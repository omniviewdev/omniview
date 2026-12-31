package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/stretchr/testify/require"
)

type generatedNativeSource struct {
	epoch, revision           string
	pages, mutations, queries int
	pageSize                  uint32
	scopeDiscovery            bool
	scopeCalls                int
	integerInputs             bool
	actions                   bool
	writes                    bool
	declares                  []resourcev2.WriteDeclaration
	// unprepared leaves prepared dispatch unstated, as a plugin that did not negotiate it.
	unprepared           bool
	unmarked             bool
	history              *resourcev2.HistoryPolicy
	agentValues          resourcev2.AgentValues
	actionDescriptors    []sdkaction.Descriptor
	connectionActions    []sdkaction.Descriptor
	actionDiscoveryError error
	actionCalls          int
	expectedAction       *sdkaction.Descriptor
	validateAction       func(resourcev2.ActionRequest) error
	gets                 bool
	catalogCalls         atomic.Int64 // a held catalog is filled while a call reads it
	typeCount            int
	displayName          string
	system               string
	// typeDescription is what the type says of itself. The relay copies it into no tool.
	typeDescription     string
	onActions           func()
	onMutation          func()
	mutationIncarnation *string
	// facts, when set, is declared as a "tier" fact and returned with every record.
	facts *resourcev2.DerivedFacts
	// body, when set, is the body of each record that is read.
	body *resourcev2.Value
}

