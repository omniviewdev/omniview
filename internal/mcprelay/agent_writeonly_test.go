package mcprelay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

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

func (writeOnlySource) ResolveSchema(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	revision := "schema:one"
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

	require.Error(t, err)
	require.Zero(t, source.mutations)
}

type allowEveryCall struct{}

func (allowEveryCall) Authorize(invocation.Principal, string, invocation.Target) error { return nil }
func (allowEveryCall) RegisterDelegation(context.Context, invocation.Delegation) (func(), error) {
	return func() {}, nil
}

// An agent is shown no write-only value, so its update of an object that holds one never reaches the plugin.
func TestAnAgentUpdateNeverWritesOverAWriteOnlyValue(t *testing.T) {
	h := newHarness(t)
	ctrl, source := writeOnlyController(t, invocation.NewBoundary(h.relay.authority))
	service := newLaneService(t, ctrl)
	serveResources(h, service, service)
	const group = "fixture_resource_write"
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	update := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opResourceMutate)
	session := h.connect(t, nil)
	stored := generatedRecord(resourcev2.ReadTarget{}, "item")

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: group, Arguments: map[string]any{
		"connection_id": "route-a", "operation": "update", "resource_type": update.Resource.Type,
		"arguments": map[string]any{"reference": laneReference(update, update.Resource.Type), "input": stored.Body},
	}})

	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Zero(t, source.mutations)
}
