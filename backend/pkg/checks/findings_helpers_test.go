package checks_test

import (
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	storeConnection = "conn-a"
	storeType       = "type-a"
	storePlugin     = "plugin-a"
)

// storeEpoch is where the fake clock of a store test starts.
func storeEpoch() time.Time { return time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC) }

// storeFixture is a store over a fake clock that tells a recording sink.
type storeFixture struct {
	clock *memports.Clock
	sink  *memports.Sink
	store *checks.Store
}

func newStoreFixture(t *testing.T) *storeFixture {
	t.Helper()
	clock := memports.NewClock(storeEpoch())
	sink := new(memports.Sink)
	store := checks.NewStore(t.Context(), clock, sink)
	t.Cleanup(store.Close)
	return &storeFixture{clock: clock, sink: sink, store: store}
}

// storeSubject is an object of storeType on a connection, as an adapter gives it with no facts and no body. Its key is
// its name, and it lives in the namespace ns-1.
func storeSubject(connection, name string) *checks.Subject {
	return &checks.Subject{
		Connection: connection,
		Provider:   storePlugin,
		Type:       storeType,
		Key:        name,
		Durable:    true,
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider:  storePlugin,
				Authority: "authority-1",
				Type:      storeType,
				Scope:     []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns-1"}},
				ID:        name,
			},
			Incarnation: nil,
		},
		Version:      1,
		BodyRevision: "",
		Sensitive:    false,
		Facts:        nil,
		Body:         nil,
	}
}

// storeCheck is a check of storePlugin with a warning severity.
func storeCheck(name string) checks.FindingCheck {
	return checks.FindingCheck{
		Plugin:   storePlugin,
		ID:       storePlugin + "/" + name,
		Version:  "1.0.0",
		Major:    1,
		Severity: severity.Warning,
		Declared: "",
	}
}

// partOf is the part of a kind and a name.
func partOf(kind, name string) *resourcev2.Part { return &resourcev2.Part{Kind: kind, Name: name} }

// firing, clearing and undecided are the evaluations of a check as the evaluator gives them: with the id of the check,
// and for a part or for none.
func firing(c checks.FindingCheck, part *resourcev2.Part, message string) eval.Evaluation {
	return eval.Evaluation{Check: c.ID, Part: part, Result: check.Result{Outcome: check.OutcomeFire, Message: message}}
}

func clearing(c checks.FindingCheck, part *resourcev2.Part) eval.Evaluation {
	return eval.Evaluation{Check: c.ID, Part: part, Result: check.Result{Outcome: check.OutcomeClear}}
}

func undecided(c checks.FindingCheck, part *resourcev2.Part, reason check.Reason, detail string) eval.Evaluation {
	return eval.Evaluation{
		Check:  c.ID,
		Part:   part,
		Result: check.Result{Outcome: check.OutcomeUnknown, Reason: reason, Detail: detail},
	}
}

// judged is what a check gave for a subject.
func judged(subject *checks.Subject, c checks.FindingCheck, evaluations ...eval.Evaluation) checks.Verdict {
	return checks.Verdict{Subject: subject, Check: c, Evaluations: evaluations}
}

func fireOn(subject *checks.Subject, c checks.FindingCheck, message string) checks.Verdict {
	return judged(subject, c, firing(c, nil, message))
}

func clearOn(subject *checks.Subject, c checks.FindingCheck) checks.Verdict {
	return judged(subject, c, clearing(c, nil))
}

func unknownOn(subject *checks.Subject, c checks.FindingCheck, reason check.Reason, detail string) checks.Verdict {
	return judged(subject, c, undecided(c, nil, reason, detail))
}

// onPart returns the verdict with every evaluation of v made about one part of the subject. v is not changed.
func onPart(v checks.Verdict, kind, name string) checks.Verdict {
	v.Evaluations = slices.Clone(v.Evaluations)
	for i := range v.Evaluations {
		v.Evaluations[i].Part = partOf(kind, name)
	}
	return v
}

func (f *storeFixture) apply(verdicts ...checks.Verdict) { f.store.Apply(verdicts) }

// live returns the live findings of every connection, in the order of a snapshot.
func (f *storeFixture) live() []*checks.Finding {
	var found []*checks.Finding
	for finding := range f.store.Findings(checks.Query{}).All() {
		found = append(found, finding)
	}
	return found
}

// one returns the only finding of a query, and fails the test if there is not exactly one.
func (f *storeFixture) one(t *testing.T, query checks.Query) *checks.Finding {
	t.Helper()
	snapshot := f.store.Findings(query)
	if snapshot.Len() != 1 {
		t.Fatalf("query %+v: got %d findings, want 1", query, snapshot.Len())
	}
	return snapshot.At(0)
}

// kinds returns what the sink was told about the findings of a connection, once everything told has been delivered.
func (f *storeFixture) kinds(connection string) []checks.TransitionKind {
	f.store.Flush()
	return f.sink.Kinds(connection)
}

// stepKinds returns the kinds of the transitions a finding keeps.
func stepKinds(finding *checks.Finding) []checks.TransitionKind {
	kinds := make([]checks.TransitionKind, 0, len(finding.Transitions))
	for _, step := range finding.Transitions {
		kinds = append(kinds, step.Kind)
	}
	return kinds
}

// ownedBytes is what a finding keeps for itself, without its evidence: its value, and what the value points at that no
// other finding shares. The key and the reference of a subject, and the strings of a check, belong to every finding of
// the subject or the check.
func ownedBytes(f *checks.Finding) int {
	owned := int(unsafe.Sizeof(*f)) + len(f.ID) + len(f.Message)
	if f.Stale != nil {
		owned += int(unsafe.Sizeof(*f.Stale)) + len(f.Stale.Detail)
	}
	if f.Part != nil {
		owned += int(unsafe.Sizeof(*f.Part)) + len(f.Part.Kind) + len(f.Part.Name)
	}
	return owned + cap(f.Transitions)*int(unsafe.Sizeof(checks.Step{}))
}
