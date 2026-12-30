package mcprelay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func closedFixtureSchema(properties map[string]sdkaction.SchemaProperty, required ...string) *sdkaction.Schema {
	return &sdkaction.Schema{Properties: properties, Required: required, AdditionalProperties: new(false)}
}

func excludedAgentFixtures(base sdkaction.Descriptor) []sdkaction.Descriptor {
	missing, disabled, hidden, openUI, streaming := base, base, base, base, base
	missing.ID, missing.ParamsSchema = "missing_input", nil
	disabled.ID, disabled.Presentation = "agent_disabled", &sdkaction.Presentation{Agent: new(false)}
	hidden.ID, hidden.Hidden = "hidden", true
	openUI.ID, openUI.Effect = "open_ui", sdkaction.EffectOpenUI
	streaming.ID, streaming.Streaming = "stream", true
	return []sdkaction.Descriptor{missing, disabled, hidden, openUI, streaming}
}

// discoveredActionTools is the tools of the opted-in actions of each plugin, with the list_connections tool of every plugin that has a connection action, as discovery makes them.
func discoveredActionTools(plugins ...string) func(map[string][]sdkaction.Descriptor, map[string]string) []ToolInfo {
	return func(declared map[string][]sdkaction.Descriptor, names map[string]string) []ToolInfo {
		relay := &Relay{names: func(id string) string { return names[id] }}
		var catalog []ToolInfo
		for _, id := range plugins {
			catalog = append(catalog, agentActionTools(id, relay.pluginName(id), declared[id])...)
		}
		return withListConnections(catalog)
	}
}

func TestActionToolsAreNamedAndTakeTheConnection(t *testing.T) {
	catalog := discoveredActionTools("alpha", "kubernetes")(map[string][]sdkaction.Descriptor{
		"kubernetes": {
			optedIn(sdkaction.Descriptor{ID: "list_pods", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead,
				ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"namespace": {Type: sdkaction.SchemaString}}, "namespace"), OutputSchema: &sdkaction.Schema{}}),
			optedIn(sdkaction.Descriptor{ID: "bad schema", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}),
			optedIn(sdkaction.Descriptor{ID: "invalid_schema", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: &sdkaction.Schema{Required: []string{"n", "n"}}}),
		},
		"alpha": {optedIn(sdkaction.Descriptor{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)})},
	}, map[string]string{"kubernetes": "Kubernetes"})

	names := make([]string, 0, len(catalog))
	for _, info := range catalog {
		names = append(names, info.MCPName+":"+info.Status)
	}
	require.Equal(t, []string{
		"alpha_ping:ok",
		"kubernetes_bad schema:invalid-name",
		"kubernetes_invalid_schema:invalid-schema",
		"kubernetes_list_pods:ok",
		"kubernetes_list_connections:ok",
	}, names)

	require.Equal(t, "alpha", catalog[0].PluginName, "plugin name falls back to the ID")

	listConnections := catalog[4]
	require.True(t, listConnections.BuiltIn)
	require.True(t, listConnections.ReadOnly)
	require.Equal(t, ScopePlugin, listConnections.Scope)
	require.Equal(t, "Kubernetes", listConnections.PluginName)

	listPods := catalog[3]
	require.Equal(t, ScopeConnection, listPods.Scope)
	require.Equal(t, "Kubernetes", listPods.PluginName)
	properties, ok := listPods.InputSchema["properties"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, properties, "connection_id")
	connectionID, ok := properties["connection_id"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, connectionID["description"], "kubernetes_list_connections")
	require.Equal(t, []any{"namespace", "connection_id"}, listPods.InputSchema["required"])
	require.Nil(t, listPods.OutputSchema, "the answer of an action is a tagged value: no output schema is advertised, whatever the descriptor declares")
	require.Nil(t, listPods.outputValidator)
}

func TestBorrowedConnectionOwnerSurvivesCatalog(t *testing.T) {
	catalog := discoveredActionTools("flux")(map[string][]sdkaction.Descriptor{
		"flux": {pluginAction("status", sdkaction.ScopeConnection, "kubernetes")},
	}, nil)
	require.Len(t, catalog, 2)
	require.Equal(t, "kubernetes", catalog[0].ConnectionOwner)
	require.Equal(t, StatusOK, catalog[0].Status)
}

