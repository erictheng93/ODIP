package domain

// Field 是規範化後的單欄值，空字串與明確清空不同。
type Field struct {
	Value   string
	Cleared bool
}

type Presence uint8

const (
	Absent Presence = iota
	Null
	Present
	Clear
)

type SourceChange struct {
	Version  uint64
	Presence Presence
	Value    string
}

type Intent struct {
	Desired       Field
	Revoked, Sent bool
}

// 各項均代表已比對同一操作的證據，不能只檢查欄位非空。
type EchoEvidence struct {
	TransactionMatches, VersionMatches, DetailsMatch bool
}

type MergeInput struct {
	Base        Field
	BaseVersion uint64
	Source      SourceChange
	// 非 nil 表示平台專屬欄位，獨立保存平台值與上次來源值。
	PlatformValue *Field
	AllowClear    bool
	Edit          *Intent
	Evidence      EchoEvidence
}

type MergeDecision string

const (
	Preserve    MergeDecision = "preserve"
	ApplySource MergeDecision = "apply_source"
	KeepIntent  MergeDecision = "keep_intent"
	Echo        MergeDecision = "echo"
	Investigate MergeDecision = "investigate"
	Conflict    MergeDecision = "conflict"
	IgnoreOlder MergeDecision = "ignore_older"
	Quarantine  MergeDecision = "quarantine"
)

type Projection struct {
	Base, Display         Field
	Version               uint64
	Decision              MergeDecision
	BlockDispatch, Lookup bool
}

// MergeField 只判定投影與後續處理，回音不代表已對帳完成。
func MergeField(in MergeInput) Projection {
	s, e := in.Source, in.Edit
	p := Projection{Base: in.Base, Display: in.Base, Version: in.BaseVersion, Decision: Preserve}
	active := e != nil && !e.Revoked
	if in.PlatformValue != nil {
		p.Display = *in.PlatformValue
		if active {
			p.Display = e.Desired
		}
	}
	if s.Presence == Absent {
		return p
	}
	if s.Version < in.BaseVersion {
		p.Decision = IgnoreOlder
		return p
	}
	var next Field
	switch s.Presence {
	case Present:
		next.Value = s.Value
	case Clear:
		if !in.AllowClear {
			p.Decision = Quarantine
			return p
		}
		next.Cleared = true
	default:
		// null 無明確清空語意，保留原值並隔離。
		p.Decision = Quarantine
		return p
	}
	if s.Version == in.BaseVersion && next != in.Base {
		p.Decision = Quarantine
		return p
	}
	p.Version = s.Version
	p.Base = next
	if in.PlatformValue == nil {
		p.Display = next
	}
	switch {
	case !active:
		p.Decision = ApplySource
	case next == in.Base:
		p.Decision = KeepIntent
	case next == e.Desired:
		ev := in.Evidence
		if ev.TransactionMatches && ev.VersionMatches && ev.DetailsMatch {
			p.Decision = Echo
		} else {
			p.Decision = Investigate
			p.Lookup = true
		}
	default:
		p.Decision = Conflict
		p.BlockDispatch = !e.Sent
		p.Lookup = e.Sent
	}
	return p
}
