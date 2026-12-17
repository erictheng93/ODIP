package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	api "pltr/contracts"
	"pltr/internal/projection"
)

// T15、T24：平台維運沒有據點總覽權，仍能收到更新並查閱各來源的同名建置。
func TestSourceScopedRuns(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("ops")
	w.relate(ref, "platform_ops", "tenant:"+w.tenant.String())
	s := e.open(t, token, "", "")
	shift := projection.Batch{Run: "r1", Source: "shift", Mode: "delta", Through: 1, CoveredAt: base, Pages: 1,
		Fetch: func(context.Context, int) ([]byte, error) { return nil, nil }}
	if _, err := w.p.Run(t.Context(), shift); err != nil {
		t.Fatal(err)
	}
	if ev := eventsOf(t, s, 1)[0]; ev.Kind != api.SourceChanged || ev.ReleaseId != nil || ev.ObjectId != nil || ev.Revision != nil {
		t.Fatalf("unexpected source notification: %+v", ev)
	}
	for _, source := range []string{"erp", "shift"} {
		var run api.Run
		e.get(t, token, "/runs/r1?source_id="+source).json(t, &run)
		if run.SourceId != source || run.RunId != "r1" {
			t.Fatalf("expected %s/r1, got %+v", source, run)
		}
	}
	problemOf(t, e.get(t, token, "/runs/r1"), 404, "not_found")
	problemOf(t, e.get(t, token, "/runs/r1?source_id=missing"), 404, "not_found")
}

func actionOf(t *testing.T, d api.WorkOrderDetail, name api.AvailableActionName) api.AvailableAction {
	t.Helper()
	for _, a := range d.AvailableActions {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("action %s missing", name)
	return api.AvailableAction{}
}

// S1-9 的 API 部分：ERP 覆蓋停滯 180 秒仍可完工，181 秒停用且原因為來源過期；
// 空批成功後恢復；班表不受影響。
func TestStaleSourceDisablesComplete(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	shift := projection.Batch{Run: "s1", Source: "shift", Mode: "delta", After: 0, Through: 1, CoveredAt: base, Pages: 1,
		Fetch: func(context.Context, int) ([]byte, error) { return nil, nil }}
	if _, err := w.p.Run(t.Context(), shift); err != nil {
		t.Fatal(err)
	}
	object := w.order["A/W-00001"]
	tech, ref := w.user("tech")
	w.relate(ref, "technician", w.siteRef("A"))
	w.relate(ref, "assigned_technician", "work_order:"+object.String())
	sup, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))

	detail := func(token string) api.WorkOrderDetail {
		var d api.WorkOrderDetail
		r := e.get(t, token, "/work-orders/"+object.String())
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		r.json(t, &d)
		return d
	}
	stale := func(token string) (int, bool) {
		d := w.dashboard(token, "")
		v := card(d, api.StaleSources)
		if v == nil {
			t.Fatalf("stale_sources unknown with both sources covered: %+v", d.Cards)
		}
		shiftStale := false
		for _, s := range d.StaleSources {
			if s.SourceId == "shift" {
				shiftStale = true
			}
		}
		return *v, shiftStale
	}

	e.clock.Set(180 * time.Second)
	if a := actionOf(t, detail(tech), api.AvailableActionNameComplete); !a.Enabled || a.BlockedReason != nil {
		t.Fatalf("180s must still allow complete: %+v", a)
	}
	if n, shiftStale := stale(sup); n != 0 || shiftStale {
		t.Fatalf("180s: stale=%d", n)
	}

	e.clock.Set(181 * time.Second)
	a := actionOf(t, detail(tech), api.AvailableActionNameComplete)
	if a.Enabled || a.BlockedReason == nil || *a.BlockedReason != api.AvailableActionBlockedReasonStaleSource {
		t.Fatalf("181s must disable complete as stale_source: %+v", a)
	}
	// 其他人看到同樣的原因（主管本來就不能提出完工，但來源過期對所有人相同）。
	if a := actionOf(t, detail(sup), api.AvailableActionNameComplete); a.Enabled || *a.BlockedReason != api.AvailableActionBlockedReasonStaleSource {
		t.Fatalf("supervisor: %+v", a)
	}
	n, shiftStale := stale(sup)
	d := w.dashboard(sup, "")
	if n != 1 || shiftStale || len(d.StaleSources) != 1 || d.StaleSources[0].SourceId != "erp" || d.StaleSources[0].ThresholdSeconds != 180 {
		t.Fatalf("181s: stale=%d %+v", n, d.StaleSources)
	}
	// 欄位狀態也標示為過期，不假裝是最新。
	var raw struct {
		Fields map[string]map[string]any `json:"fields"`
	}
	e.get(t, sup, "/work-orders/"+object.String()).json(t, &raw)
	if raw.Fields["status"]["status"] != "stale" {
		t.Fatalf("fields must be stale: %v", raw.Fields["status"])
	}

	// 空批成功（只更新覆蓋時間）後恢復。
	w.publish()
	if a := actionOf(t, detail(tech), api.AvailableActionNameComplete); !a.Enabled {
		t.Fatalf("empty successful batch must restore complete: %+v", a)
	}
	if n, _ := stale(sup); n != 0 {
		t.Fatalf("after heartbeat: stale=%d", n)
	}
	// 沒有權限的動作原因是 permission，不是 enabled。
	if a := actionOf(t, detail(sup), api.AvailableActionNameComplete); a.Enabled || *a.BlockedReason != api.AvailableActionBlockedReasonPermission {
		t.Fatalf("supervisor cannot propose completion: %+v", a)
	}
}

