// Package fakeerp models the single demo/A/W-1001 completion in the acceptance plan.
package fakeerp

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Faults struct {
	DelayMS                    int
	DropReply, Partial, Reject bool
}
type Command struct {
	Key, Order, Line  string
	Version, Quantity int
}
type Receipt struct {
	Command                    Command
	Status, Transaction, Draft string
	Consumed                   int
	OrderClosed, Released      bool
}
type State struct {
	Version, OnHand, Calls int
	Completed, Frozen      bool
	Faults                 Faults
}
type ERP struct {
	mu       sync.Mutex
	state    State
	receipts map[string]Receipt
}

func New() *ERP {
	return &ERP{state: State{Version: 41, OnHand: 10}, receipts: make(map[string]Receipt)}
}
func (e *ERP) Configure(f Faults) { e.mu.Lock(); defer e.mu.Unlock(); e.state.Faults = f }
func (e *ERP) Snapshot() State    { e.mu.Lock(); defer e.mu.Unlock(); return e.state }
func (e *ERP) Lookup(key string) (Receipt, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.receipts[key]
	return r, ok
}

var ErrLost = errors.New("reply lost")
var ErrConflict = errors.New("key reused with different command")

func (e *ERP) Complete(ctx context.Context, c Command) (Receipt, error) {
	e.mu.Lock()
	e.state.Calls++
	f := e.state.Faults
	e.mu.Unlock()
	if f.DelayMS > 0 {
		timer := time.NewTimer(time.Duration(f.DelayMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return Receipt{}, ctx.Err()
		case <-timer.C:
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if c.Key == "" {
		return Receipt{}, errors.New("missing key")
	}
	r, ok := e.receipts[c.Key]
	if ok && r.Command != c {
		return Receipt{}, ErrConflict
	}
	if !ok {
		s := &e.state
		r.Command = c
		switch {
		case c.Version != s.Version:
			r.Status = "version_conflict"
		case f.Reject || s.Completed || s.Frozen || c.Order != "W-1001" || c.Line != "L1" || c.Quantity <= 0 || c.Quantity > s.OnHand-3:
			r.Status = "rejected"
		default:
			s.Version++
			s.OnHand -= c.Quantity
			r.Transaction = "TX-9"
			r.Consumed = c.Quantity
			r.OrderClosed = true
			if f.Partial {
				s.Frozen = true
				r.Status = "partial"
			} else {
				s.Completed = true
				r.Status = "completed"
				r.Released = true
				r.Draft = "F9"
			}
		}
		e.receipts[c.Key] = r
	}
	if f.DropReply {
		return Receipt{}, ErrLost
	}
	return r, nil
}
