package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a source observes was planned from a catalog. When a session reads a catalog of another revision, the plan that made the
// source may now be wider than what the catalog says, and nothing can be observed through it until a new plan replaces it.

func TestGraphHistoryAConnectionWhoseCatalogChangedReadsNothingUntilItIsPlannedAgain(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	ctx := context.Background()
	held := rig.ingest.connection("p1", reachFull)
	require.NotNil(t, held)
	held.mu.Lock()
	revision := held.revision
	held.mu.Unlock()
	require.NotEmpty(t, revision, "the connection was planned from a catalog")

	require.True(t, held.revisionChanged(revision+"-newer"), "a session read a catalog of another revision")
	_, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	assert.Equal(t, "UNAVAILABLE", codeOf(t, err), "the plan is outdated, and no new one has taken its place: the sources observe nothing, and no history is recorded for the connection")

	rig.ingest.SettingsChanged()
	require.Eventually(t, func() bool {
		_, readErr := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
		return readErr == nil
	}, 10*time.Second, time.Millisecond, "a plan made from the catalog takes its place, and what the sources observe is read again")
}
