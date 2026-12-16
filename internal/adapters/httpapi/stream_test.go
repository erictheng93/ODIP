package httpapi_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	api "pltr/contracts"
	"pltr/internal/adapters/httpapi"
)

const wait = 5 * time.Second

func eventsOf(t *testing.T, s *stream, n int) []api.StreamEvent {
	t.Helper()
	var out []api.StreamEvent
	for len(out) < n {
		f, ok := s.next(wait)
		if !ok {
			t.Fatalf("got %d events, want %d", len(out), n)
		}
		if f.Event == "reset" {
			t.Fatalf("unexpected reset: %s", f.Data)
		}
		ev := f.decode(t)
		if f.Event != string(ev.Kind) || f.ID != ev.EventId {
			t.Fatalf("frame name/id must be kind/event_id: %+v", f)
		}
		out = append(out, ev)
	}
	return out
}

func noEvent(t *testing.T, s *stream, within time.Duration) {
	t.Helper()
	if f, ok := s.next(within); ok {
		t.Fatalf("unexpected event delivered: %+v", f)
	}
}

// S1-11：事件只含識別與版本，不含欄位值。
func TestStreamPayloadHasNoFieldValues(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 2})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	cursor := w.dashboard(token, "").StreamCursor

	s := e.open(t, token, "?cursor="+cursor, "")
	if s.status != 200 || !strings.HasPrefix(s.header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %s", s.status, s.header.Get("Content-Type"))
	}
	w.publish(event("A", 1, 2, "cancelled"))

	got := eventsOf(t, s, 2)
	if got[0].Kind != api.ObjectChanged || got[0].ObjectId == nil || *got[0].ObjectId != w.order["A/W-00001"].String() || got[0].Revision == nil || *got[0].Revision != 2 {
		t.Fatalf("object event: %+v", got[0])
	}
	if got[1].Kind != api.MetricsChanged || got[1].ObjectId != nil || got[1].Revision != nil || got[1].ReleaseId == nil {
		t.Fatalf("metrics event: %+v", got[1])
	}
	// 以原始 JSON 檢查：鍵只能是這五個，且文字中沒有狀態值或期限。
	w.publish(event("A", 2, 2, "completed"))
	for i := 0; i < 2; i++ {
		f, ok := s.next(wait)
		if !ok {
			t.Fatal("missing event")
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal([]byte(f.Data), &keys); err != nil {
			t.Fatal(err)
		}
		for k := range keys {
			switch k {
			case "event_id", "kind", "object_id", "revision", "release_id":
			default:
				t.Fatalf("event carries field %q: %s", k, f.Data)
			}
		}
		for _, secret := range []string{"cancelled", "completed", "in_progress", "2026-12-15", "due_at", "status"} {
			if strings.Contains(f.Data, secret) {
				t.Fatalf("event leaks %q: %s", secret, f.Data)
			}
		}
	}
}

// 心跳是具名事件，不是註解行，間隔可調。
func TestStreamHeartbeatIsNamedEvent(t *testing.T) {
	e := newEnv(t, httpapi.Config{Heartbeat: 100 * time.Millisecond, Poll: 20 * time.Millisecond}, 2)
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	s := e.open(t, token, "", "")
	start := time.Now()
	s.heartbeats(t, 3)
	if time.Since(start) > 3*time.Second {
		t.Fatal("heartbeat interval is not configurable")
	}
}

// S1-10 伺服器端：斷線後以 Last-Event-ID 補送，不重複、依序；過期游標收到 reset。
func TestStreamResume(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 3})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	cursor := w.dashboard(token, "").StreamCursor
	if cursor == "" {
		t.Fatal("dashboard has no stream cursor")
	}

	first := e.open(t, token, "?cursor="+cursor, "")
	w.publish(event("A", 1, 2, "cancelled"))
	seen := eventsOf(t, first, 2)
	first.cancel()
	first.done(wait)

	// 斷線期間又發佈兩批。
	w.publish(event("A", 2, 2, "cancelled"))
	w.publish(event("A", 3, 2, "cancelled"))

	// 網址上仍是舊 cursor，瀏覽器重連時帶 Last-Event-ID，後者為準。
	second := e.open(t, token, "?cursor="+cursor, seen[len(seen)-1].EventId)
	got := eventsOf(t, second, 4)
	want := []string{w.order["A/W-00002"].String(), "", w.order["A/W-00003"].String(), ""}
	for i, ev := range got {
		if want[i] == "" {
			if ev.Kind != api.MetricsChanged {
				t.Fatalf("event %d: %+v", i, ev)
			}
			continue
		}
		if ev.ObjectId == nil || *ev.ObjectId != want[i] {
			t.Fatalf("event %d: %+v want %s", i, ev, want[i])
		}
		if ev.EventId == seen[0].EventId || ev.EventId == seen[1].EventId {
			t.Fatal("already delivered event was sent again")
		}
	}
	noEvent(t, second, 300*time.Millisecond)

	// 從中間續傳：只補送該事件之後的。
	third := e.open(t, token, "", seen[0].EventId)
	again := eventsOf(t, third, 5)
	if again[0].EventId != seen[1].EventId {
		t.Fatalf("resume must start right after the given id: %+v", again[0])
	}

	// 沒有游標：從現在開始，不補送歷史。
	fresh := e.open(t, token, "", "")
	noEvent(t, fresh, 400*time.Millisecond)
	w.publish(event("A", 1, 3, "in_progress"))
	eventsOf(t, fresh, 2)
}

