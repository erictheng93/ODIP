package domain

type CommandState string

const (
	Submitted   CommandState = "submitted"
	Queued      CommandState = "queued"
	Dispatching CommandState = "dispatching"
	Accepted    CommandState = "accepted"
	Unknown     CommandState = "unknown"
	Partial     CommandState = "partial"
	Confirmed   CommandState = "confirmed"
	Rejected    CommandState = "rejected"
	Cancelled   CommandState = "cancelled"
	Expired     CommandState = "expired"
	Compensated CommandState = "compensated"
)

// 事件代表已驗證的業務事實。單一 HTTP 成功回覆不構成對帳成功。
type CommandEvent uint8

const (
	Approve CommandEvent = iota + 1
	ReturnProposal
	Cancel
	Expire
	Claim
	ERPAccepted
	NoEffectRejected
	ResultUncertain
	PartialEvidence
	ReconciledAllFour
	CompensationVerified
)

var transitions = map[CommandState]map[CommandEvent]CommandState{
	Submitted:   {Approve: Queued, ReturnProposal: Rejected, Cancel: Cancelled, Expire: Expired},
	Queued:      {Claim: Dispatching, Cancel: Cancelled},
	Dispatching: {ERPAccepted: Accepted, NoEffectRejected: Rejected, ResultUncertain: Unknown, PartialEvidence: Partial},
	Accepted:    {ReconciledAllFour: Confirmed, PartialEvidence: Partial, ResultUncertain: Unknown},
	// 待查只能由查單證據收斂，不回到派送或受理。
	Unknown: {ReconciledAllFour: Confirmed, PartialEvidence: Partial, NoEffectRejected: Rejected},
	Partial: {CompensationVerified: Compensated},
}

type Command struct {
	State         CommandState
	Version       uint64
	BlockedReason string
}

// Advance 拒絕過期、重複與非法事件，拒絕時完整保留輸入。
func (c Command) Advance(expectedVersion uint64, event CommandEvent) (Command, bool) {
	next, ok := transitions[c.State][event]
	if !ok || c.Version != expectedVersion || c.Version == ^uint64(0) {
		return c, false
	}
	if c.BlockedReason != "" && (event == Claim || event == Approve) {
		return c, false
	}
	c.State = next
	c.Version++
	return c, true
}
