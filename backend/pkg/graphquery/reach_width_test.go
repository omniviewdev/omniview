package graphquery

import (
	"fmt"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// widen pads the allow list of the fixture to the widest list a read may carry, with a population of a type the history holds nothing of for every place that is left, before
// the populations the caller reads: the reach of a connection that observes a great many types, in which a read of the list from its start finds them last.
func (f *fixture) widen() {
	padded := make([]graphhistory.Population, 0, graphhistory.MaxAllow)
	for i := range graphhistory.MaxAllow - len(f.allow) {
		padded = append(padded, graphhistory.Population{Environment: f.env, Type: fmt.Sprintf("kind-%04d", i), Scope: ""})
	}
	f.allow = append(padded, f.allow...)
}

// What a read holds an answer to is what the caller may read, which does not depend on how many populations the list of it holds, or where in it the ones that matter
// stand: the hub lays the list out for the resources an answer names, and every answer that a narrow reach refuses a reach of the widest list refuses in the same words,
// and shows every one that it shows.
func TestAReachAsWideAsTheLimitAllowsHoldsEveryAnswerToTheListAsANarrowOneDoes(t *testing.T) {
	for _, test := range everyLie() {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, false)
			f.widen()
			if len(f.allow) != graphhistory.MaxAllow {
				t.Fatalf("the reach holds %d populations, and not the %d the limit allows", len(f.allow), graphhistory.MaxAllow)
			}
			lying := &liar{Reader: f.reader}
			f.hub.reader = lying
			test.answer(f, lying)

			requireClass(t, test.call(f), test.code)
		})
	}
}
