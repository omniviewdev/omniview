package checks_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

func TestCoverageCountsWhatEveryEvaluationDecided(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	fires := fireOn(storeSubject(storeConnection, "subject-1"), rule, "a")
	fires.Evaluations[0].Result.Evidence = []check.EvidenceItem{
		{Name: "name-a", Value: []byte(`1`), Reason: ""},
		{Name: "name-b", Value: nil, Reason: check.ReasonInvalid},
	}
	fx.apply(
		fires,
		clearOn(storeSubject(storeConnection, "subject-2"), rule),
		unknownOn(storeSubject(storeConnection, "subject-3"), rule, check.ReasonMissing, "fact-a"),
		unknownOn(storeSubject(storeConnection, "subject-4"), rule, check.ReasonForbidden, ""),
		unknownOn(storeSubject(storeConnection, "subject-5"), rule, "not a reason", ""),
	)
	fx.store.Skipped(storeConnection, storeType, rule.ID, 7)

	rows := fx.store.Coverage(storeConnection).Rows
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	row := rows[0]
	wantUnknown := make(map[check.Reason]uint64)
	wantUnknown[check.ReasonMissing] = 1
	wantUnknown[check.ReasonForbidden] = 1
	wantUnknown[check.ReasonInvalid] = 1
	if row.Type != storeType || row.Check != rule.ID || row.Evaluated != 5 || row.Fired != 1 || row.Cleared != 1 ||
		row.Skipped != 7 || row.EvidenceErrors != 1 || row.Quarantined || !maps.Equal(row.Unknown, wantUnknown) {
		t.Fatalf("row %+v", row)
	}

	// A pass starts the counts of what was done again, not what is undecided: that stays until it is judged or gone.
	fx.store.BeginPass(storeConnection, storeType, rule.ID)
	fx.apply(clearOn(storeSubject(storeConnection, "subject-2"), rule))
	row = fx.store.Coverage(storeConnection).Rows[0]
	if row.Evaluated != 1 || row.Cleared != 1 || row.Skipped != 0 || row.EvidenceErrors != 0 || !maps.Equal(row.Unknown, wantUnknown) {
		t.Fatalf("row after a new pass began: %+v", row)
	}
	fx.apply(clearOn(storeSubject(storeConnection, "subject-3"), rule))
	fx.store.Gone(storeConnection, "subject-4")
	fx.store.Gone(storeConnection, "subject-5")
	if row = fx.store.Coverage(storeConnection).Rows[0]; row.Unknown != nil {
		t.Fatalf("row with nothing left undecided: %+v", row)
	}
}

// An object with parts is undecided while the check could not decide of one of them: judging one part alone and deciding it says nothing of the others.
func TestAnObjectStaysUndecidedUntilAllOfItIsDecided(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	subject := storeSubject(storeConnection, "subject-1")
	unknown := func() map[check.Reason]uint64 { return fx.store.Coverage(storeConnection).Rows[0].Unknown }
	one := func() map[check.Reason]uint64 {
		counts := make(map[check.Reason]uint64)
		counts[check.ReasonMissing] = 1
		return counts
	}()
	first, second := partOf("container", "a"), partOf("container", "b")

	fx.apply(judged(subject, rule, clearing(rule, first), undecided(rule, second, check.ReasonMissing, "")))
	require.Equal(t, one, unknown())

	alone := judged(subject, rule, clearing(rule, first))
	alone.OnePart = true
	fx.apply(alone)
	require.Equal(t, one, unknown())

	fx.apply(judged(subject, rule, clearing(rule, first), clearing(rule, second)))
	require.Nil(t, unknown())

	fx.apply(judged(subject, rule, undecided(rule, first, check.ReasonMissing, ""), undecided(rule, second, check.ReasonForbidden, "")))
	require.Equal(t, one, unknown(), "one object, by the first reason")
	fx.store.Gone(storeConnection, subject.Key)
	require.Nil(t, unknown())
}