// S1-13：GET /sources 與 /runs/{id} 不外送 source_run.error 的原文。
func TestSourcesNeverExposeRawErrors(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	aud, ref := w.user("aud")
	w.relate(ref, "auditor", "tenant:"+w.tenant.String())
	sup, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))

	boom := projection.Batch{Run: "boom", Source: "erp", Mode: "delta", After: 1, Through: 2, CoveredAt: base.Add(time.Minute), Pages: 1,
		Fetch: func(context.Context, int) ([]byte, error) {
			return nil, errors.New(`SECRET-RAW-TEXT password=hunter2 select * from "secret_table" SQLSTATE 28P01`)
		}}
	if _, err := w.p.Run(t.Context(), boom); err == nil {
		t.Fatal("run should fail")
	}

	r := e.get(t, aud, "/sources")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	assertClean(t, r)
	for _, bad := range []string{"hunter2", "secret_table", "SECRET", "28P01"} {
		if strings.Contains(string(r.Body), bad) {
			t.Fatalf("/sources leaks %q: %s", bad, r.Body)
		}
	}
	var sources struct {
		Items []api.SourceHealth `json:"items"`
	}
	r.json(t, &sources)
	erp := sources.Items[0]
	if erp.SourceId != "erp" || erp.Status != api.Failing || erp.LastGoodRunId == nil || *erp.LastGoodRunId != "r1" || erp.ActiveVersion == nil || *erp.ActiveVersion != "r1" {
		t.Fatalf("erp health: %+v", erp)
	}
	if shift := sources.Items[1]; shift.Status != api.Unknown {
		t.Fatalf("shift never ran: %+v", shift)
	}

	run := e.get(t, aud, "/runs/boom")
	assertClean(t, run)
	var failed api.Run
	run.json(t, &failed)
	if failed.State != api.Failed || failed.QuarantineReasons == nil || len(*failed.QuarantineReasons) != 0 {
		t.Fatalf("failed run must not carry error text: %s", run.Body)
	}

	// 被隔離的執行會列出原因，但只限管線以固定句型產生的內容。
	w.exec(`update source_run set state='quarantined',quarantine_reasons=$2::jsonb where tenant_id=$1 and source_id='erp' and run_id='boom'`, w.tenant,
		`["A/W-00001 v2: conflicting version","password=hunter2 select * from x"]`)
	run = e.get(t, aud, "/runs/boom")
	var quarantined api.Run
	run.json(t, &quarantined)
	if quarantined.QuarantineReasons == nil || len(*quarantined.QuarantineReasons) != 1 || (*quarantined.QuarantineReasons)[0] != "A/W-00001 v2: conflicting version" {
		t.Fatalf("reasons must be filtered: %s", run.Body)
	}
	good := e.get(t, aud, "/runs/r1")
	var published api.Run
	good.json(t, &published)
	if published.State != api.Published || published.Version == nil || *published.Version != "r1" || published.Inputs == nil || len(*published.Inputs) != 1 ||
		!strings.HasPrefix((*published.Inputs)[0], "sha256:") || strings.Contains(string(good.Body), "evidence/") {
		t.Fatalf("published run: %s", good.Body)
	}

	// 沒有資料健康權限：清單 403，執行詳情與不存在同為 404。
	problemOf(t, e.get(t, sup, "/sources"), 403, "forbidden")
	missing := problemOf(t, e.get(t, sup, "/runs/does-not-exist"), 404, "not_found")
	denied := problemOf(t, e.get(t, sup, "/runs/boom"), 404, "not_found")
	if missing.Title != denied.Title {
		t.Fatal("denied run is distinguishable from a missing one")
	}
}
