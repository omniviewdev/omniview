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
	return typesOfFour(250), nil
}

// typesOfFour are count resource types of four operations each.
func typesOfFour(count int) toolcatalog.ResourceTypes {
	var out toolcatalog.ResourceTypes
	for i := range count {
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
	return out
}

// benchRelay is a relay that publishes the grouped tools and the list of connections of each plugin, all allowed.
func benchRelay(plugins ...string) *Relay {
	relay := &Relay{published: map[string]ToolInfo{}, inventoryReady: true}
	relay.cfg = DefaultConfig("token")
	relay.cfg.Global.Preset = actions.PresetAll
	for _, plugin := range plugins {
		for _, tool := range append(resourceGroupTools(plugin, plugin), listConnectionsInfo(plugin, plugin)) {
			relay.published[tool.MCPName] = tool
		}
	}
	return relay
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

	relay := benchRelay("fixture-plugin")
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

// fullIndex is a host whose two plugins declare as many types as an index holds, over 20 connections each.
type fullIndex struct{ manyTypes }

func (fullIndex) Plugins(context.Context) (map[string]string, error) {
	return map[string]string{"fixture-plugin": "Fixture", "other-plugin": "Other"}, nil
}

func (fullIndex) Inventory(context.Context) toolcatalog.Inventory {
	ids := map[string][]string{"fixture-plugin": benchConnections(), "other-plugin": benchConnections()}
	return toolcatalog.Inventory{Configured: ids, Connected: ids, Complete: true}
}

func (fullIndex) ResourceTypes(context.Context, string, string) (toolcatalog.ResourceTypes, error) {
	return typesOfFour(4096), nil
}

// BenchmarkCatalogSearchPageOverSize is the dearest search: the largest index, as many words and words to leave out as a
// query holds, and a page that stays over the reply size, so that it is cut four times.
func BenchmarkCatalogSearchPageOverSize(b *testing.B) {
	builder := toolcatalog.New(toolcatalog.Options{Source: fullIndex{}})
	defer builder.Close()
	builder.Build(b.Context())
	defer builder.HoldResources()()
	builder.Wait()
	snapshot := builder.Snapshot()
	relay := benchRelay("fixture-plugin", "other-plugin")
	text := "widget wdget widgte widgets get enumerate create delete"
	for i := range 16 {
		text += " -q" + strconv.Itoa(10+i)
	}
	frame := newReplyFrame(context.Background(), "omniview", kindTools, "")
	frame.size, frame.identifies, frame.textOnly = 1, searchIdentifier, true
	b.ReportAllocs()
	for b.Loop() {
		query := toolcatalog.Query{Text: text, Limit: 20}
		if _, err := searchPage(snapshot, relay.catalogAccess().searched(), query, true, nil, frame); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(snapshot.Entries)), "entries")
}