func TestActionToolsMarkConflicts(t *testing.T) {
	catalog := discoveredActionTools("a", "a_b")(map[string][]sdkaction.Descriptor{
		"a":   {pluginAction("b_c", sdkaction.ScopePlugin, "")},
		"a_b": {pluginAction("c", sdkaction.ScopePlugin, "")},
	}, nil)
	require.Len(t, catalog, 2)
	for _, info := range catalog {
		require.Equal(t, "a_b_c", info.MCPName)
		require.Equal(t, StatusOK, info.Status, "naming does not resolve names")
	}
	finalizeCatalog(catalog)
	for _, info := range catalog {
		require.Equal(t, StatusConflict, info.Status, "the plugin %q does not get the name", info.PluginID)
	}
}

func TestActionToolsWithoutConnectionActionsHaveNoListConnections(t *testing.T) {
	catalog := discoveredActionTools("alpha")(map[string][]sdkaction.Descriptor{
		"alpha": {pluginAction("ping", sdkaction.ScopePlugin, "")},
	}, nil)
	require.Len(t, catalog, 1)
	require.Equal(t, "alpha_ping", catalog[0].MCPName)
	require.Equal(t, false, catalog[0].InputSchema["additionalProperties"])
}

func TestCustomSchemaRejectsUnsafeDeclarations(t *testing.T) {
	for _, raw := range []string{
		`{"type":"object","properties":null}`,
		`{"type":"object","properties":[]}`,
		`{"type":"object","required":"connection_id"}`,
		`{"type":"object","required":[1]}`,
		`{"type":"object","required":7}`,
		`{"type":"object","type":"object"}`,
		`{"type":"object","properties":{"x":{"type":"string","format":"unknown-format"}}}`,
		`{"type":"object","properties":{"x":{"type":"integer","enum":[9007199254740993]}}}`,
		`{"type":"object","$ref":"https://example.com/schema"}`,
		`{"type":"object","$schema":"http://json-schema.org/draft-07/schema#"}`,
		`{"type":"string"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			var schema sdkaction.Schema
			require.Error(t, json.Unmarshal([]byte(raw), &schema))
		})
	}
}

func TestCustomCatalogReservesConnectionID(t *testing.T) {
	for _, params := range []*sdkaction.Schema{
		{Required: []string{"connection_id"}},
		{Properties: map[string]sdkaction.SchemaProperty{"connection_id": {Type: sdkaction.SchemaInteger}}},
	} {
		info := toolInfo("alpha", "Alpha", sdkaction.Descriptor{
			ID: "unsafe", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: params,
			OutputSchema: closedFixtureSchema(nil),
		}, toolcatalog.PluginKind)
		require.Equal(t, StatusInvalidSchema, info.Status)
		require.Nil(t, info.InputSchema)
		// The output is projected before the connection id is judged: two such tools that differ in it are not the same tool.
		require.NotNil(t, info.OutputSchema)
		require.NotNil(t, info.outputValidator)
	}
}

func TestCustomCatalogPreservesExactSchemaNumbers(t *testing.T) {
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"n": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740993"), Maximum: sdkaction.Number("18446744073709551615")},
	}, "n")
	info := toolInfo("alpha", "Alpha", sdkaction.Descriptor{
		ID: "exact", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: schema, OutputSchema: schema,
	}, toolcatalog.PluginKind)
	require.Equal(t, StatusOK, info.Status)
	for _, schema := range []map[string]any{info.InputSchema, info.OutputSchema} {
		encoded, err := json.Marshal(schema)
		require.NoError(t, err)
		require.Contains(t, string(encoded), `"minimum":9007199254740993`)
		require.Contains(t, string(encoded), `"maximum":18446744073709551615`)
	}
}

func TestMCPInventoryKeepsBuiltinAndDropsUnsafeActionTools(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	h.hub.mu.Lock()
	overflow := closedFixtureSchema(map[string]sdkaction.SchemaProperty{"n": {Type: sdkaction.SchemaNumber, Minimum: sdkaction.Number("1e400")}})
	h.hub.declared["kubernetes"] = append(h.hub.declared["kubernetes"],
		optedIn(sdkaction.Descriptor{ID: listConnectionsTool, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}),
		optedIn(sdkaction.Descriptor{ID: "unsafe_output", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: &sdkaction.Schema{Required: []string{"n", "n"}}}),
		optedIn(sdkaction.Descriptor{ID: "reserved", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: &sdkaction.Schema{Required: []string{"connection_id"}}}),
		optedIn(sdkaction.Descriptor{ID: "overflow_input", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: overflow}),
		optedIn(sdkaction.Descriptor{ID: "overflow_output", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: overflow}),
	)
	// A plugin whose id breaks the rule has its action named and refused. (The host loads a plugin only under a good id, so it has no connection here.)
	h.hub.declared["bad/name"] = []sdkaction.Descriptor{pluginAction("read", sdkaction.ScopePlugin, "")}
	h.hub.mu.Unlock()
	// The person allows every tool, so that what keeps the tools below off the wire is what the relay made of them and not the default preset.
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetAll))
	rediscover(h.relay)

	// What the relay made of each: a refused name and refused schemas keep their statuses, the action that takes the built-in's name is the one in conflict.
	h.relay.mu.Lock()
	statuses := map[string][]string{}
	for _, tool := range h.relay.catalog {
		statuses[tool.MCPName] = append(statuses[tool.MCPName], tool.Status)
	}
	h.relay.mu.Unlock()
	require.Equal(t, []string{StatusInvalidName}, statuses["bad/name_read"])
	for _, name := range []string{"kubernetes_unsafe_output", "kubernetes_reserved", "kubernetes_overflow_input"} {
		require.Equal(t, []string{StatusInvalidSchema}, statuses[name], name)
	}
	// The output schema of an action is not projected for an agent, so one that MCP cannot carry does not keep the action out; the digest still binds the declaration.
	require.Equal(t, []string{StatusOK}, statuses["kubernetes_overflow_output"])
	require.ElementsMatch(t, []string{StatusConflict, StatusOK}, statuses["kubernetes_list_connections"], "the action gives way to the built-in")

	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	count := 0
	for _, tool := range result.Tools {
		require.NotEqual(t, "kubernetes_unsafe_output", tool.Name)
		require.NotEqual(t, "kubernetes_reserved", tool.Name)
		require.NotEqual(t, "kubernetes_overflow_input", tool.Name)
		require.NotEqual(t, "bad/name_read", tool.Name)
		if tool.Name == "kubernetes_list_connections" {
			count++
			require.Contains(t, tool.Description, "connections the AI tools may target")
			raw, err := json.Marshal(tool.InputSchema)
			require.NoError(t, err)
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			var schema map[string]any
			require.NoError(t, decoder.Decode(&schema))
			require.Equal(t, false, schema["additionalProperties"])
		}
	}
	require.Equal(t, 1, count)
}

func TestActionToolsExcludeNonAgentDescriptorsEvenUnderAllowPolicy(t *testing.T) {
	h := newHarness(t)
	base := optedIn(sdkaction.Descriptor{ID: "allowed", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)})
	excluded := excludedAgentFixtures(base)
	h.hub.mu.Lock()
	h.hub.declared["kubernetes"] = append([]sdkaction.Descriptor{base}, excluded...)
	h.hub.mu.Unlock()
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetAll))
	h.relay.resync()

	session := h.connect(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	names := toolNames(t, session)
	require.Contains(t, names, "kubernetes_allowed")
	for _, d := range excluded {
		name := "kubernetes_" + d.ID
		require.NotContains(t, names, name)
		_, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: name, Arguments: map[string]any{"connection_id": "prod"},
		})
		require.Error(t, err)
	}
	require.Zero(t, h.hub.callCount())
}

func TestCatalogBuiltinWinsEarlierPluginCollision(t *testing.T) {
	catalog := discoveredActionTools("a", "a_b")(map[string][]sdkaction.Descriptor{
		"a":   {pluginAction("b_list_connections", sdkaction.ScopePlugin, "")},
		"a_b": {pluginAction("read", sdkaction.ScopeConnection, "")},
	}, nil)
	require.Len(t, catalog, 3)
	finalizeCatalog(catalog)
	require.Equal(t, StatusConflict, catalog[0].Status)
	require.True(t, catalog[1].BuiltIn)
	require.Equal(t, StatusOK, catalog[1].Status)
	require.Equal(t, catalog[0].MCPName, catalog[1].MCPName)
}

// The catalog is ordered by name, then by plugin, and entries that are alike in both keep the order they came in: enough of them that a sort which did not keep it would show.
func TestFinalizeCatalogKeepsTheOrderOfEntriesThatShareANameAndAPlugin(t *testing.T) {
	const entries = 64
	catalog := make([]ToolInfo, 0, entries)
	for i := range entries {
		catalog = append(catalog, ToolInfo{MCPName: "tool_" + strconv.Itoa(3-i%4), PluginID: "plugin_" + strconv.Itoa(i%2), Title: strconv.Itoa(i)})
	}
	want := slices.Clone(catalog)
	slices.SortStableFunc(want, func(a, b ToolInfo) int {
		return cmp.Or(strings.Compare(a.MCPName, b.MCPName), strings.Compare(a.PluginID, b.PluginID))
	})

	finalizeCatalog(catalog)

	for i := range want {
		require.Equal(t, want[i].Title, catalog[i].Title, "place %d", i)
	}
}
