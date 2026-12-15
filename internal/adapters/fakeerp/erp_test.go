package fakeerp

import (
	"context"
	"sync"
	"testing"
	"time"
)

var cmd = Command{"A9", "W-1001", "L1", 41, 2}

func TestDelay(t *testing.T) {
	e := New()
	e.Configure(Faults{DelayMS: 1000})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := e.Complete(ctx, cmd); err != context.DeadlineExceeded || e.Snapshot().OnHand != 10 {
		t.Fatal(err)
	}
}
func TestDropReply(t *testing.T) {
	e := New()
	e.Configure(Faults{DropReply: true})
	if _, err := e.Complete(t.Context(), cmd); err != ErrLost {
		t.Fatal(err)
	}
	r, ok := e.Lookup(cmd.Key)
	if !ok || r.Transaction != "TX-9" || r.Draft != "F9" || !r.Released {
		t.Fatal(r)
	}
	e.Configure(Faults{})
	retry, err := e.Complete(t.Context(), cmd)
	if err != nil || retry != r || e.Snapshot().OnHand != 8 {
		t.Fatal(retry, err)
	}
}
func TestPartial(t *testing.T) {
	e := New()
	e.Configure(Faults{Partial: true})
	r, _ := e.Complete(t.Context(), cmd)
	if r.Status != "partial" || !r.OrderClosed || r.Consumed != 2 || r.Released || r.Draft != "" || !e.Snapshot().Frozen || e.Snapshot().Completed {
		t.Fatal(r)
	}
}
func TestReject(t *testing.T) {
	e := New()
	e.Configure(Faults{Reject: true})
	r, _ := e.Complete(t.Context(), cmd)
	if r.Status != "rejected" || r.Transaction != "" || e.Snapshot().OnHand != 10 {
		t.Fatal(r)
	}
}
func TestVersionAndKey(t *testing.T) {
	e := New()
	c := cmd
	c.Version--
	r, _ := e.Complete(t.Context(), c)
	if r.Status != "version_conflict" || e.Snapshot().Version != 41 {
		t.Fatal(r)
	}
	if _, err := e.Complete(t.Context(), cmd); err != ErrConflict {
		t.Fatal(err)
	}
}
func TestConcurrentReplay(t *testing.T) {
	e := New()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := e.Complete(t.Context(), cmd); err != nil || r.Status != "completed" {
				t.Error(r, err)
			}
		}()
	}
	wg.Wait()
	if s := e.Snapshot(); s.OnHand != 8 || s.Version != 42 || s.Calls != 20 {
		t.Fatal(s)
	}
}
