// Package app 是 API 的應用層：授權後的讀取流程，以及不碰網路與資料庫的政策函式。
//
// 政策層（本檔）是第三道防線。RLS 只隔離租戶，OpenFGA 回答關係，
// 欄位遮罩、無權即 404、可用動作與來源新鮮度這些情境規則都在這裡，全部是純函式。
package app

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"time"

	api "pltr/contracts"
	"pltr/internal/domain"
	"pltr/internal/projection"
)

// 應用層錯誤。HTTP 層把它們對應成 problem+json，內容不含任何底層訊息。
var (
	ErrNotFound    = errors.New("not found")
	ErrForbidden   = errors.New("forbidden")
	ErrGone        = errors.New("gone")
	ErrInvalid     = errors.New("invalid request")
	ErrUnavailable = errors.New("authorization unavailable")
)

// Resolve 實作「無權回 404」：不存在與存在但無權必須得到同一個結果，
// 呼叫端無法由回應分辨兩者。
func Resolve(exists, allowed bool) error {
	if !exists || !allowed {
		return ErrNotFound
	}
	return nil
}

// Grants 是呼叫者對單一工單的欄位級授權。
type Grants struct{ PII, Amount bool }

type requirement int

const (
	open requirement = iota
	needsPII
	needsAmount
)

// 欄位對授權的需求。未列出的欄位視為一般欄位。
var fieldRequirement = map[string]requirement{
	"technician":  needsPII,
	"uploaded_by": needsPII, // 證據的上傳者是技師身分，與工單的技師欄同級
	"amount":      needsAmount,
}

func (g Grants) allows(r requirement) bool {
	switch r {
	case needsPII:
		return g.PII
	case needsAmount:
		return g.Amount
	}
	return true
}

// MaskedField 是被遮罩欄位的唯一形式：狀態 masked，沒有值，也沒有任何出處。
func MaskedField() api.FieldValue { return api.FieldValue{Status: api.FieldValueStatusMasked} }

// ApplyFieldPolicy 依授權遮罩欄位，回傳新 map，不修改輸入。
func ApplyFieldPolicy(fields map[string]api.FieldValue, g Grants) map[string]api.FieldValue {
	out := make(map[string]api.FieldValue, len(fields))
	for name, f := range fields {
		if g.allows(fieldRequirement[name]) {
			out[name] = f
		} else {
			out[name] = MaskedField()
		}
	}
	return out
}

// MaskSummary 遮罩清單列。被遮罩的欄位值為 null，欄位名記在 masked，前端據此顯示「已遮罩」而非「未知」。
func MaskSummary(s api.WorkOrderSummary, g Grants) api.WorkOrderSummary {
	var masked []string
	if !g.allows(fieldRequirement["technician"]) {
		s.Technician = nil
		masked = append(masked, "technician")
	}
	if len(masked) > 0 {
		s.Masked = &masked
	}
	return s
}

// 可用動作的固定順序。
var actionNames = []api.AvailableActionName{
	api.AvailableActionNameAssign, api.AvailableActionNameSimulate, api.AvailableActionNameComplete,
	api.AvailableActionNameDecide, api.AvailableActionNameReconcile,
}

// ActionNames 回傳詳情要列出的動作與其 OpenFGA 關係。
func ActionNames() []api.AvailableActionName { return actionNames }

// ActionRelation 是動作對應的工單關係。
func ActionRelation(n api.AvailableActionName) string {
	switch n {
	case api.AvailableActionNameAssign:
		return "can_assign"
	case api.AvailableActionNameSimulate:
		return "can_simulate"
	case api.AvailableActionNameComplete:
		return "can_propose_complete"
	case api.AvailableActionNameDecide:
		return "can_decide"
	default:
		return "can_reconcile"
	}
}

// ActionState 是判斷可用動作所需的情境。
type ActionState struct {
	Permitted bool // OpenFGA 關係
	Frozen    bool // 物件被凍結
	Stale     bool // ERP 覆蓋已過期或未知
}

// Availability 決定一個動作是否可用及原因。原因的優先序：
// 來源過期（只影響依賴 ERP 新鮮度的完工與覆核）、無權限、凍結。
// 來源過期優先於無權限，因為它對所有人相同，且是使用者唯一能等待解除的原因。
func Availability(name api.AvailableActionName, s ActionState) api.AvailableAction {
	a := api.AvailableAction{Name: name}
	reason := func(r api.AvailableActionBlockedReason) api.AvailableAction {
		a.BlockedReason = &r
		return a
	}
	dependsOnERP := name == api.AvailableActionNameComplete || name == api.AvailableActionNameDecide
	switch {
	case dependsOnERP && s.Stale:
		return reason(api.AvailableActionBlockedReasonStaleSource)
	case !s.Permitted:
		return reason(api.AvailableActionBlockedReasonPermission)
	case s.Frozen:
		return reason(api.AvailableActionBlockedReasonFrozen)
	}
	a.Enabled = true
	return a
}

