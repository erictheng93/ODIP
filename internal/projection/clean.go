package projection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"pltr/internal/domain"
)

// 合成來源每個站點有獨立的工單編號。未提供欄位為部分更新，清空用 {"clear":true}。
type Event struct {
	Site      string          `json:"site"`
	Key       string          `json:"key"`
	Version   int64           `json:"version"`
	Status    json.RawMessage `json:"status,omitempty"`
	Due       json.RawMessage `json:"due_at,omitempty"`
	Completed json.RawMessage `json:"completed_at,omitempty"`
	Delete    bool            `json:"tombstone,omitempty"`
}

func (e Event) id() string { return e.Site + "/" + e.Key }

type record struct {
	Site      string `json:"site"`
	Key       string `json:"key"`
	Version   int64  `json:"version"`
	Status    string `json:"status"`
	Due       string `json:"due_at"`
	Completed string `json:"completed_at"`
	Deleted   bool   `json:"tombstone"`
	StatusRun string `json:"status_run"`
	DueRun    string `json:"due_run"`
}

func (r record) id() string { return r.Site + "/" + r.Key }

type invalid struct{ reason string }

func (e invalid) Error() string { return e.reason }

func field(raw json.RawMessage, base string, version int64, optional bool) (string, error) {
	change := domain.SourceChange{Version: uint64(version)}
	switch {
	case raw == nil:
		change.Presence = domain.Absent
	case string(raw) == "null":
		change.Presence = domain.Null
	case json.Unmarshal(raw, &change.Value) == nil:
		change.Presence = domain.Present
		if optional {
			t, err := time.Parse(time.RFC3339Nano, change.Value)
			if err != nil {
				return "", invalid{"invalid due_at"}
			}
			change.Value = t.UTC().Format(time.RFC3339Nano)
		}
	default:
		var clear struct {
			Clear bool `json:"clear"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&clear) != nil || !clear.Clear {
			return "", invalid{"invalid clear"}
		}
		change.Presence = domain.Clear
	}
	p := domain.MergeField(domain.MergeInput{Base: domain.Field{Value: base}, Source: change, AllowClear: optional})
	if p.Decision == domain.Quarantine {
		return "", invalid{"null or forbidden clear"}
	}
	return p.Display.Value, nil
}

func apply(old record, e Event, run string) (record, error) {
	r := old
	r.Site, r.Key, r.Version, r.Deleted = e.Site, e.Key, e.Version, e.Delete
	if e.Delete {
		if e.Status != nil || e.Due != nil || e.Completed != nil {
			return r, invalid{"tombstone contains fields"}
		}
		return r, nil
	}
	var err error
	r.Status, err = field(e.Status, old.Status, e.Version, false)
	if err != nil {
		return r, err
	}
	switch r.Status {
	case "in_progress", "cancelled", "completed", "open":
	default:
		return r, invalid{"missing or invalid status"}
	}
	r.Due, err = field(e.Due, old.Due, e.Version, true)
	if err != nil {
		return r, err
	}
	r.Completed, err = field(e.Completed, old.Completed, e.Version, true)
	if err != nil {
		return r, invalid{"invalid completed_at"}
	}
	if r.Status != "completed" {
		r.Completed = ""
	}
	if e.Status != nil {
		r.StatusRun = run
	}
	if e.Due != nil {
		r.DueRun = run
	}
	return r, nil
}

type Stats struct {
	Received   int  `json:"received"`
	Duplicates int  `json:"duplicates"`
	Older      int  `json:"older"`
	Scanned    int  `json:"scanned_keys"`
	Changed    int  `json:"changed_keys"`
	Published  bool `json:"published"`
}

func clean(events []Event, prior map[string]record, m *Manifest) ([]record, error) {
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].id() == events[j].id() {
			return events[i].Version < events[j].Version
		}
		return events[i].id() < events[j].id()
	})
	var rows []record
	var last string
	for _, e := range events {
		id := e.id()
		old := prior[id]
		if e.Version < old.Version {
			if m.Mode == "full" {
				return nil, invalid{id + ": outdated full snapshot"}
			}
			m.Counts.Older++
			continue
		}
		if m.Mode == "full" && !e.Delete && e.Status == nil {
			return nil, invalid{id + ": incomplete full row"}
		}
		r, err := apply(old, e, m.Run)
		if err != nil {
			return nil, invalid{fmt.Sprintf("%s v%d: %v", id, e.Version, err)}
		}
		if e.Version == old.Version {
			if old.Status != r.Status || old.Due != r.Due || old.Completed != r.Completed || old.Deleted != r.Deleted {
				return nil, invalid{fmt.Sprintf("%s v%d: conflicting version", id, e.Version)}
			}
			if m.Mode == "delta" || last == id {
				m.Counts.Duplicates++
				continue
			}
			// 全量重發同版同內容：不重寫、不算異動，物件 revision 與事件都不動（S1-18）。
			last = id
			continue
		}
		if last != id {
			m.Counts.Changed++
		}
		last = id
		prior[id] = r
		rows = append(rows, r)
	}
	return rows, nil
}
