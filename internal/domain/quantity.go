package domain

import (
	"errors"
	"regexp"

	"github.com/shopspring/decimal"
)

// Quantity 的零值表示未知。已知的零必須由 "0" 建立。
type Quantity struct {
	value decimal.Decimal
	known bool
}

var decimalText = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
var limit = decimal.New(1, 12)

func ParseQuantity(s string) (Quantity, error) {
	if !decimalText.MatchString(s) {
		return Quantity{}, errors.New("invalid decimal quantity")
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return Quantity{}, err
	}
	return storedQuantity(d)
}

// 寫入 numeric(18,6) 前拒絕溢位與隱性捨入。
func storedQuantity(d decimal.Decimal) (Quantity, error) {
	if d.Abs().GreaterThanOrEqual(limit) || !d.Equal(d.Truncate(6)) {
		return Quantity{}, errors.New("quantity outside numeric(18,6)")
	}
	return Quantity{d, true}, nil
}

func (q Quantity) Known() bool { return q.known }
func (q Quantity) String() string {
	if !q.known {
		return "unknown"
	}
	return q.value.String()
}
func (q Quantity) MarshalJSON() ([]byte, error) {
	if !q.known {
		return []byte("null"), nil
	}
	return []byte(`"` + q.String() + `"`), nil
}

type ReservationState string

const (
	Active    ReservationState = "active"
	Reflected ReservationState = "reflected"
	Released  ReservationState = "released"
)

type Reservation struct {
	ActionID string
	Qty      Quantity
	State    ReservationState
}

// Stock 是同一倉、料、批的單一版本快照。
type Stock struct {
	Version       string
	OnHand        Quantity
	UnknownReason string
	Reservations  []Reservation
}

// Available 只排除指定操作本身的預留。新提案傳空字串。
func (s Stock) Available(actionID string) Quantity {
	if !s.OnHand.known || s.UnknownReason != "" {
		return Quantity{}
	}
	n := s.OnHand.value
	for _, r := range s.Reservations {
		switch r.State {
		case Reflected, Released:
			continue
		case Active:
			if actionID != "" && actionID == r.ActionID {
				continue
			}
			if !r.Qty.known || !r.Qty.value.IsPositive() {
				return Quantity{}
			}
			n = n.Sub(r.Qty.value)
		default:
			return Quantity{}
		}
	}
	return Quantity{n, true}
}

type Consumption struct {
	Qty, BasePerUnit  Quantity
	ConversionVersion string
}

func (c Consumption) BaseQty() (Quantity, error) {
	if c.ConversionVersion == "" || !c.Qty.known || !c.BasePerUnit.known || !c.Qty.value.IsPositive() || !c.BasePerUnit.value.IsPositive() {
		return Quantity{}, errors.New("positive quantity and versioned conversion required")
	}
	return storedQuantity(c.Qty.value.Mul(c.BasePerUnit.value))
}

type Estimate struct {
	StockVersion                           string
	Requested, AvailableBefore             Quantity
	OnHandAfter, AvailableAfter, Shortfall Quantity
}

func (e Estimate) CanSubmit() bool { return e.Shortfall.known && e.Shortfall.value.IsZero() }

// Simulate 的所有明細必須屬於同一桶，合計後才判斷缺料。
func Simulate(s Stock, lines []Consumption) (Estimate, error) {
	if s.Version == "" || len(lines) == 0 {
		return Estimate{}, errors.New("stock version and consumption required")
	}
	total := decimal.Zero
	for _, line := range lines {
		q, err := line.BaseQty()
		if err != nil {
			return Estimate{}, err
		}
		total = total.Add(q.value)
	}
	requested, err := storedQuantity(total)
	if err != nil {
		return Estimate{}, err
	}
	e := Estimate{StockVersion: s.Version, Requested: requested, AvailableBefore: s.Available("")}
	if !e.AvailableBefore.known {
		return e, nil
	}
	e.OnHandAfter, err = storedQuantity(s.OnHand.value.Sub(total))
	if err != nil {
		return Estimate{}, err
	}
	e.AvailableAfter = Quantity{e.AvailableBefore.value.Sub(total), true}
	e.Shortfall = Quantity{decimal.Max(decimal.Zero, e.AvailableAfter.value.Neg()), true}
	return e, nil
}
