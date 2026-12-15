package graphquery

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The changes of a window name a resource for each change and for each edge that reaches it, and the host is asked about it, and admits it, once for the call: what the
// hub names of a resource it keeps for the rest of the read. A neighbourhood and a find name each resource where it stands in the answer, and keep nothing.
func TestAResourceThatTheChangesOfAWindowNameManyTimesIsAdmittedOnce(t *testing.T) {
	f := newFixture(t, false)

	changes, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	named := 0
	for _, change := range changes.Nodes {
		if change.Resource.Reference.Address.ID == "web-0" {
			named++
		}
	}
	require.Greater(t, named, 1, "the window holds more than one change of the pod, which is what the test is about")
	seen := make(map[string]int)
	for _, id := range f.admitted {
		seen[id]++
	}
	require.NotEmpty(t, seen)
	for id, times := range seen {
		assert.Equal(t, 1, times, "%s is admitted once for the call", id)
	}
}
