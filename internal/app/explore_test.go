package app

import (
	"testing"

	"github.com/google/uuid"

	api "pltr/contracts"
)

// 本體標記的敏感度必須與政策層的欄位需求一致：前端據此顯示，政策層據此遮罩，兩邊不可各說各話。
func TestOntologySensitivityMatchesPolicy(t *testing.T) {
	want := map[api.PropertyTypeSensitivity]requirement{api.Pii: needsPII, api.Amount: needsAmount}
	for _, ot := range objectTypes() {
		for _, p := range ot.Properties {
			req := fieldRequirement[p.ApiName]
			if ot.ApiName == typeTechnician && p.ApiName == "name" {
				continue // 技師物件本身就要個資權限才看得到，不是欄位層遮罩
			}
			switch {
			case p.Sensitivity == nil && req != open:
				t.Errorf("%s.%s is gated by policy but not marked sensitive", ot.ApiName, p.ApiName)
			case p.Sensitivity != nil && want[*p.Sensitivity] != req:
				t.Errorf("%s.%s sensitivity %s disagrees with policy", ot.ApiName, p.ApiName, *p.Sensitivity)
			}
		}
	}
}

func TestOntologyIsConsistent(t *testing.T) {
	types := map[string]bool{}
	for _, ot := range objectTypes() {
		types[ot.ApiName] = true
		found := false
		for _, p := range ot.Properties {
			found = found || p.ApiName == ot.PrimaryKey
		}
		if !found {
			t.Errorf("%s: primary key %s is not a property", ot.ApiName, ot.PrimaryKey)
		}
	}
	if len(types) != 6 {
		t.Fatalf("want the six object_current types, got %v", types)
	}
	for _, l := range linkTypes() {
		if !types[l.From] || !types[l.To] {
			t.Errorf("link %s references unknown type", l.ApiName)
		}
	}
	for _, a := range actionTypes() {
		if !types[a.ObjectType] || a.Status != api.Planned || a.WritesErp == nil {
			t.Errorf("action %s: %+v", a.ApiName, a)
		}
	}
}

func TestSummaryKeepsUnknownAndMaskedApart(t *testing.T) {
	secret := any("T7")
	o := obj{typ: typeWorkOrder, id: "x", key: "W-1", fields: map[string]api.FieldValue{
		"status":     fieldOf("open", "erp"),
		"amount":     {Status: api.FieldValueStatusUnknown},
		"technician": MaskedField(),
		"tracker":    {Status: api.FieldValueStatusTrusted, Value: &secret},
	}}
	s := o.summary()
	if s.Properties["status"] == nil || *s.Properties["status"] != "open" {
		t.Fatalf("%v", s.Properties)
	}
	if v, ok := s.Properties["amount"]; !ok || v != nil {
		t.Fatal("unknown must be present and null, not 0 or omitted")
	}
	if v, ok := s.Properties["technician"]; !ok || v != nil {
		t.Fatal("masked must be null")
	}
	if s.Masked == nil || len(*s.Masked) != 1 || (*s.Masked)[0] != "technician" {
		t.Fatalf("only masked fields are listed as masked: %v", s.Masked)
	}
}

func TestTechnicianIDIsStablePerTenant(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	if techID(a, "T7") != techID(a, "T7") || techID(a, "T7") == techID(a, "T8") || techID(a, "T7") == techID(b, "T7") {
		t.Fatal("technician id must be deterministic, per name and per tenant")
	}
}
