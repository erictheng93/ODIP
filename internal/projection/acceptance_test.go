package projection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"pltr/internal/domain"
)

func erpCalls(t *testing.T) int {
	t.Helper()
	res, err := http.Get("http://127.0.0.1:28090/state")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var state struct{ ERP struct{ Calls *int } }
	if err = json.NewDecoder(res.Body).Decode(&state); err != nil || state.ERP.Calls == nil {
		t.Fatal("missing simulator calls", err)
	}
	return *state.ERP.Calls
}

func businessHash(t *testing.T, p Pipeline) string {
	t.Helper()
	var n int
	var hash string
	query(t, p, `select count(*),encode(sha256(convert_to(string_agg(jsonb_build_array(attrs->>'site',display_key,status,
 to_char(due_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))::text,E'\n' order by attrs->>'site',display_key),'UTF8')),'hex')
 from object_current where frozen_reason is distinct from 'tombstone'`, &n, &hash)
	if n != 10003 {
		t.Fatal(n)
	}
	return hash
}

func TestT05(t *testing.T) {
	p := fixture(t)
	if erpCalls(t) != 0 {
		t.Fatal("reset simulator before test")
	}
	var initial, full, delta []Event
	for i := 1; i <= 10005; i++ {
		e := order(i)
		if i <= 10000 {
			initial = append(initial, e)
		}
		switch {
		case i <= 3:
			e.Version = 2
			e.Status = json.RawMessage(`"cancelled"`)
			delta = append(delta, e)
		case i <= 5:
			delta = append(delta, Event{Site: e.Site, Key: e.Key, Version: 2, Delete: true})
			continue
		case i > 10000:
			delta = append(delta, e)
		}
		full = append(full, e)
	}
	delta = append(delta, delta[0], delta[9])
	v1 := batch("v1", 1, initial...)
	v2 := batch("v2", 2, delta...)
	run(t, p, v1)
	stats := run(t, p, v2)
	if stats.Received != 12 || stats.Scanned != 10 || stats.Changed != 10 || stats.Duplicates != 2 {
		t.Fatal(stats)
	}
	hash := businessHash(t, p)
	for _, b := range []Batch{v2, v1, v2} {
		if run(t, p, b).Published {
			t.Fatal("replay published")
		}
	}
	var old, parent, manifestKey, sha string
	var n int
	query(t, p, `select payload->>'status' from base_history where external_key='A/W-00001' and source_version='1'`, &old)
	query(t, p, `select parent_version,manifest_key,manifest_sha256,(select count(*) from outbox where kind='release.published') from dataset_version where version='v2'`, &parent, &manifestKey, &sha, &n)
	if old != "in_progress" || parent != "v1" || n != 2 {
		t.Fatal(old, parent, n)
	}
	body, _, err := p.Bucket.request(t.Context(), "GET", manifestKey, nil)
	var m Manifest
	if err != nil || digest(body) != sha || json.Unmarshal(body, &m) != nil || len(m.Parts) != 1 || m.Parts[0].Rows != 10 {
		t.Fatal("invalid manifest", err)
	}
	if _, err = p.Bucket.read(t.Context(), m.Parts[0]); err != nil {
		t.Fatal(err)
	}
	// 由原始完整清單獨立建置，不能沿用增量投影。
	independent := fixture(t)
	run(t, independent, batch("full", 1, full...))
	if other := businessHash(t, independent); other != hash {
		t.Fatal(other, hash)
	}
	rebuild := batch("rebuild", 3, full...)
	rebuild.Mode = "full"
	run(t, p, rebuild)
	if businessHash(t, p) != hash || erpCalls(t) != 0 {
		t.Fatal("rebuild changed business data or posted to ERP")
	}
	t.Logf("received=%d scanned=%d changed=%d active=10003 sha256=%s ERP calls=0", stats.Received, stats.Scanned, stats.Changed, hash)
}

