package mcprelay

import (
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestResourceGroupToolsAreTheSameForEveryPlugin(t *testing.T) {
	for _, plugin := range []struct{ id, name string }{{"alpha", "Alpha"}, {"kubernetes", "Kubernetes"}} {
		tools := resourceGroupTools(plugin.id, plugin.name)
		require.Len(t, tools, 5)
		seen := map[string]bool{}
		for _, tool := range tools {
			require.NotEmpty(t, tool.Group)
			require.False(t, seen[tool.MCPName])
			seen[tool.MCPName] = true
			require.Equal(t, ScopeConnection, tool.Scope)
			require.Equal(t, plugin.id, tool.PluginID)
			require.Equal(t, plugin.name+" resource "+tool.Group, tool.Title)
			require.Equal(t, StatusOK, tool.Status)
			require.Equal(t, tool.Group != "write" && tool.Group != "action", tool.ReadOnly)
		}
		require.Equal(t, map[string]bool{
			plugin.id + "_resource_discover":  true,
			plugin.id + "_resource_read":      true,
			plugin.id + "_resource_write":     true,
			plugin.id + "_resource_action":    true,
			plugin.id + "_resource_telemetry": true,
		}, seen)
	}
}

func TestResourceGroupOperations(t *testing.T) {
	groups := map[string][]string{
		"discover":  {"catalog", "scope_values"},
		"read":      {"get", "enumerate", "native_query"},
		"write":     {"create", "update", "delete"},
		"action":    {"action"},
		"telemetry": {"events", "health", "metrics", "logs"},
	}
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		schemaJSON, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		var schema jsonschema.Schema
		require.NoError(t, json.Unmarshal(schemaJSON, &schema))
		resolved, err := schema.Resolve(nil)
		require.NoError(t, err)
		for _, operation := range groups[tool.Group] {
			t.Run(tool.Group+"/"+operation, func(t *testing.T) {
				args := map[string]any{"connection_id": "cluster", "operation": operation, "arguments": map[string]any{}}
				if operation != "catalog" && operation != "scope_values" {
					args["resource_type"] = "pods"
				}
				if operation == "native_query" {
					args["language"] = "selector"
				}
				if operation == "action" {
					args["action"] = "restart"
				}
				require.NoError(t, resolved.Validate(args))
				delete(args, "connection_id")
				raw, marshalErr := json.Marshal(args)
				require.NoError(t, marshalErr)
				selected, selectErr := resourceGroupSelectedOperation(tool.Group, raw)
				require.NoError(t, selectErr)
				require.Equal(t, operation, selected.name)
				_, parseErr := parseResourceGroupArguments(selected, raw)
				require.NoError(t, parseErr)
			})
		}
		require.Error(t, resolved.Validate(map[string]any{"connection_id": "cluster", "arguments": map[string]any{}}))
		require.Error(t, resolved.Validate(map[string]any{"connection_id": "cluster", "operation": "invalid", "arguments": map[string]any{}}))
		_, err = resourceGroupSelectedOperation(tool.Group, []byte(`{"operation":"invalid"}`))
		require.Error(t, err)
	}
	_, err := resourceGroupSelectedOperation("read", []byte(`{"operation":"delete"}`))
	require.Error(t, err)
}

