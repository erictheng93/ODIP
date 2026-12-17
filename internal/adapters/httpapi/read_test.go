package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	api "pltr/contracts"
	"pltr/internal/adapters/devauth"
	"pltr/internal/ports"
)

// 固定測資（tests/fixtures/reset.sql）：兩租戶三據點，每個據點各一張 W-1001。
const (
	demoTenant   = "fe01ce2a-7fba-c8fa-faed-7c982a04e229"
	otherTenant  = "795f3202-b17c-b6bc-3d4b-771d8c6c9eaf"
	siteA        = "a58313c7-4218-421b-f932-f8e6f2b3462e"
	siteB        = "70e2204d-6457-b6a0-4f75-6f6bd70ba042"
	otherSiteA   = "7a02218a-c72a-417d-2930-31d86d889424"
	orderA       = "1b46a410-4286-2512-62c7-88e8f19e8e52"
	orderB       = "abaed45d-7b3d-da52-06ba-86bfe03da72b"
	otherOrderA  = "5f8f5b68-cf59-beff-287f-586db3ff94b7"
	tokensFile   = "../../../tests/fixtures/dev-tokens.json"
	nonexistent  = "00000000-0000-4000-8000-000000000000"
	fixtureToken = "dev-token-"
)

func fixtureEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, fast, 4)
	static, err := devauth.Load(tokensFile)
	if err != nil {
		t.Fatal(err)
	}
	// 固定使用者與測試用 token 並存：fixture token 轉交給真正的 devauth 轉接器。
	for _, user := range []string{"M1", "M2", "MB", "auditor", "wall", "T7", "other-M1"} {
		req, _ := http.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+fixtureToken+user)
		id, err := static.Authenticate(req)
		if err != nil {
			t.Fatal(user, err)
		}
		e.auth.add(fixtureToken+user, id)
	}
	// 同名但屬於另一租戶的帳號：OpenFGA 的 user:M1 在 demo 據點有關係，此帳號必須因 RLS 看不到任何東西。
	e.auth.add("same-name-other-tenant", ports.Identity{Tenant: uuid.MustParse(otherTenant), User: "M1"})
	return e
}

func tok(user string) string { return fixtureToken + user }

