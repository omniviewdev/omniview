package checks_test

import (
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func TestStoreOpenClearReopen(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")

	fx.apply(fireOn(subject, rule, "sentence one"))
	opened := fx.one(t, checks.Query{})
	if opened.State != checks.StateOpen || opened.Count != 1 || !opened.Stable {
		t.Fatalf("opened finding: state %q, count %d, stable %v", opened.State, opened.Count, opened.Stable)
	}
	if want := check.Fingerprint(storePlugin, rule.ID, rule.Major, subject.Key, nil); opened.ID != want {
		t.Fatalf("id %q, want the fingerprint %q", opened.ID, want)
	}

	fx.clock.Advance(time.Minute)
	fx.apply(fireOn(subject, rule, "sentence one"))
	confirmed := fx.one(t, checks.Query{})
	if !confirmed.FirstSeen.Equal(storeEpoch()) || !confirmed.LastSeen.Equal(storeEpoch().Add(time.Minute)) {
		t.Fatalf("seen %v to %v after a second firing", confirmed.FirstSeen, confirmed.LastSeen)
	}
	if got := stepKinds(confirmed); !slices.Equal(got, []checks.TransitionKind{checks.TransitionOpened}) {
		t.Fatalf("a firing that changes nothing is a transition: %v", got)
	}
	if !opened.LastSeen.Equal(storeEpoch()) {
		t.Fatalf("a finding that was handed out changed: last seen %v", opened.LastSeen)
	}

	fx.clock.Advance(time.Minute)
	fx.apply(clearOn(subject, rule))
	if live := fx.live(); len(live) != 0 {
		t.Fatalf("a cleared finding is still live: %d", len(live))
	}
	resolved := fx.one(t, checks.Query{State: checks.StateResolved})
	if !resolved.Resolved.Equal(storeEpoch().Add(2*time.Minute)) || resolved.State.Live() {
		t.Fatalf("resolved finding: state %q at %v", resolved.State, resolved.Resolved)
	}

	fx.clock.Advance(time.Minute)
	fx.apply(fireOn(subject, rule, "sentence two"))
	reopened := fx.one(t, checks.Query{})
	if reopened.ID != opened.ID || reopened.Count != 2 || !reopened.FirstSeen.Equal(storeEpoch()) || !reopened.Resolved.IsZero() {
		t.Fatalf("reopened finding: id %q, count %d, first seen %v, resolved %v", reopened.ID, reopened.Count, reopened.FirstSeen, reopened.Resolved)
	}
	want := []checks.TransitionKind{checks.TransitionOpened, checks.TransitionCleared, checks.TransitionReopened}
	if got := stepKinds(reopened); !slices.Equal(got, want) {
		t.Fatalf("history %v, want %v", got, want)
	}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}

func TestStoreTellsAChangeOfSentenceOrSeverityNotOfEvidence(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")

	fx.apply(fireOn(subject, rule, "sentence one"))
	again := fireOn(subject, rule, "sentence one")
	again.Evaluations[0].Result.Evidence = []check.EvidenceItem{{Name: "name-a", Value: []byte(`1`), Reason: ""}}
	fx.apply(again)
	if got := fx.one(t, checks.Query{}).Evidence; len(got) != 1 || got[0].Name != "name-a" {
		t.Fatalf("evidence of the latest firing: %v", got)
	}

	fx.apply(fireOn(subject, rule, "sentence two"))
	raised := rule
	raised.Severity = severity.Error
	raised.Declared = severity.Warning
	fx.apply(fireOn(subject, raised, "sentence two"))

	finding := fx.one(t, checks.Query{})
	if finding.Message != "sentence two" || finding.Severity != severity.Error || finding.Declared != severity.Warning {
		t.Fatalf("finding says %q at %q, declared %q", finding.Message, finding.Severity, finding.Declared)
	}
	want := []checks.TransitionKind{checks.TransitionOpened, checks.TransitionUpdated, checks.TransitionUpdated}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}

func TestStoreUnknownNeverResolves(t *testing.T) {
	for _, reason := range check.Reasons() {
		t.Run(string(reason), func(t *testing.T) {
			fx := newStoreFixture(t)
			subject := storeSubject(storeConnection, "subject-1")
			rule := storeCheck("rule-one")
			fx.apply(fireOn(subject, rule, "sentence one"))

			fx.clock.Advance(time.Minute)
			fx.apply(unknownOn(subject, rule, reason, "detail of "+string(reason)))
			stale := fx.one(t, checks.Query{})
			if stale.State != checks.StateOpen || !stale.IsStale() || stale.Stale.Cause != checks.Cause(reason) {
				t.Fatalf("after an unknown evaluation: state %q, stale %+v", stale.State, stale.Stale)
			}
			if stale.Stale.Detail != "detail of "+string(reason) || !stale.Stale.At.Equal(storeEpoch().Add(time.Minute)) {
				t.Fatalf("stale mark: %+v", stale.Stale)
			}

			fx.clock.Advance(time.Minute)
			fx.apply(unknownOn(subject, rule, reason, "detail of "+string(reason)))
			if got := stepKinds(fx.one(t, checks.Query{})); len(got) != 2 {
				t.Fatalf("the same mark was told again: %v", got)
			}

			fx.apply(clearOn(subject, rule))
			if live := fx.live(); len(live) != 0 {
				t.Fatalf("a clear left %d findings live", len(live))
			}
		})
	}
}

func TestStoreUnknownOpensNothingAndResolvedStaysResolved(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")

	fx.apply(unknownOn(subject, rule, check.ReasonMissing, ""))
	if stats := fx.store.Stats(); stats.Open+stats.Resolved != 0 {
		t.Fatalf("an unknown evaluation made a finding: %+v", stats)
	}

	fx.apply(fireOn(subject, rule, "sentence one"), clearOn(subject, rule), unknownOn(subject, rule, check.ReasonMissing, ""))
	if stats := fx.store.Stats(); stats.Open != 0 || stats.Resolved != 1 || stats.Stale != 0 {
		t.Fatalf("an unknown evaluation changed a resolved finding: %+v", stats)
	}
}

func TestStoreStaleMarkKeepsItsTimeAndAnythingThatIsNotAReasonIsInvalid(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	fx.apply(fireOn(subject, rule, "sentence one"))

	fx.clock.Advance(time.Minute)
	fx.apply(unknownOn(subject, rule, check.ReasonMissing, "fact-a"))
	fx.clock.Advance(time.Minute)
	fx.apply(unknownOn(subject, rule, "", "fact-a"))
	finding := fx.one(t, checks.Query{})
	if !finding.IsStale() || finding.Stale.Cause != checks.Cause(check.ReasonInvalid) || !finding.Stale.At.Equal(storeEpoch().Add(time.Minute)) {
		t.Fatalf("stale mark %+v: the cause is the new one and the time is when it first went stale", finding.Stale)
	}

	fx.clock.Advance(time.Minute)
	fx.apply(fireOn(subject, rule, "sentence one"))
	if confirmed := fx.one(t, checks.Query{}); confirmed.IsStale() {
		t.Fatalf("a firing leaves the mark: %+v", confirmed.Stale)
	}
	want := []checks.TransitionKind{
		checks.TransitionOpened, checks.TransitionStale, checks.TransitionStale, checks.TransitionConfirmed,
	}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}

func TestStoreRelistMarksOneTypeStaleUntilItsPassConfirmsOrResolves(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	subjectOne := storeSubject(storeConnection, "subject-1")
	subjectTwo := storeSubject(storeConnection, "subject-2")
	other := storeSubject(storeConnection, "subject-3")
	other.Type = "type-b"
	fx.apply(fireOn(subjectOne, rule, "sentence one"), fireOn(subjectTwo, rule, "sentence one"), fireOn(other, rule, "sentence one"))

	fx.store.Relist(storeConnection, storeType)
	if !fx.store.Coverage(storeConnection).Stale {
		t.Fatal("a relisted connection is not stale")
	}
	for finding := range fx.store.Findings(checks.Query{}).All() {
		if wantStale := finding.Type == storeType; finding.IsStale() != wantStale || (wantStale && finding.Stale.Cause != checks.CauseRelist) {
			t.Fatalf("%s: stale %+v after a relist of %s", finding.Key, finding.Stale, storeType)
		}
	}

	fx.apply(fireOn(subjectOne, rule, "sentence one"), clearOn(subjectTwo, rule))
	fx.store.Settle(storeConnection, storeType)
	if fx.store.Coverage(storeConnection).Stale {
		t.Fatal("a settled connection is stale")
	}
	if stats := fx.store.Stats(); stats.Open != 2 || stats.Resolved != 1 || stats.Stale != 0 {
		t.Fatalf("after the pass: %+v", stats)
	}
	want := []checks.TransitionKind{
		checks.TransitionOpened, checks.TransitionOpened, checks.TransitionOpened,
		checks.TransitionStale, checks.TransitionStale, checks.TransitionConfirmed, checks.TransitionCleared,
	}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}

func TestStoreGoneResolvesTheSubjectsFindingsOnly(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	other := storeSubject(storeConnection, "subject-2")
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	fx.apply(fireOn(subject, ruleOne, "a"), fireOn(subject, ruleTwo, "b"), fireOn(other, ruleOne, "c"))

	fx.store.Gone(storeConnection, subject.Key)
	fx.store.Gone(storeConnection, "unknown-subject")
	live := fx.live()
	if len(live) != 1 || live[0].Key != other.Key {
		t.Fatalf("live findings after a subject went: %d", len(live))
	}
	for finding := range fx.store.Findings(checks.Query{State: checks.StateResolved}).All() {
		if last := finding.Transitions[len(finding.Transitions)-1].Kind; finding.Key != subject.Key || last != checks.TransitionSubjectGone {
			t.Fatalf("%s resolved by %q", finding.Key, last)
		}
	}

	fx.apply(fireOn(subject, ruleOne, "a"))
	if got := fx.one(t, checks.Query{Subject: subject.Key}); got.Count != 2 {
		t.Fatalf("a subject that came back has count %d, want its finding reopened", got.Count)
	}
}

func TestStoreWithdrawResolvesOneCheckAndForgetsItsCoverage(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	fx.apply(fireOn(subject, ruleOne, "a"), fireOn(subject, ruleTwo, "b"))

	fx.store.Withdraw(storeConnection, ruleOne.ID)
	if live := fx.live(); len(live) != 1 || live[0].Check != ruleTwo.ID {
		t.Fatalf("live findings after a check was withdrawn: %d", len(live))
	}
	withdrawn := fx.one(t, checks.Query{State: checks.StateResolved})
	if got := withdrawn.Transitions[len(withdrawn.Transitions)-1].Kind; got != checks.TransitionWithdrawn {
		t.Fatalf("withdrawn finding was resolved by %q", got)
	}
	rows := fx.store.Coverage(storeConnection).Rows
	if len(rows) != 1 || rows[0].Check != ruleTwo.ID {
		t.Fatalf("coverage rows after a check was withdrawn: %+v", rows)
	}

	fx.apply(fireOn(subject, ruleOne, "a"))
	if got := fx.one(t, checks.Query{Check: ruleOne.ID}); got.Count != 2 {
		t.Fatalf("a check that runs again has count %d, want its finding reopened", got.Count)
	}
}

func TestStoreForgetWithdrawsALiveFindingsAndKeepsOtherConnections(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	fx.apply(
		fireOn(storeSubject("conn-a", "subject-1"), rule, "a"),
		fireOn(storeSubject("conn-a", "subject-2"), rule, "a"),
		clearOn(storeSubject("conn-a", "subject-2"), rule),
		fireOn(storeSubject("conn-b", "subject-1"), rule, "a"),
	)

	fx.store.Forget("conn-a")
	if got := fx.store.Findings(checks.Query{Connection: "conn-a", State: checks.StateResolved}); got.Len() != 0 {
		t.Fatalf("a forgotten connection keeps %d findings", got.Len())
	}
	if rows := fx.store.Coverage("conn-a").Rows; len(rows) != 0 {
		t.Fatalf("a forgotten connection keeps coverage: %+v", rows)
	}
	if live := fx.live(); len(live) != 1 || live[0].Connection != "conn-b" {
		t.Fatalf("live findings after a connection was forgotten: %d", len(live))
	}
	want := []checks.TransitionKind{
		checks.TransitionOpened, checks.TransitionOpened, checks.TransitionCleared, checks.TransitionWithdrawn,
	}
	if got := fx.kinds("conn-a"); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v about the forgotten connection, want %v", got, want)
	}
}

