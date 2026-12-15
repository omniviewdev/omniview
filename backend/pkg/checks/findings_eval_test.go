package checks

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// steadyClock is a Clock that reads one time. The store reads time to stamp what it does and arms nothing, so a test
// that does not step time has no need of the fake clock of memports, which this package cannot import.
type steadyClock struct{ at time.Time }

func (c steadyClock) Now() time.Time { return c.at }

func (steadyClock) After(time.Duration) <-chan time.Time { return nil }

// TestTheStoreTakesWhatEvaluateGivesAndGivesBackWhatItClears runs real evaluations into the store with nothing converted
// between them, as the engine will: the evaluations of one call are the evaluations of a verdict, and the parts that the
// store has are the parts that the next call clears when its list no longer holds them.
func TestTheStoreTakesWhatEvaluateGivesAndGivesBackWhatItClears(t *testing.T) {
	c := load(t, eachCheck())
	store := NewStore(t.Context(), steadyClock{at: epoch()}, nil)
	t.Cleanup(store.Close)
	rule := FindingCheck{
		Plugin: c.owner, ID: c.data.ID, Version: c.data.Version, Major: c.major, Severity: c.data.Severity, Declared: "",
	}
	run := func(subject Subject) {
		t.Helper()
		fired := store.Parts(subject.Connection, subject.Key, c.data.ID)
		got := evaluateWith(t, c, subject, request{params: c.params.defaults, now: epoch(), fired: fired})
		store.Apply([]Verdict{{Subject: &subject, Check: rule, Evaluations: got.results}})
	}
	// live lists the parts that have a live finding, and says why one is stale.
	live := func() []string {
		var parts []string
		for finding := range store.Findings(Query{}).All() {
			part := finding.Part.Name
			if finding.IsStale() {
				part += fmt.Sprintf(" (stale: %s)", finding.Stale.Cause)
			}
			parts = append(parts, part)
		}
		return parts
	}
	expectLive := func(step string, want ...string) {
		t.Helper()
		if got := live(); !slices.Equal(got, want) {
			t.Fatalf("%s: live findings %q, want %q", step, got, want)
		}
	}

	run(pods("ok-1", "bad-1", "bad-2"))
	expectLive("two elements fire", "bad-1", "bad-2")

	run(pods("ok-1", "bad-1"))
	expectLive("the list no longer has bad-2", "bad-1")
	gone := store.Findings(Query{State: StateResolved})
	if gone.Len() != 1 || gone.At(0).Part.Name != "bad-2" || gone.At(0).Transitions[len(gone.At(0).Transitions)-1].Kind != TransitionCleared {
		t.Fatalf("the part that is gone was not cleared: %d resolved findings", gone.Len())
	}

	tooLong := make([]string, MaxEachElements+1)
	for i := range tooLong {
		tooLong[i] = fmt.Sprintf("p%d", i)
	}
	run(pods(tooLong...))
	expectLive("a list that cannot be judged whole", "bad-1 (stale: over-budget)")
	if store.Stats().Resolved != 1 {
		t.Fatalf("an unknown list resolved a finding: %+v", store.Stats())
	}

	run(pods("bad-1"))
	expectLive("the next firing confirms it", "bad-1")

	run(pods())
	expectLive("an empty list clears every part")
	if store.Stats().Resolved != 2 {
		t.Fatalf("after an empty list: %+v", store.Stats())
	}
}
