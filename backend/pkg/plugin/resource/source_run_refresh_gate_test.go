package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What lets an action run refresh a session (source_run_refresh.go) beyond the tests of source_run_refresh_test.go: a run is read once, at its end, and only a run on one instance is
// observed at all.

// A run says what it affected while it runs, and the host's history of runs is told each of those frames: they are not its end. The row the run acted on is read when the run ends, once,
// and no refresh is left owed for a later time.
func TestAnActionRunIsReadOnceAtItsEndWhateverItSaysWhileItRunsAndLeavesNoRefreshOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1", "web-2")
		synctest.Wait()

		observer := rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), rig.runStart("p1", "conn-1", "web-2"))
		require.NotNil(t, observer)
		for sequence := range uint32(3) {
			observer.Affected(&sdkaction.AffectedFrame{Sequence: sequence, Resources: nil, Final: false})
		}
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Empty(t, again, "a run that has not ended has changed nothing that is read again")

		observer.Finish(sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ = rig.provider.drain()
		require.Len(t, again, 1, "the end of the run is one read of the source")
		snapshot(again[0], "web-1")
		synctest.Wait()

		// The least time between two refreshes is long past, and no other run ended: nothing is waiting for it.
		time.Sleep(10 * sourceRunRefreshInterval)
		synctest.Wait()
		again, _ = rig.provider.drain()
		require.Empty(t, again, "no refresh is owed for a run that was read when it ended")
	})
}

// Only a run on one instance acts on a row that a session holds by its address. A run on a type, a connection or a plugin is not observed, whatever its request carries: the history does
// not hand the coordinator a run that no row of a session belongs to.
func TestOnlyARunOnOneInstanceIsObservedByTheSourcesThatReadWhatItChanges(t *testing.T) {
	rig := newAudienceRig(t, listOfPodsWithoutUpdates)
	history := rig.ctrl.RefreshAfterRuns()
	instance := rig.runStart("p1", "conn-1", "web-1")
	require.Equal(t, sdkaction.ScopeInstance, instance.Request.Scope())
	require.NotNil(t, history.BindActionRun(t.Context(), instance), "a run on one instance is observed")

	// A type action names a type, and a request that names a row as well is still a request for the type.
	typed := instance
	typed.Request.TypeTarget = &resourcev2.TypeActionTarget{
		Provider: instance.Request.Reference.Address.Provider, Authority: instance.Request.Reference.Address.Authority,
		Type: instance.Request.Reference.Address.Type, Scope: resourcev2.QueryScope{},
	}
	require.Equal(t, sdkaction.ScopeType, typed.Request.Scope())
	require.Nil(t, history.BindActionRun(t.Context(), typed), "a run on a type is not observed")

	connection := instance
	connection.Request.Reference = resourcev2.ResourceReference{}
	require.Equal(t, sdkaction.ScopeConnection, connection.Request.Scope())
	require.Nil(t, history.BindActionRun(t.Context(), connection), "a run on a connection is not observed")

	plugin := connection
	plugin.Request.Route = resourcev2.AccessRoute{}
	require.Equal(t, sdkaction.ScopePlugin, plugin.Request.Scope())
	require.Nil(t, history.BindActionRun(t.Context(), plugin), "a run on a plugin is not observed")
}
