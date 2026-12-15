package domain

import (
	"sync"
	"time"
)

type Clock interface{ Now() time.Time }

type Fixed struct {
	mu  sync.Mutex
	now time.Time
}

func Baseline() *Fixed {
	return &Fixed{now: time.Date(2026, 12, 15, 9, 50, 0, 0, time.FixedZone("Asia/Taipei", 8*3600))}
}

func (c *Fixed) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Fixed) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.now = c.now.Add(d)
	}
}

// Deadline classifies an open order at read time, even without new ERP data.
func Deadline(c Clock, due time.Time) string {
	return DeadlineAt(c.Now(), due)
}

func DeadlineAt(now, due time.Time) string {
	if due.IsZero() {
		return "missing"
	}
	remaining := due.Sub(now)
	switch {
	case remaining < 0:
		return "overdue"
	case remaining <= time.Hour:
		return "due_soon"
	default:
		return "later"
	}
}
