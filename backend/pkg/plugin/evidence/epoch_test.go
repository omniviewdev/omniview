package evidence

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvidenceEpochTrustedRestoreIsScopedAndOneShot(t *testing.T) {
	var epochs, anotherHost Epochs
	route := Route{PluginID: "owner", ConnectionID: "live"}
	sibling := Route{PluginID: "owner", ConnectionID: "other"}
	original, release, err := epochs.Pin(route)
	require.NoError(t, err)
	defer release()
	otherRoute, releaseOther, err := epochs.Pin(sibling)
	require.NoError(t, err)
	defer releaseOther()
	foreign, releaseForeign, err := anotherHost.Pin(route)
	require.NoError(t, err)
	defer releaseForeign()
	require.False(t, epochs.DeclareRestore(foreign))
	require.True(t, original.Current())

	require.True(t, epochs.DeclareRestore(original))
	require.False(t, original.Current())
	require.ErrorIs(t, original.Context().Err(), context.Canceled)
	require.True(t, otherRoute.Current())
	require.True(t, foreign.Current())
	restored, releaseRestored, err := epochs.Pin(route)
	require.NoError(t, err)
	defer releaseRestored()
	require.Equal(t, ContinuityRestored, restored.Continuity())
	require.False(t, epochs.DeclareRestore(original))
	require.True(t, restored.Current())

	epochs.RecordGap(route.PluginID, route.ConnectionID)
	require.False(t, restored.Current())
	unknown, releaseUnknown, err := epochs.Pin(route)
	require.NoError(t, err)
	defer releaseUnknown()
	require.Equal(t, ContinuityUnknown, unknown.Continuity(), "another gap cannot inherit an earlier restore declaration")
	require.True(t, otherRoute.Current())
}

func TestEvidenceEpochAbandonedApprovalsReclaimCapacity(t *testing.T) {
	var epochs Epochs
	for i := range maxEpochRoutes + 1 {
		pin, release, err := epochs.Pin(Route{PluginID: "owner", ConnectionID: strconv.Itoa(i)})
		require.NoError(t, err)
		release()
		require.False(t, pin.Current())
	}
	pin, release, err := epochs.Pin(Route{PluginID: "owner", ConnectionID: "another"})
	require.NoError(t, err)
	defer release()
	require.Equal(t, ContinuityUnverified, pin.Continuity(), "denied approvals must not pressure remembered boundaries")
}

func TestEvidenceEpochCapacityOnlyEvictsIdleBoundaries(t *testing.T) {
	var epochs Epochs
	restoredRoute := Route{PluginID: "owner", ConnectionID: "restored"}
	prior, releasePrior, err := epochs.Pin(restoredRoute)
	require.NoError(t, err)
	require.True(t, epochs.DeclareRestore(prior))
	releasePrior()

	var first EpochPin
	for i := range maxEpochRoutes - 1 {
		pin, release, pinErr := epochs.Pin(Route{PluginID: "owner", ConnectionID: strconv.Itoa(i)})
		require.NoError(t, pinErr)
		t.Cleanup(release)
		if i == 0 {
			first = pin
		}
	}
	// Only the old restore classification is idle, so the active epochs
	// stay valid when the next route needs that capacity.
	freshRoute := Route{PluginID: "owner", ConnectionID: "fresh"}
	fresh, releaseFresh, err := epochs.Pin(freshRoute)
	require.NoError(t, err)
	require.Equal(t, ContinuityUnknown, fresh.Continuity())
	require.True(t, first.Current())
	_, _, err = epochs.Pin(restoredRoute)
	require.ErrorIs(t, err, ErrEpochCapacity, "every slot is now held")
	require.True(t, fresh.Current())
	releaseFresh()

	revisited, releaseRevisited, err := epochs.Pin(restoredRoute)
	require.NoError(t, err)
	defer releaseRevisited()
	require.Equal(t, ContinuityUnknown, revisited.Continuity(), "an evicted restore must not regain unverified/full coverage")
	require.False(t, epochs.DeclareRestore(prior), "eviction must not resurrect an old pin")
	require.True(t, first.Current())
}
