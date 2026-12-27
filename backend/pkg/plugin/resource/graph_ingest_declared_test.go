package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// What each type of a catalog declares that can link it, kept with the plan for the reads that ask which types can: every type of the catalog, whether or not it is recorded.

func TestThePlanKeepsWhatEveryTypeDeclaresThatCanLinkIt(t *testing.T) {
	catalog := resourcev2.Catalog{Provider: "acme", Revision: "one", Types: []resourcev2.ResourceType{
		{Type: "widgets", Keys: []link.KeyField{{Kind: "serial", Path: "serial"}, {Kind: "arn", Path: "arn", Relationship: "uses"}}},
		{Type: "gears"},
	}}
	// The history records the edges of the first alone: the second is held by the other end, and the third is read from no field.
	declared := map[string][]resourcev2.RelationshipDescriptor{"widgets": {
		ingestDeclared(resourcev2.RelUses, "gears", resourcev2.EdgeOutgoing, ingestFieldPath("spec.gear")),
		ingestDeclared(resourcev2.RelOwns, "cogs", resourcev2.EdgeOutgoing, ingestFieldPath("spec.cog")),
		{Type: resourcev2.RelUses, TargetType: "lamps"},
	}}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []graphquery.TypeDeclaration{
		{Type: "widgets", Holds: []string{"serial"}, Refers: []graphquery.TypeReference{{Kind: "arn", Relationship: "uses"}}, Targets: []string{"gears"},
			Relations: []graphquery.TypeRelation{{Target: "gears", Relationship: "uses", Label: "label of uses", Selects: false}}},
		{Type: "gears", Holds: nil, Refers: nil, Targets: nil, Relations: nil},
	}, plan.declares)
}

func TestPluginGraphCatalogTellsAPageTheLinkedTypesOfItsOwnPluginAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		ctrl := rig.ingest.ctrl
		ctrl.connsMu.Lock()
		ctrl.connections["p2"] = []types.Connection{{ID: "cloud"}}
		ctrl.connsMu.Unlock()
		// A pod refers to what a type of another plugin holds.
		busy := rig.ingest.connection("p1", "busy")
		busy.mu.Lock()
		busy.plan.declares = []graphquery.TypeDeclaration{{Type: "pods", Holds: nil, Refers: []graphquery.TypeReference{{Kind: link.KindAWSVPCID, Relationship: "uses"}}, Targets: nil}}
		busy.mu.Unlock()
		cloud := ingestConnectionKey{pluginID: "p2", connection: "cloud"}
		other := &ingestConnection{ingest: rig.ingest, key: cloud, ctx: t.Context(), cancel: func() {}, poke: make(chan struct{}, 1), revision: "one"}
		other.plan = ingestPlan{revision: "one", declares: []graphquery.TypeDeclaration{{Type: "vpcs", Holds: []string{link.KindAWSVPCID}, Refers: nil, Targets: nil}}}
		rig.ingest.mu.Lock()
		rig.ingest.connections[cloud] = other
		rig.ingest.mu.Unlock()
		defer func() {
			rig.ingest.mu.Lock()
			delete(rig.ingest.connections, cloud)
			rig.ingest.mu.Unlock()
		}()
		request := graphquery.CatalogRequest{Target: graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}, Type: "pods"}

		window, err := reads.queries.Catalog(own.ctx, request)
		require.NoError(t, err)
		require.NotNil(t, window.LinkedTypes)
		assert.Contains(t, window.LinkedTypes.Types, graphquery.LinkedType{PluginID: "p2", Type: "vpcs", Weak: false, Connection: "cloud"}, "the person's window is told")

		page, err := reads.service.Catalog(own.ctx, PluginGraphCaller{Plugin: "p1"}, request)
		require.NoError(t, err)
		require.NotNil(t, page.LinkedTypes)
		assert.Empty(t, page.LinkedTypes.Types, "a page is told its own plugin's types alone")
		assert.Equal(t, graphquery.LinkedTypesListed, page.LinkedTypes.State)
	})
}