func (source *generatedNativeSource) Catalog(_ context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	source.catalogCalls.Add(1)
	revision, err := resourcev2.BindCatalogRevision(source.epoch, source.revision)
	if err != nil {
		return resourcev2.Catalog{}, err
	}
	capabilities := []resourcev2.Capability{{Operation: resourcev2.OperationDelete, Scope: resourcev2.QueryScope{}}}
	if request.Route.Connection == "route-a" {
		capabilities = append(capabilities, resourcev2.Capability{Operation: resourcev2.OperationEnumerate, Scope: resourcev2.QueryScope{}}, resourcev2.Capability{Operation: resourcev2.OperationNativeQuery, Scope: resourcev2.QueryScope{}})
	}
	descriptor := resourcev2.ResourceType{Type: "opaque/items", DisplayName: "Items", IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{}, Representations: []resourcev2.Representation{generatedRepresentation()}, DefaultRepresentation: "native", ModelRepresentation: "native", Capabilities: capabilities}
	if source.displayName != "" {
		descriptor.DisplayName = source.displayName
	}
	if source.system != "" {
		descriptor.NativeAuthorityHint = &resourcev2.NativeAuthorityHint{Scheme: "test", ID: source.system, Continuity: resourcev2.ContinuityConnectionLocal}
	}
	descriptor.Description = source.typeDescription
	descriptor.History = source.history
	descriptor.AgentValues = source.agentValues
	if request.Route.Connection == "route-a" {
		descriptor.NativeQueries = []resourcev2.NativeQueryDescriptor{{Language: "fixture.filter.v1", InputSchema: sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"selector": {Type: sdkaction.SchemaString}}, Required: []string{"selector"}}}}
	}
	if request.Route.Connection == "route-b" {
		descriptor.DefaultRepresentation = ""
		descriptor.ModelRepresentation = ""
	}
	if source.scopeDiscovery {
		descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}, {Name: "unsupported"}}
		for index := range descriptor.Capabilities {
			descriptor.Capabilities[index].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}, {Dimension: "unsupported", Match: resourcev2.ScopeAny}}
		}
	}
	if source.integerInputs && len(descriptor.NativeQueries) > 0 {
		descriptor.NativeQueries[0].InputSchema.Properties["selector"] = sdkaction.SchemaProperty{Type: sdkaction.SchemaInteger}
	}
	if source.gets {
		get := resourcev2.Capability{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}
		descriptor.Capabilities = append(descriptor.Capabilities, get)
	}
	if source.facts != nil {
		descriptor.Facts = []resourcev2.FactField{{Name: "tier", Kind: resourcev2.FactKindString}}
	}
	descriptor.Writes = source.declares
	if source.writes {
		descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationCreate, Scope: resourcev2.QueryScope{}}, resourcev2.Capability{Operation: resourcev2.OperationMutationUpdate, Scope: resourcev2.QueryScope{}})
	}
	if source.actions {
		descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationAction, Scope: resourcev2.QueryScope{}})
	}
	types := []resourcev2.ResourceType{descriptor}
	for index := 1; index < source.typeCount; index++ {
		next := descriptor
		next.Type = fmt.Sprintf("opaque/items-%d", index)
		types = append(types, next)
	}
	return resourcev2.Catalog{Provider: "fixture-native", Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: types}, nil
}
func generatedRepresentation() resourcev2.Representation {
	return resourcev2.Representation{ID: "native", Revision: "one"}
}
func generatedRecord(target resourcev2.ReadTarget, id string) resourcev2.Record {
	return resourcev2.Record{Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: id, Scope: []resourcev2.ScopeEntry{}}}, Body: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"uint": {Kind: "uint64", Uint: "18446744073709551615"}, "int": {Kind: "int64", Int: "-9223372036854775808"}, "time": {Kind: "timestamp", Timestamp: "2026-10-30T12:00:00.123456789Z"}, "zero": {Kind: "double", Double: math.Copysign(0, -1)}}}, Representation: generatedRepresentation(), Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}}
}
func (source *generatedNativeSource) Enumerate(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	source.pages++
	source.pageSize = request.PageSize
	catalog, err := source.Catalog(ctx, resourcev2.CatalogRequest{Route: request.Target.Route})
	if err != nil {
		return resourcev2.SourcePage{}, err
	}
	if err := resourcev2.CheckCatalogRevision(ctx, catalog); err != nil {
		return resourcev2.SourcePage{}, err
	}
	start := 0
	if request.Cursor != nil {
		start, err = strconv.Atoi(*request.Cursor)
		if err != nil {
			return resourcev2.SourcePage{}, err
		}
	}
	end := start + int(request.PageSize)
	if end > 700 {
		end = 700
	}
	records := make([]resourcev2.Record, 0, end-start)
	for index := start; index < end; index++ {
		record := generatedRecord(request.Target, strconv.Itoa(index))
		record.Derived = source.facts
		if source.body != nil {
			record.Body = *source.body
		}
		records = append(records, record)
	}
	var next *string
	if end < 700 {
		value := strconv.Itoa(end)
		next = &value
	}
	revision := "content-one"
	return resourcev2.SourcePage{Records: records, NextCursor: next, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "partial", Paths: []string{}, Reason: "Native source page only."}, Consistency: "bestEffort", SourceRevision: &revision}, nil
}
func (source *generatedNativeSource) Get(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	record := generatedRecord(addressTarget(request.Route, request.Reference.Address), request.Reference.Address.ID)
	record.Derived = source.facts
	if source.body != nil {
		record.Body = *source.body
	}
	return record, nil
}
func addressTarget(route resourcev2.AccessRoute, address resourcev2.ResourceAddress) resourcev2.ReadTarget {
	return resourcev2.ReadTarget{
		Route: route, Provider: address.Provider, Authority: address.Authority, Type: address.Type,
	}
}
func (source *generatedNativeSource) NativeQuery(ctx context.Context, request resourcev2.NativeQueryRequest) (resourcev2.SourcePage, error) {
	source.queries++
	return source.Enumerate(ctx, resourcev2.EnumerateRequest{Target: request.Target, PageSize: request.PageSize, Cursor: request.Cursor})
}
func (source *generatedNativeSource) Mutate(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	source.mutations++
	if source.onMutation != nil {
		source.onMutation()
	}
	record := generatedRecord(addressTarget(request.Route, request.Reference.Address), request.Reference.Address.ID)
	record.Reference.Incarnation = source.mutationIncarnation
	return record, nil
}
func generatedController(t testing.TB) (resource.Controller, *generatedNativeSource) {
	t.Helper()
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	source := &generatedNativeSource{epoch: epoch, revision: "one"}
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": source}})))
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("fixture", config.PluginMeta{}))
		require.NoError(t, ctrl.(interface{ ServiceShutdown() error }).ServiceShutdown())
	})
	return ctrl, source
}
func generatedTools(t *testing.T, ctrl resource.Service) []ToolInfo {
	t.Helper()
	tools, err := BuildResourceCatalog(invocation.HostContext(context.Background()), ctrl, []ResourceRoute{{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}, {PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-b"}}})
	require.NoError(t, err)
	return tools
}
func findGenerated(t testing.TB, tools []ToolInfo, route, operation string) ToolInfo {
	t.Helper()
	for _, tool := range tools {
		if tool.Resource.Route.Connection == route && tool.Resource.Operation == operation {
			return tool
		}
	}
	t.Fatalf("missing %s on %s", operation, route)
	return ToolInfo{}
}

func TestGeneratedResourcesActualAdmissionAndContinuation(t *testing.T) {
	ctrl, source := generatedController(t)
	tools := generatedTools(t, ctrl)
	list := findGenerated(t, tools, "route-a", "resource.Enumerate")
	value, err := DispatchResource(invocation.HostContext(context.Background()), ctrl, list, json.RawMessage(`{"limit":500}`))
	require.NoError(t, err)
	first := value.(ResourceCollection)
	require.Len(t, first.Records, 500)
	require.True(t, first.Truncated)
	require.NotNil(t, first.Continuation)
	require.Equal(t, 2, source.pages)
	require.Equal(t, uint32(256), source.pageSize)
	require.Equal(t, "unknown", first.SourcePages[0].Count.Kind)
	require.Equal(t, "partial", first.SourcePages[0].Coverage.Kind)
	encoded, err := json.Marshal(first.Records[0])
	require.NoError(t, err)
	var record viewdata.HostRecord
	require.NoError(t, json.Unmarshal(encoded, &record))
	require.Equal(t, "18446744073709551615", record.Record.Body.Map["uint"].Uint)
	require.Equal(t, "-9223372036854775808", record.Record.Body.Map["int"].Int)
	require.True(t, math.Signbit(record.Record.Body.Map["zero"].Double))
	require.Equal(t, "2026-10-30T12:00:00.123456789Z", record.Record.Body.Map["time"].Timestamp)
	arguments, err := json.Marshal(map[string]any{"limit": 500, "cursor": *first.Continuation})
	require.NoError(t, err)
	value, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, list, arguments)
	require.NoError(t, err)
	second := value.(ResourceCollection)
	require.Len(t, second.Records, 200)
	require.False(t, second.Truncated)
	require.Nil(t, second.Continuation)
	require.Equal(t, "500", second.Records[0].Record.Reference.Address.ID)
	require.Equal(t, 3, source.pages)
}
func TestGeneratedDeleteOnlyRouteAndStaleAdvertisement(t *testing.T) {
	ctrl, source := generatedController(t)
	tools := generatedTools(t, ctrl)
	deleteTool := findGenerated(t, tools, "route-b", "resource.Mutate")
	for _, tool := range tools {
		if tool.Resource.Route.Connection == "route-b" {
			require.Equal(t, "resource.Mutate", tool.Resource.Operation)
		}
	}
	other := findGenerated(t, tools, "route-a", "resource.Mutate")
	require.NotEqual(t, other.MCPName, deleteTool.MCPName)
	require.NotEqual(t, other.InputSchema, deleteTool.InputSchema)
	reference := generatedRecord(deleteTool.Resource.Target, "real-native-id").Reference
	arguments, err := json.Marshal(map[string]any{"reference": reference, "input": resourcev2.Value{Kind: "null"}})
	require.NoError(t, err)
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, deleteTool, arguments)
	require.NoError(t, err)
	require.Equal(t, 1, source.mutations)
	require.Zero(t, source.pages)
	source.revision = "two"
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, deleteTool, arguments)
	require.Error(t, err)
	require.Equal(t, 1, source.mutations)
}