func TestStoreRetentionByTheInjectedClock(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	resolvedQuery := checks.Query{State: checks.StateResolved}

	fx.apply(fireOn(subject, rule, "a"), clearOn(subject, rule))
	fx.clock.Advance(checks.Retention - time.Nanosecond)
	if got := fx.store.Findings(resolvedQuery).Len(); got != 1 {
		t.Fatalf("a resolved finding is gone a nanosecond before its time: %d", got)
	}
	// It fires again and clears again within its time: its time starts again from the second clear.
	fx.apply(fireOn(subject, rule, "a"))
	reopened := fx.one(t, checks.Query{})
	if reopened.Count != 2 {
		t.Fatalf("count %d, want a reopened finding", reopened.Count)
	}
	fx.apply(clearOn(subject, rule))
	fx.clock.Advance(time.Nanosecond)
	if got := fx.store.Findings(resolvedQuery).Len(); got != 1 {
		t.Fatalf("the first deadline dropped a finding that was resolved again: %d", got)
	}
	fx.clock.Advance(checks.Retention - time.Nanosecond)
	if got := fx.store.Findings(resolvedQuery).Len(); got != 0 {
		t.Fatalf("a resolved finding is kept past its time: %d", got)
	}
	if stats := fx.store.Stats(); stats.Resolved != 0 {
		t.Fatalf("the store still holds %d resolved findings", stats.Resolved)
	}
}

