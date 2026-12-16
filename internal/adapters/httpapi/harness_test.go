package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "pltr/contracts"
	"pltr/internal/adapters/httpapi"
	"pltr/internal/adapters/openfga"
	"pltr/internal/app"
	"pltr/internal/db"
	"pltr/internal/domain"
	"pltr/internal/ports"
	"pltr/internal/projection"
)

const (
	apiDSN      = "postgres://ops_api:localonly@127.0.0.1:25432/ops?sslmode=disable"
	pipelineDSN = "postgres://ops_pipeline:localonly@127.0.0.1:25432/ops?sslmode=disable"
	bucket      = "http://127.0.0.1:29000/evidence"
	storeFile   = "../../../.local/store.json"
)

// require 在 npm run api 下（PLTR_API_INTEGRATION=1）服務不可用就是失敗，不是略過。
// 沒設環境變數時整個整合測試略過，單獨執行 go test ./... 才不會因為沒有服務而失敗。
func require(t *testing.T) {
	t.Helper()
	if os.Getenv("PLTR_API_INTEGRATION") != "1" {
		t.Skip("integration test: run npm run api after npm run reset")
	}
}

var base = domain.Baseline().Now()

// testClock 可由測試推進，驅動 180 秒過期判斷。
type testClock struct{ offset atomic.Int64 }

func (c *testClock) Now() time.Time          { return base.Add(time.Duration(c.offset.Load())) }
func (c *testClock) Advance(d time.Duration) { c.offset.Add(int64(d)) }
func (c *testClock) Set(d time.Duration)     { c.offset.Store(int64(d)) }

// memAuth 讓測試為每個臨時使用者註冊 token。
type memAuth struct {
	mu     sync.Mutex
	tokens map[string]ports.Identity
}

func (a *memAuth) Authenticate(r *http.Request) (ports.Identity, error) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	a.mu.Lock()
	defer a.mu.Unlock()
	if id, ok := a.tokens[token]; ok && token != "" {
		return id, nil
	}
	return ports.Identity{}, ports.ErrUnauthenticated
}

func (a *memAuth) add(token string, id ports.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens[token] = id
}

// gate 包住真正的 OpenFGA，可模擬授權服務失聯。
type gate struct {
	ports.Authorizer
	down  atomic.Bool
	calls atomic.Int64
}

func (g *gate) Check(ctx context.Context, user, relation, object string) (bool, error) {
	g.calls.Add(1)
	if g.down.Load() {
		return false, ports.ErrAuthzUnavailable
	}
	return g.Authorizer.Check(ctx, user, relation, object)
}

func (g *gate) ListObjects(ctx context.Context, user, relation, objectType string) ([]string, error) {
	g.calls.Add(1)
	if g.down.Load() {
		return nil, ports.ErrAuthzUnavailable
	}
	return g.Authorizer.ListObjects(ctx, user, relation, objectType)
}

type env struct {
	fga    *openfga.Client
	store  *db.Store
	gate   *gate
	clock  *testClock
	auth   *memAuth
	srv    *httptest.Server
	active atomic.Int64 // 進行中的 handler 數，用來驗證斷線後資源釋放
}

func newEnv(t *testing.T, cfg httpapi.Config, maxConns int32) *env {
	t.Helper()
	require(t)
	fga, err := openfga.FromStoreFile("http://127.0.0.1:28080", storeFile)
	if err != nil {
		t.Fatal("run npm run reset first:", err)
	}
	store, err := db.Open(t.Context(), apiDSN, maxConns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	e := &env{fga: fga, store: store, gate: &gate{Authorizer: fga}, clock: &testClock{}, auth: &memAuth{tokens: map[string]ports.Identity{}}}
	svc := &app.Service{DB: store, Authz: e.gate, Clock: e.clock, SnapshotTTL: 30 * time.Minute, EventRetention: 24 * time.Hour}
	handler := httpapi.NewHandler(svc, e.auth, cfg)
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.active.Add(1)
		defer e.active.Add(-1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

var fast = httpapi.Config{Heartbeat: 150 * time.Millisecond, Poll: 20 * time.Millisecond}

type response struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r response) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("status %d body %s: %v", r.Status, r.Body, err)
	}
}

func (e *env) do(t *testing.T, method, token, path string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, e.srv.URL+"/ops/v1"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return response{res.StatusCode, res.Header, body}
}

func (e *env) get(t *testing.T, token, path string) response { return e.do(t, "GET", token, path) }

