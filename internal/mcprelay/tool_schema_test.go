package mcprelay

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	contexttools "github.com/omniviewdev/omniview/backend/pkg/agentcontext/tools"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	problemstools "github.com/omniviewdev/omniview/backend/pkg/problems/tools"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Every tool that a session lists, of the host's real families, of plugins, and the grouped tools, is one that the models' APIs take. The limits:
//   - Anthropic: a name is ^[a-zA-Z0-9_-]{1,128}$, and the schema has no oneOf, allOf or anyOf at the top.
//     https://platform.claude.com/docs/en/agents-and-tools/tool-use/define-tools
//   - Claude Code: a property at the top is ^[a-zA-Z0-9_.-]{1,64}$, and the schema is valid JSON Schema 2020-12. It leaves out a tool that breaks one.
//     It puts mcp__<server>__ before a name, and writes _ for a dot in it. https://code.claude.com/docs/en/mcp#tool-input-schemas-with-a-root-level-combinator
//   - OpenAI: a function's name has at most 64 characters, and the top is an object and no union. In a strict schema 10 levels and 5000 properties.
//     https://developers.openai.com/api/docs/guides/structured-outputs https://developers.openai.com/api/docs/guides/function-calling
func TestEveryListedToolIsOneThatTheModelsTake(t *testing.T) {
	h := newHarnessWith(t, func(o *Options) {
		dev := devtools.New(linkedPlugin{}, linkedPlugin{}, func(string, any) {})
		t.Cleanup(dev.Close)
		o.HostTools = []toolcatalog.HostTools{dev.MCPTools(), graphtools.New(graphtools.Config{Hub: nil, Reads: noReads{}, Boundary: nil}), contexttools.New(nil), problemstools.New(problemstools.Config{})}
	})
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset, h.relay.cfg.GraphReads = actions.PresetAll, true
	h.relay.mu.Unlock()
	rediscover(h.relay)
	listed, err := h.connect(t, nil).ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.LessOrEqual(t, len(listed.Tools), 128, "OpenAI takes no more")
	names := make([]string, 0, len(listed.Tools))
	property := regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		require.Regexp(t, `^[a-zA-Z0-9_.-]{1,64}$`, tool.Name)
		require.LessOrEqual(t, len("mcp__omniview__"+tool.Name), 128, tool.Name)
		schema, ok := tool.InputSchema.(map[string]any)
		require.True(t, ok, tool.Name)
		require.Equal(t, "object", schema["type"], tool.Name)
		require.Empty(t, slices.DeleteFunc(slices.Sorted(maps.Keys(schema)), func(key string) bool {
			return slices.Contains([]string{"type", "properties", "required", "additionalProperties", "description"}, key)
		}), "%s has a keyword at the top that is not one of a plain object", tool.Name)
		properties, _ := schema["properties"].(map[string]any)
		for name := range properties {
			require.Regexp(t, property, name, tool.Name)
		}
		require.LessOrEqual(t, schemaDepth(schema), 10, tool.Name)
		encoded, marshalErr := json.Marshal(schema)
		require.NoError(t, marshalErr)
		var read jsonschema.Schema
		require.NoError(t, json.Unmarshal(encoded, &read), tool.Name)
		_, err = read.Resolve(nil)
		require.NoError(t, err, tool.Name)
	}
	for _, name := range []string{"kubernetes_resource_read", "kubernetes_delete_resource", "alpha_ping", "omniview_dev_plugins", "omniview_graph_find", "omniview_context_current", "omniview_problems_search", "omniview_problems_get"} {
		require.Contains(t, names, name)
	}
}

// linkedPlugin is the one development plugin that the dev tools need to be offered.
type linkedPlugin struct {
	devtools.Plugins
	devtools.DevServers
}

func (linkedPlugin) ListPlugins() []plugintypes.PluginInfo {
	return []plugintypes.PluginInfo{{PluginInfo: sdktypes.PluginInfo{ID: "alpha", DevMode: true}}}
}
func (linkedPlugin) GetDevServerState(string) devserver.DevServerState {
	return devserver.DevServerState{}
}
func (linkedPlugin) GetDevServerProblems(string) []devserver.Problem { return nil }

