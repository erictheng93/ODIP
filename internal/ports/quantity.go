package ports

import (
	"strconv"

	"pltr/internal/domain"
)

// 假 ERP 僅接受整件。禁止截斷小數或將未知量送成零。
func ToERPUnits(q domain.Quantity) (int, error)   { return strconv.Atoi(q.String()) }
func FromERPUnits(n int) (domain.Quantity, error) { return domain.ParseQuantity(strconv.Itoa(n)) }