func TestResourceGroupCatalogDescriptorsListOnlyTheirPlugin(t *testing.T) {
	schema := map[string]any{"type": "object", "required": []string{"connection_id"}}
	items := []ToolInfo{
		{MCPName: "hashed-get", PluginID: "alpha", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "alpha", Type: "pods", Operation: "resource.Get"}},
		{MCPName: "hashed-create", PluginID: "alpha", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "alpha", Type: "pods", Operation: "resource.Mutate", Verb: "create"}},
		{MCPName: "hashed-query", PluginID: "alpha", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "alpha", Type: "pods", Operation: "resource.NativeQuery", Language: "selector"}},
		{MCPName: "hashed-action", PluginID: "alpha", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "alpha", Type: "pods", Operation: opResourceAction, Action: "restart",
				ActionDescriptor: &sdkaction.Descriptor{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil)}}},
		{MCPName: "hashed-events", PluginID: "alpha", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "alpha", Operation: opGetResourceEvents, Types: map[string]RouteType{"pods": {}, "nodes": {}}}},
		{MCPName: "other-get", PluginID: "beta", Status: StatusOK, InputSchema: schema,
			Resource: &ResourceBinding{PluginID: "beta", Type: "buckets", Operation: "resource.Get"}},
	}
	got := resourceGroupCatalogDescriptors("alpha", items)
	require.Len(t, got, 6)
	require.Equal(t, "alpha_resource_read", got[0].Name)
	require.Equal(t, "get", got[0].Operation)
	require.Equal(t, "pods", got[0].ResourceType)
	require.Equal(t, schema, got[0].InputSchema)
	require.Equal(t, "alpha_resource_write", got[1].Name)
	require.Equal(t, "create", got[1].Operation)
	require.Equal(t, "native_query", got[2].Operation)
	require.Equal(t, "selector", got[2].Language)
	require.Equal(t, "alpha_resource_action", got[3].Name)
	require.Equal(t, "action", got[3].Operation)
	require.Equal(t, "restart", got[3].Action)
	require.Equal(t, "alpha_resource_telemetry", got[4].Name)
	require.Equal(t, "events", got[4].Operation)
	require.Equal(t, "nodes", got[4].ResourceType)
	require.Equal(t, "pods", got[5].ResourceType)

	beta := resourceGroupCatalogDescriptors("beta", items)
	require.Len(t, beta, 1)
	require.Equal(t, "beta_resource_read", beta[0].Name)
}

func TestAPluginActionNamedLikeAGroupIsNotOne(t *testing.T) {
	catalog := withListConnections(actionCatalog(map[string][]sdkaction.Descriptor{"alpha": {pluginDescriptor("resource_read", sdkaction.ScopeConnection)}}))
	require.Len(t, catalog, 2) // the plugin's own list_connections and its tool
	for _, tool := range catalog {
		require.Empty(t, tool.Group, tool.MCPName)
	}
	// Beside the host's grouped tool of the same name, the plugin's tool is the one that gives way.
	catalog = append(catalog, resourceGroupTools("alpha", "Alpha")...)
	finalizeCatalog(catalog)
	for _, tool := range catalog {
		if tool.MCPName == "alpha_resource_read" {
			require.Equal(t, tool.Group != "", tool.Status == StatusOK, "group %q status %s", tool.Group, tool.Status)
		}
	}
}

