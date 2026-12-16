package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The host's counters for source sessions (source_diagnostics.go) are sampled from the state that holds them. The counters of the deliveries are tested with the delivery, in package viewdata.

func TestTheCountersSampleTheUpstreamsByAudienceTheirReadersAndTheLingeringOnesAndNameNoCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ctrl.boundary = invocation.NewBoundary(deliveryRules(nil))
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		agent := invocation.ForAgent("session-1")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		agentCtx := agent.Context(t.Context())

		state := rig.ctrl.sources.viewState()
		require.Empty(t, state.Upstreams, "a host that reads nothing has no upstream")
		require.Zero(t, state.Readers+state.Windows)

		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		viewAgent := rig.open(agentCtx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 2, "two windows share one upstream, and the agent has one of its own")
		for _, open := range opens {
			snapshot(open, "r1")
		}
		synctest.Wait()

		state = rig.ctrl.sources.viewState()
		require.Equal(t, map[string]int64{"person": 1, "agent": 1}, state.Upstreams, "open upstreams by the class of their audience: no session id, no window")
		require.Empty(t, state.Lingering)
		require.EqualValues(t, 3, state.Readers, "the readers of the upstreams, added")
		require.EqualValues(t, 2, state.MostReaders, "and the most one upstream has")
		require.Zero(t, state.Degraded)
		require.Zero(t, state.HeldBytes, "everything that was given to a window was told")
		require.Zero(t, state.Dropped)

		// The windows leave. The person's upstream follows its source and holds its rows, so it lingers for a reader that returns; the agent's stays, for its reader.
		require.NoError(t, rig.ctrl.CloseSourceView(actx, "p1", viewA.ViewID))
		require.NoError(t, rig.ctrl.CloseSourceView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		state = rig.ctrl.sources.viewState()
		require.Equal(t, map[string]int64{"agent": 1}, state.Upstreams)
		require.Equal(t, map[string]int64{"person": 1}, state.Lingering, "lingering upstreams, by audience")
		require.EqualValues(t, 1, state.Readers)
		require.EqualValues(t, 1, state.MostReaders)

		require.NoError(t, rig.ctrl.CloseSourceView(agentCtx, "p1", viewAgent.ViewID))
		time.Sleep(sourceSessionLinger)
		synctest.Wait()
		state = rig.ctrl.sources.viewState()
		require.Empty(t, state.Upstreams, "after the linger, and 5 s, no upstream is left")
		require.Empty(t, state.Lingering)
		require.Zero(t, state.Readers)
	})
}
