package checks

import (
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

type stillClock struct{ Clock }

func (stillClock) Now() time.Time { return time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC) }

func verdictOn(key string, outcome check.Outcome) Verdict {
	return Verdict{
		Subject: &Subject{Connection: "c", Type: "widget", Key: key},
		Check:   FindingCheck{Plugin: "p", ID: "p/c"},
		Evaluations: []eval.Evaluation{{
			Check: "p/c", Result: check.Result{Outcome: outcome, Evidence: []check.EvidenceItem{{Name: "n"}}},
		}},
	}
}

// The view a snapshot was made of holds findings that changed since, and their evidence: a change lets go of it.
func TestAChangeReleasesTheCachedView(t *testing.T) {
	s := NewStore(t.Context(), stillClock{}, nil)
	t.Cleanup(s.Close)
	s.Apply([]Verdict{verdictOn("k", check.OutcomeFire)})
	s.Findings(Query{})
	s.Apply([]Verdict{verdictOn("k", check.OutcomeClear)})
	if view := s.parts["c"].view; view != nil {
		t.Fatalf("the view of %d findings is still held", len(view))
	}
}

// A finding that reopens and resolves over and over behind one that stays leaves no more than a bounded queue.
func TestTheQueueOfResolvedFindingsIsBounded(t *testing.T) {
	s := NewStore(t.Context(), stillClock{}, nil)
	t.Cleanup(s.Close)
	s.Apply([]Verdict{verdictOn("stays", check.OutcomeFire), verdictOn("stays", check.OutcomeClear)})
	for range 3 * MaxResolved {
		s.Apply([]Verdict{verdictOn("flaps", check.OutcomeFire), verdictOn("flaps", check.OutcomeClear)})
	}
	if n := len(s.parts["c"].resolved); n > 2*MaxResolved+1 {
		t.Fatalf("%d places in the queue of resolved findings", n)
	}
}
