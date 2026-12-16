package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	api "pltr/contracts"
	"pltr/internal/domain"
)

func TestResolveHidesUnauthorizedAsNotFound(t *testing.T) {
	// 不存在、存在但無權，兩者必須是同一個錯誤；只有存在且有權才放行。
	if Resolve(false, true) != ErrNotFound || Resolve(false, false) != ErrNotFound || Resolve(true, false) != ErrNotFound {
		t.Fatal("hidden objects must resolve to ErrNotFound")
	}
	if Resolve(true, true) != nil {
		t.Fatal("visible object rejected")
	}
	if Resolve(true, false) != Resolve(false, true) {
		t.Fatal("existence must not be distinguishable")
	}
}

func TestMaskedFieldHasNoValueOrProvenance(t *testing.T) {
	raw, err := json.Marshal(MaskedField())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["status"] != "masked" {
		t.Fatal(m)
	}
	for _, k := range []string{"value", "pending"} {
		if _, ok := m[k]; ok {
			t.Fatalf("masked field has %q: %s", k, raw)
		}
	}
	for _, k := range []string{"source", "source_version", "observed_at", "rule", "conflict_id"} {
		if v, ok := m[k]; ok && v != nil {
			t.Fatalf("masked field exposes %s=%v", k, v)
		}
	}
}

func TestApplyFieldPolicy(t *testing.T) {
	value := any("secret")
	in := map[string]api.FieldValue{
		"status":     {Status: api.FieldValueStatusTrusted, Value: &value},
		"technician": {Status: api.FieldValueStatusTrusted, Value: &value},
		"amount":     {Status: api.FieldValueStatusTrusted, Value: &value},
	}
	for _, c := range []struct {
		g      Grants
		masked []string
	}{
		{Grants{}, []string{"technician", "amount"}},
		{Grants{PII: true}, []string{"amount"}},
		{Grants{Amount: true}, []string{"technician"}},
		{Grants{PII: true, Amount: true}, nil},
	} {
		out := ApplyFieldPolicy(in, c.g)
		got := map[string]bool{}
		for name, f := range out {
			if f.Status == api.FieldValueStatusMasked {
				got[name] = true
				if f.Value != nil {
					t.Fatalf("%v: %s masked with value", c.g, name)
				}
			}
		}
		if len(got) != len(c.masked) {
			t.Fatalf("%v: masked %v want %v", c.g, got, c.masked)
		}
		for _, name := range c.masked {
			if !got[name] {
				t.Fatalf("%v: %s not masked", c.g, name)
			}
		}
		if out["status"].Status == api.FieldValueStatusMasked {
			t.Fatal("ordinary field masked")
		}
	}
	if in["technician"].Status != api.FieldValueStatusTrusted {
		t.Fatal("input mutated")
	}
}

func TestMaskSummary(t *testing.T) {
	tech := "T7"
	s := api.WorkOrderSummary{Technician: &tech}
	masked := MaskSummary(s, Grants{})
	if masked.Technician != nil || masked.Masked == nil || (*masked.Masked)[0] != "technician" {
		t.Fatalf("%+v", masked)
	}
	open := MaskSummary(s, Grants{PII: true})
	if open.Technician == nil || open.Masked != nil {
		t.Fatalf("%+v", open)
	}
	if s.Technician == nil {
		t.Fatal("input mutated")
	}
}

func TestAvailability(t *testing.T) {
	reason := func(a api.AvailableAction) string {
		if a.BlockedReason == nil {
			return ""
		}
		return string(*a.BlockedReason)
	}
	complete := api.AvailableActionNameComplete
	for _, c := range []struct {
		name    api.AvailableActionName
		state   ActionState
		enabled bool
		reason  string
	}{
		{complete, ActionState{Permitted: true}, true, ""},
		{complete, ActionState{Permitted: true, Stale: true}, false, "stale_source"},
		{complete, ActionState{Permitted: false, Stale: true}, false, "stale_source"},
		{complete, ActionState{Permitted: false}, false, "permission"},
		{complete, ActionState{Permitted: true, Frozen: true}, false, "frozen"},
		{api.AvailableActionNameDecide, ActionState{Permitted: true, Stale: true}, false, "stale_source"},
		{api.AvailableActionNameAssign, ActionState{Permitted: true, Stale: true}, true, ""},
		{api.AvailableActionNameReconcile, ActionState{Permitted: true, Stale: true}, true, ""},
	} {
		a := Availability(c.name, c.state)
		if a.Enabled != c.enabled || reason(a) != c.reason {
			t.Errorf("%s %+v: got enabled=%t reason=%q", c.name, c.state, a.Enabled, reason(a))
		}
	}
}

func TestERPStaleBoundary(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 50, 0, 0, time.UTC)
	at := func(seconds int) bool {
		c := now.Add(-time.Duration(seconds) * time.Second)
		return ERPStale(&c, now)
	}
	if at(180) || !at(181) {
		t.Fatal("threshold is 180 seconds, stale only after it")
	}
	if !ERPStale(nil, now) {
		t.Fatal("unknown coverage must not count as fresh")
	}
}

