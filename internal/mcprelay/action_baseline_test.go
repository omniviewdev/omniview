package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	hostactions "github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	actionBaselinePlugin         = "action-fixture"
	actionBaselineConnection     = "synthetic-cluster"
	actionBaselineTypes          = 20
	actionBaselineActionsPerType = 25
	actionBaselineActions        = actionBaselineTypes * actionBaselineActionsPerType
)

func actionBaselineRoute() ResourceRoute {
	return ResourceRoute{
		PluginID: actionBaselinePlugin, PluginName: actionBaselinePlugin,
		Route: resourcev2.AccessRoute{Connection: actionBaselineConnection},
	}
}

type actionBaselineSource struct {
	catalog         resourcev2.Catalog
	actions         map[string][]sdkaction.Descriptor
	catalogReads    atomic.Uint64
	actionListReads atomic.Uint64
}

func newActionBaselineSource(tb testing.TB) *actionBaselineSource {
	tb.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(tb, err)
	revision, err := resourcev2.BindCatalogRevision(epoch, "one")
	require.NoError(tb, err)
	source := &actionBaselineSource{
		catalog: resourcev2.Catalog{
			Provider: "action-fixture-native", Revision: revision,
			Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
			Types:    make([]resourcev2.ResourceType, actionBaselineTypes),
		},
		actions: make(map[string][]sdkaction.Descriptor, actionBaselineTypes),
	}
	dimensions := []resourcev2.Dimension{{Name: "namespace"}}
	capabilities := []resourcev2.Capability{{
		Operation: resourcev2.OperationAction,
		Scope:     resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}},
	}}
	params := &sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{"reason": {Type: sdkaction.SchemaString}},
		Required:   []string{"reason"},
	}
	for i := range source.catalog.Types {
		resourceType := fmt.Sprintf("fixture.example/v1/workloads-%02d", i)
		source.catalog.Types[i] = resourcev2.ResourceType{
			Type: resourceType, DisplayName: fmt.Sprintf("Workloads %02d", i),
			IdentityDimensions: dimensions, QueryDimensions: dimensions,
			Representations:       []resourcev2.Representation{{ID: "native", Revision: "one"}},
			DefaultRepresentation: "native", ModelRepresentation: "native", Capabilities: capabilities,
		}
		actions := make([]sdkaction.Descriptor, actionBaselineActionsPerType)
		for j := range actions {
			actions[j] = sdkaction.Descriptor{
				ID: "restart-" + strconv.Itoa(i*actionBaselineActionsPerType+j), Label: "Restart",
				Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, ParamsSchema: params,
			}
		}
		source.actions[resourceType] = actions
	}
	return source
}

func (s *actionBaselineSource) Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	s.catalogReads.Add(1)
	return s.catalog, nil
}

func (s *actionBaselineSource) GetActions(_ context.Context, _ resourcev2.AccessRoute, resourceType string) ([]sdkaction.Descriptor, error) {
	s.actionListReads.Add(1)
	return s.actions[resourceType], nil
}

func (s *actionBaselineSource) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	return preparedFeatures(ctx, struct {
		*actionBaselineSource
		noFeatures
	}{actionBaselineSource: s})
}

func (*actionBaselineSource) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	panic("a listing ran an action")
}

func actionBaselineController(tb testing.TB, source *actionBaselineSource) resource.Controller {
	tb.Helper()
	state := appstate.NewTestService(tb)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, boundary)
	ctrl.Run(context.Background())
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": source}})
	require.NoError(tb, ctrl.OnPluginStart(actionBaselinePlugin, config.PluginMeta{}, backend))
	tb.Cleanup(func() {
		require.NoError(tb, ctrl.OnPluginStop(actionBaselinePlugin, config.PluginMeta{}))
		shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
		require.True(tb, ok, "resource controller does not support shutdown")
		require.NoError(tb, shutdown.ServiceShutdown())
	})
	return ctrl
}

func actionBaselineObserver(tb testing.TB, ctrl resource.Controller) catalogObserver {
	tb.Helper()
	observer, ok := ctrl.(catalogObserver)
	require.True(tb, ok, "resource controller does not support catalog observation")
	return observer
}

