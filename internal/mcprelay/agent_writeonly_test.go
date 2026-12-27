package mcprelay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
)

// writeOnlySource is the native source with a schema that marks a value of every record write-only.
type writeOnlySource struct{ *generatedNativeSource }

func (source writeOnlySource) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	return preparedFeatures(ctx, struct {
		writeOnlySource
		noFeatures
	}{writeOnlySource: source})
}

// Get answers with a revision, without which no write of a marked type can be checked at all.
func (source writeOnlySource) Get(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	record, err := source.generatedNativeSource.Get(ctx, request)
	record.SourceRevision = new("content-one")
	return record, err
}

func (source writeOnlySource) ResolveSchema(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	revision := "schema:" + source.revision
	if source.unmarked {
		return resourcev2.SchemaBinding{
			State: "available", Revision: &revision, Dialect: resourcev2.DialectJSONSchema202012,
			Document: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`),
		}, nil
	}
	return resourcev2.SchemaBinding{
		State: "available", Revision: &revision, Dialect: resourcev2.DialectJSONSchema202012,
		Document: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"int":{"type":"integer","writeOnly":true}}}`),
	}, nil
}

// writeOnlyController is a controller behind the boundary that serves the native source with its write-only schema.
func writeOnlyController(t *testing.T, boundary *invocation.Boundary) (resource.Controller, *generatedNativeSource) {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	source := &generatedNativeSource{epoch: epoch, revision: "one", gets: true, writes: true}
	ctrl := resource.NewController(logging.NewNop(), nil, appstate.NewTestService(t).PluginStore, boundary)
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": writeOnlySource{source}}})))
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("fixture", config.PluginMeta{}))
		service, ok := ctrl.(interface{ ServiceShutdown() error })
		require.True(t, ok)
		require.NoError(t, service.ServiceShutdown())
	})
	return ctrl, source
}

// A plugin that borrows a connection is held to the same rule.
func TestABorrowedUpdateNeverWritesOverAWriteOnlyValue(t *testing.T) {
	boundary := invocation.NewBoundary(allowEveryCall{})
	ctrl, source := writeOnlyController(t, boundary)
	operations := []string{"catalog", "get", "update"}
	grant, err := config.GrantConnections(
		config.PluginMeta{ID: "consumer", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "fixture", Operations: operations, ResourceTypes: []string{"opaque/*"}}}}},
		config.PluginMeta{ID: "fixture", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: operations, ResourceTypes: []string{"opaque/*"}}}},
	)
	require.NoError(t, err)
	ctx, err := boundary.Admit(invocation.HostContext(context.Background()), "tools.call", invocation.Target{Provider: "consumer", Connection: "route-a"})
	require.NoError(t, err)
	resources, ok := ctrl.(connshare.Resources)
	require.True(t, ok)
	shared := connshare.New("consumer", resources, boundary)
	route := resourcev2.AccessRoute{Connection: "route-a"}
	token, stop, err := shared.Begin(ctx, "fixture", route, grant, false, nil, func() error { return nil })
	require.NoError(t, err)
	defer stop()
	target, err := shared.ResolveTarget(context.Background(), token, "fixture", hostconnections.ResolveTargetRequest{Route: route, Type: "opaque/items", Scope: resourcev2.QueryScope{}})
	require.NoError(t, err)
	stored := generatedRecord(target.Target, "item")

	_, err = shared.Update(context.Background(), token, "fixture", target.TargetID, resourcev2.MutationRequest{
		Route: route, Reference: stored.Reference, Operation: "update", Input: stored.Body, ExpectedRevision: new("content-one"),
	})

	// The refusal of the stored value, and not one of a write that could not be checked.
	require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
	require.Zero(t, source.mutations)
}

type allowEveryCall struct{}

func (allowEveryCall) Authorize(invocation.Principal, string, invocation.Target) error { return nil }
func (allowEveryCall) RegisterDelegation(context.Context, invocation.Delegation) (func(), error) {
	return func() {}, nil
}

const writeOnlyAgentSentence = "This type has write-only values, so an agent cannot update it."

// agentUpdate is a relay over the controller and the call of an agent's update of the source's object.
func agentUpdate(t *testing.T, h *harness, service resource.Service, observer catalogObserver) *mcp.CallToolParams {
	t.Helper()
	serveResources(h, service, observer)
	update := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opResourceMutate)
	stored := generatedRecord(resourcev2.ReadTarget{}, "item")
	return &mcp.CallToolParams{Name: "fixture_resource_write", Arguments: map[string]any{
		"connection_id": "route-a", "operation": "update", "resource_type": update.Resource.Type,
		"arguments": map[string]any{"reference": laneReference(update, update.Resource.Type), "input": stored.Body},
	}}
}

// marksKnown is the relay's connections with what the controller, which is them in the app, knows of a type's marks.
type marksKnown struct {
	*laneHTTPConnections
	writeOnlyMarks
}

// An agent is shown no write-only value, so its update of a type that marks one never reaches the plugin, and once the
// host knows the mark nobody is asked about it.
func TestAnAgentUpdateNeverWritesOverAWriteOnlyValue(t *testing.T) {
	h := newHarness(t)
	ctrl, source := writeOnlyController(t, invocation.NewBoundary(h.relay.authority))
	marks, ok := ctrl.(writeOnlyMarks)
	require.True(t, ok)
	service := newLaneService(t, ctrl)
	call := agentUpdate(t, h, service, service)
	connections, ok := h.relay.connections.(*laneHTTPConnections)
	require.True(t, ok)
	h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
	h.relay.connections = marksKnown{laneHTTPConnections: connections, writeOnlyMarks: marks}
	set := func(confirm bool) {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, call.Name, ToolOverride{Enabled: new(true), Confirm: &confirm}))
	}
	set(false)
	session := h.connect(t, nil)

	result, err := session.CallTool(context.Background(), call)

	text, failed := toolText(t, result, err)
	require.True(t, failed)
	require.Equal(t, writeOnlyAgentSentence, text)
	require.Zero(t, source.mutations)

	set(true)
	text, failed = requireUnasked(t, h, asyncRelayTool(t.Context(), h.connect(t, nil), call))
	require.True(t, failed)
	require.Equal(t, writeOnlyAgentSentence, text)
	require.Zero(t, source.mutations)

	// The plugin's next catalog declares a type with no mark, which nothing has read: the old verdict refuses no more.
	source.revision, source.unmarked = "two", true
	set(false)
	result, err = h.connect(t, nil).CallTool(context.Background(), call)
	text, failed = toolText(t, result, err)
	require.False(t, failed, text)
	require.Equal(t, 1, source.mutations)
}

// A type that marks nothing is updated by an agent as before, with no read of the object.
func TestAnAgentUpdateOfATypeThatMarksNothingReadsNothingMore(t *testing.T) {
	h := newHarness(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	source := &generatedNativeSource{epoch: epoch, revision: "one", writes: true}
	ctrl := resource.NewController(logging.NewNop(), nil, appstate.NewTestService(t).PluginStore, invocation.NewBoundary(h.relay.authority))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": source}})))
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("fixture", config.PluginMeta{}))
		closing, ok := ctrl.(interface{ ServiceShutdown() error })
		require.True(t, ok)
		require.NoError(t, closing.ServiceShutdown())
	})
	service := newLaneService(t, ctrl)
	call := agentUpdate(t, h, service, service)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, call.Name, ToolOverride{Enabled: new(true), Confirm: new(false)}))

	result, err := h.connect(t, nil).CallTool(context.Background(), call)

	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	require.Equal(t, 1, source.mutations)
}
