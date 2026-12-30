package checks

import (
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// A forgotten type leaves nothing of its findings, the queue of the resolved ones included.
func TestForgettingATypeEmptiesItsPlacesInTheQueueOfResolved(t *testing.T) {
	s := NewStore(t.Context(), stillClock{}, nil)
	t.Cleanup(s.Close)
	other := verdictOn("o", check.OutcomeFire)
	other.Subject.Type = "gadget"
	cleared := verdictOn("o", check.OutcomeClear)
	cleared.Subject.Type = "gadget"
	s.Apply([]Verdict{verdictOn("k", check.OutcomeFire), verdictOn("k", check.OutcomeClear), other, cleared})

	s.ForgetType("c", "widget")

	queue := s.parts["c"].resolved
	if len(queue) != 1 || queue[0].Type != "gadget" {
		t.Fatalf("the queue holds %d places", len(queue))
	}
}
