package app

import (
	"regexp"
	"time"

	api "pltr/contracts"
)

// WorkOrder 是從 object_current 讀出的一列。Attrs 與 Prov 是資料庫的 jsonb。
type WorkOrder struct {
	ID, DisplayKey, Site string
	Status               string
	Pending              *string
	DueAt                *time.Time
	Revision             int64
	BaseVersion          *string
	Frozen               *string
	Attrs, Prov          map[string]any
	ProvVersion          *string // provenance 的來源版本，由 SQL 以文字取出，不經 JSON 數字
}

var decimal = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

func str(m map[string]any, key string) (string, bool) {
	v, ok := m[key].(string)
	return v, ok && v != ""
}

// BuildFields 組出詳情的欄位與出處。只信任字串形式的數量與金額，
// JSON 數字型別一律視為未知，不做任何浮點轉換。
// coverage 是 ERP 覆蓋時間，stale 表示已過期；過期時 ERP 來源的欄位狀態為 stale。
func BuildFields(w WorkOrder, coverage *time.Time, stale bool) map[string]api.FieldValue {
	observed := coverage
	if observed == nil {
		if raw, ok := str(w.Prov, "covered_at"); ok {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				t = t.UTC()
				observed = &t
			}
		}
	}
	version := w.ProvVersion
	erp := func(value any) api.FieldValue {
		f := api.FieldValue{Status: api.FieldValueStatusTrusted, Value: &value, ObservedAt: observed, SourceVersion: version}
		src := "erp"
		f.Source = &src
		if stale {
			f.Status = api.FieldValueStatusStale
		}
		return f
	}
	platform := func(value any) api.FieldValue {
		src := "platform"
		return api.FieldValue{Status: api.FieldValueStatusTrusted, Value: &value, Source: &src}
	}
	unknown := api.FieldValue{Status: api.FieldValueStatusUnknown}

	fields := map[string]api.FieldValue{}
	fields["status"] = erp(w.Status)
	if w.Pending != nil {
		f := fields["status"]
		var pending any = *w.Pending
		f.Pending = &pending
		f.Status = api.FieldValueStatusPendingReview
		fields["status"] = f
	}
	if w.DueAt != nil {
		fields["due_at"] = erp(w.DueAt.UTC().Format(time.RFC3339Nano))
	} else {
		fields["due_at"] = unknown
	}
	if v, ok := str(w.Attrs, "site"); ok {
		fields["site"] = erp(v)
	} else {
		fields["site"] = unknown
	}
	if v, ok := str(w.Attrs, "tracker"); ok {
		fields["tracker"] = platform(v)
	} else {
		fields["tracker"] = unknown
	}
	if v, ok := str(w.Attrs, "technician"); ok {
		fields["technician"] = erp(v)
	} else {
		fields["technician"] = unknown
	}
	for _, name := range []struct{ field, attr string }{{"demand_ea", "demand_ea"}, {"amount", "amount"}} {
		if v, ok := str(w.Attrs, name.attr); ok && decimal.MatchString(v) {
			fields[name.field] = erp(v)
		} else {
			fields[name.field] = unknown
		}
	}
	return fields
}

// Summary 把一列轉成清單列，遮罩與旗標由呼叫端另行套用。
func Summary(w WorkOrder) api.WorkOrderSummary {
	s := api.WorkOrderSummary{
		Id: w.ID, DisplayKey: w.DisplayKey, Site: w.Site, OfficialStatus: w.Status,
		RequestedStatus: w.Pending, Revision: int(w.Revision),
	}
	if w.DueAt != nil {
		t := w.DueAt.UTC()
		s.DueAt = &t
	}
	if v, ok := str(w.Attrs, "tracker"); ok {
		s.Tracker = &v
	}
	if v, ok := str(w.Attrs, "technician"); ok {
		s.Technician = &v
	}
	return s
}