func TestStoreParts(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	fx.apply(judged(subject, rule,
		firing(rule, partOf("part-kind", "part-b"), "a"),
		firing(rule, partOf("part-kind", "part-a"), "a"),
		firing(rule, partOf("other-kind", "part-a"), "a"),
		clearing(rule, partOf("part-kind", "part-b")),
	))

	got := fx.store.Parts(storeConnection, subject.Key, rule.ID)
	want := []resourcev2.Part{{Kind: "other-kind", Name: "part-a"}, {Kind: "part-kind", Name: "part-a"}}
	if !slices.Equal(got, want) {
		t.Fatalf("parts with a live finding: %+v, want %+v", got, want)
	}
	if none := fx.store.Parts(storeConnection, subject.Key, "plugin-a/rule-two"); len(none) != 0 {
		t.Fatalf("parts of a check with no finding: %+v", none)
	}
}

func TestStoreUnknownWithNoPartConcernsEveryPart(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	fx.apply(judged(subject, rule,
		firing(rule, partOf("part-kind", "part-a"), "a"),
		firing(rule, partOf("part-kind", "part-b"), "a"),
	))

	fx.apply(unknownOn(subject, rule, check.ReasonOverBudget, "list too long"))
	if stats := fx.store.Stats(); stats.Open != 2 || stats.Stale != 2 {
		t.Fatalf("an unknown list left %+v", stats)
	}

	fx.apply(judged(subject, rule, undecided(rule, partOf("part-kind", "part-a"), check.ReasonInvalid, "element")))
	for finding := range fx.store.Findings(checks.Query{}).All() {
		wantCause := checks.Cause(check.ReasonOverBudget)
		if finding.Part.Name == "part-a" {
			wantCause = checks.Cause(check.ReasonInvalid)
		}
		if !finding.IsStale() || finding.Stale.Cause != wantCause {
			t.Fatalf("part %s: stale mark %+v, want cause %q", finding.Part.Name, finding.Stale, wantCause)
		}
	}
}

