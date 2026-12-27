package resource

import (
	"crypto/sha256"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// legacyCatalogProofNodes is what the proof of legacyMembersCatalog(3000) charged on the host before SDK v0.59.0 (origin/main at
// 480d9b97f on SDK v0.58.0): the members that a later SDK adds and a catalog leaves unset must not raise it, or an unchanged
// catalog of this size no longer proves itself and every public read retires cached actions.
const legacyCatalogProofNodes = 111010

// inventoryProofCost is the nodes the proof of catalog charges, and whether it proves the catalog.
func inventoryProofCost(catalog resourcev2.Catalog) (int, bool) {
	scan := inventoryCatalogDigest{hash: sha256.New(), nodes: inventoryCatalogProofNodes, bytes: inventoryCatalogProofBytes}
	proved := scan.visit(reflect.ValueOf(catalog), 0)
	return inventoryCatalogProofNodes - scan.nodes, proved
}

// legacyMembersCatalog is a catalog of types that each have one representation and four unscoped capabilities, written only
// with members SDK v0.58.0 has.
func legacyMembersCatalog(types int) resourcev2.Catalog {
	catalog := resourcev2.Catalog{Provider: "p1", Revision: "r1", Types: make([]resourcev2.ResourceType, types)}
	for i := range catalog.Types {
		catalog.Types[i] = resourcev2.ResourceType{
			Type: "group/kind-" + strconv.Itoa(i), DisplayName: "Kind", DefaultRepresentation: "v1",
			Representations: []resourcev2.Representation{{ID: "v1", Revision: "1"}},
			Capabilities: []resourcev2.Capability{
				{Operation: resourcev2.Operation("get")}, {Operation: resourcev2.Operation("enumerate")},
				{Operation: resourcev2.Operation("watch")}, {Operation: resourcev2.Operation("update")},
			},
		}
	}
	return catalog
}

func TestTheProofOfACatalogOfLegacyMembersCostsWhatItDid(t *testing.T) {
	cost, proved := inventoryProofCost(legacyMembersCatalog(3000))
	require.True(t, proved, "a catalog of 3000 types is proved")
	require.Equal(t, legacyCatalogProofNodes, cost)
}

// A member that SDK v0.59.0 added is still proved when it is set: a catalog that sets it, even to an empty list, has another
// proof than the same catalog that leaves it unset.
func TestTheMembersOfSDK059AreProvedWhenSet(t *testing.T) {
	base := legacyMembersCatalog(1)
	unset, proved := inventoryCatalogFingerprint(base)
	require.True(t, proved)
	for name, set := range map[string]func(*resourcev2.Catalog){
		"capability dry run": func(c *resourcev2.Catalog) { c.Types[0].Capabilities[3].DryRun = true },
		"capability patch":   func(c *resourcev2.Catalog) { c.Types[0].Capabilities[3].Patch = true },
		"short names":        func(c *resourcev2.Catalog) { c.Types[0].ShortNames = []string{"k"} },
		"empty categories":   func(c *resourcev2.Catalog) { c.Types[0].Categories = []string{} },
		"keywords":           func(c *resourcev2.Catalog) { c.Types[0].Keywords = []string{"kind"} },
		"deletes contents":   func(c *resourcev2.Catalog) { c.Types[0].DeletesContents = true },
		"plural":             func(c *resourcev2.Catalog) { c.Types[0].Plural = "Kinds" },
		"agent values":       func(c *resourcev2.Catalog) { c.Types[0].AgentValues = resourcev2.AgentValuesHidden },
		"presentation":       func(c *resourcev2.Catalog) { c.Types[0].Presentation = &resourcev2.TypePresentation{} },
		"dropped":            func(c *resourcev2.Catalog) { c.Dropped.Presentation = 1 },
		"unread":             func(c *resourcev2.Catalog) { c.Unread = []string{"*"} },
		"empty unread":       func(c *resourcev2.Catalog) { c.Unread = []string{} },
	} {
		catalog := legacyMembersCatalog(1)
		set(&catalog)
		fingerprint, ok := inventoryCatalogFingerprint(catalog)
		require.True(t, ok, name)
		require.NotEqual(t, unset, fingerprint, name)
	}
}