// The frozen service supplies already acquired metadata to the real projection.
// No controller, source, policy, or transport work is timed on this path.
type actionBaselineSnapshot struct {
	resource.Service
	catalog  resourcev2.Catalog
	features resourcev2.FeatureSet
	targets  map[string]resourcev2.ReadTarget
	actions  map[string][]sdkaction.Descriptor
}

func (s *actionBaselineSnapshot) ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return s.catalog, resource.Observation{}, nil
}

func (s *actionBaselineSnapshot) Features(context.Context, string) (resourcev2.FeatureSet, error) {
	return s.features, nil
}

func (s *actionBaselineSnapshot) ResolveToolTarget(_ context.Context, _ string, _ resourcev2.AccessRoute, resourceType string) (resourcev2.ReadTarget, error) {
	return s.targets[resourceType], nil
}

func (s *actionBaselineSnapshot) ObserveActions(_ context.Context, _ string, _ resourcev2.AccessRoute, resourceType string) ([]sdkaction.Descriptor, hostactions.ActionObservation, error) {
	return s.actions[resourceType], hostactions.ActionObservation{}, nil
}

func (s *actionBaselineSnapshot) ListTypeActions(_ context.Context, _ string, _ resourcev2.AccessRoute, resourceType string) ([]sdkaction.Descriptor, error) {
	return s.actions[resourceType], nil
}

func BenchmarkActionBaselineMCPProjection(b *testing.B) {
	benchmarkMCPProjection(b, newActionBaselineSource(b))
}

// BenchmarkMCPProjection measures the complete grouped action projection from
// warm metadata. Discovery, policy, JSON encoding and transport are separate.
// The projection budget is 5 ms for 500 actions.
func BenchmarkMCPProjection(b *testing.B) {
	source := newActionBaselineSource(b)
	route := actionBaselineRoute().Route
	templates := mcpProjectionTemplates()
	for _, typ := range source.catalog.Types {
		list := source.actions[typ.Type]
		for i := range list {
			d := templates[i%len(templates)]
			d.ID += "-" + strconv.Itoa(i/len(templates))
			list[i] = d
		}
		require.NoError(b, resourcev2.ValidateActionCatalogResponse(route, typ.Type, list))
	}
	benchmarkMCPProjection(b, source)
}

func mcpProjectionTemplates() []sdkaction.Descriptor {
	return []sdkaction.Descriptor{
		{
			ID: "inspect", Label: "Inspect", Description: "Check rollout status on the selected workload.",
			Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Idempotent: true,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"includeConditions": {Type: sdkaction.SchemaBoolean},
			}),
		},
		{
			ID: "scale", Label: "Scale", Description: "Set the replica count for the selected workload.",
			Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"replicas": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("0"), Maximum: sdkaction.Number("128")},
				"reason":   {Type: sdkaction.SchemaString, MinLength: new(uint64(2))},
			}, "replicas"),
		},
		{
			ID: "refresh", Label: "Refresh", Description: "Refresh workloads within the selected namespace scope.",
			Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"selector": {Type: sdkaction.SchemaObject, AdditionalProperties: new(false), Properties: map[string]sdkaction.SchemaProperty{
					"mode":   {Type: sdkaction.SchemaString, Enum: []string{"any", "all"}},
					"labels": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{Type: sdkaction.SchemaString}},
				}},
			}),
		},
		{
			ID: "purge", Label: "Purge", Description: "Remove the selected workload's archived revisions.",
			Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectDestructive,
			Confirmation: &sdkaction.Confirmation{Title: "Purge revisions for {name}", Message: "Archived revisions cannot be recovered.", Label: "Purge"},
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"retention": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("1"), Maximum: sdkaction.Number("20")},
			}, "retention"),
		},
		{
			ID: "compare", Label: "Compare", Description: "Compare deployment history in the selected namespaces.",
			Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, Idempotent: true,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"revisions": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{Type: sdkaction.SchemaString, MinLength: new(uint64(1))}},
			}, "revisions"),
		},
	}
}

