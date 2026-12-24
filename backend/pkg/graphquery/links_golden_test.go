package graphquery

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The members that following links added to the answers of Changes and Catalog, pinned byte for byte as a window is sent them, beside the neighbourhood's. The runtime reads the same files as
// its hand-written types, so that a member that the hub adds, renames or drops fails there and not in a plugin.

// requireGoldenOf holds the JSON of an answer, as a window is sent it, to the file testdata/name.
func requireGoldenOf(t *testing.T, name string, answer any) {
	t.Helper()
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	var indented bytes.Buffer
	require.NoError(t, json.Indent(&indented, encoded, "", "  "))
	requireGolden(t, name, indented.String())
}

// The changes of a neighbourhood that follows links, for a person's own window with the strong links that the default asks for: two links that a rule of references made and one that a rule of a
// pair made, each opened in the window and saying what made it (the kind of its key, the rule and how sure it is, and for the pair the kind of the second key), and no value of a key; the type
// that is live only, which no window of the history can show, is named in the coverage. The widget that the host's admission refuses is in no word of it.
func TestTheLinkChangesOfANeighbourhoodKeepTheirShape(t *testing.T) {
	web := gadget()
	far := widget("far", farName, false, false)
	far.Keys = append(far.Keys, keyOf(hostKind, "app.example", ""))
	twin := linktest.Resource{
		ID: "twin", Plugin: "initech", Environment: "initech-env", Type: "records", Name: "app", Keys: []linktest.Key{keyOf(serialKind, sharedKey, ""), keyOf(hostKind, "app.example", "")},
	}
	hidden := widget("hidden", hiddenName, false, true)
	gizmo := widget("gizmo", "live-gizmo", true, false)
	gizmo.Type = "gizmos"
	pair := linktest.Rule{Name: "matches", Join: linktest.RulePair, Kind: serialKind, With: hostKind, Relationship: "same_resource", Sense: linktest.SenseSymmetric, Strength: sdklink.Strong}
	w := newHubWorld(t, []linktest.Rule{usesSerialRule(), pair}, nil, []linktest.Resource{web, far, twin, hidden, gizmo}, 1)
	root := w.byID("gadget")
	principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), root)

	changes, err := w.hub.Changes(ctx, principal, ChangesRequest{Target: w.target(root), Up: 1, Down: 1}, WithPerson())

	require.NoError(t, err)
	var keyed, paired int
	for i := range changes.Edges {
		if changes.Edges[i].Origin != OriginKeys {
			continue
		}
		keyed++
		if changes.Edges[i].Via.With != nil {
			paired++
		}
	}
	assert.Equal(t, 3, keyed, "the gadget uses the serial of both widgets, and the two widgets are one resource by the pair of their keys")
	assert.Equal(t, 1, paired)
	assert.Equal(t, []LeftOut{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "gizmos"}}, changes.Coverage.Left)
	text := jsonOf(t, changes)
	for _, never := range []string{sharedKey, "app.example", hiddenName, "live-gizmo"} {
		assert.NotContains(t, text, never, "no value of a key, no resource that the host refuses, and no resource that is live only")
	}
	requireGoldenOf(t, "changesLinks.json", changes)
}

// The kinds of key of a catalog, for a window that reads one connection: the kinds that the catalogs of the connections it reads declare, sorted by name, each with how a resource holds a value of
// it, how sure a link of it is and whether its values are stored as a hash. It holds no value and no count, and no word of the kind that only a connection it may not read names.
func TestTheKeyKindsOfTheCatalogKeepTheirShape(t *testing.T) {
	f := newFixture(t, false)
	kube, elsewhere := access.Key{Plugin: "kubernetes", Connection: "c1"}, access.Key{Plugin: "globex", Connection: "g1"}
	source := &worldSource{
		Index: links.New(links.DefaultLimits()), rules: nil, sensitive: map[string]bool{"acme.secret": true}, mu: sync.Mutex{}, left: nil, person: nil, recorded: nil,
		kinds: []LinkKind{
			{Name: hostKind, Cardinality: "shared", Strength: "weak", Connections: []access.Key{kube}},
			{Name: "acme.secret", Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{elsewhere, kube}},
			{Name: serialKind, Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{kube}},
			{Name: "globex.ticket", Cardinality: "exclusive", Strength: "strong", Connections: []access.Key{elsewhere}},
		},
	}
	t.Cleanup(source.Close)
	f.hub.links = source

	catalog, err := f.hub.Catalog(f.ctx, f.principal, CatalogRequest{Target: f.connection()})

	require.NoError(t, err)
	assert.Equal(t, []KeyKind{
		{Name: hostKind, Cardinality: "shared", Strength: "weak", Sensitive: false},
		{Name: "acme.secret", Cardinality: "exclusive", Strength: "strong", Sensitive: true},
		{Name: serialKind, Cardinality: "exclusive", Strength: "strong", Sensitive: false},
	}, catalog.KeyKinds)
	assert.NotContains(t, jsonOf(t, catalog), "globex.ticket", "a kind that only a connection the caller does not read names is not told")
	requireGoldenOf(t, "catalogKeyKinds.json", catalog)
}
