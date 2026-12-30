package mcprelay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// selectorSource declares, beside what the generated source does, types and query languages that no caller could name as
// they would be shown.
type selectorSource struct{ *generatedNativeSource }

func (s selectorSource) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := s.generatedNativeSource.Catalog(ctx, request)
	if err != nil {
		return catalog, err
	}
	items := catalog.Types[0]
	hidden, keyed := items, items
	hidden.Type = "opaque/items\u200b"
	keyed.Type, keyed.IdentityDimensions = "opaque/keyed", []resourcev2.Dimension{{Name: "na\x1bme"}}
	items.NativeQueries = append(items.NativeQueries,
		resourcev2.NativeQueryDescriptor{Language: "fixture.hid\u200bden.v1", InputSchema: sdkaction.Schema{}},
		resourcev2.NativeQueryDescriptor{Language: "fixture.other.v1", InputSchema: sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"se\u202elector": {Type: sdkaction.SchemaString}},
		}})
	catalog.Types = []resourcev2.ResourceType{items, hidden, keyed}
	return catalog, nil
}

func selectorAction(id string, properties map[string]sdkaction.SchemaProperty) sdkaction.Descriptor {
	return sdkaction.Descriptor{ID: id, Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(properties)}
}

// selectorController serves what provider makes of a generated source that declares these actions, as the plugin fixture.
func selectorController(
	t *testing.T, provider func(*generatedNativeSource) any, declared ...sdkaction.Descriptor,
) (resource.Controller, *generatedNativeSource) {
	t.Helper()
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	source := &generatedNativeSource{epoch: epoch, revision: "one", actions: true, actionDescriptors: declared}
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore,
		invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{},
		plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider(source)}})))
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("fixture", config.PluginMeta{}))
		service, ok := ctrl.(interface{ ServiceShutdown() error })
		require.True(t, ok)
		require.NoError(t, service.ServiceShutdown())
	})
	return ctrl, source
}

// An identifier is what a caller sends back to run a thing, so one that cannot be shown as it is, is not offered: it is
// never rewritten, a call cannot reach it, and the catalog says how many were left out without saying which.
func TestAnIdentifierThatCannotBeShownAsItIsIsNotOffered(t *testing.T) {
	amount := map[string]sdkaction.SchemaProperty{"amount": {Type: sdkaction.SchemaInteger}}
	ctrl, source := selectorController(t, func(source *generatedNativeSource) any { return selectorSource{source} },
		selectorAction("calculate", amount),
		selectorAction("calc\u200bulate", amount),
		selectorAction("property", map[string]sdkaction.SchemaProperty{"am\x00ount": {Type: sdkaction.SchemaInteger}}),
		selectorAction("value", map[string]sdkaction.SchemaProperty{"unit": {Type: sdkaction.SchemaString, Enum: []string{"a\tb"}}}),
	)

	// Every metric of the type has an id that cannot be shown, so there is no metrics entry to say it: the catalog does.
	relay := &Relay{connections: ctrl, authority: openAuthority(), metrics: &listMetricReader{metrics: []sdkmetric.MetricDescriptor{
		currentMetric("hid\u200bden", "Hidden"), currentMetric("two\nlines", "Lines"),
	}}}
	tool := actionBaselineDiscoverTool(t, resourceGroupTools("fixture", "fixture"))
	call := func(arguments string) *mcp.CallToolResult {
		// The largest reply a person can set, so that the catalog is whole.
		ctx := agentout.WithResponseBytes(invocation.HostContext(t.Context()), agentout.MaxResponseBytes)
		result, failed := relay.dispatchResourceGroup(ctx, tool, &sdktypes.Connection{ID: "route-a"}, []byte(arguments))
		require.NoError(t, failed)
		return result
	}
	result := call(`{"operation":"catalog","arguments":{}}`)
	listed, _ := actionBaselineDecodeCatalog(t, result)
	var types, actions, languages []string
	for _, item := range listed {
		types = append(types, item.ResourceType)
		if item.Action != "" {
			actions = append(actions, item.Action)
		}
		if item.Language != "" {
			languages = append(languages, item.Language)
		}
	}
	require.NotContains(t, types, "opaque/keyed")
	require.NotContains(t, types, "opaque/items\u200b")
	require.Equal(t, []string{"calculate"}, actions)
	require.Equal(t, []string{"fixture.filter.v1"}, languages)
	var answer struct {
		NotOffered map[string]int `json:"notOffered"`
	}
	require.NoError(t, json.Unmarshal(structuredOf(t, result), &answer))
	require.Equal(t, map[string]int{"resourceTypes": 2, "actions": 3, "queryLanguages": 2, "metrics": 2}, answer.NotOffered)

	tool = resourceGroupTools("fixture", "fixture")[3]
	require.Equal(t, resourceActionGroup, tool.Group)
	for name, arguments := range map[string]string{
		"the action":   `{"operation":"action","resource_type":"opaque/items","action":"calc\u200bulate","arguments":{"input":{"kind":"map","value":{}}}}`,
		"the property": `{"operation":"action","resource_type":"opaque/items","action":"property","arguments":{"input":{"kind":"map","value":{}}}}`,
	} {
		require.True(t, call(arguments).IsError, name)
	}
	require.Zero(t, source.actionCalls)
}

// A connection or plugin action whose input names something that cannot be shown as it is has no tool, and is listed for
// the person as refused.
func TestAPluginActionWithAnInputThatCannotBeShownIsNotOffered(t *testing.T) {
	for name, property := range map[string]map[string]sdkaction.SchemaProperty{
		"a property name": {"na\u200bme": {Type: sdkaction.SchemaString}},
		"a value":         {"name": {Type: sdkaction.SchemaString, Enum: []string{"a\nb"}}},
		"a nested name": {"many": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{
			Type: sdkaction.SchemaObject, Properties: map[string]sdkaction.SchemaProperty{"na\x1bme": {Type: sdkaction.SchemaString}},
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			info := toolInfo("fixture-plugin", "Fixture", sdkaction.Descriptor{
				ID: "mark", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(property),
			}, toolcatalog.PluginKind)
			require.Equal(t, StatusInvalidSchema, info.Status)
		})
	}
}
