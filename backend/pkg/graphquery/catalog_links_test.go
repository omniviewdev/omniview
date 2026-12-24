package graphquery

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The catalog lists the kinds of key that the catalogs of the connections a caller may read declare: a name, how a resource holds a value of the kind, how sure a link of it is and whether its
// values are stored as a hash. It counts nothing, and says nothing of a kind that only connections the caller may not read name.

func (r *ingressRig) catalogOf(kind invocation.Kind) (CatalogResult, error) {
	r.t.Helper()
	scope := invocation.NewScope(kind)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(r.t.Context(), scope), OperationCatalog, invocation.Target{
		Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(r.t, err)
	return r.hub.Catalog(ctx, scope.Principal(), CatalogRequest{Target: Target{PluginID: "", Route: connectionRoute(""), Reference: nil}})
}

func TestCatalogLinksExcludeDeniedConnectionsBeforeExpansion(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource(nil)
	denied := access.Key{Plugin: "aws", Connection: "a1"}
	source.kinds = []LinkKind{{Name: serialKind, Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{denied}}}
	scope := invocation.NewScope(invocation.KindWindow)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == denied.Connection {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationCatalog, invocation.Target{})
	require.NoError(t, err)
	rig.sources.observed = func(key access.Key) { assert.NotEqual(t, denied, key) }
	read := func() CatalogResult {
		result, readErr := rig.hub.Catalog(ctx, scope.Principal(), CatalogRequest{})
		require.NoError(t, readErr)
		return result
	}
	with := read()
	rig.sources.remove(denied)
	assert.Equal(t, read(), with, "not even a skipped connection or a count")
	assert.Empty(t, with.KeyKinds)
}

// The page of a browser is a window the host did not create: it follows no link. A list asks what can link to its type as soon as it shows, before anything of the connection
// is recorded, and is answered as it is once something is: a catalog that says nothing of links.
func TestCatalogOfATypeOfAnUnrecordedConnectionIsEmptyForAWindowThatFollowsNoLink(t *testing.T) {
	rig := newIngressRig(t)
	rig.linkSource(nil).rules = canLinkRules()
	rig.hub.policy = access.New(rig.sources, access.WithWindows(linkWindows{}))
	rig.hub.gate = worldGate{recorded: nil}
	read := func(typ string) (CatalogResult, error) {
		scope := invocation.NewScope(invocation.KindWindow)
		allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
		ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(t.Context(), scope), OperationCatalog, invocation.Target{
			Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
		})
		require.NoError(t, err)
		return rig.hub.Catalog(ctx, scope.Principal(), CatalogRequest{Target: Target{PluginID: "kubernetes", Route: connectionRoute("k1"), Reference: nil}, Type: typ})
	}

	got, err := read("ingresses")
	require.NoError(t, err)
	assert.Empty(t, got.Types)
	assert.Empty(t, got.Relationships)
	assert.Empty(t, got.LabelKeys)
	assert.Nil(t, got.LinkedTypes)
	assert.Nil(t, got.KeyKinds)

	_, err = read("")
	assert.Equal(t, "UNAVAILABLE", codeOf(err), "a catalog of what is recorded, of a connection with nothing recorded, is still told as such")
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

func TestCatalogListsTheTypesThatCanLinkToATypeFromTheConnectionsTheCallerMayRead(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource(nil)
	source.rules = canLinkRules()
	source.declared = []ConnectionDeclarations{
		{Plugin: "kubernetes", Connection: "k1", Planned: true, Types: []TypeDeclaration{typeOf("ingresses", nil, []string{"arn"}, "services"), typeOf("services", nil, nil)}},
		{Plugin: "aws", Connection: "a1", Planned: true, Types: []TypeDeclaration{typeOf("certificates", []string{"arn"}, nil)}},
		// The caller may not read this connection: it is not told of, and that it has said nothing is not either.
		{Plugin: "ghost", Connection: "g1", Planned: false, Types: []TypeDeclaration{typeOf("shadows", []string{"arn"}, nil)}},
	}
	read := func(route, typ string, opts ...Option) (CatalogResult, error) {
		scope := invocation.NewScope(invocation.KindWindow)
		allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
		ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(t.Context(), scope), OperationCatalog, invocation.Target{
			Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
		})
		require.NoError(t, err)
		target := Target{PluginID: "kubernetes", Route: connectionRoute(route), Reference: nil}
		if route == "" {
			target.PluginID = ""
		}
		return rig.hub.Catalog(ctx, scope.Principal(), CatalogRequest{Target: target, Type: typ}, opts...)
	}

	got, err := read("k1", "ingresses")
	require.NoError(t, err)
	require.NotNil(t, got.LinkedTypes)
	assert.Equal(t, LinkedTypesListed, got.LinkedTypes.State)
	assert.Equal(t, []string{"aws/certificates", "kubernetes/services"}, canLinkNames(got.LinkedTypes.Types))

	got, err = read("k1", "ingresses", LinkedTypesOf("kubernetes"))
	require.NoError(t, err)
	assert.Equal(t, []string{"kubernetes/services"}, canLinkNames(got.LinkedTypes.Types), "a plugin's page is told its own alone")
	source.declared[1].Planned = false
	again, err := read("k1", "ingresses", LinkedTypesOf("kubernetes"))
	require.NoError(t, err)
	assert.Equal(t, got.LinkedTypes, again.LinkedTypes, "nothing of another plugin's connection, not even that it has said nothing")

	// More connections than one call reads, and ordered before the rig's own: what they declare is not known, and the one asked about is read all the same.
	for i := range 40 {
		rig.sources.set(accesstest.Connection{
			Key: access.Key{Plugin: "aaa", Connection: "c" + strconv.Itoa(100+i)}, Provider: "aaa", Unobserved: nil,
			Observed: []access.Observed{{Type: "things", Authority: "a", Environment: graphhistory.Environment("aaa-" + strconv.Itoa(i)), Scopes: []string{""}}},
		})
	}
	source.declared[1].Planned = true
	window, err := read("k1", "ingresses")
	require.NoError(t, err)
	assert.Equal(t, LinkedTypesNotKnownYet, window.LinkedTypes.State, "a connection that the call did not come to may declare more")
	assert.Contains(t, canLinkNames(window.LinkedTypes.Types), "kubernetes/services")
	page, err := read("k1", "ingresses", LinkedTypesOf("kubernetes"))
	require.NoError(t, err)
	assert.Equal(t, got.LinkedTypes, page.LinkedTypes, "a page reads its own plugin's connections alone, however many others there are")

	without, err := read("k1", "")
	require.NoError(t, err)
	assert.Nil(t, without.LinkedTypes, "a catalog that names no type says nothing of links")
	_, err = read("", "ingresses")
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a type is a connection's")
}
