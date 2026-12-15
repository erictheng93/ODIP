package ports

import (
	"context"
	"testing"

	"pltr/internal/adapters/fakeerp"
	"pltr/internal/domain"
)

func TestERPQuantityBoundary(t *testing.T) {
	erp := fakeerp.New()
	q, err := domain.ParseQuantity("2.000000")
	if err != nil {
		t.Fatal(err)
	}
	units, err := ToERPUnits(q)
	if err != nil {
		t.Fatal(err)
	}
	r, err := erp.Complete(context.Background(), fakeerp.Command{Key: "k", Order: "W-1001", Line: "L1", Version: 41, Quantity: units})
	if err != nil || r.Status != "completed" {
		t.Fatal(r, err)
	}
	got, err := FromERPUnits(r.Consumed)
	if err != nil || got.String() != "2" {
		t.Fatal(got, err)
	}
	fraction, err := domain.ParseQuantity("1.01")
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []domain.Quantity{fraction, {}} {
		if _, err := ToERPUnits(invalid); err == nil {
			t.Fatal("lossy conversion")
		}
	}
}