// S1-12（T24）：B 據點主管、另一租戶、大螢幕與唯讀帳號，對詳情、計數、清單皆取不到受限內容。
func TestT24ReadEndpoints(t *testing.T) {
	e := fixtureEnv(t)

	t.Run("detail is 404 and indistinguishable", func(t *testing.T) {
		missing := e.get(t, tok("M1"), "/work-orders/"+nonexistent)
		missingProblem := problemOf(t, missing, 404, "not_found")
		for name, c := range map[string]struct{ token, id string }{
			"B supervisor on A order":    {tok("MB"), orderA},
			"A supervisor on B order":    {tok("M1"), orderB},
			"other tenant on A order":    {tok("other-M1"), orderA},
			"same name other tenant":     {"same-name-other-tenant", orderA},
			"wallboard (read only)":      {tok("wall"), orderA},
			"A supervisor on other-A":    {tok("M1"), otherOrderA},
			"garbage id":                 {tok("M1"), "not-a-uuid"},
			"other tenant on own object": {tok("MB"), otherOrderA},
		} {
			r := e.get(t, c.token, "/work-orders/"+c.id)
			p := problemOf(t, r, 404, "not_found")
			if p.Title != missingProblem.Title || p.Type != missingProblem.Type || len(r.Body) != len(missing.Body) {
				t.Errorf("%s: denial differs from nonexistent: %s vs %s", name, r.Body, missing.Body)
			}
			if r.Header.Get("ETag") != "" {
				t.Errorf("%s: ETag leaked", name)
			}
			assertClean(t, r)
			if strings.Contains(string(r.Body), "W-1001") || strings.Contains(string(r.Body), "T7") {
				t.Errorf("%s: body leaks object content: %s", name, r.Body)
			}
		}
	})

	t.Run("allowed detail", func(t *testing.T) {
		for _, user := range []string{"M1", "M2", "T7", "auditor"} {
			r := e.get(t, tok(user), "/work-orders/"+orderA)
			if r.Status != 200 || r.Header.Get("ETag") != `"17"` {
				t.Fatalf("%s: %d etag=%q %s", user, r.Status, r.Header.Get("ETag"), r.Body)
			}
			var d api.WorkOrderDetail
			r.json(t, &d)
			if d.Id != orderA || d.DisplayKey != "W-1001" || d.Revision != 17 {
				t.Fatalf("%s: %+v", user, d)
			}
		}
		// MB 對自己據點的同名工單可看，但那是另一個物件。
		var d api.WorkOrderDetail
		e.get(t, tok("MB"), "/work-orders/"+orderB).json(t, &d)
		if d.Id != orderB || d.DisplayKey != "W-1001" {
			t.Fatalf("%+v", d)
		}
	})

	t.Run("field masking", func(t *testing.T) {
		fieldsOf := func(user string) map[string]map[string]any {
			var raw struct {
				Fields map[string]map[string]any `json:"fields"`
			}
			e.get(t, tok(user), "/work-orders/"+orderA).json(t, &raw)
			return raw.Fields
		}
		manager := fieldsOf("M1")
		if manager["technician"]["status"] != "trusted" || manager["technician"]["value"] != "T7" {
			t.Fatalf("supervisor should see technician: %v", manager["technician"])
		}
		if manager["amount"]["status"] != "unknown" {
			t.Fatalf("amount is unknown, not 0 and not masked, for a finance-capable supervisor: %v", manager["amount"])
		}
		assigned := fieldsOf("T7")
		if assigned["technician"]["status"] != "trusted" || assigned["amount"]["status"] != "masked" {
			t.Fatalf("technician sees own case but not amount: %v %v", assigned["technician"], assigned["amount"])
		}
		for _, user := range []string{"auditor"} {
			f := fieldsOf(user)
			for _, name := range []string{"technician", "amount"} {
				if f[name]["status"] != "masked" {
					t.Fatalf("%s %s not masked: %v", user, name, f[name])
				}
				if _, hasValue := f[name]["value"]; hasValue {
					t.Fatalf("%s %s masked field carries a value: %v", user, name, f[name])
				}
				if f[name]["source"] != nil || f[name]["source_version"] != nil {
					t.Fatalf("%s %s masked field carries provenance: %v", user, name, f[name])
				}
			}
		}
	})

	t.Run("dashboard counts are scoped to authorized sites", func(t *testing.T) {
		count := func(user, query string) *int {
			r := e.get(t, tok(user), "/dashboard"+query)
			if r.Status != 200 {
				t.Fatalf("%s %s: %d %s", user, query, r.Status, r.Body)
			}
			var d api.Dashboard
			r.json(t, &d)
			return card(d, api.DueSoon)
		}
		one := func(v *int) bool { return v != nil && *v == 1 }
		if !one(count("M1", "")) || !one(count("MB", "")) || !one(count("T7", "")) || !one(count("wall", "")) || !one(count("other-M1", "")) {
			t.Fatal("each single-site user sees exactly their own site's order")
		}
		if v := count("auditor", ""); v == nil || *v != 2 {
			t.Fatalf("auditor spans A and B in demo only (not other): %v", v)
		}
		if v := count("auditor", "?site="+siteB); !one(v) {
			t.Fatalf("auditor on B: %v", v)
		}
		// 其他據點、其他租戶的據點、不存在的據點：同一個答案。
		missing := problemOf(t, e.get(t, tok("MB"), "/dashboard?site="+nonexistent), 404, "not_found")
		for name, c := range map[string]struct{ user, site string }{
			"B supervisor asks for A":   {"MB", siteA},
			"A supervisor asks for B":   {"M1", siteB},
			"A supervisor asks other-A": {"M1", otherSiteA},
			"other tenant asks demo A":  {"other-M1", siteA},
			"technician asks for B":     {"T7", siteB},
			"wallboard asks for B":      {"wall", siteB},
			"malformed site":            {"M1", "A"},
		} {
			r := e.get(t, tok(c.user), "/dashboard?site="+c.site)
			p := problemOf(t, r, 404, "not_found")
			if p.Title != missing.Title {
				t.Errorf("%s: %+v", name, p)
			}
			assertClean(t, r)
		}
		// 同名帳號在另一租戶：沒有任何可看據點。
		r := e.get(t, "same-name-other-tenant", "/dashboard")
		problemOf(t, r, 403, "forbidden")
	})

	t.Run("me lists only authorized sites", func(t *testing.T) {
		sites := func(token string) []string {
			var me api.Me
			e.get(t, token, "/me").json(t, &me)
			var ids []string
			for _, s := range me.Sites {
				ids = append(ids, s.Id)
			}
			return ids
		}
		if got := sites(tok("MB")); len(got) != 1 || got[0] != siteB {
			t.Fatalf("MB: %v", got)
		}
		if got := sites(tok("other-M1")); len(got) != 1 || got[0] != otherSiteA {
			t.Fatalf("other-M1: %v", got)
		}
		if got := sites("same-name-other-tenant"); len(got) != 0 {
			t.Fatalf("authorization from another tenant leaked into /me: %v", got)
		}
		var me api.Me
		e.get(t, tok("T7"), "/me").json(t, &me)
		if len(me.Sites) != 1 || me.Sites[0].CanListWorkOrders || me.CanViewSources {
			t.Fatalf("technician: %+v", me)
		}
		e.get(t, tok("auditor"), "/me").json(t, &me)
		if !me.CanViewSources || len(me.Sites) != 2 {
			t.Fatalf("auditor: %+v", me)
		}
	})

	t.Run("list follows the snapshot and the caller", func(t *testing.T) {
		snapshot := func(user, query string) string {
			var d api.Dashboard
			e.get(t, tok(user), "/dashboard"+query).json(t, &d)
			return d.SnapshotId
		}
		var list struct {
			Items []api.WorkOrderSummary `json:"items"`
		}
		s := snapshot("M1", "")
		e.get(t, tok("M1"), "/work-orders?snapshot_id="+s+"&filter=due_soon").json(t, &list)
		if len(list.Items) != 1 || list.Items[0].Id != orderA || list.Items[0].DisplayKey != "W-1001" || list.Items[0].Site != siteA {
			t.Fatalf("%+v", list.Items)
		}
		if tech := list.Items[0].Technician; tech == nil || *tech != "T7" || list.Items[0].Masked != nil {
			t.Fatalf("supervisor sees technician: %+v", list.Items[0])
		}
		// 另一人拿到別人的快照 ID：與到期同一個答案。
		problemOf(t, e.get(t, tok("MB"), "/work-orders?snapshot_id="+s), 410, "snapshot_expired")
		problemOf(t, e.get(t, tok("other-M1"), "/work-orders?snapshot_id="+s), 410, "snapshot_expired")
		// 稽核可清單，但個資遮罩：值為 null、欄位名在 masked。
		as := snapshot("auditor", "?site="+siteA)
		r := e.get(t, tok("auditor"), "/work-orders?snapshot_id="+as)
		r.json(t, &list)
		if len(list.Items) != 1 || list.Items[0].Technician != nil || list.Items[0].Masked == nil || (*list.Items[0].Masked)[0] != "technician" {
			t.Fatalf("auditor list must mask technician: %s", r.Body)
		}
		if strings.Contains(string(r.Body), "T7") {
			t.Fatalf("masked value leaked: %s", r.Body)
		}
		// 技師只看到自己獲派的工單，沒有整據點清單權。
		ts := snapshot("T7", "")
		r = e.get(t, tok("T7"), "/work-orders?snapshot_id="+ts)
		r.json(t, &list)
		if r.Status != 200 || len(list.Items) != 1 || list.Items[0].Id != orderA {
			t.Fatalf("technician list: %d %s", r.Status, r.Body)
		}
		// 大螢幕沒有清單權：403，不是空清單。
		ws := snapshot("wall", "")
		problemOf(t, e.get(t, tok("wall"), "/work-orders?snapshot_id="+ws), 403, "forbidden")
	})

	t.Run("sources", func(t *testing.T) {
		problemOf(t, e.get(t, tok("M1"), "/sources"), 403, "forbidden")
		problemOf(t, e.get(t, tok("wall"), "/sources"), 403, "forbidden")
		var out struct {
			Items []api.SourceHealth `json:"items"`
		}
		e.get(t, tok("auditor"), "/sources").json(t, &out)
		if len(out.Items) != 2 || out.Items[0].Status != api.Unknown || out.Items[0].CoveredAt != nil {
			t.Fatalf("no coverage must be unknown, not fresh: %+v", out.Items)
		}
	})
}

