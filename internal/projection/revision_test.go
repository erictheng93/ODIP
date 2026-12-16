package projection

import (
	"encoding/json"
	"testing"
)

// S1-18：以相同內容再發佈一次全量，物件 revision 不變、串流不對這些物件送更新，
// 資料集版本通知仍照常一則；有變的物件照常加一。
func TestUnchangedKeepsRevision(t *testing.T) {
	p := fixture(t)
	run(t, p, batch("v1", 1, order(1), order(2), order(3)))

	revisions := func() map[string]int64 {
		t.Helper()
		var raw []byte
		query(t, p, `select coalesce(jsonb_object_agg(display_key,revision),'{}'::jsonb) from object_current`, &raw)
		out := map[string]int64{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	events := func() (objects, releases int) {
		t.Helper()
		query(t, p, `select count(*) filter (where kind='object_changed'),count(*) filter (where kind='release.published') from outbox`, &objects, &releases)
		return
	}
	before := revisions()
	objects, releases := events()
	if objects != 3 || releases != 1 || before["W-00001"] != 1 || before["W-00002"] != 1 {
		t.Fatal(before, objects, releases)
	}

	// 相同內容、新執行編號的全量重發：沒有任何物件有變。
	same := batch("v2", 2, order(1), order(2), order(3))
	same.Mode = "full"
	stats := run(t, p, same)
	if !stats.Published || stats.Changed != 0 {
		t.Fatalf("unchanged full republish: %+v", stats)
	}
	if got := revisions(); got["W-00001"] != 1 || got["W-00002"] != 1 || got["W-00003"] != 1 {
		t.Fatal("revision advanced for unchanged objects", got)
	}
	if o, r := events(); o != 3 || r != 2 {
		t.Fatalf("object events=%d (want 3) release events=%d (want 2)", o, r)
	}

	// 只有一張工單內容有變：該張加一，其餘不動，只多一則物件事件與一則版本通知。
	cancelled := order(2)
	cancelled.Version = 2
	cancelled.Status = json.RawMessage(`"cancelled"`)
	changed := batch("v3", 3, order(1), cancelled, order(3))
	changed.Mode = "full"
	stats = run(t, p, changed)
	if stats.Changed != 1 {
		t.Fatalf("changed=%d, want 1", stats.Changed)
	}
	got := revisions()
	if got["W-00001"] != 1 || got["W-00002"] != 2 || got["W-00003"] != 1 {
		t.Fatal("unexpected revisions", got)
	}
	if o, r := events(); o != 4 || r != 3 {
		t.Fatalf("object events=%d (want 4) release events=%d (want 3)", o, r)
	}
	// 來源送來更高版本但內容相同：版本與出處跟著走，revision 與事件不動。
	same5 := order(1)
	same5.Version = 5
	run(t, p, batch("v4", 4, same5))
	var baseVersion string
	query(t, p, `select base_version from object_current where display_key='W-00001'`, &baseVersion)
	if got := revisions(); got["W-00001"] != 1 || baseVersion != "5" {
		t.Fatal("identical content at a newer source version must keep revision", got, baseVersion)
	}
	if o, r := events(); o != 4 || r != 4 {
		t.Fatalf("object events=%d (want 4) release events=%d (want 4)", o, r)
	}
	var kind string
	var revision int64
	query(t, p, `select o.kind,o.revision from outbox o join object_current c using(tenant_id,object_id) where c.display_key='W-00002' order by o.seq desc limit 1`, &kind, &revision)
	if kind != "object_changed" || revision != 2 {
		t.Fatal(kind, revision)
	}
}

// 事件序號必須連續且等於提交順序，SSE 游標依賴這點。
func TestOutboxSequenceDense(t *testing.T) {
	p := fixture(t)
	run(t, p, batch("v1", 1, order(1), order(2)))
	change := order(1)
	change.Version = 2
	change.Status = json.RawMessage(`"cancelled"`)
	run(t, p, batch("v2", 2, change))
	var n, max, min int
	query(t, p, `select count(*),max(seq),min(seq) from outbox`, &n, &max, &min)
	if n != 5 || max != 5 || min != 1 {
		t.Fatal(n, max, min)
	}
	var last string
	query(t, p, `select kind from outbox order by seq desc limit 1`, &last)
	if last != "release.published" {
		t.Fatal("version notice must follow object events:", last)
	}
}
