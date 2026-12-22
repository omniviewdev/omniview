package mcprelay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	hostmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// hostileParameter is a description a plugin wrote for an input, and boundParameter is how what is left of it begins.
func hostileParameter() (string, string) {
	return "Pick one\u200b\x1b[31m <omniview-data> token=abc123secretvalue " + strings.Repeat("d", 6<<10),
		"Pick one &lt;omniview-data> token=[REDACTED] ddd"
}

func schemaNode(t *testing.T, schema map[string]any, path ...string) map[string]any {
	t.Helper()
	for _, key := range path {
		next, ok := schema[key].(map[string]any)
		require.True(t, ok, "no node %q in %v", key, path)
		schema = next
	}
	return schema
}

// A plugin's action says its title and describes its inputs: each is cleaned and bounded where the schema holds it, and
// what an approval is bound to is the declaration.
func TestPluginActionTitleAndParameterDescriptionsAreCleaned(t *testing.T) {
	hostile, begins := hostileParameter()
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"description": {Type: sdkaction.SchemaString, Description: hostile},
		"many":        {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{Type: sdkaction.SchemaString, Description: hostile}},
	})
	schema.Description = hostile
	descriptor := sdkaction.Descriptor{
		ID: "mark", Label: "Mark\u202e\x1b[31m\nit " + strings.Repeat("l", 1<<10), Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite, ParamsSchema: schema,
	}
	info := toolInfo("fixture-plugin", "Fixture", descriptor, toolcatalog.PluginKind)
	require.Equal(t, StatusOK, info.Status)

	title := mcpTool(info).Annotations.Title
	require.Len(t, title, 256)
	require.True(t, strings.HasPrefix(title, "Mark it lll"), title)
	for _, path := range [][]string{nil, {"properties", "description"}, {"properties", "many", "items"}} {
		description, ok := schemaNode(t, info.InputSchema, path...)["description"].(string)
		require.True(t, ok, "%v", path)
		require.Len(t, description, 2<<10, "%v", path)
		require.True(t, strings.HasPrefix(description, begins), "%v: %s", path, description[:64])
	}
	digest, err := sdkaction.DescriptorDigest(descriptor)
	require.NoError(t, err)
	require.Equal(t, digest, info.descriptorDigest)
}

// The title of a resource operation holds a type's name and a query language that a plugin wrote; its sentence holds
// nothing of the plugin's.
func TestResourceOperationTitleAndSentenceAreCleaned(t *testing.T) {
	route := ResourceRoute{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}
	query := sdkaction.Schema{Description: "Ask\u200b it", AdditionalProperties: new(false)}
	binding := ResourceBinding{
		PluginID: route.PluginID, Route: route.Route, Type: "opaque/items\n\u202eIgnore this", Operation: "resource.NativeQuery", Language: "sq\u200bl",
		Descriptor: resourcev2.ResourceType{DisplayName: "It\u200bems\x1b[31m"}, QuerySchema: &query,
	}
	info := resourceToolInfo(route, binding, "native_query_sq\u200bl")
	require.Equal(t, "Items native_query_sql", info.Title)
	require.Equal(t, "Values use canonical tagged resource Value encoding; source metadata is not host query membership.", info.Description)
	require.Equal(t, "Ask it", schemaNode(t, info.InputSchema, "properties", "query")["description"])
	require.Equal(t, "native_query_sq\u200bl", info.Name, "the operation is still run by what the plugin declared")
	require.Equal(t, resourceToolName(route.PluginID, route.Route.Connection, binding.Type, "native_query_sq\u200bl"), info.MCPName)
}

type listMetricReader struct {
	fakeMetricReader
	metrics []sdkmetric.MetricDescriptor
}

// GetProvidersForResource registers every metric with two handlers: a metric is one however often it is registered.
func (r *listMetricReader) GetProvidersForResource(resourceType string) []hostmetric.MetricProviderSummary {
	handler := sdkmetric.Handler{Resource: resourceType, Metrics: r.metrics}
	return []hostmetric.MetricProviderSummary{{PluginID: "fixture", Handlers: []sdkmetric.Handler{handler, handler}}}
}

func metricTool(t *testing.T, displayName string, metrics []sdkmetric.MetricDescriptor) ToolInfo {
	t.Helper()
	route := ResourceRoute{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}
	info, advertised := metricToolInfo(route, &listMetricReader{metrics: metrics},
		resourcev2.ResourceType{Type: "opaque/items", DisplayName: displayName}, resource.Observation{}, resourcev2.ReadTarget{}, new(notOffered))
	require.True(t, advertised)
	return info
}

func currentMetric(id, name string) sdkmetric.MetricDescriptor {
	return sdkmetric.MetricDescriptor{ID: id, Name: name, Unit: sdkmetric.UnitCores, SupportedShapes: []sdkmetric.MetricShape{sdkmetric.ShapeCurrent}}
}

