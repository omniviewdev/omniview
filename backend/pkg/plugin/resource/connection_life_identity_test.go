package resource

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The relay reads the identities while a plugin's list is published: what the publication writes, the read locks.
func TestIdentitiesAreReadWhileAListIsPublished(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	generation := ctrl.plugins["plugin"]
	generation.features = resource.FeatureSet{Traits: []resource.Feature{resource.FeatureConnectionFormerIDs, resource.FeatureConnectionOverlay}}
	generation.featuresReady = true
	ctx := testInvocationContext()
	listed := []types.Connection{profileTestConnection("alpha", "A")}
	var working sync.WaitGroup
	working.Go(func() {
		for range 500 {
			ctrl.profileLocks.plugin("plugin").Lock()
			err := ctrl.publishProfileConnections(ctx, "plugin", generation, listed, listed)
			ctrl.profileLocks.plugin("plugin").Unlock()
			if !assert.NoError(t, err) {
				return
			}
		}
	})
	working.Go(func() {
		// Without the admission of the call, whose own locks would order the two by chance.
		for range 500 {
			ctrl.heldIdentities()
		}
	})
	working.Wait()
}

// The plugin lists each connection under a new id with the one it had; the host holds an override kept under the old id and a
// profile a person added. Only what the plugin lists itself has a claim, also after the plugin changes its list by itself.
func TestOnlyWhatAPluginListsItselfClaimsAFormerID(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	before := profileTestConnection("alpha", "A")
	native := []types.Connection{before}
	provider := connectionOverlayTestProvider()
	provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return native, nil }
	// An effective connection carries what the plugin's own says it was called before, as the SDK's controller has it.
	provider.ApplyConnectionOverlayFunc = func(ctx context.Context, overlay resource.ConnectionOverlay) error {
		for i := range overlay.Upserts {
			for _, own := range native {
				if own.ID == overlay.Upserts[i].ID {
					overlay.Upserts[i].FormerIDs = own.FormerIDs
				}
			}
		}
		return provider.applyConnectionOverlay(ctx, overlay)
	}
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
		"mine":  {ID: "mine", Added: true, Manual: true},
	}, identities())

	// The plugin renames its connection and its watched list says so: the host asked it for that list only.
	after := profileTestConnection("alpha-1111111111", "A")
	after.FormerIDs = types.FormerIDs{"alpha"}
	native = []types.Connection{after}
	require.NoError(t, provider.ApplyConnectionOverlay(ctx, state.overlay()))
	_, err = ctrl.refreshWatchedConnections(ctx, "plugin", provider, generation)
	require.NoError(t, err)
	// What was saved under the old id is the renamed connection's from this list on.
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha-1111111111": {ID: "alpha-1111111111", Stated: true, FormerIDs: []string{"alpha"}},
		"mine":             {ID: "mine", Added: true, Manual: true},
	}, identities())

	// The plugin lists, and cannot say what of it is its own: nothing is, and every connection keeps its claim.
	listed := native
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
	// A list that comes with the error is no list: it claims nothing either.
	provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return listed, errors.New("the sources cannot be read")
	}
	_, err = ctrl.refreshWatchedConnections(ctx, "plugin", provider, generation)
	require.NoError(t, err)
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha-1111111111": {ID: "alpha-1111111111", Added: true, FormerIDs: []string{"alpha"}},
		"mine":             {ID: "mine", Added: true, Manual: true},
	}, identities())

	// A plugin that states nothing claims nothing and has nothing added to tell apart.
	generation.features.Traits = nil
	require.Equal(t, map[string]ConnectionIdentity{
		"alpha-1111111111": {ID: "alpha-1111111111"},
		"mine":             {ID: "mine"},
	}, identities())
}

// A list that failed says nothing about which connections the plugin has: the policy of agents keeps deciding by those that
// the host listed last, until a list succeeds.
func TestIdentitiesStandWhileTheLastListFailed(t *testing.T) {
	for name, fail := range map[string]func(*testing.T, *controller, *mockProvider, *pluginState){
		"a load": func(t *testing.T, ctrl *controller, provider *mockProvider, _ *pluginState) {
			provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("no") }
			_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
			require.Error(t, err)
		},
		"a watched refresh": func(t *testing.T, ctrl *controller, provider *mockProvider, generation *pluginState) {
			provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("no") }
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, generation)
			require.Error(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			listed := []types.Connection{profileTestConnection("beta", "B"), profileTestConnection("alpha", "A")}
			provider := connectionOverlayTestProvider(listed...)
			provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
			registerMockPlugin(ctrl, "plugin", provider)
			ctx := testInvocationContext()
			_, err := ctrl.LoadConnections(ctx, "plugin")
			require.NoError(t, err)
			before, err := ctrl.ListConnectionIdentities(ctx)
			require.NoError(t, err)
			require.Len(t, before["plugin"], 2)

			fail(t, ctrl, provider, ctrl.plugins["plugin"])

			after, err := ctrl.ListConnectionIdentities(ctx)
			require.NoError(t, err)
			assert.ElementsMatch(t, before["plugin"], after["plugin"])
		})
	}
}
