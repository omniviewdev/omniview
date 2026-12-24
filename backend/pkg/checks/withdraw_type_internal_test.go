package checks

import (
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// What is forgotten of a type leaves the count of the findings kept, which bounds the resolved ones, and takes nothing of
// another type with it.
func TestForgetTypeDropsOneTypeAndItsCount(t *testing.T) {
	s := NewStore(t.Context(), stillClock{}, nil)
	t.Cleanup(s.Close)
	other := verdictOn("other", check.OutcomeFire)
	other.Subject.Type = "gadget"
	s.Apply([]Verdict{verdictOn("open", check.OutcomeFire), verdictOn("done", check.OutcomeFire), other})
	s.Apply([]Verdict{verdictOn("done", check.OutcomeClear)})

	s.ForgetType("c", "widget")

	var left []string
	for _, state := range []State{StateOpen, StateResolved} {
		for f := range s.Findings(Query{State: state}).All() {
			left = append(left, f.Type+"/"+f.Key)
		}
	}
	if len(left) != 1 || left[0] != "gadget/other" {
		t.Fatalf("findings left = %v", left)
	}
	if kept := s.parts["c"].kept; kept != 0 {
		t.Fatalf("resolved findings counted as kept = %d", kept)
	}
}