// 沒有或錯誤的憑證一律 401 problem+json，所有端點相同。
func TestUnauthenticated(t *testing.T) {
	e := fixtureEnv(t)
	for _, token := range []string{"", "nope", "dev-token-"} {
		for _, path := range []string{"/me", "/dashboard", "/work-orders?snapshot_id=x", "/work-orders/" + orderA, "/sources", "/runs/r1", "/events", "/actions"} {
			r := e.get(t, token, path)
			problemOf(t, r, 401, "unauthenticated")
			assertClean(t, r)
		}
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/ops/v1/me", nil)
	req.Header.Set("Authorization", "Basic "+fixtureToken+"M1")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 401 {
		t.Fatal("non-bearer scheme must be rejected", err)
	}
	res.Body.Close()
}

// 其餘操作屬於後續批次：回 501 problem+json，沒有任何副作用，也不因缺標頭變成別的狀態碼。
func TestOtherOperationsAreNotImplemented(t *testing.T) {
	e := fixtureEnv(t)
	for _, c := range []struct{ method, path string }{
		{"POST", "/scenarios"}, {"POST", "/work-orders/" + orderA + "/complete"}, {"POST", "/work-orders/" + orderA + "/assign"},
		{"POST", "/actions/x/decision"}, {"GET", "/actions"}, {"GET", "/actions/x"}, {"GET", "/alerts"}, {"POST", "/alerts/x/claim"},
		{"GET", "/conflicts"}, {"POST", "/sources/erp/runs"}, {"POST", "/attachments"}, {"GET", "/attachments/x/content"},
	} {
		r := e.do(t, c.method, tok("M1"), c.path)
		problemOf(t, r, 501, "not_implemented")
	}
	problemOf(t, e.get(t, tok("M1"), "/no/such/path"), 404, "not_found")
}

// 授權服務失聯時一律拒絕，不退回快取或放行。
func TestFailClosedWhenAuthorizationDown(t *testing.T) {
	e := fixtureEnv(t)
	var d api.Dashboard
	e.get(t, tok("M1"), "/dashboard").json(t, &d)
	e.gate.down.Store(true)
	for _, path := range []string{"/me", "/dashboard", "/work-orders/" + orderA, "/work-orders?snapshot_id=" + d.SnapshotId, "/sources"} {
		r := e.get(t, tok("M1"), path)
		problemOf(t, r, 503, "authz_unavailable")
		assertClean(t, r)
		if strings.Contains(string(r.Body), "W-1001") {
			t.Fatalf("%s leaked data while authorization was down: %s", path, r.Body)
		}
	}
	e.gate.down.Store(false)
	if r := e.get(t, tok("M1"), "/work-orders/"+orderA); r.Status != 200 {
		t.Fatalf("recovers after outage: %d", r.Status)
	}
}

// S1-12：連線池重用不外洩。兩個租戶的請求在只有 2 條連線的池上交錯並行，
// 每個回應都只能含自己租戶的資料。
func TestInterleavedTenantsDoNotLeak(t *testing.T) {
	e := newEnv(t, fast, 2)
	small := newWorld(t, e, map[string]int{"A": 3})
	large := newWorld(t, e, map[string]int{"A": 5})
	type actor struct {
		w            *world
		token        string
		want         int
		own, foreign string
	}
	var actors []actor
	for _, w := range []*world{small, large} {
		token, ref := w.user("sup")
		w.relate(ref, "supervisor", w.siteRef("A"))
		actors = append(actors, actor{w: w, token: token, want: len(w.order)})
	}
	actors[0].own, actors[0].foreign = small.order["A/W-00001"].String(), large.order["A/W-00001"].String()
	actors[1].own, actors[1].foreign = large.order["A/W-00001"].String(), small.order["A/W-00001"].String()

	var wg sync.WaitGroup
	errs := make(chan string, 1000)
	for _, a := range actors {
		for worker := 0; worker < 6; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					d := a.w.dashboard(a.token, "")
					if v := card(d, api.DueSoon); v == nil || *v != a.want {
						errs <- fmt.Sprintf("dashboard due_soon=%v want %d", v, a.want)
					}
					var list struct {
						Items []api.WorkOrderSummary `json:"items"`
					}
					r := e.get(t, a.token, "/work-orders?snapshot_id="+d.SnapshotId+"&limit=100")
					_ = r.Status
					if err := jsonInto(r.Body, &list); err != nil || len(list.Items) != a.want {
						errs <- fmt.Sprintf("list %d items want %d: %s", len(list.Items), a.want, r.Body)
					}
					for _, item := range list.Items {
						if item.Site != a.w.site["A"].String() {
							errs <- "list item from another site " + item.Site
						}
					}
					if r := e.get(t, a.token, "/work-orders/"+a.own); r.Status != 200 {
						errs <- fmt.Sprintf("own object %d", r.Status)
					}
					if r := e.get(t, a.token, "/work-orders/"+a.foreign); r.Status != 404 {
						errs <- fmt.Sprintf("foreign object %d", r.Status)
					}
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	// 池內不可殘留租戶設定：以擁有 API 角色的新交易不設租戶，必須看到 0 列。
	var n int
	if err := e.store.Pool().QueryRow(t.Context(), "select count(*) from object_current").Scan(&n); err != nil || n != 0 {
		t.Fatalf("connection without tenant context sees %d rows (err %v)", n, err)
	}
}

// T13：翻頁之間第一張工單延後到期，原快照仍依最初的期限順序逐筆回傳。
func TestSnapshotOrderAcrossPages(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 2})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	path := "/work-orders?snapshot_id=" + w.dashboard(token, "").SnapshotId + "&limit=1"
	type page struct {
		Items []api.WorkOrderSummary `json:"items"`
		Next  *string                `json:"next_cursor"`
	}
	var first, second page
	e.get(t, token, path).json(t, &first)
	if len(first.Items) != 1 || first.Items[0].DisplayKey != "W-00001" || first.Next == nil {
		t.Fatalf("first page: %+v", first)
	}
	changed := event("A", 1, 2, "in_progress")
	changed.Due = []byte(`"2026-12-16T10:30:00+08:00"`)
	w.publish(changed)
	e.get(t, token, path+"&cursor="+*first.Next).json(t, &second)
	if len(second.Items) != 1 || second.Items[0].DisplayKey != "W-00002" || second.Next != nil {
		t.Fatalf("second page: %+v", second)
	}
}