// problemOf 要求回應是 problem+json 並回傳它。
func problemOf(t *testing.T, r response, status int, code string) api.Problem {
	t.Helper()
	var p api.Problem
	if r.Status != status || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/problem+json") {
		t.Fatalf("want %d problem+json, got %d %s %s", status, r.Status, r.Header.Get("Content-Type"), r.Body)
	}
	r.json(t, &p)
	if p.Code != code || p.TraceId == "" || p.Status != status {
		t.Fatalf("want code %s with trace_id, got %+v", code, p)
	}
	return p
}

// 錯誤與拒絕回應不得含 SQL、憑證或來源原文。
var forbiddenText = []string{"SQLSTATE", "select ", "insert ", "postgres", "localonly", "password", "ops_api", "pgx", "relation \"", "SECRET-RAW"}

func assertClean(t *testing.T, r response) {
	t.Helper()
	lower := strings.ToLower(string(r.Body))
	for _, bad := range forbiddenText {
		if strings.Contains(lower, strings.ToLower(bad)) {
			t.Fatalf("response leaks %q: %s", bad, r.Body)
		}
	}
}

// ---- 事件串流讀取 ----

type frame struct{ Event, ID, Data string }

type stream struct {
	frames chan frame
	closed chan struct{}
	cancel context.CancelFunc
	status int
	header http.Header
}

func (e *env) open(t *testing.T, token, query, lastEventID string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/ops/v1/events"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	s := &stream{frames: make(chan frame, 1024), closed: make(chan struct{}), cancel: cancel, status: res.StatusCode, header: res.Header}
	t.Cleanup(cancel)
	go func() {
		defer close(s.closed)
		defer res.Body.Close()
		scanner := bufio.NewScanner(res.Body)
		var f frame
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				if f.Event != "" {
					s.frames <- f
				}
				f = frame{}
			case strings.HasPrefix(line, "event: "):
				f.Event = line[len("event: "):]
			case strings.HasPrefix(line, "id: "):
				f.ID = line[len("id: "):]
			case strings.HasPrefix(line, "data: "):
				f.Data = line[len("data: "):]
			}
		}
	}()
	return s
}

// next 回傳下一個非心跳訊息；timeout 內沒有就回傳 ok=false。
func (s *stream) next(timeout time.Duration) (frame, bool) {
	deadline := time.After(timeout)
	for {
		select {
		case f := <-s.frames:
			if f.Event == "heartbeat" {
				continue
			}
			return f, true
		case <-deadline:
			return frame{}, false
		case <-s.closed:
			select {
			case f := <-s.frames:
				if f.Event != "heartbeat" {
					return f, true
				}
			default:
				return frame{}, false
			}
		}
	}
}

// heartbeats 等到至少 n 個心跳，期間收到的非心跳訊息一併回傳。
func (s *stream) heartbeats(t *testing.T, n int) []frame {
	t.Helper()
	var others []frame
	deadline := time.After(10 * time.Second)
	for n > 0 {
		select {
		case f := <-s.frames:
			if f.Event == "heartbeat" {
				n--
			} else {
				others = append(others, f)
			}
		case <-deadline:
			t.Fatal("timed out waiting for heartbeat")
		case <-s.closed:
			t.Fatal("stream closed while waiting for heartbeat")
		}
	}
	return others
}

