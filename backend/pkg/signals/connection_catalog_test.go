package signals_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// kinds is a catalog whose signals apply to different subjects: pods, nodes and the connection itself.
func kinds() *hubtest.Fake {
	local := catalogOf(hubtest.Alpha, "cpu", "memory", "up")
	local.Descriptors[0].Applies.Targets[0].Type = "pods"
	local.Descriptors[1].Applies.Targets[0].Type = "nodes"
	local.Descriptors[2].Applies = signals.Applies{Connection: true}
	fake := hubtest.NewFake()
	fake.SetCatalog(local)
	return fake
}

func claimsOf(catalog hub.Catalog) map[string][]string {
	out := map[string][]string{}
	for _, choice := range catalog.Descriptors {
		id := choice.Selected.Descriptor.ID
		for _, claim := range append([]hub.Claim{choice.Selected}, choice.Alternatives...) {
			out[id] = append(out[id], claim.Provider.Plugin)
		}
	}
	return out
}

func connectionCatalog(t *testing.T, h *hub.Hub, caller invocation.Principal) (hub.Catalog, error) {
	t.Helper()
	return h.ConnectionCatalog(t.Context(), caller, route(hubtest.Alpha, connection), nil, nil)
}

func TestConnectionCatalogListsTheClaimsOfEverySubject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remote := catalogOf(hubtest.Beta, "memory")
		remote.Descriptors[0].Applies.Targets[0].Type = "nodes"
		remote.Descriptors[0].Source.Native = false
		b := hubtest.NewFake()
		b.SetCatalog(remote)
		config := withSources(kinds(), b)
		config.Preferences = choosePlugin(hubtest.Beta)

		catalog, err := connectionCatalog(t, configured(t, config), host())

		require.NoError(t, err)
		require.Equal(t, map[string][]string{"cpu": {hubtest.Alpha}, "memory": {hubtest.Beta, hubtest.Alpha}, "up": {hubtest.Alpha}}, claimsOf(catalog))
	})
}

func TestConnectionCatalogListsWhatABoundSourceComputes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recipe := recipeDescriptor("cpu", "a")
		recipe.Applies.Targets[0].Type = "pods"
		h := configured(t, withSources(plain(owned(recipe)), evaluating()))

		catalog, err := connectionCatalog(t, h, host())

		require.NoError(t, err)
		require.Len(t, catalog.Descriptors, 1)
		require.Equal(t, hubtest.Beta, catalog.Descriptors[0].Selected.Provider.Plugin)
		require.Equal(t, evaluatorUID, catalog.Descriptors[0].Selected.Descriptor.Source.DatasourceUID)
	})
}

type only string

func (p only) Permits(_ invocation.Principal, key access.Key) bool { return key.Plugin == string(p) }

func TestConnectionCatalogNeitherNamesNorCountsARefusedSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := hubtest.NewFake()
		b.SetCatalog(catalogOf(hubtest.Beta, "cpu", "private"))
		config := withSources(kinds(), b)
		config.Policy = only(hubtest.Alpha)

		catalog, err := connectionCatalog(t, configured(t, config), host())

		require.NoError(t, err)
		require.Equal(t, map[string][]string{"cpu": {hubtest.Alpha}, "memory": {hubtest.Alpha}, "up": {hubtest.Alpha}}, claimsOf(catalog))
		require.Empty(t, catalog.Failures)
		require.Empty(t, b.Calls())

		config.Policy = only(hubtest.Beta)
		_, err = connectionCatalog(t, configured(t, config), host())
		require.ErrorIs(t, err, access.ErrNotPermitted)
	})
}

// What a further source could answer is said though none is bound: the kinds of the recipes of the connection's own plugin, and nothing where it has none.
func TestConnectionCatalogSaysWhatAFurtherSourceCouldAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recipe := recipeDescriptor("cpu", "a")
		recipe.Applies.Targets[0].Type = "pods"
		wanting, err := connectionCatalog(t, configured(t, withSources(plain(owned(recipe)), hubtest.NewFake())), host())
		require.NoError(t, err)
		assert.Empty(t, wanting.Descriptors, "nothing evaluates it yet")
		assert.Equal(t, []signals.Kind{recipe.Kind}, wanting.Fills)

		without, err := connectionCatalog(t, configured(t, withSources(plain(owned()), hubtest.NewFake())), host())
		require.NoError(t, err)
		assert.Empty(t, without.Fills)
	})
}
