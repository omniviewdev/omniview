package graphquery

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The catalog lists the kinds of key that the catalogs of the connections a caller may read declare: a name, how a resource holds a value of the kind, how sure a link of it is and whether its
// values are stored as a hash. It counts nothing, and says nothing of a kind that only connections the caller may not read name.

func (r *ingressRig) catalogOf(kind invocation.Kind) (CatalogResult, error) {
	r.t.Helper()
	scope := invocation.NewScope(kind)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(context.Background()), OperationCatalog, invocation.Target{
		Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(r.t, err)
	return r.hub.Catalog(ctx, scope.Principal(), CatalogRequest{Target: Target{PluginID: "", Route: connectionRoute(""), Reference: nil}})
}

func TestCatalogListsTheKeyKindsOfTheConnectionsTheCallerMayRead(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource(nil)
	source.sensitive = map[string]bool{"x509.spki": true}
	source.kinds = []LinkKind{
		{Name: graphhistorytest.KeyVPCID, Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{{Plugin: "aws", Connection: "a1"}}},
		{Name: "acme.serial", Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{{Plugin: "ghost", Connection: "g1"}}},
		{Name: "x509.spki", Cardinality: "shared", Strength: "weak", Connections: []access.Key{{Plugin: "ghost", Connection: "g1"}, {Plugin: "kubernetes", Connection: "k1"}}},
	}

	catalog, err := rig.catalogOf(invocation.KindWindow)
	require.NoError(t, err)
	assert.Equal(t, []KeyKind{
		{Name: graphhistorytest.KeyVPCID, Cardinality: "exclusive", Strength: "strong", Sensitive: false},
		{Name: "x509.spki", Cardinality: "shared", Strength: "weak", Sensitive: true},
	}, catalog.KeyKinds, "a kind is told when a connection of the reach names it; the one that only a connection the caller may not read names is not told, and no count is")
	assert.NotContains(t, jsonOf(t, catalog.KeyKinds), "acme.serial")
	assert.NotContains(t, jsonOf(t, catalog.KeyKinds), "count")

	rig.hub.links = nil
	catalog, err = rig.catalogOf(invocation.KindWindow)
	require.NoError(t, err)
	assert.Nil(t, catalog.KeyKinds, "a host with no source of links tells of no kind")
	assert.NotContains(t, jsonOf(t, catalog), "keyKinds", "and the member is absent")
}