func TestResolvedDeleteRejectsRetainedCatalogAfterABA(t *testing.T) {
	t.Run("same binding with a new revision", func(t *testing.T) {
		testResolvedDeleteABA(t, func(source *generatedNativeSource) { source.revision = "intervening" })
	})
	t.Run("same revision with new metadata", func(t *testing.T) {
		testResolvedDeleteABA(t, func(source *generatedNativeSource) { source.displayName = "Intervening display name" })
	})
}

func testResolvedDeleteABA(t *testing.T, change func(*generatedNativeSource)) {
	t.Helper()
	ctrl, source := generatedController(t)
	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	const plugin, connection = "fixture", "route-b"
	routes := []ResourceRoute{{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}}}
	catalog, err := BuildResourceCatalog(ctx, ctrl, routes)
	require.NoError(t, err)
	tool := findGenerated(t, catalog, connection, "resource.Mutate")
	reference := generatedRecord(tool.Resource.Target, "real-native-id").Reference
	raw := mustJSON(t, map[string]any{
		"operation": "delete", "resource_type": tool.Resource.Type,
		"arguments": map[string]any{"reference": reference, "input": resourcev2.Value{Kind: "null"}},
	})
	op, err := resourceGroupSelectedOperation("write", raw)
	require.NoError(t, err)
	resolved, args, err := resolveResourceGroupTool(op, plugin, connection, raw, catalog)
	require.NoError(t, err)

	revision, displayName := source.revision, source.displayName
	change(source)
	changed, err := BuildResourceCatalog(ctx, ctrl, routes)
	require.NoError(t, err)
	require.Equal(t, reference.Address.Authority, findGenerated(t, changed, connection, "resource.Mutate").Resource.Target.Authority)
	source.revision, source.displayName = revision, displayName
	catalog, err = BuildResourceCatalog(ctx, ctrl, routes)
	require.NoError(t, err)
	fresh, freshArgs, err := resolveResourceGroupTool(op, plugin, connection, raw, catalog)
	require.NoError(t, err)

	result, err := DispatchResource(ctx, ctrl, resolved, args)
	require.Nil(t, result)
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, "RESET_REQUIRED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, source.mutations)

	_, err = DispatchResource(ctx, ctrl, fresh, freshArgs)
	require.NoError(t, err, "a newly resolved delete still uses the same target")
	require.Equal(t, 1, source.mutations)
}