// noReads is the pool of a graph that nobody reads.
type noReads struct{ graphtools.Reads }

func (noReads) Retire(string) {}

// schemaDepth is how many objects and lists of a schema are within one another.
func schemaDepth(node map[string]any) int {
	deepest := 0
	if properties, ok := node["properties"].(map[string]any); ok {
		for _, child := range properties {
			if below, isNode := child.(map[string]any); isNode {
				deepest = max(deepest, schemaDepth(below))
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		deepest = max(deepest, schemaDepth(items))
	}
	return deepest + 1
}

// alternativesOf is the schema that the grouped tool of a group had before: one alternative for each operation.
func alternativesOf(group string) map[string]any {
	text := map[string]any{"type": "string"}
	properties := map[string]any{"connection_id": text, "operation": text, "resource_type": text, "arguments": map[string]any{"type": "object"}}
	var alternatives []any
	for _, op := range resourceGroupOperations() {
		if op.group != group {
			continue
		}
		required := []string{"operation"}
		if op.operation != "resource.ScopeValues" && op.operation != "resource.Catalog" {
			required = append(required, "resource_type")
		}
		if op.selector != "" {
			required = append(required, op.selector)
			properties[op.selector] = text
		}
		alternatives = append(alternatives, map[string]any{"properties": map[string]any{"operation": map[string]any{"const": op.name}}, "required": required})
	}
	return map[string]any{
		"type": "object", "properties": properties, "required": []string{"connection_id", "operation", "arguments"}, "oneOf": alternatives, "additionalProperties": false,
	}
}

// withEach is every set of arguments once without the argument and once with each of the values.
func withEach(sets []map[string]any, argument string, values ...any) []map[string]any {
	out := slices.Clone(sets)
	for _, set := range sets {
		for _, value := range values {
			with := maps.Clone(set)
			with[argument] = value
			out = append(out, with)
		}
	}
	return out
}

// The schema that a grouped tool lists is one object and says in words which operation needs what. What the alternatives refused that it had before, the host refuses, and
// it lists nothing narrower than they were.
func TestAGroupedToolRefusesWhatItsAlternativesRefused(t *testing.T) {
	operations := []any{"bogus"}
	for _, op := range resourceGroupOperations() {
		operations = append(operations, op.name)
	}
	sets := withEach([]map[string]any{{"connection_id": "one"}}, "operation", operations...)
	sets = withEach(sets, "resource_type", "t")
	sets = withEach(sets, "language", "l")
	sets = withEach(sets, "action", "a")
	sets = withEach(sets, "arguments", nil, "text", map[string]any{})
	sets = withEach(sets, "extra", "extra")
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		before, listed := resolvedSchema(t, alternativesOf(tool.Group)), resolvedSchema(t, tool.InputSchema)
		refused, taken := 0, 0
		for _, args := range sets {
			said := groupedRefusal(t, tool.Group, args)
			if before.Validate(args) != nil {
				refused++
				require.Error(t, said, "%s %v", tool.Name, args)
				continue
			}
			require.NoError(t, listed.Validate(args), "%s %v", tool.Name, args)
			if said == nil {
				taken++
			}
		}
		require.Positive(t, taken, tool.Name)
		require.Greater(t, refused, taken, tool.Name)
	}
}

func resolvedSchema(t *testing.T, schema map[string]any) *jsonschema.Resolved {
	t.Helper()
	encoded, err := json.Marshal(schema)
	require.NoError(t, err)
	var read jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &read))
	resolved, err := read.Resolve(nil)
	require.NoError(t, err)
	return resolved
}