func (s *stream) done(timeout time.Duration) bool {
	select {
	case <-s.closed:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (f frame) decode(t *testing.T) api.StreamEvent {
	t.Helper()
	var ev api.StreamEvent
	if err := json.Unmarshal([]byte(f.Data), &ev); err != nil {
		t.Fatalf("bad event data %q: %v", f.Data, err)
	}
	return ev
}

// ---- 以管線建立的租戶 ----

type world struct {
	t       *testing.T
	e       *env
	tenant  uuid.UUID
	p       projection.Pipeline
	site    map[string]uuid.UUID
	order   map[string]uuid.UUID // "A/W-00001" -> object_id
	tuples  []openfga.Tuple
	version int64
}

func (w *world) key(site string, n int) string { return fmt.Sprintf("%s/W-%05d", site, n) }

var due = json.RawMessage(`"2026-12-15T10:30:00+08:00"`)

func event(site string, n int, version int64, status string) projection.Event {
	return projection.Event{Site: site, Key: fmt.Sprintf("W-%05d", n), Version: version,
		Status: json.RawMessage(`"` + status + `"`), Due: due}
}

func (w *world) batch(events ...projection.Event) projection.Batch {
	w.version++
	var buf bytes.Buffer
	for _, e := range events {
		if err := json.NewEncoder(&buf).Encode(e); err != nil {
			w.t.Fatal(err)
		}
	}
	mode := "delta"
	if w.version == 1 {
		mode = "full"
	}
	data := buf.Bytes()
	return projection.Batch{Run: fmt.Sprintf("r%d", w.version), Source: "erp", Mode: mode, After: w.version - 1, Through: w.version,
		CoveredAt: base.Add(time.Duration(w.e.clock.offset.Load())), Pages: 1,
		Fetch: func(context.Context, int) ([]byte, error) { return data, nil }}
}

// publish 發佈一批來源事件（第一批為全量，之後為增量）。
func (w *world) publish(events ...projection.Event) {
	w.t.Helper()
	if _, err := w.p.Run(w.t.Context(), w.batch(events...)); err != nil {
		w.t.Fatal(err)
	}
}

// newWorld 建立一個獨立租戶：sites 為 據點 -> 工單數。同時寫入 OpenFGA 的租戶、據點、工單關係。
func newWorld(t *testing.T, e *env, sites map[string]int) *world {
	t.Helper()
	w := &world{t: t, e: e, tenant: uuid.New(), site: map[string]uuid.UUID{}, order: map[string]uuid.UUID{}}
	w.p = projection.Pipeline{DSN: pipelineDSN, Tenant: w.tenant, Bucket: bucket, ModelCommit: "api-test"}
	var events []projection.Event
	for site, n := range sites {
		for i := 1; i <= n; i++ {
			events = append(events, event(site, i, 1, "in_progress"))
		}
	}
	w.publish(events...)
	err := e.store.Read(t.Context(), w.tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(t.Context(), `select attrs->>'site',display_key,object_id::text,site_id::text from object_current`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var site, key, object, siteID string
			if err = rows.Scan(&site, &key, &object, &siteID); err != nil {
				return err
			}
			w.site[site] = uuid.MustParse(siteID)
			w.order[site+"/"+key] = uuid.MustParse(object)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	tenant := "tenant:" + w.tenant.String()
	for _, source := range app.KnownSources {
		w.relate(tenant, "tenant", "source:"+w.tenant.String()+"_"+source)
	}
	for site, id := range w.site {
		w.relate(tenant, "tenant", "site:"+id.String())
		for key, object := range w.order {
			if strings.HasPrefix(key, site+"/") {
				w.relate("site:"+id.String(), "site", "work_order:"+object.String())
			}
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, tuple := range w.tuples {
			_ = e.fga.Write(ctx, nil, []openfga.Tuple{tuple})
		}
	})
	return w
}

func (w *world) relate(user, relation, object string) {
	w.t.Helper()
	tuple := openfga.Tuple{User: user, Relation: relation, Object: object}
	if err := w.e.fga.Write(w.t.Context(), []openfga.Tuple{tuple}, nil); err != nil {
		w.t.Fatal(err)
	}
	w.tuples = append(w.tuples, tuple)
}

func (w *world) unrelate(user, relation, object string) {
	w.t.Helper()
	if err := w.e.fga.Write(w.t.Context(), nil, []openfga.Tuple{{User: user, Relation: relation, Object: object}}); err != nil {
		w.t.Fatal(err)
	}
}

// user 註冊一個此租戶的使用者並回傳 token。名稱帶租戶前綴，不會與其他測試的關係混用。
func (w *world) user(name string) (token, ref string) {
	full := name + "-" + w.tenant.String()[:8]
	token = "tok-" + full
	w.e.auth.add(token, ports.Identity{Tenant: w.tenant, User: full})
	return token, "user:" + full
}

func (w *world) siteRef(site string) string { return "site:" + w.site[site].String() }

func (w *world) dashboard(token, query string) api.Dashboard {
	w.t.Helper()
	r := w.e.get(w.t, token, "/dashboard"+query)
	if r.Status != 200 {
		w.t.Fatalf("dashboard: %d %s", r.Status, r.Body)
	}
	var d api.Dashboard
	r.json(w.t, &d)
	return d
}

func card(d api.Dashboard, kind api.CardKind) *int {
	for _, c := range d.Cards {
		if c.Kind == kind {
			return c.Value
		}
	}
	return nil
}

func rawJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func jsonInto(b []byte, v any) error { return json.Unmarshal(b, v) }

// exec 以管線角色在此租戶的交易內執行 SQL（造資料用，API 角色沒有這些權限）。
func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	ctx := w.t.Context()
	c, err := pgx.Connect(ctx, pipelineDSN)
	if err != nil {
		w.t.Fatal(err)
	}
	defer c.Close(ctx)
	err = pgx.BeginTxFunc(ctx, c, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select set_config('app.tenant_id',$1,true)", w.tenant.String()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
}