func TestMutationReplyRetiredAfterDispatchIsUnobserved(t *testing.T) {
	ctrl, source := generatedController(t)
	tool := findGenerated(t, generatedTools(t, ctrl), "route-b", "resource.Mutate")
	reference := generatedRecord(tool.Resource.Target, "real-native-id").Reference
	args := mustJSON(t, map[string]any{"reference": reference, "input": resourcev2.Value{Kind: "null"}})
	nextBinding, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	observer := actionBaselineObserver(t, ctrl)
	host := invocation.HostContext(t.Context())
	source.onMutation = func() {
		source.epoch = nextBinding
		_, _, rebindErr := observer.ObserveCatalog(host, tool.PluginID, tool.Resource.Route)
		require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(rebindErr), "the observation retires the old binding")
	}

	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	result, err := DispatchResource(ctx, ctrl, tool, args)
	require.Nil(t, result)
	require.Equal(t, 1, source.mutations, "the provider ran but its reply was fenced")
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, "RESET_REQUIRED", problem.Code, "the route, not the provider generation, retired")
	require.False(t, problem.NotDispatched)
	var unobserved interface{ ActionOutcomeUnknown() bool }
	require.ErrorAs(t, err, &unobserved)
	require.True(t, unobserved.ActionOutcomeUnknown())
}

func TestGeneratedCursorRejectsChangedTargetQueryAndObservation(t *testing.T) {
	ctrl, source := generatedController(t)
	tools := generatedTools(t, ctrl)
	query := findGenerated(t, tools, "route-a", "resource.NativeQuery")
	value, err := DispatchResource(invocation.HostContext(context.Background()), ctrl, query, json.RawMessage(`{"limit":1,"query":{"kind":"map","value":{"selector":{"kind":"string","value":"first"}}}}`))
	require.NoError(t, err)
	first := value.(ResourceCollection)
	require.NotNil(t, first.Continuation)
	changed, err := json.Marshal(map[string]any{"cursor": *first.Continuation, "query": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"selector": {Kind: "string", String: "second"}}}})
	require.NoError(t, err)
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, query, changed)
	require.Error(t, err)
	require.Equal(t, 1, source.queries)
	original, err := json.Marshal(map[string]any{"cursor": *first.Continuation, "query": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"selector": {Kind: "string", String: "first"}}}})
	require.NoError(t, err)
	source.revision = "changed"
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, query, original)
	require.Error(t, err)
	require.Equal(t, 1, source.queries)
}
func TestResourceTupleNamesBoundedAndUnambiguous(t *testing.T) {
	first := resourceToolName("a_b", "c", "d", "get")
	second := resourceToolName("a", "b_c", "d", "get")
	require.NotEqual(t, first, second)
	require.LessOrEqual(t, len(first), 128)
	require.True(t, ident.ValidMCPName(first))
}