func TestCoverageRowsAreOrderedAndPassesCount(t *testing.T) {
	fx := newStoreFixture(t)
	other := storeSubject(storeConnection, "subject-2")
	other.Type = "type-0"
	fx.apply(
		clearOn(storeSubject(storeConnection, "subject-1"), storeCheck("rule-b")),
		clearOn(storeSubject(storeConnection, "subject-1"), storeCheck("rule-a")),
		clearOn(other, storeCheck("rule-b")),
	)
	fx.store.PassDone(storeConnection, "type-a", "plugin-a/rule-a")
	fx.store.PassDone(storeConnection, "type-a", "plugin-a/rule-a")

	coverage := fx.store.Coverage(storeConnection)
	var got []string
	for _, row := range coverage.Rows {
		got = append(got, row.Type+"/"+row.Check)
	}
	want := []string{"type-0/plugin-a/rule-b", "type-a/plugin-a/rule-a", "type-a/plugin-a/rule-b"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("rows %v, want %v", got, want)
	}
	if coverage.Passes != 2 || coverage.Stale {
		t.Fatalf("passes %d, stale %v", coverage.Passes, coverage.Stale)
	}
	if empty := fx.store.Coverage("conn-none"); empty.Connection != "conn-none" || len(empty.Rows) != 0 || empty.Passes != 0 {
		t.Fatalf("coverage of a connection the store has not seen: %+v", empty)
	}
}

func TestQuarantineMarksFindingsStaleOnceAndReleaseLeavesThemToTheNextRun(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	fx.apply(fireOn(subject, ruleOne, "a"), fireOn(subject, ruleTwo, "b"))

	fx.clock.Advance(time.Minute)
	fx.store.Quarantine(storeConnection, ruleOne.ID, checks.QuarantineBreaches)
	fx.store.Quarantine(storeConnection, ruleOne.ID, checks.QuarantineFindings)
	if !fx.store.Quarantined(storeConnection, ruleOne.ID) || fx.store.Quarantined(storeConnection, ruleTwo.ID) {
		t.Fatal("quarantine of the wrong check")
	}
	stale := fx.one(t, checks.Query{Check: ruleOne.ID})
	if stale.State != checks.StateOpen || !stale.IsStale() || stale.Stale.Cause != checks.Cause(check.ReasonOverBudget) {
		t.Fatalf("a quarantined check's finding: state %q, stale %+v: it stays open and is stale", stale.State, stale.Stale)
	}
	if fx.one(t, checks.Query{Check: ruleTwo.ID}).IsStale() {
		t.Fatal("the quarantine reached another check")
	}

	coverage := fx.store.Coverage(storeConnection)
	if len(coverage.Quarantines) != 1 || coverage.Quarantines[0].Cause != checks.QuarantineBreaches || !coverage.Quarantines[0].At.Equal(storeEpoch().Add(time.Minute)) {
		t.Fatalf("quarantines %+v", coverage.Quarantines)
	}
	for _, row := range coverage.Rows {
		if row.Quarantined != (row.Check == ruleOne.ID) {
			t.Fatalf("row %s quarantined %v", row.Check, row.Quarantined)
		}
	}

	fx.store.Release(storeConnection, ruleOne.ID)
	fx.store.Release(storeConnection, ruleOne.ID)
	if fx.store.Quarantined(storeConnection, ruleOne.ID) || !fx.one(t, checks.Query{Check: ruleOne.ID}).IsStale() {
		t.Fatal("a release must end the quarantine and leave the finding stale until the check runs")
	}
	fx.apply(fireOn(subject, ruleOne, "a"))
	if fx.one(t, checks.Query{Check: ruleOne.ID}).IsStale() {
		t.Fatal("a firing after the release leaves the mark")
	}

	fx.store.Flush()
	var told []string
	for _, call := range fx.sink.Calls() {
		switch {
		case call.Quarantined != nil:
			told = append(told, "quarantined")
		case call.Released != nil:
			told = append(told, "released")
		case call.Transition != nil:
			told = append(told, string(call.Transition.Kind))
		}
	}
	// The quarantine is told before the stale marks it causes.
	want := []string{"opened", "opened", "quarantined", "stale", "released", "confirmed"}
	if !slices.Equal(told, want) {
		t.Fatalf("the sink was told %v, want %v", told, want)
	}
}