// groupedRefusal is what the host says of the arguments of a grouped tool before it reads the live catalog.
func groupedRefusal(t *testing.T, group string, args map[string]any) error {
	t.Helper()
	args = maps.Clone(args)
	delete(args, "connection_id")
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	op, err := resourceGroupSelectedOperation(group, raw)
	if err != nil {
		return err
	}
	request, err := parseResourceGroupArguments(op, raw)
	if err != nil {
		return err
	}
	var object map[string]json.RawMessage
	return json.Unmarshal(request.Arguments, &object)
}

// An agent that left out what an operation needs, or named none, is told what it is.
func TestARefusalOfAGroupedToolSaysWhatIsMissing(t *testing.T) {
	for name, tc := range map[string]struct {
		group string
		args  map[string]any
		says  string
	}{
		"no operation":        {"read", map[string]any{"arguments": map[string]any{}}, "operation must be one of: get, enumerate, native_query"},
		"another's operation": {"read", map[string]any{"operation": "delete", "arguments": map[string]any{}}, "operation must be one of: get, enumerate, native_query"},
		"no type":             {"read", map[string]any{"operation": "get", "arguments": map[string]any{}}, "resource_type is required"},
		"no language":         {"read", map[string]any{"operation": "native_query", "resource_type": "t", "arguments": map[string]any{}}, "language is required"},
		"no action":           {"action", map[string]any{"operation": "action", "resource_type": "t", "arguments": map[string]any{}}, "action is required"},
		"a language too many": {"read", map[string]any{"operation": "get", "resource_type": "t", "language": "l", "arguments": map[string]any{}}, "language is not an argument of operation get"},
		"no arguments":        {"read", map[string]any{"operation": "get", "resource_type": "t"}, "arguments must be an object"},
	} {
		t.Run(name, func(t *testing.T) {
			require.EqualError(t, groupedRefusal(t, tc.group, tc.args), tc.says)
		})
	}
}

// What the schema no longer says, the words do, for each operation and in each group.
func TestAGroupedToolSaysWhichOperationNeedsWhat(t *testing.T) {
	needs := map[string]string{}
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		operation, _ := properties["operation"].(map[string]any)
		words, _ := operation["description"].(string)
		needs[tool.Group] = fmt.Sprintf("%v %s%v", operation["enum"], words, tool.InputSchema["required"])
	}
	require.Equal(t, map[string]string{
		"discover":  "[catalog scope_values] [connection_id operation arguments]",
		"read":      "[get enumerate native_query] native_query also needs language.[connection_id operation arguments resource_type]",
		"write":     "[create update delete] [connection_id operation arguments resource_type]",
		"action":    "[action] [connection_id operation arguments resource_type action]",
		"telemetry": "[events health metrics logs] [connection_id operation arguments resource_type]",
	}, needs)
}

// A tool whose schema an agent's client would leave out without a word is refused by the host, with the reason in the log, and the others are listed.
func TestAToolThatNoClientTakesIsRefusedWithItsReason(t *testing.T) {
	plain := func() map[string]any { return map[string]any{"type": "object", "properties": map[string]any{}} }
	long := strings.Repeat("a", 65)
	for name, tc := range map[string]struct {
		change func(map[string]any)
		says   string
	}{
		"a plain object":       {func(map[string]any) {}, ""},
		"a union below":        {func(s map[string]any) { s["properties"] = map[string]any{"a": map[string]any{"oneOf": []any{}}} }, ""},
		"oneOf":                {func(s map[string]any) { s["oneOf"] = []any{} }, "oneOf at the top of the input schema"},
		"anyOf":                {func(s map[string]any) { s["anyOf"] = []any{} }, "anyOf at the top of the input schema"},
		"allOf":                {func(s map[string]any) { s["allOf"] = []any{} }, "allOf at the top of the input schema"},
		"not":                  {func(s map[string]any) { s["not"] = map[string]any{} }, "not at the top of the input schema"},
		"$ref":                 {func(s map[string]any) { s["$ref"] = "#/$defs/a" }, "$ref at the top of the input schema"},
		"if":                   {func(s map[string]any) { s["if"] = map[string]any{} }, "if at the top of the input schema"},
		"no object":            {func(s map[string]any) { s["type"] = "array" }, "the input schema is not an object"},
		"a name with a space":  {func(s map[string]any) { s["properties"] = map[string]any{"a b": map[string]any{}} }, "a property name of the input schema is not 1 to 64 of A-Z a-z 0-9 _ . -"},
		"a name that is long":  {func(s map[string]any) { s["properties"] = map[string]any{long: map[string]any{}} }, "a property name of the input schema is not 1 to 64 of A-Z a-z 0-9 _ . -"},
		"a name of 64 letters": {func(s map[string]any) { s["properties"] = map[string]any{long[1:]: map[string]any{}} }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			schema := plain()
			tc.change(schema)
			catalog := []ToolInfo{{MCPName: "alpha_a", Status: StatusOK, InputSchema: schema}, {MCPName: "alpha_b", Status: StatusOK, InputSchema: plain()}}
			refused := refuseUnlistable(catalog)
			require.Equal(t, StatusOK, catalog[1].Status)
			if tc.says == "" {
				require.Empty(t, refused)
				require.Equal(t, StatusOK, catalog[0].Status)
				return
			}
			require.Equal(t, map[string]string{"alpha_a": tc.says}, refused)
			require.Equal(t, StatusInvalidSchema, catalog[0].Status)
		})
	}
}

