package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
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

		assert.True(t, rig.host.CheckSettings("p1", checkRigConnection, info).Enabled)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		assert.False(t, rig.host.CheckSettings("p1", checkRigConnection, info).Enabled)
	})
}
