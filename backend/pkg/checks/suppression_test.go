package checks_test

import (
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// suppressedKeys returns "<subject>/<check>" for each suppressed finding of the store, in order.
func suppressedKeys(fx *storeFixture) []string {
	var keys []string
	for finding := range fx.store.Findings(checks.Query{}).All() {
		if finding.State == checks.StateSuppressed {
			keys = append(keys, finding.Key+"/"+finding.Check)
		}
	}
	return keys
}

func TestStoreSuppressionScopes(t *testing.T) {
	ruleOne, ruleTwo := storeCheck("rule-one"), storeCheck("rule-two")
	subjectOne := storeSubject(storeConnection, "subject-1")
	subjectTwo := storeSubject(storeConnection, "subject-2")
	subjectTwo.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns-2"}}

	tests := []struct {
		name        string
		suppression checks.Suppression
		want        []string
	}{
		{
			"one finding",
			checks.Suppression{ID: "sup-1", Scope: checks.SuppressByFinding, Finding: "", Subject: "", Check: "", Dimension: "", Value: "", Reason: checks.SuppressOther, Expires: time.Time{}},
			[]string{"subject-1/plugin-a/rule-one"},
		},
		{
			"one subject",
			checks.Suppression{ID: "sup-1", Scope: checks.SuppressBySubject, Finding: "", Subject: "subject-1", Check: "", Dimension: "", Value: "", Reason: checks.SuppressNotApplicable, Expires: time.Time{}},
			[]string{"subject-1/plugin-a/rule-one", "subject-1/plugin-a/rule-two"},
		},
		{
			"one check",
			checks.Suppression{ID: "sup-1", Scope: checks.SuppressByCheck, Finding: "", Subject: "", Check: ruleOne.ID, Dimension: "", Value: "", Reason: checks.SuppressAcceptedRisk, Expires: time.Time{}},
			[]string{"subject-1/plugin-a/rule-one", "subject-2/plugin-a/rule-one"},
		},
		{
			"one check within a scope value",
			checks.Suppression{ID: "sup-1", Scope: checks.SuppressByCheckIn, Finding: "", Subject: "", Check: ruleOne.ID, Dimension: "namespace", Value: "ns-2", Reason: checks.SuppressFalsePositive, Expires: time.Time{}},
			[]string{"subject-2/plugin-a/rule-one"},
		},
		{
			"the whole connection",
			checks.Suppression{ID: "sup-1", Scope: checks.SuppressByConnection, Finding: "", Subject: "", Check: "", Dimension: "", Value: "", Reason: checks.SuppressHandledElsewhere, Expires: time.Time{}},
			[]string{"subject-1/plugin-a/rule-one", "subject-2/plugin-a/rule-one", "subject-1/plugin-a/rule-two"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fx := newStoreFixture(t)
			fx.apply(fireOn(subjectOne, ruleOne, "a"), fireOn(subjectOne, ruleTwo, "b"), fireOn(subjectTwo, ruleOne, "c"))
			if test.suppression.Scope == checks.SuppressByFinding {
				test.suppression.Finding = fx.one(t, checks.Query{Subject: "subject-1", Check: ruleOne.ID}).ID
			}

			fx.store.SetSuppressions(storeConnection, []checks.Suppression{test.suppression})
			if got := suppressedKeys(fx); !slices.Equal(got, test.want) {
				t.Fatalf("suppressed %v, want %v", got, test.want)
			}

			fx.store.SetSuppressions(storeConnection, nil)
			if got := suppressedKeys(fx); len(got) != 0 {
				t.Fatalf("still suppressed after the suppression went: %v", got)
			}
			var unsuppressed int
			for _, kind := range fx.kinds(storeConnection) {
				if kind == checks.TransitionUnsuppressed {
					unsuppressed++
				}
			}
			if unsuppressed != len(test.want) {
				t.Fatalf("told %d findings unsuppressed, want %d", unsuppressed, len(test.want))
			}
		})
	}
}

func TestStoreSuppressionHoldsFromTheStartAndStillRecords(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	fx.store.SetSuppressions(storeConnection, []checks.Suppression{
		{ID: "sup-b", Scope: checks.SuppressByConnection, Finding: "", Subject: "", Check: "", Dimension: "", Value: "", Reason: checks.SuppressOther, Expires: time.Time{}},
		{ID: "sup-a", Scope: checks.SuppressByCheck, Finding: "", Subject: "", Check: rule.ID, Dimension: "", Value: "", Reason: checks.SuppressOther, Expires: time.Time{}},
	})

	fx.apply(fireOn(subject, rule, "sentence one"))
	finding := fx.one(t, checks.Query{})
	if finding.State != checks.StateSuppressed || finding.SuppressedBy != "sup-a" {
		t.Fatalf("a finding that opens under two suppressions: state %q by %q, want the least id", finding.State, finding.SuppressedBy)
	}

	// A suppressed finding is still evaluated and still recorded.
	fx.clock.Advance(time.Minute)
	fx.apply(fireOn(subject, rule, "sentence two"))
	finding = fx.one(t, checks.Query{})
	if finding.State != checks.StateSuppressed || finding.Message != "sentence two" || !finding.LastSeen.Equal(storeEpoch().Add(time.Minute)) {
		t.Fatalf("a suppressed finding that fired again: state %q, %q, last seen %v", finding.State, finding.Message, finding.LastSeen)
	}

	// The suppression that covered it goes, and another takes its place.
	fx.store.SetSuppressions(storeConnection, []checks.Suppression{
		{ID: "sup-b", Scope: checks.SuppressByConnection, Finding: "", Subject: "", Check: "", Dimension: "", Value: "", Reason: checks.SuppressOther, Expires: time.Time{}},
	})
	if got := fx.one(t, checks.Query{}); got.State != checks.StateSuppressed || got.SuppressedBy != "sup-b" {
		t.Fatalf("after a suppression was replaced: state %q by %q", got.State, got.SuppressedBy)
	}

	// A clear resolves a suppressed finding. It comes back suppressed.
	fx.apply(clearOn(subject, rule))
	if live := fx.live(); len(live) != 0 {
		t.Fatalf("a cleared suppressed finding is still live")
	}
	fx.apply(fireOn(subject, rule, "sentence three"))
	want := []checks.TransitionKind{
		checks.TransitionOpened, checks.TransitionSuppressed, checks.TransitionUpdated, checks.TransitionSuppressed,
		checks.TransitionCleared, checks.TransitionReopened, checks.TransitionSuppressed,
	}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}

func TestStoreSuppressionExpiresByTheInjectedClock(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	ends := storeEpoch().Add(time.Hour)
	fx.apply(fireOn(subject, rule, "sentence one"))
	fx.store.SetSuppressions(storeConnection, []checks.Suppression{
		{ID: "sup-1", Scope: checks.SuppressByCheck, Finding: "", Subject: "", Check: rule.ID, Dimension: "", Value: "", Reason: checks.SuppressOther, Expires: ends},
	})
	if got := suppressedKeys(fx); len(got) != 1 {
		t.Fatalf("suppressed %v", got)
	}

	if next, ahead := fx.store.Expire(); !ahead || !next.Equal(ends) {
		t.Fatalf("next end %v, %v; want %v", next, ahead, ends)
	}
	fx.clock.Advance(time.Hour - time.Nanosecond)
	if next, ahead := fx.store.Expire(); !ahead || !next.Equal(ends) || len(suppressedKeys(fx)) != 1 {
		t.Fatalf("before it ends: next %v, %v; suppressed %v", next, ahead, suppressedKeys(fx))
	}

	fx.clock.Advance(time.Nanosecond)
	if _, ahead := fx.store.Expire(); ahead {
		t.Fatal("a suppression that has ended is still ahead")
	}
	if finding := fx.one(t, checks.Query{}); finding.State != checks.StateOpen || finding.SuppressedBy != "" {
		t.Fatalf("after the suppression ended: state %q by %q", finding.State, finding.SuppressedBy)
	}

	// A finding that opens after it ended is not covered by it, though the settings still list it.
	other := storeSubject(storeConnection, "subject-2")
	fx.apply(fireOn(other, rule, "sentence one"))
	if got := fx.one(t, checks.Query{Subject: "subject-2"}); got.State != checks.StateOpen {
		t.Fatalf("a finding opened under an ended suppression is %q", got.State)
	}
	want := []checks.TransitionKind{
		checks.TransitionOpened, checks.TransitionSuppressed, checks.TransitionUnsuppressed, checks.TransitionOpened,
	}
	if got := fx.kinds(storeConnection); !slices.Equal(got, want) {
		t.Fatalf("the sink was told %v, want %v", got, want)
	}
}
