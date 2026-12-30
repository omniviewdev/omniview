package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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

// A plan is made from a catalog that is read first, and the plugin is asked for more after that. What sessions read meanwhile says whether the plan is current.
func TestGraphHistoryAPlanOpensTheReadsOnlyWhenItIsOfTheCatalogThatSessionsReadWhileItWasMade(t *testing.T) {
	for name, test := range map[string]struct {
		planned string
		read    []string
		open    bool
	}{
		"the catalog changed after the plan read it":                {planned: "r1", read: []string{"r2"}},
		"the catalog went back to the one of the plan before":       {planned: "r2", read: []string{"r1"}},
		"the plan had read the new catalog already":                 {planned: "r2", read: []string{"r2"}, open: true},
		"sessions read both, and which is the newer one is unknown": {planned: "r2", read: []string{"r1", "r2"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newReachRig(t, resourcev2.QueryScope{})
				var hold atomic.Pointer[chan struct{}]
				rig.holdPlans(&hold)
				rig.recordFull(t)
				rig.observes(t, reachFull, "pods")
				synctest.Wait()

				first, second := make(chan struct{}), make(chan struct{})
				hold.Store(&first)
				rig.provider.revise(test.planned)
				rig.ingest.SettingsChanged()
				synctest.Wait()
				for _, revision := range test.read {
					rig.provider.revise(revision)
					rig.sessionReadsCatalog(t)
				}
				hold.Store(&second)
				close(first)
				synctest.Wait()
				if err := rig.findPods(); test.open {
					assert.NoError(t, err)
				} else {
					assert.Equal(t, "UNAVAILABLE", codeOf(t, err), "the plan is not known to be of the catalog in force")
				}

				// Nothing but the reading of the catalogs has asked for the next plan.
				close(second)
				synctest.Wait()
				require.NoError(t, rig.findPods())
			})
		})
	}
}

// No plan is in place to be marked while the first one is made.
func TestGraphHistoryACatalogThatChangedDuringTheFirstPlanIsPlannedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReachRig(t, resourcev2.QueryScope{})
		first, second := make(chan struct{}), make(chan struct{})
		var hold atomic.Pointer[chan struct{}]
		hold.Store(&first)
		rig.holdPlans(&hold)
		rig.ingest.connectionReady("p1", reachFull)
		synctest.Wait()
		rig.provider.revise("r2")
		rig.sessionReadsCatalog(t)
		hold.Store(&second)
		close(first)
		synctest.Wait()
		held := rig.ingest.connection("p1", reachFull)
		require.NotNil(t, held)
		assert.True(t, held.planOutdated(), "the first plan was made from the catalog before the change")

		close(second)
		synctest.Wait()
		assert.False(t, held.planOutdated())
	})
}

// holdPlans has a plan wait, after it read its catalog, for the channel that hold has when the plan asks for the last type.
func (r *reachRig) holdPlans(hold *atomic.Pointer[chan struct{}]) {
	relationships := r.provider.GetRelationshipsFunc
	r.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if held := hold.Load(); held != nil && typ == "nodes" {
			select {
			case <-*held:
			case <-ctx.Done():
			}
		}
		return relationships(ctx, route, typ)
	}
}

// sessionReadsCatalog says that a session of the full connection read the catalog that the plugin answers now. The read itself asks for no plan.
func (r *reachRig) sessionReadsCatalog(t *testing.T) {
	t.Helper()
	route := resourcev2.AccessRoute{Connection: reachFull}
	_, catalog, err := r.ctrl.routeCatalog(context.WithValue(invocation.HostContext(context.Background()), planningReadKey{}, true), "p1", route)
	require.NoError(t, err)
	r.ingest.catalogObserved("p1", route, catalog.Revision)
}

// revise has the plugin answer the same catalog under another revision.
func (p *ingestProvider) revise(revision string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revision = revision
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
