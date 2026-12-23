package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The plugin lists each connection under a new id with the one it had; the host holds an override kept under the old id and a
// profile a person added. Only what the plugin lists itself has a claim, also after the plugin changes its list by itself.
func TestOnlyWhatAPluginListsItselfClaimsAFormerID(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	before := profileTestConnection("alpha", "A")
	native := []types.Connection{before}
	provider := connectionOverlayTestProvider()
	provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return native, nil }
	registerMockPlugin(ctrl, "plugin", provider)
	ctx := testInvocationContext()

	features, err := resource.DetectFeatures(ctx, provider)
	require.NoError(t, err)
	features.Traits = append(features.Traits, resource.FeatureConnectionFormerIDs)
	generation := ctrl.plugins["plugin"]
	generation.features, generation.featuresReady = features, true

	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	state := emptyDesiredConnections()
	for source, id := range map[string]string{"override": "alpha", "manual": "mine"} {
		profile := desiredConnectionProfile{Source: source}
		profile.Configuration = profileConfig(profileTestConnection(id, "kept"))
		state.Profiles = append(state.Profiles, profile)
	}
	data, err := encodeDesiredConnections(state)
	require.NoError(t, err)
	require.NoError(t, writeDesiredConnections(root, data))

	_, err = ctrl.replayConnectionProfiles(ctx, "plugin", native)
	require.NoError(t, err)
	identities := func() map[string]ConnectionIdentity {
		all, listErr := ctrl.ListConnectionIdentities(ctx)
		require.NoError(t, listErr)
		byID := map[string]ConnectionIdentity{}
		for _, identity := range all["plugin"] {
			byID[identity.ID] = identity
		}
		return byID
	}
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha": {ID: "alpha", Stated: true},
		"mine":  {ID: "mine", Added: true},
	}, identities())

	// The plugin renames its connection and its watched list says so: the host asked it for that list only.
	after := profileTestConnection("alpha-1111111111", "A")
	after.FormerIDs = types.FormerIDs{"alpha"}
	native = []types.Connection{after}
	require.NoError(t, provider.ApplyConnectionOverlay(ctx, state.overlay()))
	_, err = ctrl.refreshWatchedConnections(ctx, "plugin", provider, generation)
	require.NoError(t, err)
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha-1111111111": {ID: "alpha-1111111111", Stated: true, FormerIDs: []string{"alpha"}},
		"alpha":            {ID: "alpha", Added: true},
		"mine":             {ID: "mine", Added: true},
	}, identities())

	// A plugin that states nothing claims nothing and has nothing added to tell apart.
	generation.features.Traits = nil
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha-1111111111": {ID: "alpha-1111111111"},
		"alpha":            {ID: "alpha"},
		"mine":             {ID: "mine"},
	}, identities())
}