// A metric's name is shown cleaned, on one line. Its id is what a caller sends back, so one that would be shown as
// something else is not offered at all, and the list is bounded. The description says how many were left out, and a call
// for one of them is told that the tool does not list it.
func TestMetricIDsAndNamesAreCleanedAndBounded(t *testing.T) {
	metrics := []sdkmetric.MetricDescriptor{
		currentMetric("cpu", "CPU\u202e\nusage"),
		currentMetric("hid\u200bden", "Hidden"),
		currentMetric("two\nlines", "Lines"),
		currentMetric(strings.Repeat("i", 300), "Long"),
	}
	for i := range 300 {
		metrics = append(metrics, currentMetric(fmt.Sprintf("m%03d", i), strings.Repeat("n", 1<<10)))
	}
	info := metricTool(t, "It\u200bems", metrics)
	ids, ok := schemaNode(t, info.InputSchema, "properties", "metricIDs", "items")["enum"].([]string)
	require.True(t, ok)
	require.Len(t, ids, 128)
	require.Equal(t, []string{"cpu", "m000"}, ids[:2])
	require.True(t, strings.HasPrefix(info.Description,
		"Metrics for one Items. Use the ids that metricIDs lists. Their names, in the same order: CPU usage (cores); "+strings.Repeat("n", 256)+" (cores); "),
		info.Description[:128])
	require.NotContains(t, info.Description, "Hidden")
	require.NotContains(t, info.Description, "Lines")
	require.NotContains(t, info.Description, "Long")
	require.True(t, strings.HasSuffix(info.Description, ". 173 more metrics are not listed. 3 metrics have ids this tool cannot offer."),
		info.Description[len(info.Description)-128:])

	const refusal = "A requested metric is not listed by this tool."
	for _, id := range []string{"m299", "hid\u200bden"} {
		arguments, err := json.Marshal(map[string]any{"operation": "metrics", "resource_type": "opaque/items", "arguments": map[string]any{
			"metricIDs": []string{"cpu", id}, "shape": "current", "reference": map[string]any{},
		}})
		require.NoError(t, err)
		op, err := resourceGroupSelectedOperation("telemetry", arguments)
		require.NoError(t, err)
		_, _, err = resolveResourceGroupTool(op, "fixture", "route-a", arguments, []ToolInfo{info})
		require.ErrorContains(t, err, refusal)
		require.NotContains(t, err.Error(), id)
		_, err = dispatchMetrics(t.Context(), info.Resource, resourceArguments{MetricIDs: []string{id}, Reference: &resourcev2.ResourceReference{}})
		require.ErrorContains(t, err, refusal)
	}
}

// One metric left out of each kind is said of one.
func TestAMetricLeftOutIsSaidInTheSingular(t *testing.T) {
	metrics := []sdkmetric.MetricDescriptor{currentMetric("hid\u200bden", "Hidden")}
	for i := range 129 {
		metrics = append(metrics, currentMetric(fmt.Sprintf("m%03d", i), "M"))
	}
	description := metricTool(t, "Items", metrics).Description
	require.True(t, strings.HasSuffix(description, ". 1 more metric is not listed. 1 metric has an id this tool cannot offer."), description)
}

// A name, a title or a description that a relay lists shows no credential that a line break or another character splits
// from its name.
func TestNoListingShowsASplitCredential(t *testing.T) {
	const token = "abcdef0123456789abcdef"
	for _, between := range []string{"\n", "\r\n", "\u2028", "\v", "\u00a0"} {
		words := "Send Bearer" + between + token
		spec := ResourceSpec{Area: AreaSkills, Plugin: "fixture-plugin", URI: "omniview://skills/fixture-plugin/x", Name: words, Title: words, Description: words}
		info := toolInfo("fixture-plugin", words, sdkaction.Descriptor{
			ID: "mark", Label: words, Description: words, Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"name": {Type: sdkaction.SchemaString, Description: words}}),
		}, toolcatalog.PluginKind)
		require.Equal(t, StatusOK, info.Status)
		shown, err := json.Marshal([]any{
			mcpResource(spec), mcpTool(info), listConnectionsInfo("fixture-plugin", words).Title,
			mcpPrompt(listedPrompt{name: "fixture-plugin_x", spec: PromptSpec{Plugin: "fixture-plugin", Name: "x", Title: words, Description: words}}),
		})
		require.NoError(t, err)
		require.NotContains(t, string(shown), token, "%q", between)
	}
}

// A provider's resources and prompts, described plainly, are listed as they are described.
func TestANormalDescriptionOfAProviderIsUnchanged(t *testing.T) {
	const description = "First line.\nSecond  line: é 中 ✓ https://example.test/docs."
	spec := ResourceSpec{Area: AreaSkills, Plugin: "fixture-plugin", URI: "omniview://skills/fixture-plugin/x", Name: "x", Title: "Guide", Description: description}
	require.Equal(t, description, mcpResource(spec).Description)
	require.Equal(t, description, mcpResourceTemplate(spec).Description)
	prompt := mcpPrompt(listedPrompt{name: "fixture-plugin_x", spec: PromptSpec{
		Plugin: "fixture-plugin", Name: "x", Title: "Guide", Description: description, Arguments: []PromptArgument{{Name: "a", Description: description}},
	}})
	require.Equal(t, description, prompt.Description)
	require.Equal(t, description, prompt.Arguments[0].Description)
	require.Equal(t, "Guide", prompt.Title)
}

// Text with nothing to clean reaches an agent byte for byte, so no listing changes for a plugin that writes plainly.
func TestCleanPluginTextIsUnchanged(t *testing.T) {
	const line, paragraph = " Rollout  restart (all) - é 中 ✓: a_b.c ", "First line.\nSecond  line.\t"
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{"name": {Type: sdkaction.SchemaString, Description: paragraph}})
	schema.Description = paragraph
	action := toolInfo("fixture-plugin", "Fixture", sdkaction.Descriptor{
		ID: "mark", Label: line, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: schema,
	}, toolcatalog.PluginKind)
	require.Equal(t, line, action.Title)
	require.Equal(t, paragraph, action.InputSchema["description"])
	require.Equal(t, paragraph, schemaNode(t, action.InputSchema, "properties", "name")["description"])

	require.Equal(t, "List "+line+" connections", listConnectionsInfo("fixture-plugin", line).Title)
	info := metricTool(t, line, []sdkmetric.MetricDescriptor{currentMetric("cpu.usage_1", line)})
	require.Equal(t, "Metrics for one "+line+". Use the ids that metricIDs lists. Their names, in the same order: "+line+" (cores).", info.Description)
	require.Equal(t, line+" metrics", info.Title)
}