func TestCanonicalResourceScalarsThroughRealMCPClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctrl, _ := generatedController(t)
	tool := findGenerated(t, generatedTools(t, ctrl), "route-a", "resource.Enumerate")
	server := mcp.NewServer(&mcp.Implementation{Name: "resource-regression", Version: "test"}, nil)
	server.AddTool(mcpTool(tool), func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var arguments map[string]json.RawMessage
		if err := json.Unmarshal(request.Params.Arguments, &arguments); err != nil {
			return nil, err
		}
		delete(arguments, "connection_id")
		raw, err := json.Marshal(arguments)
		if err != nil {
			return nil, err
		}
		value, err := DispatchResource(invocation.HostContext(ctx), ctrl, tool, raw)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{StructuredContent: json.RawMessage(encoded)}, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(endpoint.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "scalar-consumer", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint.URL}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool.MCPName, Arguments: map[string]any{"connection_id": "route-a", "limit": 1}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	root := result.StructuredContent.(map[string]any)
	records := root["records"].([]any)
	record := records[0].(map[string]any)["record"].(map[string]any)
	body := record["body"].(map[string]any)["value"].(map[string]any)
	require.Equal(t, "18446744073709551615", body["uint"].(map[string]any)["value"])
	require.Equal(t, "-9223372036854775808", body["int"].(map[string]any)["value"])
	require.Equal(t, "2026-10-30T12:00:00.123456789Z", body["time"].(map[string]any)["value"])
	require.True(t, math.Signbit(body["zero"].(map[string]any)["value"].(float64)))
}

func (source *generatedNativeSource) ScopeValues(ctx context.Context, route resourcev2.AccessRoute, dimension string) ([]string, error) {
	source.scopeCalls++
	catalog, err := source.Catalog(ctx, resourcev2.CatalogRequest{Route: route})
	if err != nil {
		return nil, err
	}
	if err := resourcev2.CheckCatalogRevision(ctx, catalog); err != nil {
		return nil, err
	}
	if dimension != "namespace" {
		return nil, resourcev2.NewError("UNSUPPORTED", "Scope suggestions are unavailable for this dimension.")
	}
	return []string{"default"}, nil
}
func (source *generatedNativeSource) GetActions(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	if typ == "" && source.connectionActions != nil {
		return source.connectionActions, nil
	}
	if source.onActions != nil {
		source.onActions()
	}
	if source.actionDiscoveryError != nil {
		return nil, source.actionDiscoveryError
	}
	if source.actionDescriptors != nil {
		return source.actionDescriptors, nil
	}
	return []sdkaction.Descriptor{{
		ID: "calculate", Label: "Calculate", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead,
		ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"amount": {Type: sdkaction.SchemaInteger}}, "amount"),
	}}, nil
}
func (source *generatedNativeSource) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return source.Action(ctx, request)
}

func (source *generatedNativeSource) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	return preparedFeatures(ctx, struct {
		*generatedNativeSource
		noFeatures
	}{generatedNativeSource: source})
}

// withoutPrepared is the features of the same plugin as one that did not negotiate prepared dispatch.
func withoutPrepared(features resourcev2.FeatureSet, err error) (resourcev2.FeatureSet, error) {
	features.Traits = slices.DeleteFunc(features.Traits, func(f resourcev2.Feature) bool { return f == resourcev2.FeaturePreparedActions })
	return features, err
}

func (source *generatedNativeSource) Action(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	source.actionCalls++
	source.expectedAction = request.ExpectedDescriptor
	if source.validateAction != nil {
		if err := source.validateAction(request); err != nil {
			return resourcev2.Value{}, err
		}
	}
	return request.Input, nil
}

func TestScopeDiscoveryIsOneNegotiatedLaneNotPerDimensionPromise(t *testing.T) {
	ctrl, source := generatedController(t)
	source.scopeDiscovery = true
	tools := generatedTools(t, ctrl)
	count := 0
	for _, tool := range tools {
		if tool.Resource.Route.Connection == "route-a" && tool.Resource.Operation == "resource.ScopeValues" {
			count++
		}
	}
	require.Equal(t, 1, count)
	tool := findGenerated(t, tools, "route-a", "resource.ScopeValues")
	require.Contains(t, tool.Description, "does not promise suggestions")
	result, err := DispatchResource(invocation.HostContext(context.Background()), ctrl, tool, json.RawMessage(`{"dimension":"namespace"}`))
	require.NoError(t, err)
	require.Equal(t, []string{"default"}, result.(ResourceScopeValuesResult).Values)
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, tool, json.RawMessage(`{"dimension":"unsupported"}`))
	require.Error(t, err)
	require.Equal(t, 2, source.scopeCalls)
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, tool, json.RawMessage(`{"dimension":"undeclared"}`))
	require.Error(t, err)
	require.Equal(t, 2, source.scopeCalls)
}