func TestStreamExpiredCursorGetsReset(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	w.publish(event("A", 1, 2, "cancelled"))

	newest := w.dashboard(token, "")
	old := uuid.NewString()
	w.exec(`insert into outbox(event_id,tenant_id,seq,kind,object_id,revision,release_id,created_at)
 select $2,$1,coalesce(max(seq),0)+1,'object_changed',$3,1,1,now()-interval '48 hours' from outbox where tenant_id=$1`,
		w.tenant, old, w.order["A/W-00001"])

	for name, c := range map[string]struct{ query, header string }{
		"event older than retention header": {"", old},
		"event older than retention cursor": {"?cursor=" + old, ""},
		"unknown event id":                  {"", uuid.NewString()},
		"garbage":                           {"?cursor=not-a-cursor", ""},
		"numeric cursor from the future":    {"?cursor=999999", ""},
	} {
		s := e.open(t, token, c.query, c.header)
		f, ok := s.next(wait)
		if !ok || f.Event != "reset" {
			t.Fatalf("%s: got %+v ok=%v", name, f, ok)
		}
		if strings.Contains(f.Data, "object_id") {
			t.Fatalf("%s: reset carries event data: %s", name, f.Data)
		}
		if !s.done(wait) {
			t.Fatalf("%s: stream must close after reset", name)
		}
	}
	// 插入舊事件之前取得的水位仍可用：串流保持開啟，並補送水位之後的那一則。
	ok := e.open(t, token, "?cursor="+newest.StreamCursor, "")
	if f, got := ok.next(wait); !got || f.Event != "object_changed" {
		t.Fatalf("valid cursor must resume, got %+v", f)
	}
	if ok.done(100 * time.Millisecond) {
		t.Fatal("valid cursor must stay open")
	}
}

// 逐事件授權：不同據點、不同租戶、大螢幕與無關係的人只收到自己能看的事件。
func TestStreamAuthorizationPerEvent(t *testing.T) {
	e := newEnv(t, fast, 6)
	w := newWorld(t, e, map[string]int{"A": 1, "B": 1})
	other := newWorld(t, e, map[string]int{"A": 1})

	supA, ref := w.user("supA")
	w.relate(ref, "supervisor", w.siteRef("A"))
	supB, ref := w.user("supB")
	w.relate(ref, "supervisor", w.siteRef("B"))
	wall, ref := w.user("wall")
	w.relate(ref, "wallboard", w.siteRef("A"))
	nobody, _ := w.user("nobody")
	outsider, ref := other.user("sup")
	other.relate(ref, "supervisor", other.siteRef("A"))

	open := func(token string, w *world) *stream {
		return e.open(t, token, "?cursor="+w.dashboardCursor(token), "")
	}
	sA, sB, sWall, sNobody, sOutsider := open(supA, w), open(supB, w), e.open(t, wall, "", ""), e.open(t, nobody, "", ""), open(outsider, other)

	w.publish(event("A", 1, 2, "cancelled"))

	got := eventsOf(t, sA, 2)
	if got[0].ObjectId == nil || *got[0].ObjectId != w.order["A/W-00001"].String() || got[1].Kind != api.MetricsChanged {
		t.Fatalf("site A supervisor: %+v", got)
	}
	// B 據點主管：看不到 A 的物件事件。tenant 層的 metrics_changed 他有權收（他有可看的據點），
	// 但不得出現任何物件識別。
	for {
		f, ok := sB.next(400 * time.Millisecond)
		if !ok {
			break
		}
		ev := f.decode(t)
		if ev.Kind != api.MetricsChanged || ev.ObjectId != nil {
			t.Fatalf("site B supervisor received %+v", ev)
		}
	}
	// 大螢幕只有指標事件。
	ws := eventsOf(t, sWall, 1)
	if ws[0].Kind != api.MetricsChanged {
		t.Fatalf("wallboard: %+v", ws)
	}
	noEvent(t, sWall, 300*time.Millisecond)
	// 沒有任何關係的人、另一租戶的人：什麼都收不到。
	noEvent(t, sNobody, 300*time.Millisecond)
	noEvent(t, sOutsider, 100*time.Millisecond)

	// 另一租戶發佈：本租戶任何人都收不到。
	other.publish(event("A", 1, 2, "cancelled"))
	noEvent(t, sA, 400*time.Millisecond)
	noEvent(t, sB, 100*time.Millisecond)
	if got := eventsOf(t, sOutsider, 2); got[0].ObjectId == nil || *got[0].ObjectId != other.order["A/W-00001"].String() {
		t.Fatalf("outsider: %+v", got)
	}
}