func benchmarkMCPProjection(b *testing.B, source *actionBaselineSource) {
	ctx := invocation.HostContext(b.Context())
	route := actionBaselineRoute()
	ctrl := actionBaselineController(b, source)
	observer := actionBaselineObserver(b, ctrl)
	catalog, observation, err := observer.ObserveCatalog(ctx, route.PluginID, route.Route)
	require.NoError(b, err)
	features, err := ctrl.Features(ctx, route.PluginID)
	require.NoError(b, err)
	snapshot := &actionBaselineSnapshot{
		catalog: catalog, features: features, actions: source.actions,
		targets: make(map[string]resourcev2.ReadTarget, len(catalog.Types)),
	}
	retained := observation.DiscoveryContext(ctx)
	for _, descriptor := range catalog.Types {
		target, resolveErr := observer.ResolveToolTarget(retained, route.PluginID, route.Route, descriptor.Type)
		require.NoError(b, resolveErr)
		snapshot.targets[descriptor.Type] = target
	}
	routes := []ResourceRoute{route}
	var projected []resourceGroupDescriptor
	b.ReportAllocs()
	for b.Loop() {
		projection, buildErr := BuildResourceCatalog(ctx, snapshot, routes)
		if buildErr != nil {
			b.Fatal(buildErr)
		}
		finalizeCatalog(projection)
		projected = resourceGroupCatalogDescriptors(route.PluginID, projection)
	}
	require.Len(b, projected, actionBaselineActions)
	b.ReportMetric(float64(len(projected)), "actions/op")
}

func actionBaselineGroupList(relay *Relay, configured map[string][]string) []ToolInfo {
	catalog := withListConnections(relay.resourceGroupCatalog(configured))
	finalizeCatalog(catalog)
	return catalog
}

func actionBaselineDiscoverTool(tb testing.TB, catalog []ToolInfo) ToolInfo {
	tb.Helper()
	for _, tool := range catalog {
		if tool.Group == "discover" {
			return tool
		}
	}
	tb.Fatal("missing resource discovery tool")
	return ToolInfo{}
}

func actionBaselineDecodeCatalog(tb testing.TB, result *mcp.CallToolResult) ([]resourceGroupDescriptor, int) {
	tb.Helper()
	require.NotNil(tb, result)
	require.False(tb, result.IsError, "%v", result.Content)
	var catalog struct {
		Tools []resourceGroupDescriptor `json:"tools"`
	}
	payload, ok := result.StructuredContent.(json.RawMessage)
	require.True(tb, ok, "catalog payload type %T", result.StructuredContent)
	require.NoError(tb, json.Unmarshal(payload, &catalog))
	return catalog.Tools, len(payload)
}

// actionBaselineCatalogCut is the notice of a catalog answer that left tools out, or nil for one that is whole.
func actionBaselineCatalogCut(tb testing.TB, result *mcp.CallToolResult) *cutNotice {
	tb.Helper()
	var catalog struct {
		Cut *cutNotice `json:"cut"`
	}
	payload, ok := result.StructuredContent.(json.RawMessage)
	require.True(tb, ok, "catalog payload type %T", result.StructuredContent)
	require.NoError(tb, json.Unmarshal(payload, &catalog))
	return catalog.Cut
}