func TestResolveResourceGroupTool(t *testing.T) {
	op := resourceGroupOperation{name: "native_query", operation: "resource.NativeQuery", readOnly: true, selector: "language"}
	binding := &ResourceBinding{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster"}, Type: "pods", Operation: op.operation, Language: "selector"}
	tool := ToolInfo{MCPName: "real", PluginID: "alpha", Status: StatusOK, Resource: binding,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"connection_id": map[string]any{"type": "string", "enum": []string{"cluster"}},
			"query":         map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer"}}, "required": []string{"count"}, "additionalProperties": false},
		}, "required": []string{"connection_id", "query"}, "additionalProperties": false}}
	valid := []byte(`{"operation":"native_query","resource_type":"pods","language":"selector","arguments":{"query":{"count":9007199254740993}}}`)
	selected, args, err := resolveResourceGroupTool(op, "alpha", "cluster", valid, []ToolInfo{tool})
	require.NoError(t, err)
	require.Equal(t, "real", selected.MCPName)
	require.JSONEq(t, `{"query":{"count":9007199254740993}}`, string(args))
	var exact map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(args, &exact))
	require.Contains(t, string(exact["query"]), "9007199254740993")

	for _, tc := range []struct {
		name, raw, plugin, connection string
		catalog                       []ToolInfo
	}{
		{"another plugin's binding", string(valid), "beta", "cluster", []ToolInfo{tool}},
		{"wrong connection", string(valid), "alpha", "other", []ToolInfo{tool}},
		{"wrong type", `{"operation":"native_query","resource_type":"nodes","language":"selector","arguments":{"query":{"count":1}}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"wrong language", `{"operation":"native_query","resource_type":"pods","language":"other","arguments":{"query":{"count":1}}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"invalid live schema", `{"operation":"native_query","resource_type":"pods","language":"selector","arguments":{"query":{"count":"one"}}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"unknown field", `{"operation":"native_query","resource_type":"pods","language":"selector","arguments":{"query":{"count":1},"extra":true}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"connection spoof", `{"operation":"native_query","resource_type":"pods","language":"selector","arguments":{"connection_id":"other","query":{"count":1}}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"duplicate", `{"operation":"native_query","resource_type":"pods","resource_type":"nodes","language":"selector","arguments":{}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"missing operation", `{"resource_type":"pods","language":"selector","arguments":{}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"wrong operation", `{"operation":"get","resource_type":"pods","language":"selector","arguments":{}}`, "alpha", "cluster", []ToolInfo{tool}},
		{"ambiguous", string(valid), "alpha", "cluster", []ToolInfo{tool, tool}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, resolveErr := resolveResourceGroupTool(op, tc.plugin, tc.connection, []byte(tc.raw), tc.catalog)
			require.Error(t, resolveErr)
		})
	}
}

func TestGroupedActionRetainsExactProofWithLargeCatalog(t *testing.T) {
	// The first type used to lose its exact descriptor proof to the other 512
	// types before the caller could approve dispatch.
	const actionTypes = 513
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{
		actions: true, typeCount: actionTypes, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()},
	}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, groupChangeCall())
	// Every pass over this catalog is slow on a loaded machine, so neither wait has a clock of its own: each ends at
	// what the call does next, and the test binary's timeout catches a call that does nothing.
	var exact shownConsent
	select {
	case exact = <-h.presenter.shown:
	case early := <-done:
		t.Fatalf("the call ended without asking for consent: %v %v", early.result, early.err)
	}
	require.Equal(t, "opaque/items", exact.request.Target.ResourceType)
	exact.decide <- true

	reply := <-done
	require.NoError(t, reply.err)
	require.NotNil(t, reply.result)
	require.False(t, reply.result.IsError, "%v", reply.result.Content)
	require.Equal(t, 1, provider.completedActions())
}

func TestResolveResourceGroupRouteLane(t *testing.T) {
	op := resourceGroupOperation{name: "events", operation: opGetResourceEvents, routeLane: true, readOnly: true}
	binding := &ResourceBinding{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster"}, Operation: opGetResourceEvents, Types: map[string]RouteType{"pods": {}}}
	tool := ToolInfo{MCPName: "events", PluginID: "alpha", Status: StatusOK, Resource: binding,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"connection_id": map[string]any{"type": "string"}, "reference": map[string]any{"type": "object"}}, "required": []string{"connection_id", "reference"}, "additionalProperties": false}}
	_, _, err := resolveResourceGroupTool(op, "alpha", "cluster", []byte(`{"operation":"events","resource_type":"pods","arguments":{"reference":{"address":{"type":"pods"}}}}`), []ToolInfo{tool})
	require.NoError(t, err)
	_, _, err = resolveResourceGroupTool(op, "alpha", "cluster", []byte(`{"operation":"events","resource_type":"pods","arguments":{"reference":{"address":{"type":"nodes"}}}}`), []ToolInfo{tool})
	require.Error(t, err)
	_, _, err = resolveResourceGroupTool(op, "alpha", "cluster", []byte(`{"operation":"events","resource_type":"nodes","arguments":{"reference":{"address":{"type":"nodes"}}}}`), []ToolInfo{tool})
	require.Error(t, err)
}