// A connection that records nothing, and one whose catalog changed a moment ago, still say what can link to a type: not known yet where the plan is behind, never that no history is recorded.
func TestCatalogAnswersTheLinkedTypesOfAConnectionWithNoHistory(t *testing.T) {
	for name, c := range map[string]struct {
		behind bool
		state  graphquery.LinkedTypesState
	}{
		"recording off, its types declaring keys alone": {behind: false, state: graphquery.LinkedTypesListed},
		"its catalog has just changed":                  {behind: true, state: graphquery.LinkedTypesNotKnownYet},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, own, reads := pluginGraphRig(t)
				rig.settings.silence("p1", "busy", true)
				rig.settings.silence("p1", "quiet", true)
				rig.ingest.SettingsChanged()
				rig.settleState()
				for _, connection := range []string{"busy", "quiet"} {
					held := rig.ingest.connection("p1", connection)
					require.NotNil(t, held)
					held.mu.Lock()
					held.plan.declares = []graphquery.TypeDeclaration{{Type: "pods", Holds: []string{link.KindAWSVPCID}, Refers: nil, Targets: []string{"pods"}}}
					if c.behind {
						held.outdated = true
					}
					held.mu.Unlock()
				}
				request := graphquery.CatalogRequest{Target: graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}, Type: "pods"}

				window, err := reads.queries.Catalog(own.ctx, request)
				require.NoError(t, err)
				page, err := reads.service.Catalog(own.ctx, PluginGraphCaller{Plugin: "p1"}, request)
				require.NoError(t, err)

				for _, got := range []graphquery.CatalogResult{window, page} {
					require.NotNil(t, got.LinkedTypes)
					assert.Equal(t, c.state, got.LinkedTypes.State)
					assert.Empty(t, got.Types)
				}
			})
		})
	}
}

// A page's list of types rests on the rules of its own connections: another plugin that comes to hold a kind changes nothing in it.
func TestPluginGraphCatalogLinkedTypesDoNotSayWhetherAnotherPluginHoldsAKind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		holds := func(plugin string) *keyContribution {
			return &keyContribution{
				plugin: plugin, specs: nil, kinds: []keyKind{{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Strong}}, references: nil,
				holders: []keyHolder{{name: plugin + "/pods", connection: false, kinds: []string{link.KindAWSVPCID}}},
			}
		}
		for _, connection := range []string{"busy", "quiet"} {
			rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: connection}, holds("p1"))
			held := rig.ingest.connection("p1", connection)
			held.mu.Lock()
			held.plan.declares = []graphquery.TypeDeclaration{{Type: "pods", Holds: []string{link.KindAWSVPCID}, Refers: nil, Targets: nil}}
			held.mu.Unlock()
		}
		request := graphquery.CatalogRequest{Target: graphquery.Target{PluginID: "p1", Route: reads.busy.Route, Reference: nil}, Type: "pods"}
		asked := func() ([]graphquery.LinkedType, []graphquery.LinkedType) {
			require.NoError(t, rig.history.SetKeyLinkRules(t.Context(), rig.ingest.ruleSet.rules()))
			synctest.Wait()
			told, err := reads.service.Catalog(own.ctx, PluginGraphCaller{Plugin: "p1"}, request)
			require.NoError(t, err)
			all, err := reads.queries.Catalog(own.ctx, request)
			require.NoError(t, err)
			return told.LinkedTypes.Types, all.LinkedTypes.Types
		}

		before, windowBefore := asked()
		assert.Empty(t, windowBefore, "one type holds the kind, so no rule joins it yet")
		rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p2", connection: "cloud"}, holds("p2"))
		after, windowAfter := asked()

		assert.Equal(t, before, after, "the page is told the same")
		assert.NotEmpty(t, windowAfter, "while the person's window now has a rule that joins it")
	})
}
