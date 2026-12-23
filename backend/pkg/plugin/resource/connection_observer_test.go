package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestTheConnectionsObserverHearsWhatTheWindowsAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		heard := 0
		require.NoError(t, OnConnectionsChange(rig.ctrl, func() { heard++ }))

		rig.ctrl.emitConnectionSync("p1")
		rig.ctrl.emitConnectionStatus(ConnectionStatusPayload{PluginID: "p1", ConnectionID: checkRigConnection})

		require.Equal(t, 2, heard)
		require.Error(t, OnConnectionsChange(nil, func() {}))
	})
}