func TestIntegralTaggedDoubleRemainsValidForQueryAndActionIntegerSchema(t *testing.T) {
	const integralDouble = 1e20
	ctrl, source := generatedController(t)
	source.integerInputs = true
	source.actions = true
	tools := generatedTools(t, ctrl)
	query := findGenerated(t, tools, "route-a", "resource.NativeQuery")
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"selector": {Kind: "double", Double: integralDouble}}}
	arguments, err := json.Marshal(map[string]any{"query": input, "limit": 1})
	require.NoError(t, err)
	_, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, query, arguments)
	require.NoError(t, err)
	require.Equal(t, 1, source.queries)
	action := findGenerated(t, tools, "route-a", opResourceAction)
	input.Map = map[string]resourcev2.Value{"amount": {Kind: "double", Double: integralDouble}}
	raw := mustJSON(t, map[string]any{
		"operation": "action", "resource_type": action.Resource.Type, "action": action.Resource.Action,
		"arguments": map[string]any{"input": input},
	})
	op := resourceGroupOperation{operation: opResourceAction, name: "action", selector: "action"}
	selected, arguments, err := resolveResourceGroupTool(op, "fixture", "route-a", raw, tools)
	require.NoError(t, err)
	result, err := DispatchResource(invocation.HostContext(context.Background()), ctrl, selected, arguments)
	require.NoError(t, err)
	require.Equal(t, 1, source.actionCalls)
	run, ok := result.(ResourceOperationResult)
	require.True(t, ok)
	amount := run.Value.Map["amount"]
	require.Equal(t, "double", amount.Kind)
	require.Equal(t, math.Float64bits(integralDouble), math.Float64bits(amount.Double))
	require.NotNil(t, source.expectedAction)
}

func TestResourceActionAgentExclusionsHoldForDirectDispatch(t *testing.T) {
	ctrl, source := generatedController(t)
	ctx := invocation.HostContext(t.Context())
	base := sdkaction.Descriptor{ID: "allowed", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}
	excluded := excludedAgentFixtures(base)
	source.actions = true
	source.actionDescriptors = append([]sdkaction.Descriptor{base}, excluded...)
	route := ResourceRoute{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}
	catalog, err := BuildResourceCatalog(ctx, ctrl, []ResourceRoute{route})
	require.NoError(t, err)
	advertised := findGenerated(t, catalog, route.Route.Connection, opResourceAction)
	require.Equal(t, base.ID, advertised.Resource.Action)
	for _, tool := range catalog {
		if tool.Resource.Operation == opResourceAction {
			require.Equal(t, base.ID, tool.Resource.Action)
		}
	}
	op := resourceGroupOperation{operation: opResourceAction, name: "action", selector: "action"}
	args := json.RawMessage(`{"input":{"kind":"map","value":{}}}`)
	for _, d := range excluded {
		t.Run(d.ID, func(t *testing.T) {
			binding := *advertised.Resource
			binding.Action, binding.ActionDescriptor = d.ID, &d
			direct := advertised
			direct.Resource = &binding

			raw := mustJSON(t, map[string]any{"operation": "action", "resource_type": binding.Type, "action": d.ID, "arguments": args})
			_, _, resolveErr := resolveResourceGroupTool(op, route.PluginID, route.Route.Connection, raw, []ToolInfo{direct})
			require.Error(t, resolveErr)
			_, dispatchErr := DispatchResource(ctx, ctrl, direct, args)
			require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(dispatchErr))
			var refused *apperror.AppError
			require.ErrorAs(t, dispatchErr, &refused)
			require.True(t, refused.NotDispatched)
			require.Zero(t, source.actionCalls)
		})
	}
	_, err = DispatchResource(ctx, ctrl, advertised, args)
	require.NoError(t, err)
	require.Equal(t, 1, source.actionCalls)
}