func TestWithdrawingAQuarantinedCheckReleasesIt(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	fx.apply(fireOn(storeSubject(storeConnection, "subject-1"), rule, "a"))
	fx.store.Quarantine(storeConnection, rule.ID, checks.QuarantineFindings)
	fx.store.Withdraw(storeConnection, rule.ID)
	fx.store.Flush()

	if fx.store.Quarantined(storeConnection, rule.ID) {
		t.Fatal("a withdrawn check is still quarantined")
	}
	var released int
	for _, call := range fx.sink.Calls() {
		if call.Released != nil && call.Released.Check == rule.ID {
			released++
		}
	}
	if released != 1 {
		t.Fatalf("the sink was told of %d releases, want 1", released)
	}
}

func TestOpenCountsLiveFindingsOfACheck(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	one, two := storeSubject(storeConnection, "subject-1"), storeSubject(storeConnection, "subject-2")
	fx.apply(fireOn(one, rule, "a"), fireOn(two, rule, "a"))
	if got := fx.store.Open(storeConnection, rule.ID); got != 2 {
		t.Fatalf("open findings %d, want 2", got)
	}
	fx.apply(clearOn(one, rule))
	fx.store.Gone(storeConnection, two.Key)
	if got := fx.store.Open(storeConnection, rule.ID); got != 0 {
		t.Fatalf("open findings %d after both resolved, want 0", got)
	}
	fx.apply(fireOn(one, rule, "a"))
	if got := fx.store.Open(storeConnection, rule.ID); got != 1 {
		t.Fatalf("open findings %d after one reopened, want 1", got)
	}
}

func TestARowIsInItsFirstPassUntilAPassOfItsTypeEnds(t *testing.T) {
	fx := newStoreFixture(t)
	first := func(typ string) bool {
		for _, row := range fx.store.Coverage(storeConnection).Rows {
			if row.Type == typ {
				return row.First
			}
		}
		t.Fatalf("no row of %s", typ)
		return false
	}
	fx.store.BeginPass(storeConnection, "type-a", "plugin-a/rule-a")
	fx.store.BeginPass(storeConnection, "type-b", "plugin-a/rule-a")
	if !first("type-a") {
		t.Fatal("a row that no pass has ended for is in its first")
	}
	fx.store.BeginPass(storeConnection, "type-a", "plugin-a/rule-a")
	if !first("type-a") {
		t.Fatal("a pass that began again before one ended is still the first")
	}
	fx.store.PassDone(storeConnection, "type-a", "plugin-a/rule-a")
	if first("type-a") || !first("type-b") {
		t.Fatal("the end of a pass is of its type")
	}
	fx.store.BeginPass(storeConnection, "type-a", "plugin-a/rule-a")
	if first("type-a") {
		t.Fatal("a later pass is not the first")
	}
}

func TestTheEndOfAPassIsOfTheChecksThatItCovered(t *testing.T) {
	fx := newStoreFixture(t)
	fx.store.BeginPass(storeConnection, "type-a", "plugin-a/rule-a")
	fx.store.BeginPass(storeConnection, "type-a", "plugin-a/rule-b")
	fx.store.PassDone(storeConnection, "type-a", "plugin-a/rule-a")

	var first []bool
	for _, row := range fx.store.Coverage(storeConnection).Rows {
		first = append(first, row.First)
	}
	if !slices.Equal(first, []bool{false, true}) {
		t.Fatalf("in their first pass: %v; the pass of the second has not ended", first)
	}
}