// ERPStale 回傳 ERP 覆蓋是否過期。覆蓋時間未知也視為不可用（回傳 true），符合「未知不是新鮮」。
func ERPStale(covered *time.Time, now time.Time) bool {
	if covered == nil {
		return true
	}
	stale, known := domain.Coverage{ID: "erp", CoveredAt: *covered, Threshold: projection.ERPThreshold}.Stale(now)
	return stale || !known
}

// 卡片順序與 CardKind 對應。
var cardKinds = []api.CardKind{
	api.Overdue, api.DueSoon, api.Shortage, api.WritebackPending, api.StaleSources, api.CompletedToday,
}

// CardKinds 回傳卡片固定順序。
func CardKinds() []api.CardKind { return cardKinds }

// Members 取出某張卡片在快照內的成員鍵。成員鍵對工單卡是物件識別，對 writeback_pending 是操作識別，
// 對 stale_sources 是來源代號。
func Members(m domain.Metrics, kind api.CardKind) domain.Matches {
	switch kind {
	case api.Overdue:
		return m.Overdue
	case api.DueSoon:
		return m.DueSoon
	case api.Shortage:
		return m.Shortage
	case api.WritebackPending:
		return m.WritebackPending
	case api.StaleSources:
		return m.StaleSources
	default:
		return m.CompletedToday
	}
}

// Cards 把指標轉成卡片。總數未知時值為 null，不把已知筆數當總數，更不補零。
func Cards(m domain.Metrics) []api.Card {
	cards := make([]api.Card, 0, len(cardKinds))
	for _, k := range cardKinds {
		n, known := Members(m, k).Count()
		c := api.Card{Kind: k}
		if known {
			c.Value = &n
		} else {
			reason := "incomplete_inputs"
			c.UnknownReason = &reason
		}
		cards = append(cards, c)
	}
	return cards
}

// StaleSources 列出已過期的來源。未知覆蓋的來源不在其中（卡片以 null 表示）。
func StaleSources(m domain.Metrics, covered map[string]time.Time) []api.StaleSource {
	out := []api.StaleSource{}
	for id := range m.StaleSources.Yes {
		threshold := projection.ERPThreshold
		if id == "shift" {
			threshold = projection.ShiftThreshold
		}
		out = append(out, api.StaleSource{SourceId: id, CoveredAt: covered[id].UTC(), ThresholdSeconds: int(threshold / time.Second)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourceId < out[j].SourceId })
	return out
}

// Flags 回傳某物件在快照中屬於哪些工單卡片。
func Flags(m domain.Metrics, objectID string) []api.CardKind {
	flags := []api.CardKind{}
	for _, k := range []api.CardKind{api.Overdue, api.DueSoon, api.Shortage, api.CompletedToday} {
		if _, ok := Members(m, k).Yes[objectID]; ok {
			flags = append(flags, k)
		}
	}
	return flags
}

// SourceStatus 決定資料健康狀態。最近一次執行失敗或被隔離優先，其次過期，沒有任何覆蓋為 unknown。
func SourceStatus(covered *time.Time, threshold time.Duration, lastRunState string, now time.Time) api.SourceHealthStatus {
	switch {
	case lastRunState == "failed" || lastRunState == "quarantined":
		return api.Failing
	case covered == nil:
		return api.Unknown
	}
	if stale, known := (domain.Coverage{CoveredAt: *covered, Threshold: threshold}).Stale(now); !known {
		return api.Unknown
	} else if stale {
		return api.Stale
	}
	return api.Fresh
}

// 隔離原因只允許由管線以固定句型產生的字元。含其他字元的整則丟棄，避免來源原文外洩。
var safeReason = regexp.MustCompile(`^[A-Za-z0-9 _/.:,'-]{1,200}$`)

// SafeQuarantineReasons 只在執行被隔離時回傳原因，且逐則過濾。failed 的 error 可能含資料庫或物件儲存訊息，永不外送。
func SafeQuarantineReasons(state string, reasons []string) []string {
	out := []string{}
	if state != "quarantined" {
		return out
	}
	for _, r := range reasons {
		if safeReason.MatchString(r) {
			out = append(out, r)
		}
	}
	return out
}

// EventKind 把 outbox 種類對應成對外事件種類。不認得的種類不外送。
func EventKind(outboxKind string) (api.StreamEventKind, bool) {
	switch outboxKind {
	case "object_changed":
		return api.ObjectChanged, true
	case "release.published":
		return api.MetricsChanged, true
	}
	return "", false
}

// Cursor 編碼：清單用不透明的位移，由伺服器自己產生與解析，格式不是契約。
func EncodeOffset(n int) string { return strconv.Itoa(n) }

func DecodeOffset(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, ErrInvalid
	}
	return n, nil
}
