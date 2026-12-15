package domain

import (
	"testing"
	"time"
)

func assertIDs(t *testing.T, m Matches, want ...string) {
	t.Helper()
	if n, known := m.Count(); !known || n != len(want) {
		t.Fatalf("got %+v want %v", m, want)
	}
	for _, id := range want {
		if _, ok := m.Yes[id]; !ok {
			t.Fatalf("missing %s in %+v", id, m)
		}
	}
}

// T13，靜止快照僅推進傳入的計算時間。
func TestDeadlineSnapshot(t *testing.T) {
	due := Baseline().Now().Add(40 * time.Minute)
	order := Order{ID: "A-W1001", Due: due}
	s := Snapshot{Version: "v41", Orders: []Order{order, order, {ID: "B-W1001"}, {ID: "done", Confirmed: true, Due: due}, {ID: "void", Cancelled: true, Due: due}}}
	for _, tc := range []struct {
		offset time.Duration
		want   string
	}{
		{-time.Hour - time.Nanosecond, "later"}, {-time.Hour, "due_soon"}, {0, "due_soon"}, {time.Minute, "overdue"},
	} {
		s.Now = due.Add(tc.offset)
		if got := DeadlineAt(s.Now, due); got != tc.want {
			t.Fatalf("%v: %s", s.Now, got)
		}
		m := s.Metrics()
		if m.Version != s.Version || m.ComputedAt != s.Now {
			t.Fatal(m)
		}
		assertIDs(t, m.MissingDeadline, "B-W1001")
		var soon, late []string
		if tc.want == "due_soon" {
			soon = []string{order.ID}
		}
		if tc.want == "overdue" {
			late = []string{order.ID}
		}
		assertIDs(t, m.DueSoon, soon...)
		assertIDs(t, m.Overdue, late...)
	}
}

func TestShortageAndBusinessDay(t *testing.T) {
	now := Baseline().Now()
	midnight := time.Date(2026, 12, 15, 0, 0, 0, 0, now.Location()).UTC()
	one, two := qty(t, "1"), qty(t, "2")
	s := Snapshot{Now: now, Version: "v", Orders: []Order{
		{ID: "partial", Due: now, Needs: []Need{{one, Quantity{}}, {two, one}}},
		{ID: "equal", Needs: []Need{{two, two}}},
		{ID: "done", Confirmed: true, CompletedAt: midnight},
		{ID: "yesterday", Confirmed: true, CompletedAt: midnight.Add(-time.Nanosecond)},
		{ID: "pending", CompletedAt: now},
		{ID: "void", Confirmed: true, Cancelled: true, CompletedAt: now},
	}}
	m := s.Metrics()
	assertIDs(t, m.Shortage, "partial")
	assertIDs(t, m.DueSoon, "partial")
	assertIDs(t, m.CompletedToday, "done")
	s.Orders = append(s.Orders, Order{ID: "missing", Needs: []Need{{Required: two}}})
	m = s.Metrics()
	if _, known := m.Shortage.Count(); known || len(m.Shortage.Unknown) != 1 {
		t.Fatal(m.Shortage)
	}
}

// T15，過期與已受理待查都採嚴格大於。
func TestTimeThresholds(t *testing.T) {
	now := Baseline().Now()
	accepted := now.Add(-5 * time.Minute)
	s := Snapshot{Now: now, Version: "v", Actions: []Action{
		{"a", Accepted, accepted, false}, {"u", Unknown, time.Time{}, false}, {"u", Unknown, time.Time{}, false},
		{"p", Partial, time.Time{}, false}, {"resolved", Partial, time.Time{}, true}, {"done", Confirmed, accepted, false},
	}, Sources: []Coverage{
		{"erp", now.Add(-180 * time.Second), 180 * time.Second}, {"shift", now.Add(-26 * time.Hour), 26 * time.Hour},
	}}
	m := s.Metrics()
	assertIDs(t, m.WritebackPending, "u", "p")
	assertIDs(t, m.StaleSources)
	s.Now = now.Add(time.Second)
	m = s.Metrics()
	assertIDs(t, m.WritebackPending, "u", "p", "a")
	assertIDs(t, m.StaleSources, "erp", "shift")
	s.Sources[0].CoveredAt = s.Now
	assertIDs(t, s.Metrics().StaleSources, "shift")
	s.Sources[0].CoveredAt = time.Time{}
	s.Actions[0].AcceptedAt = time.Time{}
	m = s.Metrics()
	if _, ok := m.StaleSources.Count(); ok {
		t.Fatal("unknown coverage")
	}
	if _, ok := m.WritebackPending.Count(); ok {
		t.Fatal("unknown acceptance")
	}
}