// A plugin's own tool goes through the same gate: one with such a property is not listed, and its other tools are.
func TestAPluginsToolWithAPropertyNoClientTakesIsNotListed(t *testing.T) {
	h := newHarness(t)
	bad := pluginAction("bad", sdkaction.ScopePlugin, "")
	bad.ParamsSchema = closedFixtureSchema(map[string]sdkaction.SchemaProperty{"a b": {Type: sdkaction.SchemaString}})
	h.hub.declared["alpha"] = append(h.hub.declared["alpha"], bad)
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = actions.PresetAll
	h.relay.mu.Unlock()
	rediscover(h.relay)
	statuses := map[string]string{}
	h.relay.mu.Lock()
	for _, tool := range h.relay.catalog {
		statuses[tool.MCPName] = tool.Status
	}
	h.relay.mu.Unlock()
	require.Equal(t, StatusInvalidSchema, statuses["alpha_bad"])
	require.Equal(t, StatusOK, statuses["alpha_ping"])
	listed, err := h.connect(t, nil).ListTools(t.Context(), nil)
	require.NoError(t, err)
	for _, tool := range listed.Tools {
		require.NotEqual(t, "alpha_bad", tool.Name)
	}
}

// The author of a plugin reads in the log which tool the host refused and why: the rule of the id, or what is wrong with the schema.
func TestARefusedToolOfAPluginSaysWhy(t *testing.T) {
	agent := &sdkaction.Presentation{Agent: new(true)}
	catalog := agentActionTools("github-actions", "GitHub Actions", []sdkaction.Descriptor{
		{ID: "account-summary", Label: "Summary", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), Presentation: agent},
		{ID: "bad\nid", Label: "Lines", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), Presentation: agent},
		{ID: "good", Label: "Good", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), Presentation: agent},
		{ID: "taken", Label: "Taken", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, Presentation: agent,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"connection_id": {Type: sdkaction.SchemaString}})},
	})
	require.Equal(t, map[string]string{
		`"github-actions_account-summary"`: "the id of a tool must match " + ident.ToolIDPattern,
		`"github-actions_bad\nid"`:         "the id of a tool must match " + ident.ToolIDPattern,
		`"github-actions_taken"`:           "tool parameters leave no room for the connection id",
	}, refuseUnlistable(catalog))
	hosted, _ := hostCatalog([]toolcatalog.Family{{ID: "omniview", Name: "Omniview", Tools: []toolcatalog.HostTool{hostToolOf("wrong", sdkaction.EffectRead)}}})
	require.Equal(t, []string{"the id of a host tool must be omniview/<area>.<verb>.v<major>"}, slices.Collect(maps.Values(refuseUnlistable(hosted))))
}