// 410：不存在、亂碼、到期、別人的快照都是同一個答案。
func TestSnapshotGone(t *testing.T) {
	e := fixtureEnv(t)
	for _, id := range []string{nonexistent, "garbage", uuid.NewString()} {
		problemOf(t, e.get(t, tok("M1"), "/work-orders?snapshot_id="+id), 410, "snapshot_expired")
	}
	// 到期：直接把一筆快照的建立時間改成很久以前（管線角色有 insert，用它新增一筆舊的）。
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	d := w.dashboard(token, "")
	if r := e.get(t, token, "/work-orders?snapshot_id="+d.SnapshotId); r.Status != 200 {
		t.Fatalf("fresh snapshot: %d %s", r.Status, r.Body)
	}
	old := uuid.NewString()
	user := strings.TrimPrefix(ref, "user:")
	w.exec(`insert into metric_snapshot(tenant_id,snapshot_id,computed_at,release_id,covered_at,metrics,site_ids,owner,created_at)
 values($1,$2,now(),1,'{}','{}',array[$3::uuid],$4,now()-interval '2 hours')`, w.tenant, old, w.site["A"].String(), user)
	r := e.get(t, token, "/work-orders?snapshot_id="+old)
	problemOf(t, r, 410, "snapshot_expired")
	assertClean(t, r)
}

