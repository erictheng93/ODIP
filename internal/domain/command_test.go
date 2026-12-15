package domain

import (
	"testing"
	"testing/quick"
)

// 獨立依 §05 列出每個事件可接受的前態，非法事件須保留原狀。
func expected(state CommandState, event CommandEvent) (CommandState, bool) {
	switch event {
	case Approve:
		return Queued, state == Submitted
	case ReturnProposal:
		return Rejected, state == Submitted
	case Cancel:
		return Cancelled, state == Submitted || state == Queued
	case Expire:
		return Expired, state == Submitted
	case Claim:
		return Dispatching, state == Queued
	case ERPAccepted:
		return Accepted, state == Dispatching
	case NoEffectRejected:
		return Rejected, state == Dispatching || state == Unknown
	case ResultUncertain:
		return Unknown, state == Dispatching || state == Accepted
	case PartialEvidence:
		return Partial, state == Dispatching || state == Accepted || state == Unknown
	case ReconciledAllFour:
		return Confirmed, state == Accepted || state == Unknown
	case CompensationVerified:
		return Compensated, state == Partial
	}
	return state, false
}

func TestCommandNeverRegresses(t *testing.T) {
	rank := map[CommandState]int{Submitted: 1, Queued: 2, Dispatching: 3, Accepted: 4, Unknown: 5, Partial: 6, Confirmed: 7, Rejected: 7, Cancelled: 7, Expired: 7, Compensated: 7}
	property := func(events []uint8) bool {
		for start := range rank {
			c := Command{State: start, Version: 41}
			for _, n := range events {
				event := CommandEvent(n % 14)
				version := c.Version
				if n >= 224 {
					version--
				}
				next, ok := c.Advance(version, event)
				target, legal := expected(c.State, event)
				if ok != (legal && version == c.Version) {
					return false
				}
				if !ok {
					if next != c {
						return false
					}
					continue
				}
				if next.State != target || next.Version != c.Version+1 || rank[next.State] <= rank[c.State] {
					return false
				}
				c = next
			}
		}
		return true
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 3000}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandBlockingAndLookup(t *testing.T) {
	c := Command{State: Submitted, Version: 1, BlockedReason: "conflict"}
	if next, ok := c.Advance(c.Version, Approve); ok || next != c {
		t.Fatalf("blocked approval: got %+v, ok=%v; want unchanged %+v, ok=false", next, ok, c)
	}
	c.State = Queued
	if next, ok := c.Advance(1, Claim); ok || next != c {
		t.Fatal(next)
	}
	if next, ok := c.Advance(1, Cancel); !ok || next.State != Cancelled {
		t.Fatal(next)
	}
	c.State = Dispatching
	for _, step := range []struct {
		event CommandEvent
		want  CommandState
	}{{ResultUncertain, Unknown}, {ReconciledAllFour, Confirmed}} {
		next, ok := c.Advance(c.Version, step.event)
		if !ok || next.State != step.want {
			t.Fatal(next)
		}
		c = next
	}
	if next, ok := c.Advance(c.Version, ERPAccepted); ok || next != c {
		t.Fatal(next)
	}
}