func TestStoreQuery(t *testing.T) {
	fx := newStoreFixture(t)
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	ruleTwo.Severity = severity.Fatal
	subject := storeSubject("conn-a", "subject-1")
	fx.apply(
		fireOn(subject, ruleOne, "a"),
		fireOn(subject, ruleTwo, "b"),
		fireOn(storeSubject("conn-b", "subject-2"), ruleOne, "c"),
		fireOn(storeSubject("conn-b", "subject-3"), ruleOne, "d"),
		clearOn(storeSubject("conn-b", "subject-3"), ruleOne),
	)
	byID := fx.one(t, checks.Query{Connection: "conn-a", Check: ruleTwo.ID}).ID

	tests := []struct {
		name  string
		query checks.Query
		want  int
	}{
		{"every live finding", checks.Query{}, 3},
		{"one connection", checks.Query{Connection: "conn-b"}, 1},
		{"one check", checks.Query{Check: ruleOne.ID}, 2},
		{"one subject", checks.Query{Subject: "subject-1"}, 2},
		{"one id", checks.Query{ID: byID}, 1},
		{"resolved ones", checks.Query{State: checks.StateResolved}, 1},
		{"at least an error", checks.Query{MinSeverity: severity.Error}, 1},
		{"a connection that is not there", checks.Query{Connection: "conn-c"}, 0},
	}
	for _, test := range tests {
		if got := fx.store.Findings(test.query).Len(); got != test.want {
			t.Errorf("%s: %d findings, want %d", test.name, got, test.want)
		}
	}
	if got := fx.store.Open("conn-b", ruleOne.ID); got != 1 {
		t.Errorf("open findings of a check on a connection: %d, want 1", got)
	}
}

