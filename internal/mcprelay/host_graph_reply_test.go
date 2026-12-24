package mcprelay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// graphReference is a resource of the estate as a graph tool takes it.
func graphReference(typ, name string) map[string]any {
	scope := []any{map[string]any{"dimension": "namespace", "value": "default"}}
	if typ == "nodes" {
		scope = []any{}
	}
	return map[string]any{
		"plugin": "kubernetes", "connection_id": "c1",
		"reference": map[string]any{"address": map[string]any{
			"provider": "kubernetes", "authority": "authority-of-c1", "type": typ, "scope": scope, "id": name,
		}},
	}
}

func graphConnections() []any {
	return []any{map[string]any{"plugin": "kubernetes", "connection_id": "c1"}}
}

// graphHarness is a relay over the real graph family and a hub of an estate of crowd more pods than the fixture's two, with the graph switch on and the connection open.
func graphHarness(t *testing.T, crowd int) (*harness, *mcp.ClientSession) {
	t.Helper()
	authority := NewAuthority()
	estate := newCrowdedEstate(t, authority, crowd)
	family := graphtools.New(graphtools.Config{Hub: estate.hub, Reads: idleReads{}, Boundary: estate.boundary})
	h := hostHarness(t, family, nil, func(options *Options) { options.Authority = authority })
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "c1", actions.AccessAllowed))
	rediscover(h.relay)
	return h, h.connect(t, nil)
}

// requireOneEnvelopeOfTheStructuredContent holds a reply of a host family to what the relay promises: the text is exactly one envelope of the host, whose data is the structured
// content as it is written, and the result is at most the size.
func requireOneEnvelopeOfTheStructuredContent(t *testing.T, result *mcp.CallToolResult, kind string, size int) {
	t.Helper()
	require.False(t, result.IsError, "%s: %s", kind, blockText(t, result.Content[0]))
	require.Len(t, result.Content, 1)
	text := blockText(t, result.Content[0])
	data := dataIn(t, text)
	require.Equal(t, 1, strings.Count(strings.ToLower(text), "<omniview-data"), "%s: one envelope, never two for one block", kind)
	require.NotNil(t, result.StructuredContent, kind)
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, data, string(raw), "%s: the text holds what the structured content holds", kind)
	require.Equal(t, map[string]any{"plugin": ident.HostPlugin, "kind": kind}, result.Meta[provenanceKey], kind)
	require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, size, "%s at %d", kind, size)
}

// graphCall is one call of a tool of the graph family: the verb of omniview_graph_<verb> and its arguments.
type graphCall struct {
	verb string
	args map[string]any
}

// graphCalls is one call of each of the twelve tools of the graph family, over the estate of the fixture.
func graphCalls() []graphCall {
	return []graphCall{
		{"neighbourhood", map[string]any{"target": graphReference("replicasets", "rs-1"), "down": 1}},
		{"linked", map[string]any{"targets": []any{graphReference("replicasets", "rs-1")}, "kinds": []any{"pods"}}},
		{"path", map[string]any{"from": graphReference("pods", "web-0"), "to": graphReference("pods", "web-1"), "hops": 2}},
		{"explain", map[string]any{"a": graphReference("pods", "web-0"), "b": graphReference("pods", "web-1"), "hops": 2}},
		{"diff", map[string]any{"target": graphReference("pods", "web-0"), "from": "2000-01-01T00:00:00Z"}},
		{"changes", map[string]any{"target": graphReference("pods", "web-0")}},
		{"history", map[string]any{"target": graphReference("pods", "web-0")}},
		{"find", map[string]any{"connections": graphConnections(), "type": "pods"}},
		{"catalog", map[string]any{"connections": graphConnections()}},
		{"coverage", map[string]any{"connections": graphConnections(), "types": []any{"pods"}}},
		{"statement", map[string]any{"text": "MATCH (p:pods {scope: 'namespace=default', name: 'web-0'}) RETURN p.name", "connections": graphConnections()}},
		{"action_runs", map[string]any{"connections": graphConnections()}},
	}
}

// The twelve graph tools, through the relay, at each size: one envelope, structured content that is the text inside it, a provenance, and a result that is at most the size.
func TestEachGraphToolThroughTheRelayIsOneEnvelopeAtEachSize(t *testing.T) {
	h, session := graphHarness(t, 0)
	calls := graphCalls()
	require.Len(t, calls, 12, "every tool of the family")
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		for _, call := range calls {
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "omniview_graph_" + call.verb, Arguments: call.args})
			require.NoError(t, err, call.verb)
			requireOneEnvelopeOfTheStructuredContent(t, result, "graph."+call.verb, size)
		}
	}
}

// A neighbourhood of 250 nodes, through the relay, at each size: the reply fits the size as it is written, whole entries are kept with the edges among them, what was left out is
// counted, and a larger size keeps more, up to all of it.
func TestAGraphNeighbourhoodOf250NodesFitsOrIsCutHonestly(t *testing.T) {
	h, session := graphHarness(t, int(graphquery.MaxNeighbourhoodNodes))
	arguments := map[string]any{"target": graphReference("replicasets", "rs-1"), "down": 1}
	var kept []int
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "omniview_graph_neighbourhood", Arguments: arguments})
		require.NoError(t, err)
		requireOneEnvelopeOfTheStructuredContent(t, result, "graph.neighbourhood", size)
		raw, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		var read struct {
			Nodes []struct {
				Name string `json:"name"`
			} `json:"nodes"`
			Edges []struct {
				From int `json:"from"`
				To   int `json:"to"`
			} `json:"edges"`
			Omitted *struct {
				Nodes int `json:"nodes"`
			} `json:"omitted"`
		}
		require.NoError(t, json.Unmarshal(raw, &read))
		for _, edge := range read.Edges {
			require.Less(t, edge.From, len(read.Nodes), "an edge is kept with both of its nodes, at %d", size)
			require.Less(t, edge.To, len(read.Nodes))
		}
		left := 0
		if read.Omitted != nil {
			left = read.Omitted.Nodes
			require.Greater(t, wireSize(t, result)+resultTypeReserve, size*9/10, "a cut answer fills the size, at %d", size)
		}
		require.Equal(t, int(graphquery.MaxNeighbourhoodNodes), len(read.Nodes)+left, "every node the hub read is shown or counted, at %d", size)
		kept = append(kept, len(read.Nodes))
	}
	t.Logf("nodes kept at %v: %v of %d", replySizes(), kept, graphquery.MaxNeighbourhoodNodes)
	require.Less(t, kept[0], kept[1], "a larger size keeps more: %v", kept)
	require.Less(t, kept[1], kept[2], "a larger size keeps more: %v", kept)
	require.Less(t, kept[0], int(graphquery.MaxNeighbourhoodNodes), "the least size cannot hold them all: %v", kept)
}

// A graph reply is never quoted twice: the family leaves its text as data and the relay puts it in one envelope, whatever a name in the graph says. A pod named like the end of the
// envelope is shown inside one.
func TestAGraphReplyIsNotQuotedTwice(t *testing.T) {
	h, session := graphHarness(t, 0)
	require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, agentout.DefaultResponseBytes))
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "omniview_graph_find", Arguments: map[string]any{"connections": graphConnections(), "type": "pods"}})
	require.NoError(t, err)
	text := blockText(t, result.Content[0])
	require.Equal(t, 1, strings.Count(text, "<omniview-data "))
	require.Equal(t, 1, strings.Count(text, "</omniview-data>"))
}
