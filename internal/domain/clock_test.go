package domain

import (
	"testing"
	"time"
)

func TestDeadline(t *testing.T) {
	c := Baseline()
	due, _ := time.Parse(time.RFC3339, "2026-12-15T02:30:00Z")
	for _, tc := range []struct {
		minutes int
		want    string
	}{{0, "due_soon"}, {40, "due_soon"}, {1, "overdue"}} {
		c.Advance(time.Duration(tc.minutes) * time.Minute)
		if got := Deadline(c, due); got != tc.want {
			t.Fatalf("%v: %s", c.Now(), got)
		}
	}
	if Deadline(c, time.Time{}) != "missing" {
		t.Fatal("missing due date")
	}
}
