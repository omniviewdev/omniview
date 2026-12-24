package graphquery

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The reads of the history that name one environment (a find of a type, the coverage of populations) are asked once for each environment that the reach holds what the
// call is about in, in the order the history lists them, ascending, so that a call that reaches several connections reads all of them whatever environments they record in.
// Two connections to one cluster share an environment and are one read.

// environmentsWhere lists the environments of the allow list that hold a population the call is about, each once, in ascending order.
func environmentsWhere(allow []graphhistory.Population, about func(graphhistory.Population) bool) []graphhistory.Environment {
	var environments []graphhistory.Environment
	for _, population := range allow {
		if about(population) && !slices.Contains(environments, population.Environment) {
			environments = append(environments, population.Environment)
		}
	}
	slices.Sort(environments)
	return environments
}

// trust is what the reads of several environments say together of how far to trust the answers they made one: a population was not observed if any read says so, the
// history starts at the latest start of the environments, a bound cut the answer if it cut any read, and the answer is complete up to the earliest instant that any read says
// it is, and up to none when one cannot say. The answer of one read is what that read says.
type trust struct {
	coverage   graphhistory.Coverage
	truncation graphhistory.Truncation
	settled    graphhistory.Instant
	reads      int
}

// add takes in what one more read says. It never changes a list that a read returned: the first read's lists are the seam's own, and the ones that follow are joined into new
// ones.
func (t *trust) add(coverage graphhistory.Coverage, truncation graphhistory.Truncation, settled graphhistory.Instant) {
	t.reads++
	if t.reads == 1 {
		t.coverage, t.truncation, t.settled = coverage, truncation, settled
		return
	}
	t.coverage.Partial = t.coverage.Partial || coverage.Partial
	t.coverage.BeforeHistoryStart = t.coverage.BeforeHistoryStart || coverage.BeforeHistoryStart
	t.coverage.UnobservedTotal += coverage.UnobservedTotal
	t.coverage.Unobserved = slices.Concat(t.coverage.Unobserved, coverage.Unobserved)
	if len(t.coverage.Unobserved) > MaxUnobserved {
		t.coverage.Unobserved = t.coverage.Unobserved[:MaxUnobserved]
	}
	t.coverage.HistoryStart = latest(t.coverage.HistoryStart, coverage.HistoryStart)
	t.truncation.Truncated = t.truncation.Truncated || truncation.Truncated
	for _, cause := range truncation.Causes {
		if !slices.Contains(t.truncation.Causes, cause) {
			t.truncation.Causes = slices.Concat(t.truncation.Causes, []graphhistory.Cause{cause})
		}
	}
	t.settled = earliest(t.settled, settled)
}

// latest is the later of two instants, and the one that is an instant when the other is not, or is empty.
func latest(a, b graphhistory.Instant) graphhistory.Instant {
	aMicros, aErr := a.Micros()
	bMicros, bErr := b.Micros()
	if aErr != nil || aMicros == 0 || (bErr == nil && bMicros > aMicros) {
		return b
	}
	return a
}

// earliest is the earlier of two instants, and empty when either is: a read that cannot say what its answer is complete up to leaves the answers of the others unsaid.
func earliest(a, b graphhistory.Instant) graphhistory.Instant {
	aMicros, aErr := a.Micros()
	bMicros, bErr := b.Micros()
	if aErr != nil || bErr != nil || aMicros == 0 || bMicros == 0 {
		return ""
	}
	if bMicros < aMicros {
		return b
	}
	return a
}
