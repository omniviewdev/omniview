package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// credentialWords are identifiers that read like credentials and are not: what a caller sends back to name a thing.
func credentialWords() []string { return []string{"secret:read", "token=a", "password"} }

// credentialSource declares a type and a query language whose ids read like credentials.
type credentialSource struct{ *generatedNativeSource }

func (s credentialSource) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := s.generatedNativeSource.Catalog(ctx, request)
	if err != nil {
		return catalog, err
	}
	vault := catalog.Types[0]
	vault.Type = "vault::secret::kv"
	vault.NativeQueries = []resourcev2.NativeQueryDescriptor{{Language: "fixture.token:v1", InputSchema: sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{"password": {Type: sdkaction.SchemaString, Enum: credentialWords()}},
	}}}
	catalog.Types = []resourcev2.ResourceType{vault}
	return catalog, nil
}

// An identifier is not a secret. Each is advertised as it was declared, in both copies of the catalog answer, and the call
// that names it as advertised is the call that reaches it.
func TestAnIdentifierThatReadsLikeACredentialIsAdvertisedAsDeclared(t *testing.T) {
	declared := selectorAction("secret:read", map[string]sdkaction.SchemaProperty{
		"password": {Type: sdkaction.SchemaString},
		"token":    {Type: sdkaction.SchemaString, Enum: credentialWords()},
	})
	ctrl, _ := selectorController(t, func(source *generatedNativeSource) any { return credentialSource{source} }, declared)

	relay := &Relay{connections: ctrl, authority: openAuthority()}
	ctx := agentout.WithResponseBytes(invocation.HostContext(t.Context()), agentout.MaxResponseBytes)
	result, err := relay.dispatchResourceGroup(ctx, resourceGroupTools("fixture", "fixture")[0], &sdktypes.Connection{ID: "route-a"},
		[]byte(`{"operation":"catalog","arguments":{}}`))
	require.NoError(t, err)

	for _, body := range []string{string(structuredOf(t, result)), dataIn(t, blockText(t, result.Content[0]))} {
		var answer struct {
			Tools []resourceGroupDescriptor `json:"tools"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &answer))
		var actions, languages []string
		var schemas strings.Builder
		for _, item := range answer.Tools {
			require.Equal(t, "vault::secret::kv", item.ResourceType)
			if item.Action != "" {
				actions = append(actions, item.Action)
			}
			if item.Language != "" {
				languages = append(languages, item.Language)
			}
			encoded, marshalErr := json.Marshal(item.InputSchema)
			require.NoError(t, marshalErr)
			schemas.Write(encoded)
		}
		require.Equal(t, []string{"secret:read"}, actions)
		require.Equal(t, []string{"fixture.token:v1"}, languages)
		require.Equal(t, 2, strings.Count(schemas.String(), `"enum":["secret:read","token=a","password"]`), "the action's value and the query's")
		require.Contains(t, schemas.String(), `"password":{`)
	}

	tools, err := BuildResourceCatalog(ctx, ctrl, []ResourceRoute{{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
	require.NoError(t, err)
	arguments := []byte(`{"operation":"action","resource_type":"vault::secret::kv","action":"secret:read","arguments":{"input":{"kind":"map","value":{"token":{"kind":"string","value":"secret:read"}}}}}`)
	op, err := resourceGroupSelectedOperation(resourceActionGroup, arguments)
	require.NoError(t, err)
	selected, _, err := resolveResourceGroupTool(op, "fixture", "route-a", arguments, tools)
	require.NoError(t, err)
	require.Equal(t, "secret:read", selected.Resource.Action)

	// A tool of a connection or plugin action is listed with its schema as it was declared.
	listed := toolInfo("fixture-plugin", "Fixture", sdkaction.Descriptor{
		ID: "mark", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: declared.ParamsSchema,
	}, toolcatalog.PluginKind)
	require.Equal(t, StatusOK, listed.Status)
	wire, err := json.Marshal(mcpTool(listed))
	require.NoError(t, err)
	require.Contains(t, string(wire), `"enum":["secret:read","token=a","password"]`)
}

// catalogCopies are the tools of a whole catalog answer of these tools, as each of the two copies of the reply writes them,
// with the bytes of each copy.
func catalogCopies(t *testing.T, connection string, tools ...ToolInfo) ([]resourceGroupDescriptor, []string) {
	t.Helper()
	result, err := catalogResult(sizedContext(agentout.DefaultResponseBytes), "fixture", connection, askCatalog("", ""),
		resourceGroupCatalogDescriptors("fixture", tools))
	require.NoError(t, err)
	bodies := []string{string(structuredOf(t, result)), dataIn(t, blockText(t, result.Content[0]))}
	var entries []resourceGroupDescriptor
	for _, body := range bodies {
		var answer struct {
			Tools []resourceGroupDescriptor `json:"tools"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &answer))
		require.Len(t, answer.Tools, len(tools))
		entries = append(entries, answer.Tools...)
	}
	return entries, bodies
}

// A reply redacts its prose and keeps its identifiers, so prose that named one could say other than the enum or the member
// that holds it. The metrics description names none and points to the enum, and so does the refusal.
func TestTheMetricsProseNamesNoID(t *testing.T) {
	info := metricTool(t, "Items", []sdkmetric.MetricDescriptor{currentMetric("secret:read", "Reads"), currentMetric("cpu", "CPU")})
	entries, bodies := catalogCopies(t, "route-a", info)
	for i, entry := range entries {
		require.Equal(t, []any{"secret:read", "cpu"}, schemaNode(t, entry.InputSchema, "properties", "metricIDs", "items")["enum"])
		require.Equal(t, "Metrics for one Items. Use the ids that metricIDs lists. Their names, in the same order: Reads (cores); CPU (cores).",
			entry.Description)
		require.NotContains(t, bodies[i], "[REDACTED]")
	}

	refused := info.Resource.listsMetrics([]string{"secret:write"})
	require.ErrorContains(t, refused, "A requested metric is not listed by this tool. Use an id that metricIDs lists in its input schema.")
	require.NotContains(t, refused.Error(), "secret")
}

