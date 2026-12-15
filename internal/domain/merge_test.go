package domain

import "testing"

// S1-2，依工程設計 §04 的六列順序。
func TestMergeField(t *testing.T) {
	b, s, e := Field{Value: "B"}, Field{Value: "S"}, Field{Value: "E"}
	edit := &Intent{Desired: e}
	proof := EchoEvidence{true, true, true}
	for _, tc := range []struct {
		name   string
		source SourceChange
		edit   *Intent
		proof  EchoEvidence
		want   Projection
	}{
		{"absent", SourceChange{42, Absent, ""}, edit, EchoEvidence{}, Projection{b, b, 41, Preserve, false, false}},
		{"revoked", SourceChange{42, Present, "S"}, &Intent{Desired: e, Revoked: true}, EchoEvidence{}, Projection{s, s, 42, ApplySource, false, false}},
		{"unchanged", SourceChange{42, Present, "B"}, edit, EchoEvidence{}, Projection{b, b, 42, KeepIntent, false, false}},
		{"proved echo", SourceChange{42, Present, "E"}, edit, proof, Projection{e, e, 42, Echo, false, false}},
		{"unproved", SourceChange{42, Present, "E"}, edit, EchoEvidence{}, Projection{e, e, 42, Investigate, false, true}},
		{"conflict", SourceChange{42, Present, "S"}, edit, proof, Projection{s, s, 42, Conflict, true, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := MergeInput{Base: b, BaseVersion: 41, Source: tc.source, Edit: tc.edit, Evidence: tc.proof}
			if got := MergeField(in); got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestPlatformProjectionAndEvidence(t *testing.T) {
	edit := &Intent{Desired: Field{Value: "E"}, Sent: true}
	in := MergeInput{Base: Field{Value: "B"}, BaseVersion: 41, Source: SourceChange{42, Present, "S"}, PlatformValue: &Field{Value: "owner"}}
	if p := MergeField(in); p.Display != *in.PlatformValue || p.Base.Value != "S" {
		t.Fatal(p)
	}
	in.Edit = edit
	if p := MergeField(in); p.Decision != Conflict || p.Display != edit.Desired || !p.Lookup || p.BlockDispatch {
		t.Fatal(p)
	}
	in.Source.Value = "B"
	if p := MergeField(in); p.Display != edit.Desired || p.Decision != KeepIntent {
		t.Fatal(p)
	}
	in.Source.Value = "E"
	for _, ev := range []EchoEvidence{{false, true, true}, {true, false, true}, {true, true, false}} {
		in.Evidence = ev
		if p := MergeField(in); p.Decision != Investigate || !p.Lookup {
			t.Fatal(p)
		}
	}
}

// T09
func TestVersionAndClear(t *testing.T) {
	in := MergeInput{Base: Field{Value: "B"}, BaseVersion: 41}
	for _, tc := range []struct {
		source SourceChange
		want   MergeDecision
	}{
		{SourceChange{40, Present, "S"}, IgnoreOlder},
		{SourceChange{41, Present, "S"}, Quarantine},
		{SourceChange{42, Null, ""}, Quarantine},
		{SourceChange{42, Clear, ""}, Quarantine},
	} {
		in.Source = tc.source
		if p := MergeField(in); p.Decision != tc.want || p.Base != in.Base || p.Version != 41 {
			t.Fatal(p)
		}
	}
	in.AllowClear = true
	if p := MergeField(in); !p.Base.Cleared || p.Version != 42 || p.Decision != ApplySource {
		t.Fatal(p)
	}
}
