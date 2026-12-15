package domain

import "time"

// Snapshot 由呼叫端提供同一授權範圍、同一版本的資料。
// Now 的時區是據點當地時區，ID 使用穩定唯一鍵，不使用工單顯示號。
type Snapshot struct {
	Version string
	Now     time.Time
	Orders  []Order
	Actions []Action
	Sources []Coverage
}

type Order struct {
	ID                   string
	Due, CompletedAt     time.Time
	Cancelled, Confirmed bool
	Needs                []Need
}

// 每個 Need 代表一桶合計後的需求，可用量已排除本操作的預留。
type Need struct{ Required, Available Quantity }
type Action struct {
	ID         string
	State      CommandState
	AcceptedAt time.Time
	Resolved   bool
}
type Coverage struct {
	ID        string
	CoveredAt time.Time
	Threshold time.Duration
}

type IDs map[string]struct{}

// Matches 保留鑽取用的唯一鍵。缺值時不能將已知筆數當成總數。
type Matches struct{ Yes, Unknown IDs }

func (m Matches) Count() (int, bool) { return len(m.Yes), len(m.Unknown) == 0 }
func (m *Matches) record(id string, yes, known bool) {
	if yes {
		if m.Yes == nil {
			m.Yes = make(IDs)
		}
		m.Yes[id] = struct{}{}
		delete(m.Unknown, id)
	} else if !known {
		if _, ok := m.Yes[id]; ok {
			return
		}
		if m.Unknown == nil {
			m.Unknown = make(IDs)
		}
		m.Unknown[id] = struct{}{}
	}
}

type Metrics struct {
	Version                           string
	ComputedAt                        time.Time
	Overdue, DueSoon, MissingDeadline Matches
	Shortage, WritebackPending        Matches
	StaleSources, CompletedToday      Matches
}

func (o Order) Open() bool { return !o.Confirmed && !o.Cancelled }

func (o Order) Shortage() (bool, bool) {
	known := true
	for _, n := range o.Needs {
		if !n.Required.known || !n.Available.known {
			known = false
			continue
		}
		if n.Required.value.GreaterThan(n.Available.value) {
			return true, true
		}
	}
	return false, known
}

func (o Order) CompletedToday(now time.Time) (bool, bool) {
	if !o.Confirmed || o.Cancelled {
		return false, true
	}
	if o.CompletedAt.IsZero() {
		return false, false
	}
	local := o.CompletedAt.In(now.Location())
	return !local.After(now) && local.Year() == now.Year() && local.YearDay() == now.YearDay(), true
}

func (a Action) WritebackPending(now time.Time) (bool, bool) {
	if a.Resolved {
		return false, true
	}
	switch a.State {
	case Unknown, Partial:
		return true, true
	case Accepted:
		if a.AcceptedAt.IsZero() {
			return false, false
		}
		return now.Sub(a.AcceptedAt) > 5*time.Minute, true
	}
	return false, true
}

func (c Coverage) Stale(now time.Time) (bool, bool) {
	if c.CoveredAt.IsZero() || c.Threshold <= 0 {
		return false, false
	}
	return now.Sub(c.CoveredAt) > c.Threshold, true
}

func (s Snapshot) Metrics() Metrics {
	m := Metrics{Version: s.Version, ComputedAt: s.Now}
	for _, o := range s.Orders {
		if o.Open() {
			switch DeadlineAt(s.Now, o.Due) {
			case "overdue":
				m.Overdue.record(o.ID, true, true)
			case "due_soon":
				m.DueSoon.record(o.ID, true, true)
			case "missing":
				m.MissingDeadline.record(o.ID, true, true)
			}
			yes, known := o.Shortage()
			m.Shortage.record(o.ID, yes, known)
		}
		yes, known := o.CompletedToday(s.Now)
		m.CompletedToday.record(o.ID, yes, known)
	}
	for _, a := range s.Actions {
		yes, known := a.WritebackPending(s.Now)
		m.WritebackPending.record(a.ID, yes, known)
	}
	for _, c := range s.Sources {
		yes, known := c.Stale(s.Now)
		m.StaleSources.record(c.ID, yes, known)
	}
	return m
}
