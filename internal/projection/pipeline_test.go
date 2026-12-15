package projection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pltr/internal/domain"
)

const bucket = "http://127.0.0.1:29000/evidence"

var now = domain.Baseline().Now()
var due = json.RawMessage(`"2026-12-15T10:30:00+08:00"`)
var working = json.RawMessage(`"in_progress"`)

func fixture(t *testing.T) Pipeline {
	t.Helper()
	if os.Getenv("PLTR_INTEGRATION") != "1" {
		t.Skip("npm run pipeline")
	}
	p := Pipeline{DSN: "postgres://ops_pipeline:localonly@127.0.0.1:25432/ops?sslmode=disable", Tenant: uuid.New(), Bucket: bucket, ModelCommit: os.Getenv("PLTR_MODEL")}
	if p.ModelCommit == "" {
		p.ModelCommit = "local"
	}
	t.Log("tenant", p.Tenant)
	return p
}
func batch(run string, n int64, events ...Event) Batch {
	var buf bytes.Buffer
	for _, e := range events {
		if err := json.NewEncoder(&buf).Encode(e); err != nil {
			panic(err)
		}
	}
	mode := "delta"
	if n == 1 {
		mode = "full"
	}
	return Batch{Run: run, Source: "erp", Mode: mode, After: n - 1, Through: n, CoveredAt: now, Pages: 1, Fetch: func(context.Context, int) ([]byte, error) { return buf.Bytes(), nil }}
}
func order(i int) Event {
	return Event{Site: "A", Key: fmt.Sprintf("W-%05d", i), Version: 1, Status: working, Due: due}
}
func run(t *testing.T, p Pipeline, b Batch) Stats {
	t.Helper()
	result, err := p.Run(t.Context(), b)
	if err != nil {
		t.Fatal(b.Run, err)
	}
	return result
}
func query(t *testing.T, p Pipeline, sql string, dest ...any) {
	t.Helper()
	ctx := t.Context()
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	err = p.transaction(ctx, c, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql).Scan(dest...) })
	if err != nil {
		t.Fatal(err)
	}
}
func baseline(t *testing.T, p Pipeline) {
	t.Helper()
	run(t, p, batch("v1", 1, order(1)))
}

func TestRejectedBeforeLanding(t *testing.T) {
	for _, tc := range []struct {
		run, reason, wantVersion string
		through                  int64
	}{
		{"cursor-gap", "cursor or coverage regression/gap", "v1", 3},
		{"missing-baseline", "missing full baseline", "", 1},
	} {
		t.Run(tc.run, func(t *testing.T) {
			p := fixture(t)
			if tc.wantVersion != "" {
				baseline(t, p)
			}
			b := batch(tc.run, tc.through)
			b.Mode = "delta"
			b.Fetch = func(context.Context, int) ([]byte, error) {
				t.Fatal("unexpected fetch before validation")
				return nil, nil
			}
			_, err := p.Run(t.Context(), b)
			var rejected invalid
			if !errors.As(err, &rejected) || rejected.reason != tc.reason {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}

			var state, detail, version string
			var finished, emptyInputs bool
			var attempts int
			query(t, p, `select r.state, coalesce(r.error,''), r.finished_at is not null,
  count(a.attempt), coalesce(bool_and(a.inputs='[]'::jsonb and a.state='quarantined'),false),
  coalesce((select version from active_release where dataset='work_orders'),'')
from source_run r left join source_attempt a using (tenant_id,source_id,run_id)
where r.source_id='erp' and r.mode='delta'
group by r.tenant_id,r.source_id,r.run_id`, &state, &detail, &finished, &attempts, &emptyInputs, &version)
			if state != "quarantined" || detail != tc.reason || !finished || attempts != 1 || !emptyInputs || version != tc.wantVersion {
				t.Fatalf("state=%s error=%q finished=%t attempts=%d emptyInputs=%t version=%q", state, detail, finished, attempts, emptyInputs, version)
			}
		})
	}
}

func TestT09(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	e := order(1)
	e.Version = 2
	e.Due = nil
	run(t, p, batch("absent", 2, e))
	var value time.Time
	var origin string
	query(t, p, "select due_at,provenance->>'due_at' from object_current", &value, &origin)
	if !value.Equal(now.Add(40*time.Minute)) || origin != "v1" {
		t.Fatal(value, origin)
	}
	e.Version = 3
	e.Due = json.RawMessage("null")
	bad := batch("null", 3, e)
	e.Version = 2
	e.Status = json.RawMessage(`"cancelled"`)
	e.Due = nil
	empty := batch("empty", 3)
	empty.Mode = "full"
	for _, b := range []Batch{bad, batch("conflict", 3, e), empty} {
		var violation invalid
		if _, err := p.Run(t.Context(), b); !errors.As(err, &violation) {
			t.Fatalf("%s: %v", b.Run, err)
		}
	}
	var count int
	query(t, p, `select count(*) from source_run where state='quarantined' and quarantine_reasons::text like '%A/W-00001%'`, &count)
	if count != 2 {
		t.Fatal(count)
	}
	run(t, p, batch("old", 3, order(1)))
	var version string
	query(t, p, "select base_version,due_at from object_current", &version, &value)
	if version != "2" || !value.Equal(now.Add(40*time.Minute)) {
		t.Fatal(version, value)
	}
	e.Version = 3
	e.Status = nil
	e.Due = json.RawMessage(`{"clear":true}`)
	run(t, p, batch("clear", 4, e))
	query(t, p, "select count(*) from object_current where due_at is null and status='in_progress'", &count)
	if count != 1 {
		t.Fatal(count)
	}
}

func TestT06(t *testing.T) {
	p := fixture(t)
	baseline(t, p)
	b := batch("retry", 2)
	b.Pages = 3
	b.Fetch = func(_ context.Context, page int) ([]byte, error) {
		if page == 3 {
			return nil, errors.New("page fault")
		}
		return json.Marshal(order(page + 1))
	}
	if _, err := p.Run(t.Context(), b); err == nil || !strings.Contains(err.Error(), "page 3") {
		t.Fatal(err)
	}
	check := func() {
		var version string
		var cursor string
		var count int
		query(t, p, `select a.version,r.cursor_through,(select count(*) from object_current) from active_release a join source_run r on a.version=r.run_id`, &version, &cursor, &count)
		if version != "v1" || cursor != "1" || count != 1 {
			t.Fatal(version, cursor, count)
		}
	}
	check()
	b.Fetch = func(_ context.Context, page int) ([]byte, error) {
		if page != 3 {
			t.Fatal("refetched landed page")
		}
		return json.Marshal(order(4))
	}
	target, _ := url.Parse("http://127.0.0.1:29000")
	proxy := httputil.NewSingleHostReverseProxy(target)
	fault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, ".manifest.json") {
			http.Error(w, "fault", 503)
			return
		}
		r.Host = target.Host
		proxy.ServeHTTP(w, r)
	}))
	defer fault.Close()
	p.Bucket = Bucket(fault.URL + "/evidence")
	if _, err := p.Run(t.Context(), b); err == nil || !strings.Contains(err.Error(), ".manifest.json: 503") {
		t.Fatal(err)
	}
	check()
	p.Bucket = bucket
	b.Fetch = func(context.Context, int) ([]byte, error) { return nil, errors.New("unexpected extraction") }
	run(t, p, b)
	var failures, total int
	query(t, p, `select count(*),(select count(*) from object_current) from source_attempt where state='failed'`, &failures, &total)
	if failures != 2 || total != 4 {
		t.Fatal(failures, total)
	}
}