func BenchmarkActionBaselineGroupedDiscovery(b *testing.B) {
	configured := map[string][]string{actionBaselinePlugin: {actionBaselineConnection}}
	b.Run("ToolList", func(b *testing.B) {
		// Configured profile only: no live resource discovery or policy publication.
		relay := &Relay{}
		var catalog []ToolInfo
		b.ReportAllocs()
		for b.Loop() {
			catalog = actionBaselineGroupList(relay, configured)
		}
		require.Len(b, catalog, 6)
		b.ReportMetric(float64(len(catalog)), "tools/op")
	})
	b.Run("Catalog", func(b *testing.B) {
		// Warm host controller; each grouped call acquires a live synthetic catalog
		// and encodes its response. The provider has no connection lifecycle,
		// and no network, MCP transport, or relay policy runs here.
		source := newActionBaselineSource(b)
		relay := &Relay{connections: actionBaselineController(b, source), authority: openAuthority()}
		tool := actionBaselineDiscoverTool(b, actionBaselineGroupList(relay, configured))
		connection := &sdktypes.Connection{ID: actionBaselineConnection}
		args := []byte(`{"operation":"catalog","arguments":{}}`)
		// The reply is what an agent gets at the most that a person can allow: the catalog is cut to it.
		ctx := agentout.WithResponseBytes(invocation.HostContext(b.Context()), agentout.MaxResponseBytes)
		result, err := relay.dispatchResourceGroup(ctx, tool, connection, args)
		require.NoError(b, err)
		require.False(b, result.IsError, "%v", result.Content)
		catalogBefore, actionsBefore := source.catalogReads.Load(), source.actionListReads.Load()
		b.ReportAllocs()
		for b.Loop() {
			result, err = relay.dispatchResourceGroup(ctx, tool, connection, args)
			if err != nil || result.IsError {
				b.Fatalf("grouped catalog: result %v, error %v", result, err)
			}
		}
		catalog, responseBytes := actionBaselineDecodeCatalog(b, result)
		require.NotEmpty(b, catalog)
		require.LessOrEqual(b, len(catalog), actionBaselineActions)
		b.ReportMetric(float64(len(catalog)), "actions/op")
		b.ReportMetric(float64(responseBytes), "response-B/op")
		b.ReportMetric(float64(source.catalogReads.Load()-catalogBefore)/float64(b.N), "catalog-reads/op")
		b.ReportMetric(float64(source.actionListReads.Load()-actionsBefore)/float64(b.N), "action-list-reads/op")
	})
}

// BenchmarkActionBaselineListedBytes measures what tools/list sends for one
// plugin with a configured connection: each tool as a client receives it,
// encoded as JSON. The tool catalog plan's listed-bytes budget is judged against
// listed-grouped-B/plugin (the five grouped resource tools) and listed-B/plugin
// (those and list_connections). It is read by hand and is not a nightly row.
func BenchmarkActionBaselineListedBytes(b *testing.B) {
	relay := &Relay{}
	catalog := actionBaselineGroupList(relay, map[string][]string{actionBaselinePlugin: {actionBaselineConnection}})
	require.Len(b, catalog, 6)
	var listed, grouped int
	b.ReportAllocs()
	for b.Loop() {
		listed, grouped = 0, 0
		for _, tool := range catalog {
			encoded, err := json.Marshal(mcpTool(tool))
			if err != nil {
				b.Fatal(err)
			}
			listed += len(encoded)
			if tool.Group != "" {
				grouped += len(encoded)
			}
		}
	}
	b.ReportMetric(float64(listed), "listed-B/plugin")
	b.ReportMetric(float64(grouped), "listed-grouped-B/plugin")
}