func (w *world) dashboardCursor(token string) string { return w.dashboard(token, "").StreamCursor }

// S1-12：撤權後下一則事件不再送出，不沿用先前的允許結果。
func TestStreamRevocationStopsNextEvent(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 2})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	s := e.open(t, token, "?cursor="+w.dashboardCursor(token), "")

	w.publish(event("A", 1, 2, "cancelled"))
	eventsOf(t, s, 2)

	w.unrelate(ref, "supervisor", w.siteRef("A"))
	w.publish(event("A", 2, 2, "cancelled"))
	// 連線仍在（心跳照常），但撤權之後的事件一則都不能送出，包含指標事件。
	if leaked := s.heartbeats(t, 3); len(leaked) != 0 {
		t.Fatalf("event delivered after revocation: %+v", leaked)
	}
}

// 授權服務失聯：不送、不略過、不推進游標；恢復後以 Last-Event-ID 重連可補齊。
func TestStreamFailsClosedAndLosesNothing(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	cursor := w.dashboardCursor(token)
	s := e.open(t, token, "?cursor="+cursor, "")

	e.gate.down.Store(true)
	w.publish(event("A", 1, 2, "cancelled"))
	if _, ok := s.next(2 * time.Second); ok {
		t.Fatal("event delivered while authorization was down")
	}
	if !s.done(wait) {
		t.Fatal("stream must end when authorization cannot be confirmed")
	}
	e.gate.down.Store(false)
	again := e.open(t, token, "?cursor="+cursor, "")
	got := eventsOf(t, again, 2)
	if got[0].ObjectId == nil || *got[0].ObjectId != w.order["A/W-00001"].String() {
		t.Fatalf("event lost across outage: %+v", got)
	}
}

// 慢速或落後太多的訂閱者：收到 reset 並被斷線，伺服器不阻塞。
func TestStreamOverflowResets(t *testing.T) {
	e := newEnv(t, httpapi.Config{Heartbeat: time.Second, Poll: 20 * time.Millisecond, MaxLag: 2, BatchSize: 2}, 4)
	w := newWorld(t, e, map[string]int{"A": 4})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	cursor := w.dashboardCursor(token)
	w.publish(event("A", 1, 2, "cancelled"), event("A", 2, 2, "cancelled"), event("A", 3, 2, "cancelled"))

	s := e.open(t, token, "?cursor="+cursor, "")
	f, ok := s.next(wait)
	if !ok || f.Event != "reset" {
		t.Fatalf("lagging subscriber must be reset, got %+v", f)
	}
	if !s.done(wait) {
		t.Fatal("lagging subscriber must be disconnected")
	}
}

// 用戶端斷線後，伺服器端的 handler 與連線資源要釋放。
func TestStreamReleasesResourcesOnDisconnect(t *testing.T) {
	e := newEnv(t, fast, 4)
	w := newWorld(t, e, map[string]int{"A": 1})
	token, ref := w.user("sup")
	w.relate(ref, "supervisor", w.siteRef("A"))
	var streams []*stream
	for i := 0; i < 5; i++ {
		streams = append(streams, e.open(t, token, "", ""))
	}
	deadline := time.Now().Add(wait)
	for e.active.Load() < 5 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.active.Load() < 5 {
		t.Fatalf("only %d handlers active", e.active.Load())
	}
	for _, s := range streams {
		s.cancel()
	}
	for e.active.Load() > 0 && time.Now().Before(deadline.Add(wait)) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.active.Load(); n != 0 {
		t.Fatalf("%d handlers still running after clients disconnected", n)
	}
	if n := e.store.Pool().Stat().AcquiredConns(); n != 0 {
		t.Fatalf("%d database connections still held", n)
	}
}

// 沒有身分就不開串流。
func TestStreamRefusedWithoutIdentity(t *testing.T) {
	e := newEnv(t, fast, 2)
	r := e.get(t, "", "/events")
	problemOf(t, r, 401, "unauthenticated")
}
