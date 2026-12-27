package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a source observes was planned from a catalog. When a session reads a catalog of another revision, the plan that made the
// source may now be wider than what the catalog says, and nothing can be observed through it until a new plan replaces it.

func TestGraphHistoryAConnectionWhoseCatalogChangedReadsNothingUntilItIsPlannedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReachRig(t, resourcev2.QueryScope{})
		rig.recordFull(t)
		rig.observes(t, reachFull, "pods")
		// A plan that the connection was still asked for would take the place of the outdated one.
		synctest.Wait()

		rig.catalogChanged(t)
		assert.Equal(t, "UNAVAILABLE", codeOf(t, rig.findPods()), "the plan is outdated, and no new one has taken its place: the sources observe nothing, and no history is recorded for the connection")

		rig.ingest.SettingsChanged()
		synctest.Wait()
		require.NoError(t, rig.findPods(), "a plan made from the catalog takes its place, and what the sources observe is read again")
	})
}

// A plan is made from a catalog that is read first, and the plugin is asked for more after that. A change seen meanwhile is not in it.
func TestGraphHistoryAPlanMadeFromTheCatalogBeforeAChangeDoesNotOpenTheReadsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReachRig(t, resourcev2.QueryScope{})
		var hold atomic.Pointer[chan struct{}]
		relationships := rig.provider.GetRelationshipsFunc
		rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			if held := hold.Load(); held != nil {
				<-*held
			}
			return relationships(ctx, route, typ)
		}
		rig.recordFull(t)
		rig.observes(t, reachFull, "pods")
		synctest.Wait()

		release := make(chan struct{})
		hold.Store(&release)
		rig.ingest.SettingsChanged()
		synctest.Wait()
		rig.catalogChanged(t)
		close(release)
		synctest.Wait()
		assert.Equal(t, "UNAVAILABLE", codeOf(t, rig.findPods()), "the plan that took the place of the outdated one was made from the catalog before the change")

		rig.ingest.SettingsChanged()
		synctest.Wait()
		require.NoError(t, rig.findPods())
	})
}

// catalogChanged says that a session of the full connection read a catalog of another revision, and asks for no new plan.
func (r *reachRig) catalogChanged(t *testing.T) {
	t.Helper()
	held := r.ingest.connection("p1", reachFull)
	require.NotNil(t, held)
	held.mu.Lock()
	revision := held.revision
	held.mu.Unlock()
	require.NotEmpty(t, revision, "the connection was planned from a catalog")
	require.True(t, held.revisionChanged(revision+"-newer"), "a session read a catalog of another revision")
}

func (r *reachRig) findPods() error {
	_, err := r.service.Find(context.Background(), graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	return err
}
