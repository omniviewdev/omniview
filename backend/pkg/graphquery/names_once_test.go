package graphquery

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunAdmissionIsReusedOnlyWithinOneRead(t *testing.T) {
	f := busyFixture(t)
	runs, err := f.hub.ActionRuns(f.ctx, f.principal, ActionRunsRequest{Target: f.connection()}, DetailTrimmed)
	require.NoError(t, err)
	require.Len(t, runs.Runs, 7)
	assert.ElementsMatch(t, []string{"web-0", "web-1"}, f.admitted, "a link repeated across runs is admitted only once")

	f.admitted = nil
	f.denied["web-1"] = true
	page, err := f.hub.Changes(f.ctx, f.principal, windowForms()["of populations"](f))
	require.NoError(t, err)
	require.Len(t, page.Runs, 5, "the previous admission does not authorize a later request")
	assert.ElementsMatch(t, []string{"web-0", "web-1", "rs-1", "node-1"}, f.admitted, "changes, edges and runs share admission")
}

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
