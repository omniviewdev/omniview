package checks

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func eachCheck() check.Check {
	data := widgetCheck()
	data.ID = "demo/widget.pods"
	data.Each = &check.Each{In: "self.facts.pods", As: "p", Key: "p", Part: "pod"}
	data.When = `p.startsWith("bad")`
	return data
}

func pods(names ...string) Subject {
	return widget(facts{"pods": resourcev2.StringsFact(names)})
}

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
	data := c.Data()
	store := NewStore(t.Context(), steadyClock{at: epoch()}, nil)
	t.Cleanup(store.Close)
	rule := FindingCheck{
		Plugin: c.Owner(), ID: data.ID, Version: data.Version, Major: c.Major(), Severity: data.Severity, Declared: "",
	}
	program, issues := c.Program(eval.Env{})
	params, err := c.BindParams(nil)
	if program == nil || len(issues) != 0 || err != nil {
		t.Fatal(issues, err)
	}
	evaluator := eval.NewEvaluator(redaction{redactor: passthrough{}})
	run := func(subject Subject) {
		t.Helper()
		fired := store.Parts(subject.Connection, subject.Key, data.ID)
		evaluator.Reset(eval.Subject{Source: &subject, Sensitive: false, Facts: subject.Facts, Body: nil, Bindings: nil})
		got, _, evalErr := evaluator.Evaluate(t.Context(), program, eval.Request{Params: params, Now: epoch(), Fired: fired}, nil)
		if evalErr != nil {
			t.Fatal(evalErr)
		}
		store.Apply([]Verdict{{Subject: &subject, Check: rule, Evaluations: got}})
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

	tooLong := make([]string, eval.MaxEachElements+1)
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