func TestTaggedD4ProjectionAndDispatchPreserveNestedAssertions(t *testing.T) {
	ctrl, source := generatedController(t)
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"checks": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{
			Type: sdkaction.SchemaObject, AdditionalProperties: new(false),
			Properties: map[string]sdkaction.SchemaProperty{
				"name": {Type: sdkaction.SchemaString, Enum: []string{"ok", "x"}, MinLength: new(uint64(2))},
				"size": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740993"), Maximum: sdkaction.Number("18446744073709551615")},
			},
			Required: []string{"name", "size"},
		}},
	}, "checks")
	schema.Description = "One rule per check"
	source.actions = true
	source.actionDescriptors = []sdkaction.Descriptor{{ID: "check", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: schema}}
	tool := findGenerated(t, generatedTools(t, ctrl), "route-a", opResourceAction)
	schemaJSON := string(mustJSON(t, tool.InputSchema))
	require.Contains(t, schemaJSON, "One rule per check")
	require.Contains(t, schemaJSON, "Native numeric minimum: 9007199254740993.")
	require.Contains(t, schemaJSON, "Native numeric maximum: 18446744073709551615.")

	op := resourceGroupOperation{operation: opResourceAction, name: "action", selector: "action"}
	resolve := func(args string) (ToolInfo, []byte, error) {
		raw := mustJSON(t, map[string]any{"operation": "action", "resource_type": tool.Resource.Type, "action": "check", "arguments": json.RawMessage(args)})
		return resolveResourceGroupTool(op, "fixture", "route-a", raw, []ToolInfo{tool})
	}
	valid := `{"input":{"kind":"map","value":{"checks":{"kind":"list","value":[{"kind":"map","value":{"name":{"kind":"string","value":"ok"},"size":{"kind":"uint64","value":"9007199254740993"}}}]}}}}`
	for _, invalid := range []string{
		strings.Replace(valid, `"ok"`, `"x"`, 1),
		strings.Replace(valid, `"ok"`, `"invalid"`, 1),
		strings.Replace(valid, `,"size":{"kind":"uint64","value":"9007199254740993"}`, "", 1),
		strings.Replace(valid, `"name":`, `"extra":{"kind":"string","value":"ok"},"name":`, 1),
		strings.Replace(valid, `"checks":`, `"extra":{"kind":"string","value":"ok"},"checks":`, 1),
	} {
		_, _, err := resolve(invalid)
		require.Error(t, err)
	}
	ctx := invocation.HostContext(t.Context())
	selected, below, err := resolve(strings.Replace(valid, "9007199254740993", "9007199254740992", 1))
	require.NoError(t, err, "the projection describes exact numeric bounds; native dispatch enforces them")
	_, err = DispatchResource(ctx, ctrl, selected, below)
	require.Error(t, err)
	require.Zero(t, source.actionCalls)

	selected, args, err := resolve(valid)
	require.NoError(t, err)
	result, err := DispatchResource(ctx, ctrl, selected, args)
	require.NoError(t, err)
	run, ok := result.(ResourceOperationResult)
	require.True(t, ok)
	size := run.Value.Map["checks"].List[0].Map["size"]
	require.Equal(t, "uint64", size.Kind)
	require.Equal(t, "9007199254740993", size.Uint)
}

func TestProjectedActionSchemasAreIndependent(t *testing.T) {
	ctrl, source := generatedController(t)
	source.actions = true
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"reason": {Type: sdkaction.SchemaString, Enum: []string{"planned", "urgent"}},
	}, "reason")
	for _, id := range []string{"inspect", "check"} {
		source.actionDescriptors = append(source.actionDescriptors, sdkaction.Descriptor{
			ID: id, Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, ParamsSchema: schema,
		})
	}
	findAction := func(tools []ToolInfo, route, action string) ToolInfo {
		t.Helper()
		for _, tool := range tools {
			if tool.Resource.Route.Connection == route && tool.Resource.Action == action {
				return tool
			}
		}
		t.Fatalf("missing action %s on %s", action, route)
		return ToolInfo{}
	}
	catalog := generatedTools(t, ctrl)
	first := findAction(catalog, "route-a", "inspect")
	sibling := findAction(catalog, "route-a", "check")
	otherRoute := findAction(catalog, "route-b", "inspect")
	want := mustJSON(t, first.InputSchema)
	wantOtherRoute := mustJSON(t, otherRoute.InputSchema)

	first.InputSchema["additionalProperties"] = true
	referenceRequired, ok := schemaAt(t, first.InputSchema, "properties", "reference", "required").([]string)
	require.True(t, ok)
	referenceRequired[0] = "changed"
	inputRequired, ok := schemaAt(t, first.InputSchema, "properties", "input", "properties", "value", "required").([]string)
	require.True(t, ok)
	inputRequired[0] = "changed"
	edited := mustJSON(t, first.InputSchema)
	require.NotEqual(t, want, edited)
	require.Equal(t, []string{"reason"}, first.Resource.ActionDescriptor.ParamsSchema.Required)

	first.Resource.ActionDescriptor.ParamsSchema.Properties["reason"].Enum[0] = "changed"
	require.Equal(t, edited, mustJSON(t, first.InputSchema))
	require.Equal(t, want, mustJSON(t, sibling.InputSchema))
	require.Equal(t, wantOtherRoute, mustJSON(t, otherRoute.InputSchema))
	next := findAction(generatedTools(t, ctrl), "route-a", "inspect")
	require.Equal(t, want, mustJSON(t, next.InputSchema))
}