func TestActionBaselineGroupedDiscovery(t *testing.T) {
	ctx := invocation.HostContext(t.Context())
	route := actionBaselineRoute()
	source := newActionBaselineSource(t)
	firstType := source.catalog.Types[0].Type
	read := &source.actions[firstType][0]
	read.Effect = sdkaction.EffectRead
	stream := *read
	stream.ID, stream.Streaming = "restart-stream", true
	source.actions[firstType] = append(source.actions[firstType], stream)
	ctrl := actionBaselineController(t, source)
	relay := &Relay{connections: ctrl, authority: openAuthority()}
	groups := actionBaselineGroupList(relay, map[string][]string{route.PluginID: {route.Route.Connection}})
	var names []string
	for _, tool := range groups {
		names = append(names, tool.MCPName)
		if tool.Group == "action" {
			annotations := mcpTool(tool).Annotations
			require.False(t, annotations.ReadOnlyHint, "the group includes both reads and writes")
			require.False(t, annotations.IdempotentHint)
			require.Equal(t, new(true), annotations.DestructiveHint)
		}
	}
	require.ElementsMatch(t, []string{
		"action-fixture_list_connections", "action-fixture_resource_discover", "action-fixture_resource_read",
		"action-fixture_resource_write", "action-fixture_resource_action", "action-fixture_resource_telemetry",
	}, names)

	tool := actionBaselineDiscoverTool(t, groups)
	connection := &sdktypes.Connection{ID: route.Route.Connection}
	// The catalog is the largest answer there is: even at the most that a person can allow, 500 actions do not fit one reply. A call that
	// names a resource type gets that type's tools first, whole, so the types asked for one by one are the whole catalog.
	largest := agentout.WithResponseBytes(ctx, agentout.MaxResponseBytes)
	result, err := relay.dispatchResourceGroup(largest, tool, connection, []byte(`{"operation":"catalog","arguments":{}}`))
	require.NoError(t, err)
	listed, _ := actionBaselineDecodeCatalog(t, result)
	cut := actionBaselineCatalogCut(t, result)
	require.NotNil(t, cut, "500 actions are more than the most a reply holds")
	require.True(t, cut.Truncated)
	require.Equal(t, actionBaselineActions-len(listed), cut.Omitted)
	require.Equal(t, agentout.MaxResponseBytes, cut.Budget.ResponseBytes)
	var catalog []resourceGroupDescriptor
	for _, descriptor := range source.catalog.Types {
		result, err = relay.dispatchResourceGroup(largest, tool, connection,
			[]byte(`{"operation":"catalog","resource_type":`+strconv.Quote(descriptor.Type)+`,"arguments":{}}`))
		require.NoError(t, err)
		answer, _ := actionBaselineDecodeCatalog(t, result)
		var ofType int
		for _, item := range answer {
			if item.ResourceType != descriptor.Type {
				break
			}
			ofType++
		}
		require.Equal(t, actionBaselineActionsPerType, ofType, "the tools of the requested type come first and whole")
		catalog = append(catalog, answer[:ofType]...)
	}
	require.Len(t, catalog, actionBaselineActions)
	want := make(map[string]string, actionBaselineActions)
	for resourceType, actions := range source.actions {
		for _, action := range actions {
			if !action.Streaming {
				want[action.ID] = resourceType
			}
		}
	}
	for _, item := range catalog {
		require.Equal(t, "action-fixture_resource_action", item.Name)
		require.Equal(t, "action", item.Operation)
		require.NotEqual(t, stream.ID, item.Action)
		require.Contains(t, want, item.Action, "unexpected or duplicate action")
		require.Equal(t, want[item.Action], item.ResourceType)
		require.Equal(t, read.ID == item.Action, item.ReadOnly, "the exact action has its own hint")
		delete(want, item.Action)
	}

	// Treat the emitted argument schema as a client would: validate a namespaced
	// instance reference and tagged input, then omit its required reason.
	sample := catalog[0]
	target, err := actionBaselineObserver(t, ctrl).ResolveToolTarget(ctx, route.PluginID, route.Route, sample.ResourceType)
	require.NoError(t, err)
	encoded, err := json.Marshal(sample.InputSchema)
	require.NoError(t, err)
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &schema))
	resolved, err := schema.Resolve(nil)
	require.NoError(t, err)
	params := map[string]any{"reason": map[string]any{"kind": "string", "value": "routine maintenance"}}
	args := map[string]any{
		"connection_id": route.Route.Connection,
		"reference": map[string]any{"address": map[string]any{
			"provider": target.Provider, "authority": target.Authority, "type": target.Type,
			"id": "example", "scope": []any{map[string]any{"dimension": "namespace", "value": "demo"}},
		}, "incarnation": "observed-uid"},
		"input": map[string]any{"kind": "map", "value": params},
	}
	require.NoError(t, resolved.Validate(args))
	delete(params, "reason")
	require.Error(t, resolved.Validate(args))
}

// openAuthority is the authority of a relay that is on, with every tool.
func openAuthority() *Authority {
	cfg := DefaultConfig("baseline")
	cfg.Enabled, cfg.Global.Preset = true, hostactions.PresetAll
	authority := NewAuthority()
	authority.UpdatePolicy(cfg)
	return authority
}
