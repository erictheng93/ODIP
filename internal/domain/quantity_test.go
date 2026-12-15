package domain

import (
	"encoding/json"
	"testing"
)

func qty(t *testing.T, s string) Quantity {
	t.Helper()
	n, err := ParseQuantity(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// S1-1、T08、T17、T22。
func TestCompletionSimulation(t *testing.T) {
	s := Stock{Version: "41", OnHand: qty(t, "10"), Reservations: []Reservation{{"other", qty(t, "3"), Active}}}
	if got := s.Available("").String(); got != "7" {
		t.Fatalf("available %s, want 7", got)
	}
	ea := Consumption{qty(t, "2"), qty(t, "1"), "ea-v1"}
	pack := Consumption{qty(t, "1"), qty(t, "10"), "pack-v2"}
	e, err := Simulate(s, []Consumption{ea})
	if err != nil || e.StockVersion != "41" || e.OnHandAfter.String() != "8" || e.AvailableAfter.String() != "5" || !e.CanSubmit() {
		t.Fatalf("two units: %+v %v", e, err)
	}
	p, err := Simulate(s, []Consumption{pack})
	if err != nil || p.Shortfall.String() != "3" || p.AvailableAfter.String() != "-3" || p.CanSubmit() {
		t.Fatalf("one pack: %+v %v", p, err)
	}
	four := Consumption{qty(t, "4"), qty(t, "1"), "ea-v1"}
	split, err := Simulate(s, []Consumption{four, four})
	if err != nil || split.Shortfall.String() != "1" || split.CanSubmit() {
		t.Fatalf("split: %+v %v", split, err)
	}
	if s.OnHand.String() != "10" || len(s.Reservations) != 1 || s.Available("").String() != "7" {
		t.Fatal("simulation changed stock")
	}
	s.Reservations = append(s.Reservations, Reservation{"mine", ea.Qty, Active}, Reservation{"old", ea.Qty, Released})
	if s.Available("").String() != "5" || s.Available("mine").String() != "7" {
		t.Fatal("active or released")
	}
	s.OnHand = qty(t, "8")
	s.Version = "42"
	s.Reservations[1].State = Reflected
	if s.Available("").String() != "5" {
		t.Fatal("double deduction")
	}
	s.UnknownReason = "missing ledger"
	for _, stock := range []Stock{s, {Version: "41"}, {Version: "41", OnHand: ea.Qty, Reservations: []Reservation{{State: Active}}}} {
		e, err := Simulate(stock, []Consumption{ea})
		if err != nil || e.AvailableBefore.Known() || e.Shortfall.Known() || e.CanSubmit() {
			t.Fatalf("unknown: %+v %v", e, err)
		}
	}
}

func TestQuantityExact(t *testing.T) {
	for _, s := range []string{"", "1e2", " 1", "+1", ".2", "1.", "1.0000001", "1000000000000", "-1000000000000"} {
		if _, err := ParseQuantity(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	encoded, err := json.Marshal([]Quantity{{}, qty(t, "0"), qty(t, "-0.123400")})
	if err != nil || string(encoded) != `[null,"0","-0.1234"]` {
		t.Fatal(string(encoded), err)
	}
	s := Stock{Version: "v", OnHand: qty(t, "999999999999.999999")}
	line := Consumption{qty(t, "0.1"), qty(t, "0.2"), "v"}
	e, err := Simulate(s, []Consumption{line, line, line})
	if err != nil || e.Requested.String() != "0.06" || e.AvailableAfter.String() != "999999999999.939999" {
		t.Fatal(e, err)
	}
	for _, c := range []Consumption{{qty(t, "0"), line.Qty, "v"}, {line.Qty, qty(t, "-1"), "v"}, {line.Qty, qty(t, "0.000001"), "v"}, {s.OnHand, qty(t, "2"), "v"}, {line.Qty, line.Qty, ""}} {
		if _, err := c.BaseQty(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	s.OnHand = qty(t, "1")
	s.Reservations = []Reservation{{"other", qty(t, "2.1"), Active}}
	if s.Available("").String() != "-1.1" {
		t.Fatal("negative availability lost")
	}
}
