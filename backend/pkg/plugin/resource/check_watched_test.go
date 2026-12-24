package resource

import (
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// A connection stops being served when what narrows it returns, before the engine forgets it.
func TestOnlyAConnectedConnectionThatChecksReadIsServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		require.Empty(t, rig.host.Watched())
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "nodes", "exhausted")

		watched := rig.host.Watched()
		require.Len(t, watched, 1)
		assert.Equal(t, "p1", watched[0].PluginID)
		assert.Equal(t, checkRigConnection, watched[0].Connection)
		assert.Equal(t, rig.findings().At(0).Connection, watched[0].ID)
		assert.Equal(t, CheckConnectionID("p1", checkRigConnection, "p1"), watched[0].ID)
		assert.Less(t, CheckConnectionID("p1", checkRigConnection, ""), watched[0].ID)

		rig.background.Store(false)
		assert.Empty(t, rig.host.Watched(), "checks do not run in the background")
		rig.background.Store(true)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		assert.Empty(t, rig.host.Watched(), "the connection is off")
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		rig.judge()
		require.Len(t, rig.host.Watched(), 1)

		rig.host.connectionStopped("p1", checkRigConnection)
		assert.Empty(t, rig.host.Watched())
	})
}

func TestTheSettingsOfACheckAreTheOnesOfItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		info := checks.CheckInfo{ID: "p1/phase", Maturity: check.MaturityStable}

		on := rig.host.CheckSettings("p1", checkRigConnection, []checks.CheckInfo{info})
		require.Len(t, on, 1)
		assert.True(t, on[0].Enabled)
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/phase", settings.Check{
			Enabled: nil, Params: nil, Severity: severity.Error,
		}))

		rig.background.Store(false)
		off := rig.host.CheckSettings("p1", checkRigConnection, []checks.CheckInfo{info})

		assert.False(t, off[0].Enabled)
		assert.Equal(t, severity.Error, off[0].Severity, "what a person set holds while checks do not run")
	})
}

// A connection that the engine does not watch yet is not served.
func TestAConnectionWhoseCatalogIsNotReadIsNotServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.background.Store(false)
		rig.start(t, "p1", checkRigConnection)
		rig.background.Store(true)

		assert.Empty(t, rig.host.Watched())
	})
}

// The windows are told when a type's reason or what is unread changes, and not when nothing does.
func TestAChangeOfCoverageIsAnnounced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var told atomic.Int32
		rig.host.covered = func() { told.Add(1) }
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "nodes")
		rig.judge()
		require.Positive(t, told.Load(), "a type that waits")
		require.NotEmpty(t, rig.coverage())

		before := told.Load()
		ingestSnapshot(open, "exhausted", ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "web"}))
		rig.judge()
		require.Empty(t, rig.coverage())
		require.Greater(t, told.Load(), before, "the type is read")

		before = told.Load()
		ingestChanged(open, ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "api"}))
		rig.judge()
		require.Equal(t, before, told.Load(), "nothing of the coverage changed")

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		rig.judge()
		require.Greater(t, told.Load(), before, "the connection is off")
	})
}
