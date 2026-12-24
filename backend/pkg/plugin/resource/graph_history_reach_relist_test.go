package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The history asks for a population to be listed again, and a population is an environment, a type and a scope. A connection whose
// own populations the request does not name keeps reading them: a request that a low-privilege connection's frames can cause must
// not end what every other connection reads of the type.

func TestGraphHistoryARelistOfAScopeEndsTheReadingOfNoSourceThatDoesNotWriteIt(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	ctx := context.Background()

	// The pods of this connection are written whole, as one population of no scope, so a request about a scope of them is about
	// a population that another source writes.
	rig.history.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "namespace=other"}, Relist: graphhistory.RelistStale})
	assert.True(t, rig.reaches(reachFull, "pods"), "the request does not name a population this connection writes")
	_, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	require.NoError(t, err)
	assert.Len(t, rig.history.sink.of("begin", "pods"), 1, "and nothing was listed again")

	// A request about the population it does write ends what it reads of it, until the type is listed again.
	release := rig.history.hold("pods")
	t.Cleanup(release)
	rig.history.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}, Relist: graphhistory.RelistStale})
	assert.False(t, rig.reaches(reachFull, "pods"))
	assert.True(t, rig.reaches(reachFull, "nodes"), "and a type the request does not name is read as before")
}