func TestT07(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	a := order(1)
	a.Status = json.RawMessage(`"open"`)
	a.Version = 2
	b := a
	b.Version = 3
	b.Status = json.RawMessage(`"cancelled"`)
	// 同秒、同鍵逆序到達，包含重疊窗口的舊版。
	delta := batch("v2", 2, b, order(1), a, order(2))
	original := delta.Fetch
	delta.Fetch = func(ctx context.Context, page int) ([]byte, error) {
		for _, name := range []string{"scheduled1", "scheduled2"} {
			if _, err := p.Run(ctx, batch(name, 2)); !errors.Is(err, ErrBusy) {
				return nil, fmt.Errorf("lease: %v", err)
			}
		}
		return original(ctx, page)
	}
	run(t, p, delta)
	var version, status string
	var versions int
	query(t, p, `select base_version,status,(select count(*) from base_history) from object_current where display_key='W-00001'`, &version, &status, &versions)
	if version != "3" || status != "cancelled" || versions != 4 {
		t.Fatal(version, status, versions)
	}
	overlap := batch("v3", 3, b, a, order(2))
	result := run(t, p, overlap)
	if result.Changed != 0 || result.Older != 1 || result.Duplicates != 2 {
		t.Fatal(result)
	}
	var count int
	query(t, p, `select count(*) from base_history`, &count)
	if count != 4 {
		t.Fatal(count)
	}
}

func TestT13(t *testing.T) {
	p := fixture(t)
	missing := order(2)
	missing.Due = nil
	completed := order(3)
	completed.Status = json.RawMessage(`"completed"`)
	completed.Completed = json.RawMessage(`"2026-12-15T01:30:00Z"`)
	run(t, p, batch("v1", 1, order(1), missing, order(1), completed))
	var first string
	for _, minutes := range []int{40, 41} {
		d, err := p.Snapshot(t.Context(), now.Add(time.Duration(minutes)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if minutes == 40 {
			first = d.ID
		}
		stored, err := p.SnapshotMetrics(t.Context(), d.ID)
		if err != nil || len(stored.CompletedToday.Yes) != 1 {
			t.Fatal(err, stored)
		}
		soon, late := 1, 0
		if minutes == 41 {
			soon, late = 0, 1
		}
		if len(stored.DueSoon.Yes) != soon || len(stored.Overdue.Yes) != late || len(stored.MissingDeadline.Yes) != 1 {
			t.Fatal(stored)
		}
		for _, pair := range [][2]domain.Matches{{d.Metrics.DueSoon, stored.DueSoon}, {d.Metrics.Overdue, stored.Overdue}, {d.Metrics.MissingDeadline, stored.MissingDeadline}} {
			n, known := pair[0].Count()
			if !known || n != len(pair[1].Yes) {
				t.Fatal(pair)
			}
		}
	}
	old, err := p.SnapshotMetrics(t.Context(), first)
	if err != nil || len(old.DueSoon.Yes) != 1 || len(old.Overdue.Yes) != 0 {
		t.Fatal(err, old)
	}
}

func TestT15(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	shift := batch("shift1", 1)
	shift.Source = "shift"
	shift.Mode = "delta"
	run(t, p, shift)
	check := func(seconds int, stale bool) {
		d, err := p.Snapshot(t.Context(), now.Add(time.Duration(seconds)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		_, erp := d.Metrics.StaleSources.Yes["erp"]
		_, schedule := d.Metrics.StaleSources.Yes["shift"]
		action := d.AvailableActions[0]
		if schedule || erp != stale || action.Name != "complete" || action.Enabled == stale || (action.Reason == "stale_source") != stale || !d.Coverage["shift"].Equal(now) {
			t.Fatal(d)
		}
	}
	check(180, false)
	check(181, true)
	heartbeat := batch("empty", 2)
	heartbeat.CoveredAt = now.Add(181 * time.Second)
	run(t, p, heartbeat)
	check(181, false)
}
