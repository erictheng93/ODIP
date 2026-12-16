package projection

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPublishRollback(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	// 模擬兩個對照鍵指向同一物件。staging 與歷史寫入後，投影不可套用兩次。
	ctx := t.Context()
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	err = p.transaction(ctx, c, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into identity_map(tenant_id,source_ns,external_key,object_id,mapped_by)
 select tenant_id,source_ns,'A/W-00002',object_id,'test' from identity_map where tenant_id=$1`, p.Tenant)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	change := order(1)
	change.Version = 2
	change.Status = json.RawMessage(`"cancelled"`)
	_, err = p.Run(ctx, batch("bad", 2, change, order(2)))
	if err == nil {
		t.Fatal("ambiguous identity mapping published")
	}
	t.Log(err)
	var releases, histories, notifications, failures int
	var status, version string
	query(t, p, `select (select count(*) from dataset_version),(select count(*) from base_history),
 (select count(*) from outbox),(select count(*) from source_run where state='failed' and covered_at is null),
 (select status from object_current),(select version from active_release)`, &releases, &histories, &notifications, &failures, &status, &version)
	if releases != 1 || histories != 1 || notifications != 2 || failures != 1 || status != "in_progress" || version != "v1" {
		t.Fatal(releases, histories, notifications, failures, status, version)
	}
}

func TestTenantScope(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	other := fixture(t)
	ctx := t.Context()
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	check := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, want int) error {
		var n int
		err := q.QueryRow(ctx, "select count(*) from object_current").Scan(&n)
		if n != want {
			t.Fatalf("got %d objects, want %d", n, want)
		}
		return err
	}
	for _, s := range []Pipeline{p, other, p} {
		want := 1
		if s.Tenant == other.Tenant {
			want = 0
		}
		if err = s.transaction(ctx, c, func(tx pgx.Tx) error { return check(tx, want) }); err != nil {
			t.Fatal(err)
		}
		if err = check(c, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCleanVersionRules(t *testing.T) {
	e := order(1)
	conflict := e
	conflict.Status = json.RawMessage(`"cancelled"`)
	bad := e
	bad.Status = json.RawMessage(`{"clear":true}`)
	for _, events := range [][]Event{{e, conflict}, {bad}, {{Site: "A", Key: "x", Version: 1}}} {
		if _, err := clean(events, map[string]record{}, &Manifest{Mode: "delta"}); err == nil {
			t.Fatal(events)
		}
	}
	utc := e
	utc.Due = json.RawMessage(`"2026-12-15T02:30:00Z"`)
	m := Manifest{Mode: "delta"}
	rows, err := clean([]Event{e, utc}, map[string]record{}, &m)
	if err != nil || len(rows) != 1 || m.Counts.Duplicates != 1 {
		t.Fatal(rows, err)
	}
}
