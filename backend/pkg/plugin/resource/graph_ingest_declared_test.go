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
	declared := map[string][]resourcev2.RelationshipDescriptor{"widgets": {{Type: resourcev2.RelUses, TargetType: "gears"}, {Type: resourcev2.RelOwns, TargetType: "gears"}}}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []graphquery.TypeDeclaration{
		{Type: "widgets", Holds: []string{"serial"}, Refers: []graphquery.TypeReference{{Kind: "arn", Relationship: "uses"}}, Targets: []string{"gears"}},
		{Type: "gears", Holds: nil, Refers: nil, Targets: nil},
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
		assert.Contains(t, window.LinkedTypes.Types, graphquery.LinkedType{PluginID: "p2", Type: "vpcs", Weak: false}, "the person's window is told")

		page, err := reads.service.Catalog(own.ctx, PluginGraphCaller{Plugin: "p1"}, request)
		require.NoError(t, err)
		require.NotNil(t, page.LinkedTypes)
		assert.Empty(t, page.LinkedTypes.Types, "a page is told its own plugin's types alone")
		assert.Equal(t, graphquery.LinkedTypesListed, page.LinkedTypes.State)
	})
}
