package mcprelay

import (
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// generationsRelay is a loaded relay that publishes tools tools and holds the lists of plugins providers of perPlugin resources and
// prompts each: what making a generation has to give a new server.
func generationsRelay(b *testing.B, tools, plugins, perPlugin int) *Relay {
	b.Helper()
	relay := providersRelay(b, plugins, perPlugin)
	relay.mu.Lock()
	relay.published = make(map[string]ToolInfo, tools)
	for i := range tools {
		name := fmt.Sprintf("fixture-plugin_tool_%03d", i)
		relay.published[name] = ToolInfo{
			MCPName: name, PluginID: fixturePlugin, Description: "Describes what the tool does to a connection.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"connection_id": map[string]any{"type": "string"}}},
		}
	}
	relay.mu.Unlock()
	return relay
}

// BenchmarkMakeGeneration is what a change of the composed instructions costs: a server built with the relay's options and
// middleware, given every published tool and every projected entry of the providers.
func BenchmarkMakeGeneration(b *testing.B) {
	relay := generationsRelay(b, 500, 20, 5)
	b.ReportAllocs()
	for b.Loop() {
		relay.mu.Lock()
		g := relay.newGeneration(hostText())
		relay.populateLocked(g)
		relay.mu.Unlock()
	}
}

// BenchmarkAddToolToLiveGenerations is the cost of one tool that is published when four generations are live: the same tool is
// added to each server.
func BenchmarkAddToolToLiveGenerations(b *testing.B) {
	for _, live := range []int{1, maxGenerations} {
		b.Run(fmt.Sprintf("%d live", live), func(b *testing.B) {
			relay := generationsRelay(b, 0, 1, 1)
			// A session keeps its generation, as a client does: each generation has one before the next is made.
			hold := func(g *generation) {
				relay.gens.mu.Lock()
				g.sessions[new(mcp.ServerSession)] = &genSession{gen: g}
				relay.gens.mu.Unlock()
			}
			hold(relay.gens.newestGeneration())
			for i := 1; i < live; i++ {
				g := relay.newGeneration(fmt.Sprint("text ", i))
				relay.gens.install(g)
				hold(g)
			}
			require.Equal(b, live, liveGenerationCount(relay))
			tool := &mcp.Tool{Name: "fixture-plugin_tool", InputSchema: map[string]any{"type": "object"}}
			handler := relay.listedHandler(tool.Name)
			b.ReportAllocs()
			for b.Loop() {
				relay.listing.AddTool(tool, handler)
			}
		})
	}
}
