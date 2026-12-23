package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Whoever keeps something of a connection by its id hears of its removal, and of no other change: a renamed connection is the same one.
func TestOnlyARemovedConnectionIsToldAsRemoved(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	old := profileTestConnection("route", "endpoint")
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider(old))
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{old})
	require.NoError(t, err)
	var removed []string
	ctrl.OnConnectionRemoved(func(pluginID, connectionID string) { removed = append(removed, pluginID+"/"+connectionID) })

	renamed := old
	renamed.Name = "another name"
	_, err = ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", renamed, nil)
	require.NoError(t, err)
	assert.Empty(t, removed)

	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), "plugin", "route"))
	assert.Equal(t, []string{"plugin/route"}, removed)
}