func TestDashboardAsOfAndUnknown(t *testing.T) {
	e := fixtureEnv(t)
	at := func(ts string) api.Dashboard {
		var d api.Dashboard
		r := e.get(t, tok("M1"), "/dashboard?site="+siteA+"&as_of="+ts)
		r.json(t, &d)
		return d
	}
	// T13：10:30 當刻仍是即將到期，10:31 轉逾期。
	d := at("2026-12-15T10:30:00%2B08:00")
	if *card(d, api.DueSoon) != 1 || *card(d, api.Overdue) != 0 {
		t.Fatalf("10:30: %+v", d.Cards)
	}
	d = at("2026-12-15T10:31:00%2B08:00")
	if *card(d, api.DueSoon) != 0 || *card(d, api.Overdue) != 1 {
		t.Fatalf("10:31: %+v", d.Cards)
	}
	// 固定測資沒有發佈覆蓋：來源新鮮度未知，卡片是 null 而不是 0。
	for _, c := range d.Cards {
		if c.Kind == api.StaleSources && (c.Value != nil || c.UnknownReason == nil) {
			t.Fatalf("unknown coverage must be null with a reason: %+v", c)
		}
	}
	if d.StreamCursor == "" || time.Since(d.ComputedAt) < 0 {
		t.Fatalf("%+v", d)
	}
}
