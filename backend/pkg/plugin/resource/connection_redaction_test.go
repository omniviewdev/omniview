package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/knownnames"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A report is written after a plugin crashed, when the plugin can no longer say what to hide.
func TestWhatListedConnectionsAreKnownByStaysAfterThePluginStops(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	listed := []types.Connection{profileTestConnection("acme-live", "api.acme.example")}
	registerMockPlugin(ctrl, "plugin", &mockProvider{LoadConnectionsFunc: func(context.Context) ([]types.Connection, error) {
		return listed, nil
	}})
	_, err = ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	require.NoError(t, ctrl.OnPluginStop("plugin", defaultMeta()))

	ctrl.keepKnownWords(context.Background(), "plugin", resourcev2.Catalog{Types: []resourcev2.ResourceType{{Type: "acme::v1::Anvil", DisplayName: "Anvil"}}})

	data, err := root.ReadFile(knownnames.FileName)
	require.NoError(t, err)
	require.Contains(t, string(data), "acme-live")
	require.Contains(t, string(data), "api.acme.example")
	require.Contains(t, string(data), `"words":["Anvil","acme","v1"]`)
	require.Contains(t, string(data), `"keys":["endpoint"]`)
}
