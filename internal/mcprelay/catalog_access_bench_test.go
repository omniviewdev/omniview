package mcprelay

import (
	"context"
	"strconv"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// manyTypes is a host with one plugin of 250 resource types of four operations, over 20 connections.
type manyTypes struct{ emptySource }

func benchConnections() []string {
	out := make([]string, 20)
	for i := range out {
		out[i] = "c" + strconv.Itoa(100+i)
	}
	return out
}

func (manyTypes) Plugins(context.Context) (map[string]string, error) {
	return map[string]string{"fixture-plugin": "Fixture"}, nil
}

func (manyTypes) Inventory(context.Context) toolcatalog.Inventory {
	ids := map[string][]string{"fixture-plugin": benchConnections()}
	return toolcatalog.Inventory{Configured: ids, Connected: ids, Complete: true}
}

func (manyTypes) ResourceTypes(context.Context, string, string) (toolcatalog.ResourceTypes, error) {
	var out toolcatalog.ResourceTypes
	for i := range 250 {
		var typ resourcev2.ResourceType
		typ.Type, typ.DisplayName = "t"+strconv.Itoa(1000+i), "Widget"
		for _, operation := range []resourcev2.Operation{
			resourcev2.OperationGet, resourcev2.OperationEnumerate, resourcev2.OperationCreate, resourcev2.OperationDelete,
		} {
			typ.Capabilities = append(typ.Capabilities, resourcev2.Capability{Operation: operation})
		}
		out.Catalog.Types = append(out.Catalog.Types, typ)
	}
	out.Catalog.Provider, out.Catalog.Revision, out.Catalog.Coverage.Kind = "fixture", "1", "complete"
	return out, nil
}

// BenchmarkCatalogSearchUnderTheRelaysRule is one search of 1,000 entries on 20 connections each, judged as the relay
// judges them.
func BenchmarkCatalogSearchUnderTheRelaysRule(b *testing.B) {
	builder := toolcatalog.New(toolcatalog.Options{Source: manyTypes{}})
	defer builder.Close()
	builder.Build(b.Context())
	defer builder.HoldResources()()
	builder.Wait()
	snapshot := builder.Snapshot()

	relay := &Relay{published: map[string]ToolInfo{}, inventoryReady: true}
	relay.cfg = DefaultConfig("token")
	relay.cfg.Global.Preset = actions.PresetAll
	tools := append(resourceGroupTools("fixture-plugin", "Fixture"), listConnectionsInfo("fixture-plugin", "Fixture"))
	for _, tool := range tools {
		relay.published[tool.MCPName] = tool
	}
	query := toolcatalog.Query{Text: "widget", Limit: 8}
	b.ReportAllocs()
	for b.Loop() {
		// One answer: the rule is made anew, as a call makes it.
		found, err := toolcatalog.Search(snapshot, relay.catalogAccess().access(), query)
		if err != nil || found.Total != len(snapshot.Entries) || found.Total == 0 {
			b.Fatal(found.Total, len(snapshot.Entries), err)
		}
	}
}