func TestRetainedResourceActionRejectsDescriptorABA(t *testing.T) {
	ctrl, source := generatedController(t)
	source.actions = true
	source.actionDescriptors = []sdkaction.Descriptor{{
		ID: "check", Label: "Check", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil),
	}}
	route := ResourceRoute{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}
	project := func(ctx context.Context) ToolInfo {
		catalog, err := BuildResourceCatalog(ctx, ctrl, []ResourceRoute{route})
		require.NoError(t, err)
		return findGenerated(t, catalog, route.Route.Connection, opResourceAction)
	}
	caller := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	original := project(caller)
	observer := invocation.HostContext(t.Context())
	source.actionDescriptors[0].Label = "Changed"
	project(observer)
	source.actionDescriptors[0].Label = "Check"
	fresh := project(caller)
	require.Equal(t, original.Resource.ActionDescriptor, fresh.Resource.ActionDescriptor)
	require.True(t, original.Resource.Observation.Same(fresh.Resource.Observation), "the route catalog did not change")

	args := json.RawMessage(`{"input":{"kind":"map","value":{}}}`)
	_, err := DispatchResource(caller, ctrl, original, args)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	require.True(t, refused.NotDispatched)
	require.Zero(t, source.actionCalls)
	_, err = DispatchResource(caller, ctrl, fresh, args)
	require.NoError(t, err)
	require.Equal(t, 1, source.actionCalls)
}

func TestGroupedDiscoveryKeepsOtherOperationsWithoutActionDiscovery(t *testing.T) {
	ctrl, source := generatedController(t)
	source.actions = true
	source.actionDiscoveryError = resourcev2.NewError("UNSUPPORTED", "No action discovery on this route.")
	relay := &Relay{connections: ctrl, authority: openAuthority()}
	const plugin, cluster = "fixture", "route-a"
	tool := actionBaselineDiscoverTool(t, resourceGroupTools(plugin, plugin))
	ctx := invocation.HostContext(t.Context())
	result, err := relay.dispatchResourceGroup(ctx, tool, &sdktypes.Connection{ID: cluster}, []byte(`{"operation":"catalog","arguments":{}}`))
	require.NoError(t, err)
	catalog, _ := actionBaselineDecodeCatalog(t, result)
	var canEnumerate bool
	for _, item := range catalog {
		require.NotEqual(t, "action", item.Operation)
		canEnumerate = canEnumerate || item.Operation == "enumerate"
	}
	require.True(t, canEnumerate, "a missing action catalog must not hide supported reads")
}

func TestGeneratedDiscoveryCatalogAcquisitionsStayBounded(t *testing.T) {
	ctrl, source := generatedController(t)
	source.actions = true
	source.typeCount = 20
	start := source.catalogCalls.Load()
	tools, err := BuildResourceCatalog(invocation.HostContext(context.Background()), ctrl, []ResourceRoute{{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
	require.NoError(t, err)
	require.EqualValues(t, 2, source.catalogCalls.Load()-start)
	counts := map[string]int{}
	for _, tool := range tools {
		counts[tool.Resource.Operation]++
	}
	require.Equal(t, 20, counts["resource.Action"])
	require.Equal(t, 20, counts["resource.Mutate"])
	require.Equal(t, 20, counts["resource.Enumerate"])
	require.Equal(t, 20, counts["resource.NativeQuery"])
}

func TestGeneratedDiscoveryDropsWholeRouteOnCatalogChangeDuringActions(t *testing.T) {
	for _, change := range []string{"metadata", "binding"} {
		t.Run(change, func(t *testing.T) {
			ctrl, source := generatedController(t)
			source.actions = true
			source.typeCount = 3
			source.onActions = func() {
				source.onActions = nil
				switch change {
				case "metadata":
					source.displayName = "Changed with the same revision"
				case "binding":
					var err error
					source.epoch, err = resourcev2.NewCatalogBindingEpoch()
					require.NoError(t, err)
				}
			}
			tools, err := BuildResourceCatalog(invocation.HostContext(context.Background()), ctrl, []ResourceRoute{{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
			require.Error(t, err)
			require.Empty(t, tools)
		})
	}
}