// The same holds of the sentence and the title of a resource operation and of an action that has no label: the entry's
// members say the type, the action and the query language, and the call says the connection.
func TestTheProseOfAResourceOperationNamesNoID(t *testing.T) {
	const encoding = "Values use canonical tagged resource Value encoding"
	route := ResourceRoute{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "vault:secret:prod"}}
	items := resourcev2.ResourceType{DisplayName: "Items"}
	query := resourceToolInfo(route, ResourceBinding{
		PluginID: route.PluginID, Route: route.Route, Type: "vault::secret::kv", Operation: "resource.NativeQuery", Language: "fixture.token:v1",
		Descriptor: items, QuerySchema: &sdkaction.Schema{},
	}, "nativeQuery_fixture.token:v1")
	action := actionToolInfo(route, ResourceBinding{
		PluginID: route.PluginID, Route: route.Route, Type: "vault::secret::kv", Operation: opResourceAction, Action: "secret:read", Descriptor: items,
		ActionDescriptor: &sdkaction.Descriptor{ID: "secret:read", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)},
	}, "action_secret:read")

	entries, bodies := catalogCopies(t, route.Route.Connection, query, action)
	for i := 0; i < len(entries); i += 2 {
		require.Equal(t, "Items nativeQuery", entries[i].Title)
		require.Equal(t, "fixture.token:v1", entries[i].Language)
		require.Equal(t, encoding+"; source metadata is not host query membership.", entries[i].Description)
		require.Equal(t, "Items action", entries[i+1].Title)
		require.Equal(t, "secret:read", entries[i+1].Action)
		require.Equal(t, encoding+".", entries[i+1].Description)
		for _, entry := range entries[i : i+2] {
			require.Equal(t, "vault::secret::kv", entry.ResourceType)
			require.Equal(t, []any{"vault:secret:prod"}, schemaNode(t, entry.InputSchema, "properties", actions.MCPConnectionID)["enum"])
		}
	}
	for _, body := range bodies {
		require.NotContains(t, body, "[REDACTED]")
	}
}

// A cut catalog lists its types and says where the next page goes on: both are identifiers.
func TestACutCatalogKeepsItsTypesAndItsPositionAsDeclared(t *testing.T) {
	descriptors := make([]resourceGroupDescriptor, 400)
	for i := range descriptors {
		descriptors[i] = resourceGroupDescriptor{
			Name: "fixture_resource_action", ResourceType: "vault::secret::kv", Operation: opResourceAction, Action: fmt.Sprintf("secret:read-%03d", i),
			Description: strings.Repeat("d", 200),
		}
	}
	ctx := sizedContext(agentout.MinPersonBytes)
	var answer struct {
		Types []string            `json:"types"`
		Next  string              `json:"next"`
		Tools []compactDescriptor `json:"tools"`
	}
	result, err := catalogResult(ctx, "fixture", "route-a", askCatalog("", ""), descriptors)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(structuredOf(t, result), &answer))
	require.Equal(t, []string{"vault::secret::kv"}, answer.Types)

	result, err = catalogResult(ctx, "fixture", "route-a", askCatalog("vault::secret::kv", ""), descriptors)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(structuredOf(t, result), &answer))
	require.NotEmpty(t, answer.Tools)
	last := answer.Tools[len(answer.Tools)-1]
	require.True(t, strings.HasPrefix(last.Action, "secret:read-"), last.Action)
	require.Equal(t, opResourceAction+":"+last.Action+":", answer.Next)
}

// hiddenConnections lends the generated source two connections beside its own: one whose id holds a hidden character, and
// one whose id reads like a credential.
type hiddenConnections struct{ *lazyCatalogProvider }

func (hiddenConnections) LoadConnections(context.Context) ([]sdktypes.Connection, error) {
	return []sdktypes.Connection{{ID: "route-a", Name: "Plain"}, {ID: "route-a\u200b", Name: "Hidden"}, {ID: "vault:secret:prod", Name: "Worded"}}, nil
}

func (hiddenConnections) GetConnection(_ context.Context, id string) (sdktypes.Connection, error) {
	return sdktypes.Connection{ID: id, Name: "Plain"}, nil
}

// A connection id that cannot be shown as it is, is not offered and cannot be called; the list says how many there are.
func TestAConnectionIDThatCannotBeShownAsItIsIsNotOffered(t *testing.T) {
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{}, nil, func(p *lazyCatalogProvider) any { return hiddenConnections{p} })
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "alpha_list_connections")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "alpha_list_connections", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	structured, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	for _, body := range []string{string(structured), dataIn(t, blockText(t, result.Content[0]))} {
		var answer struct {
			Connections []connectionListing `json:"connections"`
			NotOffered  int                 `json:"notOffered"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &answer))
		ids := make([]string, len(answer.Connections))
		for i := range answer.Connections {
			ids[i] = answer.Connections[i].ID
		}
		require.ElementsMatch(t, []string{"route-a", "vault:secret:prod"}, ids)
		require.Equal(t, 1, answer.NotOffered)
	}

	refused, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "alpha_resource_discover", Arguments: map[string]any{
		"connection_id": "route-a\u200b", "operation": "catalog", "arguments": map[string]any{},
	}})
	require.NoError(t, err)
	require.True(t, refused.IsError)
	require.Contains(t, blockText(t, refused.Content[0]), "unknown connection")
}