func TestCardsUnknownIsNullNotZero(t *testing.T) {
	var m domain.Metrics
	m.Overdue.Yes = domain.IDs{"a": {}, "b": {}}
	m.DueSoon.Unknown = domain.IDs{"c": {}}
	byKind := map[api.CardKind]api.Card{}
	for _, c := range Cards(m) {
		byKind[c.Kind] = c
	}
	if v := byKind[api.Overdue].Value; v == nil || *v != 2 {
		t.Fatalf("overdue: %+v", byKind[api.Overdue])
	}
	if c := byKind[api.DueSoon]; c.Value != nil || c.UnknownReason == nil {
		t.Fatalf("unknown total must be null with a reason: %+v", c)
	}
	if v := byKind[api.Shortage].Value; v == nil || *v != 0 {
		t.Fatalf("known empty is 0: %+v", byKind[api.Shortage])
	}
	if len(Cards(m)) != len(CardKinds()) {
		t.Fatal("missing card")
	}
}

func TestSafeQuarantineReasons(t *testing.T) {
	reasons := []string{"A/W-00001 v2: conflicting version", "cursor or coverage regression/gap", "password=hunter2 select * from x", "x\nSQLSTATE", ""}
	got := SafeQuarantineReasons("quarantined", reasons)
	if len(got) != 2 || strings.Contains(strings.Join(got, "|"), "hunter2") {
		t.Fatalf("%v", got)
	}
	for _, state := range []string{"failed", "running", "published"} {
		if r := SafeQuarantineReasons(state, reasons); len(r) != 0 {
			t.Fatalf("%s must expose no reasons: %v", state, r)
		}
	}
}

func TestBuildFieldsNeverTrustsFloats(t *testing.T) {
	due := time.Date(2026, 12, 15, 2, 30, 0, 0, time.UTC)
	version := "41"
	w := WorkOrder{ID: "1", DisplayKey: "W-1", Status: "in_progress", DueAt: &due, Revision: 3,
		Attrs: map[string]any{"site": "A", "demand_ea": "2", "amount": 12.5, "technician": "T7"},
		Prov:  map[string]any{"covered_at": "2026-12-15T01:50:00Z"}, ProvVersion: &version}
	f := BuildFields(w, nil, false)
	if f["amount"].Status != api.FieldValueStatusUnknown || f["amount"].Value != nil {
		t.Fatalf("a float amount must be unknown, not converted: %+v", f["amount"])
	}
	if v := f["demand_ea"].Value; v == nil || (*v).(string) != "2" {
		t.Fatalf("%+v", f["demand_ea"])
	}
	if f["status"].SourceVersion == nil || *f["status"].SourceVersion != "41" || f["status"].ObservedAt == nil {
		t.Fatalf("provenance missing: %+v", f["status"])
	}
	if f["tracker"].Status != api.FieldValueStatusUnknown {
		t.Fatalf("absent tracker is unknown: %+v", f["tracker"])
	}
	stale := BuildFields(w, nil, true)
	if stale["status"].Status != api.FieldValueStatusStale {
		t.Fatal("stale coverage must mark ERP fields stale")
	}
	pending := "completed"
	w.Pending = &pending
	if p := BuildFields(w, nil, false)["status"]; p.Status != api.FieldValueStatusPendingReview || p.Pending == nil {
		t.Fatalf("%+v", p)
	}
}

func TestSourceStatus(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 50, 0, 0, time.UTC)
	fresh, old := now.Add(-time.Minute), now.Add(-time.Hour)
	for _, c := range []struct {
		covered *time.Time
		state   string
		want    api.SourceHealthStatus
	}{
		{&fresh, "published", api.Fresh},
		{&old, "published", api.Stale},
		{nil, "", api.Unknown},
		{&fresh, "failed", api.Failing},
		{&fresh, "quarantined", api.Failing},
	} {
		if got := SourceStatus(c.covered, 180*time.Second, c.state, now); got != c.want {
			t.Errorf("%v %s: got %s want %s", c.covered, c.state, got, c.want)
		}
	}
}

func TestEventKindMapping(t *testing.T) {
	if k, ok := EventKind("object_changed"); !ok || k != api.ObjectChanged {
		t.Fatal(k, ok)
	}
	if k, ok := EventKind("release.published"); !ok || k != api.MetricsChanged {
		t.Fatal(k, ok)
	}
	if _, ok := EventKind("anything.else"); ok {
		t.Fatal("unknown outbox kinds must not be exposed")
	}
}

func TestOffsetCursor(t *testing.T) {
	if n, err := DecodeOffset(""); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := DecodeOffset(EncodeOffset(50)); n != 50 || err != nil {
		t.Fatal(n, err)
	}
	for _, bad := range []string{"-1", "x", "1.5"} {
		if _, err := DecodeOffset(bad); err != ErrInvalid {
			t.Fatalf("%q accepted", bad)
		}
	}
}