func TestStoreOwnsTheReferenceOfASubjectAndKeepsTheLatest(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	fx.apply(fireOn(subject, ruleOne, "a"))

	// The caller's scope is its own: changing it afterwards changes nothing the store holds.
	subject.Reference.Address.Scope[0].Value = "changed"
	if got := fx.one(t, checks.Query{}).Reference.Address.Scope[0].Value; got != "ns-1" {
		t.Fatalf("the store's reference follows the caller's scope: %q", got)
	}

	// A later observation brings a new incarnation, and every finding the subject gets from then on says so.
	incarnation := "incarnation-2"
	subject = storeSubject(storeConnection, "subject-1")
	subject.Reference.Incarnation = &incarnation
	fx.apply(fireOn(subject, ruleOne, "a"), fireOn(subject, ruleTwo, "b"))
	for finding := range fx.store.Findings(checks.Query{}).All() {
		if got := finding.Reference.Incarnation; got == nil || *got != incarnation || got == &incarnation {
			t.Fatalf("%s: incarnation %v, want a copy of %q", finding.Check, got, incarnation)
		}
	}
}

func TestStoreKeepsTheEvidenceOfTheLatestFiringAsGiven(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	v := fireOn(subject, storeCheck("rule-one"), "a")
	evidence := []check.EvidenceItem{
		{Name: "name-a", Value: []byte(`"x"`), Reason: ""},
		{Name: "name-b", Value: nil, Reason: check.ReasonInvalid},
	}
	v.Evaluations[0].Result.Evidence = evidence
	fx.apply(v)
	if got := fx.one(t, checks.Query{}).Evidence; !slices.EqualFunc(got, evidence, func(a, b check.EvidenceItem) bool {
		return a.Name == b.Name && string(a.Value) == string(b.Value) && a.Reason == b.Reason
	}) {
		t.Fatalf("evidence %+v, want %+v", got, evidence)
	}
}
