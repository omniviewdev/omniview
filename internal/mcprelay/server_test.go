package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// ---- fakes ----

type memoryStore struct {
	mu   sync.Mutex
	data []byte
}

func (m *memoryStore) SaveMCPRelayConfig(cfg any) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.data = data
	m.mu.Unlock()
	return nil
}

func (m *memoryStore) LoadMCPRelayConfig(out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		return false, nil
	}
	return true, json.Unmarshal(m.data, out)
}

type recordedCall struct {
	pluginID   string
	connection *sdktypes.Connection
	name       string
	arguments  json.RawMessage
}

type fakeTools struct {
	mu         sync.Mutex
	plugins    map[string]tools.PluginTools
	listeners  []func()
	callErr    error
	callResult *sdktools.Result
	callHook   func(context.Context) error
	calls      []recordedCall
}

func (f *fakeTools) OnPluginInit(string, config.PluginMeta) {}
func (f *fakeTools) OnPluginStart(string, config.PluginMeta, plugintypes.PluginBackend) error {
	return nil
}
func (f *fakeTools) OnPluginStop(string, config.PluginMeta) error     { return nil }
func (f *fakeTools) OnPluginShutdown(string, config.PluginMeta) error { return nil }
func (f *fakeTools) OnPluginDestroy(string, config.PluginMeta) error  { return nil }
func (f *fakeTools) ListPlugins() ([]string, error)                   { return nil, nil }
func (f *fakeTools) HasPlugin(string) bool                            { return true }

func (f *fakeTools) ListAll() map[string]tools.PluginTools {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]tools.PluginTools, len(f.plugins))
	for k, v := range f.plugins {
		out[k] = v
	}
	return out
}

func (f *fakeTools) CallTool(ctx context.Context, pluginID string, connection *sdktypes.Connection, name string, arguments json.RawMessage) (tools.CallResult, error) {
	if err := ctx.Err(); err != nil {
		return tools.CallResult{}, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, recordedCall{pluginID: pluginID, connection: connection, name: name, arguments: arguments})
	callErr, result, hook := f.callErr, f.callResult, f.callHook
	f.mu.Unlock()
	reply := tools.CallResult{Dispatched: true}
	if hook != nil {
		if err := hook(ctx); err != nil {
			return reply, err
		}
	}
	if callErr != nil {
		return reply, callErr
	}
	switch {
	case result != nil:
		reply.Result = result
	case name == "ping":
		reply.Result, callErr = sdktools.JSONResult(map[string]any{"pong": true})
	default:
		reply.Result = sdktools.TextResult("done " + name)
	}
	return reply, callErr
}

func (f *fakeTools) OnChange(fn func()) { f.listeners = append(f.listeners, fn) }

func (f *fakeTools) lastCall() recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

type fakeConnections struct {
	resource.Service
	// shown is what a person called a connection, by plugin and connection ID. The lists say it, as the host's do; GetConnection, which a
	// plugin's own context is built from, says the name the connection has.
	shown       map[string]string
	plugins     []string
	connections map[string][]sdktypes.Connection
	states      map[string][]resource.ConnectionState
	stateErr    error
	stateHook   func()
	listHook    func()
}

// ListPlugins is the running plugins: those that plugins names, else those that have connections.
func (f *fakeConnections) ListPlugins(context.Context) ([]string, error) {
	if f.plugins != nil {
		return slices.Clone(f.plugins), nil
	}
	ids := make([]string, 0, len(f.connections))
	for id := range f.connections {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

func (f *fakeConnections) ListAllConnections(context.Context) (map[string][]sdktypes.Connection, error) {
	if len(f.shown) == 0 {
		return f.connections, nil
	}
	all := make(map[string][]sdktypes.Connection, len(f.connections))
	for pluginID, connections := range f.connections {
		all[pluginID] = f.say(pluginID, connections)
	}
	return all, nil
}

// say is a list as the host gives it to a window: a connection a person named says that name.
func (f *fakeConnections) say(pluginID string, connections []sdktypes.Connection) []sdktypes.Connection {
	if len(f.shown) == 0 {
		return connections
	}
	said := make([]sdktypes.Connection, len(connections))
	copy(said, connections)
	for i := range said {
		if name, named := f.shown[pluginID+"/"+said[i].ID]; named {
			said[i].Name = name
		}
	}
	return said
}

func (f *fakeConnections) GetAllConnectionStates(context.Context) (map[string][]resource.ConnectionState, error) {
	if f.stateHook != nil {
		f.stateHook()
	}
	if f.stateErr != nil {
		return nil, f.stateErr
	}
	if f.states != nil {
		return f.states, nil
	}
	out := make(map[string][]resource.ConnectionState)
	for plugin, connections := range f.connections {
		for _, connection := range connections {
			state := resource.ConnectionState{Connection: connection, Readiness: sdktypes.ConnectionStatusConnected}
			// As the host's states say it (LH8): the source's name of a connection a person named. The relay reads none of it.
			if _, named := f.shown[plugin+"/"+connection.ID]; named {
				state.SourceName = connection.Name
			}
			out[plugin] = append(out[plugin], state)
		}
	}
	return out, nil
}

func (f *fakeConnections) ListConnections(_ context.Context, pluginID string) ([]sdktypes.Connection, error) {
	if f.listHook != nil {
		f.listHook()
	}
	return f.say(pluginID, f.connections[pluginID]), nil
}

func (f *fakeConnections) GetConnection(_ context.Context, pluginID, connectionID string) (sdktypes.Connection, error) {
	for _, c := range f.connections[pluginID] {
		if c.ID == connectionID {
			return c, nil
		}
	}
	return sdktypes.Connection{}, errors.New("connection not found")
}

// ---- harness ----

type harness struct {
	relay       *Relay
	service     *ServiceWrapper
	settingsCtx context.Context
	tools       *fakeTools
	store       *memoryStore
	url         string
	token       string
	presenter   *controlledConsent
	activity    *hostactivity.Service
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, func(*Options) {})
}

// newHarnessWith is newHarness with the options of the relay changed by configure before the relay is built.
func newHarnessWith(t *testing.T, configure func(*Options)) *harness {
	t.Helper()
	fakeTools := &fakeTools{plugins: map[string]tools.PluginTools{
		"kubernetes": {
			Meta: config.PluginMeta{ID: "kubernetes", Name: "Kubernetes"},
			Tools: []sdkaction.Descriptor{
				{ID: "list_namespaces", Description: "lists", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)},
				{ID: "delete_resource", Description: "deletes", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectDestructive,
					ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"name": {Type: sdkaction.SchemaString}}, "name"),
					Confirmation: &sdkaction.Confirmation{Title: "Delete resource", Message: "This deletes the selected resource.", Label: "Delete"}},
			},
		},
		"alpha": {
			Meta:  config.PluginMeta{ID: "alpha", Name: "Alpha"},
			Tools: []sdkaction.Descriptor{{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}},
		},
	}}
	connections := &fakeConnections{connections: map[string][]sdktypes.Connection{
		"kubernetes": {{ID: "prod", Name: "Production"}, {ID: "test", Name: "Test cluster"}},
	}}
	store := &memoryStore{}
	presenter := newControlledConsent()
	activity := newRelayActivity(t)
	options := Options{
		Log: logging.NewNop(), Store: store, Tools: fakeTools, Connections: connections, Version: "test",
		Broker: actions.NewBroker(withSettingsApproval(presenter)), Recorder: actions.NewAgentRecorder(activity, nil),
	}
	configure(&options)
	relay := New(options)
	relay.listenAddr = "127.0.0.1:0"
	service, settingsCtx := testSettingsService(t, relay)

	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.SetToolOverride(settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(true)}))
	require.NoError(t, service.SetToolOverride(settingsCtx, Scope{}, "kubernetes_list_namespaces", ToolOverride{Enabled: new(true)}))
	require.NoError(t, service.SetEnabled(settingsCtx, true))
	cleanupRelayListener(t, relay)

	status := service.GetStatus()
	require.True(t, status.Running, status.Error)
	return &harness{relay: relay, service: service, settingsCtx: settingsCtx, tools: fakeTools, store: store, url: status.Endpoint,
		token: relayToken(relay), presenter: presenter, activity: activity}
}

func cleanupRelayListener(t *testing.T, relay *Relay) {
	t.Helper()
	t.Cleanup(relay.stopListener)
	// Run after client sessions close but before stopping the listener. A speculative
	// dial that never sent a request otherwise holds Shutdown until the header timeout.
	t.Cleanup(http.DefaultClient.CloseIdleConnections)
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func (h *harness) connect(t *testing.T, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, opts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   h.url,
		HTTPClient: &http.Client{Transport: bearerTransport{token: h.token}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func callText(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if args == nil {
		args = map[string]any{}
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	return toolText(t, result, err)
}

func toolText(t *testing.T, result *mcp.CallToolResult, err error) (string, bool) {
	t.Helper()
	require.NoError(t, err)
	require.NotEmpty(t, result.Content)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text, result.IsError
}

func callTextWithConsent(t *testing.T, presenter *controlledConsent, session *mcp.ClientSession, name string, args map[string]any, allow bool) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := presenter.call(ctx, t, session, &mcp.CallToolParams{Name: name, Arguments: args}, allow)
	return toolText(t, result, err)
}

// ---- tests ----

func TestRelayRejectsMissingBearer(t *testing.T) {
	h := newHarness(t)
	resp, err := http.Post(h.url, "application/json", nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, "Bearer", resp.Header.Get("WWW-Authenticate"))

	req, err := http.NewRequest(http.MethodPost, h.url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Origin", "http://evil.example")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestRelayListsToolsPerPolicy(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	require.Equal(t, "omniview", session.InitializeResult().ServerInfo.Name)

	require.Subset(t, toolNames(t, session), []string{"alpha_ping", "kubernetes_list_connections", "kubernetes_list_namespaces"})

	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range result.Tools {
		if tool.Name != "kubernetes_list_namespaces" {
			continue
		}
		schema, ok := tool.InputSchema.(map[string]any)
		require.True(t, ok)
		require.Contains(t, schema["properties"], "connection_id")
		require.Equal(t, []any{"connection_id"}, schema["required"])
		require.True(t, tool.Annotations.ReadOnlyHint)
	}

	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, PresetAll))
	require.Contains(t, toolNames(t, session), "kubernetes_delete_resource")

	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "kubernetes_list_namespaces", ToolOverride{Enabled: new(false)}))
	require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces")

	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "alpha", false))
	require.NotContains(t, toolNames(t, session), "alpha_ping")
	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "alpha", true))
	require.Contains(t, toolNames(t, session), "alpha_ping")

	// Config survives a reload from the store.
	var persisted Config
	found, err := h.store.LoadMCPRelayConfig(&persisted)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, PresetAll, persisted.Global.Preset)
}

func TestRelayListsResourceGroupsForDisconnectedProfile(t *testing.T) {
	h := newHarness(t)
	connections := h.relay.connections.(*fakeConnections)
	connections.states = map[string][]resource.ConnectionState{
		"kubernetes": {{Connection: connections.connections["kubernetes"][0], Readiness: sdktypes.ConnectionStatusUnknown}},
	}
	connections.stateErr = errors.New("status unavailable")
	h.relay.resync()
	session := h.connect(t, nil)
	names := toolNames(t, session)
	for _, tool := range resourceGroupTools("kubernetes", "kubernetes") {
		if tool.ReadOnly {
			require.Contains(t, names, tool.MCPName)
		} else {
			require.NotContains(t, names, tool.MCPName)
		}
	}
	require.Contains(t, names, "kubernetes_list_connections")
	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "kubernetes", false))
	for _, tool := range resourceGroupTools("kubernetes", "kubernetes") {
		require.NotContains(t, toolNames(t, session), tool.MCPName)
	}
}

type lazyCatalogProvider struct {
	*generatedNativeSource
	catalogMu sync.Mutex
	actionErr error
	started   atomic.Bool
	starts    atomic.Int32
}

func (p *lazyCatalogProvider) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	return p.generatedNativeSource.Catalog(ctx, request)
}

func (p *lazyCatalogProvider) Enumerate(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	return p.generatedNativeSource.Enumerate(ctx, request)
}

func (p *lazyCatalogProvider) LoadConnections(context.Context) ([]sdktypes.Connection, error) {
	return []sdktypes.Connection{{ID: "route-a", Name: "Disconnected cluster"}}, nil
}

func (p *lazyCatalogProvider) GetConnection(context.Context, string) (sdktypes.Connection, error) {
	return sdktypes.Connection{ID: "route-a", Name: "Disconnected cluster"}, nil
}

func (p *lazyCatalogProvider) StartConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	if err := ctx.Err(); err != nil {
		return sdktypes.ConnectionStatus{}, err
	}
	p.starts.Add(1)
	p.started.Store(true)
	return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected, Connection: &sdktypes.Connection{ID: id, Name: "Disconnected cluster"}}, nil
}

func (p *lazyCatalogProvider) StopConnection(context.Context, string) (sdktypes.Connection, error) {
	p.started.Store(false)
	return sdktypes.Connection{ID: "route-a", Name: "Disconnected cluster"}, nil
}

func (p *lazyCatalogProvider) CheckConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	return p.GetConnectionStatus(ctx, id)
}

func (p *lazyCatalogProvider) GetConnectionStatus(context.Context, string) (sdktypes.ConnectionStatus, error) {
	status := sdktypes.ConnectionStatusDisconnected
	if p.started.Load() {
		status = sdktypes.ConnectionStatusConnected
	}
	return sdktypes.ConnectionStatus{Status: status, Connection: &sdktypes.Connection{ID: "route-a", Name: "Disconnected cluster"}}, nil
}

func (p *lazyCatalogProvider) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	list, err := p.generatedNativeSource.GetActions(ctx, route, typ)
	// The host validates what it is given after this returns, and a test changes the declaration under this lock: a reader holds its own copy.
	owned := make([]sdkaction.Descriptor, len(list))
	for i := range list {
		owned[i] = list[i].Clone()
	}
	if list == nil {
		owned = nil
	}
	return owned, err
}

func (p *lazyCatalogProvider) Action(ctx context.Context, req resourcev2.ActionRequest) (resourcev2.Value, error) {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	if p.actionErr != nil {
		p.actionCalls++
		return resourcev2.Value{}, p.actionErr
	}
	return p.generatedNativeSource.Action(ctx, req)
}

func (p *lazyCatalogProvider) completedActions() int {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	return p.actionCalls
}

func newNativeRelayHarness(t *testing.T, source *generatedNativeSource, history actions.RunHistory) (*harness, *lazyCatalogProvider, func()) {
	t.Helper()
	return newNativeRelayHarnessWith(t, source, history, func(p *lazyCatalogProvider) any { return p })
}

// newNativeRelayHarnessWith serves wrap(provider) as the plugin's resource provider; the counters stay on the provider.
func newNativeRelayHarnessWith(t *testing.T, source *generatedNativeSource, history actions.RunHistory, wrap func(*lazyCatalogProvider) any) (*harness, *lazyCatalogProvider, func()) {
	t.Helper()
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	source.epoch, source.revision = epoch, "one"
	provider := &lazyCatalogProvider{generatedNativeSource: source}
	authority := NewAuthority()
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(authority))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": wrap(provider)}})))
	stopPlugin := sync.OnceFunc(func() { require.NoError(t, ctrl.OnPluginStop("alpha", config.PluginMeta{})) })
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	t.Cleanup(func() { require.NoError(t, shutdown.ServiceShutdown()) })
	t.Cleanup(stopPlugin)

	toolController := &fakeTools{plugins: map[string]tools.PluginTools{}}
	presenter := newControlledConsent()
	activity := newRelayActivity(t)
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: toolController, Connections: ctrl, Authority: authority,
		Version: "test", Broker: actions.NewBroker(withSettingsApproval(presenter)), Recorder: actions.NewAgentRecorder(activity, history),
	})
	relay.listenAddr = "127.0.0.1:0"
	service, settingsCtx := testSettingsService(t, relay)
	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.SetEnabled(settingsCtx, true))
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	return &harness{relay: relay, service: service, settingsCtx: settingsCtx, url: service.GetStatus().Endpoint, token: relayToken(relay),
		presenter: presenter, activity: activity}, provider, stopPlugin
}

func TestRelayResourceGroupsStartNativeConnectionAndConfirm(t *testing.T) {
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_read", ToolOverride{Confirm: new(true)}))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_discover", ToolOverride{Confirm: new(true)}))
	presenter := h.presenter
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "alpha_resource_discover")
	require.Contains(t, toolNames(t, session), "alpha_resource_read")
	require.False(t, provider.started.Load())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, &mcp.CallToolParams{
		Name: "alpha_resource_read", Arguments: map[string]any{"connection_id": "route-a", "operation": "enumerate",
			"resource_type": "opaque/items", "arguments": map[string]any{"limit": 1}},
	})
	group := presenter.next(t)
	require.Zero(t, provider.starts.Load(), "connection must remain stopped until consent")
	require.Equal(t, "route-a", group.request.ConnectionID)
	require.Empty(t, group.request.Target.ResourceType)
	require.Contains(t, group.request.Message, "does not approve an exact resource operation")
	group.decide <- true

	exact := presenter.next(t)
	require.EqualValues(t, 1, provider.starts.Load(), "exact-target consent follows live discovery")
	require.NotEqual(t, group.request.ID, exact.request.ID, "the group decision cannot also approve the exact resource")
	require.NotEmpty(t, exact.request.SessionID)
	require.Equal(t, group.request.SessionID, exact.request.SessionID)
	require.Equal(t, group.request.InvocationID, exact.request.InvocationID)
	require.Equal(t, "route-a", exact.request.ConnectionID)
	require.Equal(t, "opaque/items", exact.request.Target.ResourceType)
	require.NotEmpty(t, exact.request.Generation)
	require.JSONEq(t, `{"limit":1}`, exact.request.ArgumentsJSON)
	exact.decide <- true

	call := receiveRelay(t, done)
	require.NoError(t, call.err)
	require.False(t, call.result.IsError)
	payload, err := json.Marshal(call.result.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(payload), "opaque/items")
	require.Contains(t, string(payload), "18446744073709551615")
	require.True(t, provider.started.Load())
	require.EqualValues(t, 1, provider.starts.Load())

	result, err := presenter.call(ctx, t, session, &mcp.CallToolParams{
		Name: "alpha_resource_discover", Arguments: map[string]any{"connection_id": "route-a", "operation": "catalog", "arguments": map[string]any{}},
	}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	payload, err = json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(payload), "opaque/items")
	require.Contains(t, string(payload), `"operation":"enumerate"`)
}

func TestRelayNotifiesToolListChanges(t *testing.T) {
	h := newHarness(t)
	changed := make(chan struct{}, 8)
	session := h.connect(t, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	})
	_ = toolNames(t, session)
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, PresetAll))
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no tools/list_changed notification")
	}
}

func TestRelayConnectionPolicyAndConfirmation(t *testing.T) {
	h := newHarness(t)
	fake, ok := h.relay.connections.(*fakeConnections)
	require.True(t, ok)
	// A person named both: the relay tells them, and their AI client, the names they gave; the plugin's own tool is given the source's.
	fake.shown = map[string]string{"kubernetes/prod": "Live", "kubernetes/test": "Staging"}
	session := h.connect(t, nil)

	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, PresetReadOnly))
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "test"}, PresetAll))
	require.Contains(t, toolNames(t, session), "kubernetes_delete_resource")

	text, isError := callText(t, session, "kubernetes_delete_resource", map[string]any{"connection_id": "prod", "name": "cm"})
	require.True(t, isError)
	require.Contains(t, text, "not permitted on connection "+echoed("kubernetes", "Live (prod)"), "the name a person gave is data, in the envelope")

	text, isError = callText(t, session, "kubernetes_delete_resource", map[string]any{"name": "cm"})
	require.True(t, isError)
	require.Contains(t, text, "connection_id is required")

	text, isError = callText(t, session, "kubernetes_delete_resource", map[string]any{"connection_id": "ghost", "name": "cm"})
	require.True(t, isError)
	require.Contains(t, text, `unknown connection "ghost"`)

	require.Empty(t, h.presenter.shown, "blocked and invalid routes must not prompt")
	text, isError = callTextWithConsent(t, h.presenter, session, "kubernetes_delete_resource", map[string]any{"connection_id": "test", "name": "cm"}, true)
	require.False(t, isError, text)
	require.Equal(t, asData("kubernetes", "tool", "done delete_resource"), text)
	call := h.tools.lastCall()
	require.Equal(t, "kubernetes", call.pluginID)
	require.Equal(t, "test", call.connection.ID)
	require.Equal(t, "Test cluster", call.connection.Name, "the plugin's tool is given the connection as its source names it")
	require.JSONEq(t, `{"name":"cm"}`, string(call.arguments), "connection_id is stripped")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, &mcp.CallToolParams{
		Name: "kubernetes_delete_resource", Arguments: map[string]any{"connection_id": "test", "name": "cm"},
	})
	denied := h.presenter.next(t)
	require.Equal(t, "kubernetes_delete_resource", denied.request.MCPName)
	require.Equal(t, "Staging", denied.request.ConnectionName)
	denied.decide <- false
	reply := receiveRelay(t, done)
	text, isError = toolText(t, reply.result, reply.err)
	require.True(t, isError)
	require.Equal(t, "the user denied this call", text)

	// A false custom hint/override cannot suppress required conservative consent.
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "test"}, "kubernetes_delete_resource", ToolOverride{Confirm: new(false)}))
	text, isError = callTextWithConsent(t, h.presenter, session, "kubernetes_delete_resource", map[string]any{"connection_id": "test", "name": "cm2"}, true)
	require.False(t, isError, text)
}

func TestRelayListConnectionsHonoursAccess(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)

	text, isError := callText(t, session, "kubernetes_list_connections", nil)
	require.False(t, isError)
	var listing struct {
		Connections []struct {
			ID           string   `json:"id"`
			Name         string   `json:"name"`
			EnabledTools []string `json:"enabled_tools"`
		} `json:"connections"`
	}
	require.NoError(t, json.Unmarshal([]byte(dataIn(t, text)), &listing))
	require.Len(t, listing.Connections, 2)
	require.Contains(t, listing.Connections[0].EnabledTools, "kubernetes_list_namespaces")
	require.Contains(t, listing.Connections[0].EnabledTools, "kubernetes_resource_discover")
	require.NotContains(t, listing.Connections[0].EnabledTools, "kubernetes_delete_resource")

	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "prod", AccessBlocked))
	rediscover(h.relay)
	text, _ = callText(t, session, "kubernetes_list_connections", nil)
	require.NoError(t, json.Unmarshal([]byte(dataIn(t, text)), &listing))
	require.Len(t, listing.Connections, 1)
	require.Equal(t, "test", listing.Connections[0].ID)

	text, isError = callText(t, session, "kubernetes_list_namespaces", map[string]any{"connection_id": "prod"})
	require.True(t, isError)
	require.Contains(t, text, "not permitted")

	text, isError = callTextWithConsent(t, h.presenter, session, "kubernetes_list_namespaces", map[string]any{"connection_id": "test"}, true)
	require.False(t, isError, text)

	// Plugin-scoped tool with structured content.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := h.presenter.call(ctx, t, session, &mcp.CallToolParams{Name: "alpha_ping"}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, map[string]any{"pong": true}, result.StructuredContent)
	require.Nil(t, h.tools.lastCall().connection)
}

func TestRelayViewsAndPresets(t *testing.T) {
	h := newHarness(t)

	views, err := h.service.ListTools(Scope{})
	require.NoError(t, err)
	byName := map[string]ToolView{}
	for _, v := range views {
		require.NotContains(t, byName, v.MCPName)
		byName[v.MCPName] = v
	}
	require.True(t, byName["kubernetes_list_namespaces"].Enabled)
	require.Equal(t, "override", byName["kubernetes_list_namespaces"].EnabledSource)
	require.Empty(t, byName["kubernetes_list_namespaces"].ConnectionID)
	require.False(t, byName["kubernetes_delete_resource"].Enabled)
	require.True(t, byName["kubernetes_delete_resource"].Confirm)
	require.Equal(t, "required", byName["kubernetes_delete_resource"].ConfirmSource)
	require.True(t, byName["kubernetes_list_connections"].BuiltIn)

	connectionViews, err := h.service.ListTools(Scope{PluginID: "kubernetes", ConnectionID: "prod"})
	require.NoError(t, err)
	require.Equal(t, "inherited", connectionViews[0].EnabledSource)

	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "kubernetes_delete_resource", ToolOverride{Enabled: new(true)}))
	require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "Ops"))
	presets := h.service.ListPresets()
	require.Equal(t, "Ops", presets[3].Name)
	require.Equal(t, "Ops", h.service.GetConfig().GlobalPreset)
	require.Equal(t, []string{"Ops"}, h.service.GetConfig().UserPresets)

	policies, err := h.service.ListConnectionPolicies()
	require.NoError(t, err)
	require.Len(t, policies, 2)
	require.Equal(t, "Production", policies[0].ConnectionName)
	require.Equal(t, "Kubernetes", policies[0].PluginName)
	require.True(t, policies[0].EffectiveAccess)
	require.Equal(t, "Ops", policies[0].EffectivePreset)

	require.ErrorContains(t, h.service.DeleteUserPreset(h.settingsCtx, "Ops"), "in use")
	require.ErrorContains(t, h.service.SetPort(80), "port must be")
	require.ErrorContains(t, h.service.ListToolsErr(Scope{PluginID: "kubernetes"}), "scope needs")
}

func (s *ServiceWrapper) ListToolsErr(scope Scope) error {
	_, err := s.ListTools(scope)
	return err
}

func TestRelayDisableStopsListener(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetEnabled(h.settingsCtx, false))
	status := h.service.GetStatus()
	require.False(t, status.Running)
	require.False(t, status.Enabled)
	_, err := http.Post(h.url, "application/json", nil)
	require.Error(t, err)
	require.NoError(t, h.service.RotateToken())
	require.NotEqual(t, h.token, relayToken(h.relay))
}

func TestRelayToolChangeResyncs(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	h.tools.mu.Lock()
	delete(h.tools.plugins, "alpha")
	h.tools.mu.Unlock()
	for _, fn := range h.tools.listeners {
		fn()
	}
	require.NotContains(t, toolNames(t, session), "alpha_ping")
}

// arithmeticProvider performs a real computation after checking the scope
// contract received through the host controller.
type arithmeticProvider struct{}

func (arithmeticProvider) ListTools(*sdktypes.PluginContext) ([]sdkaction.Descriptor, error) {
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{"value": {Type: sdkaction.SchemaInteger}}, "value")
	return []sdkaction.Descriptor{
		{ID: "plugin_next", Scope: sdkaction.ScopePlugin, ParamsSchema: schema, Effect: sdkaction.EffectRead},
		{ID: "connection_next", Scope: sdkaction.ScopeConnection, ParamsSchema: schema, Effect: sdkaction.EffectRead},
	}, nil
}

func (arithmeticProvider) CallTool(ctx *sdktypes.PluginContext, input sdktools.CallInput) (*sdktools.Result, error) {
	if input.Name == "connection_next" {
		if input.Route == nil || input.Route.Connection != "prod" || ctx.Connection == nil || ctx.Connection.ID != "prod" {
			return nil, errors.New("connection tool requires explicit prod route")
		}
	} else if input.Route != nil || ctx.Connection != nil {
		return nil, errors.New("plugin tool must not select a connection")
	}
	var args struct {
		Value int64 `json:"value"`
	}
	if err := json.Unmarshal(input.Arguments, &args); err != nil {
		return nil, err
	}
	return sdktools.TextResult(strconv.FormatInt(args.Value+1, 10)), nil
}

type arithmeticBackend struct {
	plugintypes.PluginBackend
}

func (arithmeticBackend) Dispense(string) (interface{}, error) { return arithmeticProvider{}, nil }
func (arithmeticBackend) NegotiatedVersion() int               { return 1 }

func TestRelayHTTPUsesHostControllerRoutesAndPreservesIntegers(t *testing.T) {
	ctrl := tools.NewController(logging.NewNop(), nil)
	require.NoError(t, ctrl.OnPluginStart("arithmetic", config.PluginMeta{ID: "arithmetic"}, arithmeticBackend{}))
	connections := &fakeConnections{connections: map[string][]sdktypes.Connection{
		"arithmetic": {{ID: "prod", Name: "Production"}},
	}}
	presenter := newControlledConsent()
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Tools: ctrl, Connections: connections,
		Version: "test", Broker: actions.NewBroker(withSettingsApproval(presenter))})
	relay.listenAddr = "127.0.0.1:0"
	service, settingsCtx := testSettingsService(t, relay)
	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.ApplyPreset(settingsCtx, Scope{}, PresetAll))
	require.NoError(t, service.SetEnabled(settingsCtx, true))
	cleanupRelayListener(t, relay)
	h := &harness{url: service.GetStatus().Endpoint, token: relayToken(relay)}
	session := h.connect(t, nil)
	for _, scope := range []string{"plugin", "connection"} {
		t.Run(scope, func(t *testing.T) {
			args := map[string]any{"value": json.Number("9007199254740993")}
			if scope == "connection" {
				args[connectionIDArg] = "prod"
			}
			text, failed := callTextWithConsent(t, presenter, session, "arithmetic_"+scope+"_next", args, true)
			require.False(t, failed, text)
			require.Equal(t, asData("arithmetic", "tool", "9007199254740994"), text)
		})
	}
}

func TestAuthenticatedPostRejectsOversizeBeforeDispatch(t *testing.T) {
	h := newHarness(t)
	reached := false
	handler := h.relay.auth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(strings.Repeat("x", maxRequestBytes+1)))
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Authorization", "Bearer "+h.token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code)
	require.False(t, reached)
}

func TestSameNameReplacementPublishesNewDescriptor(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	h.tools.mu.Lock()
	entry := h.tools.plugins["alpha"]
	entry.Tools[0].Description = "replacement process"
	entry.Generation++
	h.tools.plugins["alpha"] = entry
	h.tools.mu.Unlock()
	h.relay.resync()
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range result.Tools {
		if tool.Name == "alpha_ping" {
			require.Equal(t, "replacement process", tool.Description)
			return
		}
	}
	t.Fatal("replacement tool missing")
}

func TestStoppedRelayIgnoresLateInventory(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.relay.ServiceShutdown())
	h.tools.mu.Lock()
	delete(h.tools.plugins, "alpha")
	h.tools.mu.Unlock()
	h.relay.resync()
	views, err := h.service.ListTools(Scope{})
	require.NoError(t, err)
	for _, view := range views {
		require.False(t, view.Listed, "stopped relay must not publish tools")
	}
}

func TestScopedCustomToolReadinessUsesNativeState(t *testing.T) {
	h := newHarness(t)
	connections := h.relay.connections.(*fakeConnections)
	connections.states = map[string][]resource.ConnectionState{
		"kubernetes": {{Connection: sdktypes.Connection{ID: "prod"}, Readiness: sdktypes.ConnectionStatusDisconnected}},
	}
	views, err := h.service.ListTools(Scope{PluginID: "kubernetes", ConnectionID: "prod"})
	require.NoError(t, err)
	require.NotEmpty(t, views)
	for _, view := range views {
		require.Equal(t, "prod", view.ConnectionID)
		require.False(t, view.Ready)
		if view.MCPName == "kubernetes_resource_discover" {
			require.True(t, view.Listed)
		} else if view.MCPName == "kubernetes_list_namespaces" {
			require.False(t, view.Listed)
		}
	}
	connections.stateErr = errors.New("readiness unavailable")
	_, err = h.service.ListTools(Scope{PluginID: "kubernetes", ConnectionID: "prod"})
	require.ErrorContains(t, err, "readiness unavailable")
}

func TestActualHTTPRejectsMalformedArgumentsBeforeRoutingRemarshal(t *testing.T) {
	h := newHarness(t)
	const name = "kubernetes_delete_resource"
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), name)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, raw := range []string{
		`{"connection_id":"prod","connection_id":"test","name":"one"}`,
		`{"connection_id":"test","input":{"name":"first","name":"second"}}`,
		`{"connection_id":"test","input":[{"name":"first","name":"second"}]}`,
		`{"connection_id":"test","name":"\ud800"}`,
		`{"connection_id":"test","name":"one","\udc00":true}`,
	} {
		// Pass the literal wire escapes instead of a pre-decoded Go string.
		_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(raw)})
		require.Error(t, err, raw)
		require.NoError(t, ctx.Err(), "invalid wire arguments must be rejected without waiting for consent")
	}
	require.Empty(t, h.presenter.shown)
	h.tools.mu.Lock()
	calls := len(h.tools.calls)
	h.tools.mu.Unlock()
	require.Zero(t, calls)

	result, err := h.presenter.call(ctx, t, session, &mcp.CallToolParams{
		Name: name, Arguments: json.RawMessage(`{"connection_id":"test","name":"\ud83d\udc31 \ufffd"}`),
	}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.JSONEq(t, `{"name":"🐱 �"}`, string(h.tools.lastCall().arguments))
}

func TestBuiltinFencesResultAfterPolicyRevocation(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	connections := h.relay.connections.(*fakeConnections)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	connections.listHook = func() { close(entered); <-release }
	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "kubernetes_list_connections"})
		done <- outcome{result, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("builtin did not enter native listing")
	}
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "prod", AccessBlocked))
	unblock()
	select {
	case got := <-done:
		require.True(t, got.err != nil || (got.result != nil && got.result.IsError))
	case <-time.After(time.Second):
		t.Fatal("revoked builtin did not finish")
	}
}

func TestShutdownBoundsBlockedSessionClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	done := make(chan error, 1)
	go func() {
		done <- drainHTTPServer(ctx, &http.Server{}, func() { close(entered); <-release })
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("session drain did not start")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("blocked session close escaped shutdown deadline")
	}
}

func TestSaveGlobalPresetDoesNotPromoteConnectionGrant(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, "kubernetes_delete_resource", ToolOverride{Enabled: new(true)}))
	require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "GlobalOnly"))
	h.relay.mu.Lock()
	saved := h.relay.cfg.UserPresets["GlobalOnly"]
	h.relay.mu.Unlock()
	require.NotContains(t, saved.Tools, "kubernetes_delete_resource")
	require.Contains(t, saved.Tools, "alpha_ping")
}

func TestGeneratedViewUsesSelectedScopePolicy(t *testing.T) {
	h := newHarness(t)
	const name = "resource_route_policy"
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(false), Confirm: new(false)}))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, name, ToolOverride{Enabled: new(true), Confirm: new(true)}))
	h.relay.mu.Lock()
	h.relay.catalog = append(h.relay.catalog, ToolInfo{
		MCPName: name, PluginID: "kubernetes", Scope: ScopeConnection, Status: StatusOK, ReadOnly: true,
		Resource: &ResourceBinding{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "prod"}, Operation: "resource.Get"},
	})
	h.relay.mu.Unlock()
	for _, tc := range []struct {
		scope   Scope
		enabled bool
		confirm bool
	}{
		{Scope{}, false, false},
		{Scope{PluginID: "kubernetes", ConnectionID: "prod"}, true, true},
	} {
		views, err := h.service.ListTools(tc.scope)
		require.NoError(t, err)
		found := false
		for _, view := range views {
			if view.MCPName == name {
				found = true
				require.Equal(t, "prod", view.ConnectionID)
				require.Equal(t, tc.enabled, view.Enabled)
				require.Equal(t, tc.confirm, view.Confirm)
				require.Equal(t, "override", view.EnabledSource)
			}
		}
		require.True(t, found, "generated route view missing")
	}
}

func TestActualHTTPCallsRetainOneHostSessionAfterInitializeResponse(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	var mu sync.Mutex
	var accepted []AuditEvent
	h.relay.authority.SetAudit(func(event AuditEvent) {
		if event.Outcome == "admitted" {
			mu.Lock()
			accepted = append(accepted, event)
			mu.Unlock()
		}
	})
	for range 2 {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "kubernetes_list_connections"})
		require.NoError(t, err)
		require.False(t, result.IsError, "real HTTP session must outlive the initialize POST")
	}
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, accepted, 2)
	require.NotEmpty(t, accepted[0].SessionID)
	require.Equal(t, accepted[0].SessionID, accepted[1].SessionID)
	require.Equal(t, accepted[0].CredentialID, accepted[1].CredentialID)
}

func TestActualHTTPDeleteCancelsPendingConsentBeforeSDKDrain(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	callCtx, cancelCall := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelCall()
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		_, _ = session.CallTool(callCtx, &mcp.CallToolParams{
			Name: "kubernetes_list_namespaces", Arguments: map[string]any{"connection_id": "prod"},
		})
	}()
	pending := h.presenter.next(t)
	require.Equal(t, "exact", pending.request.Stage)
	require.Equal(t, "list_namespaces", pending.request.Target.Action)
	require.Equal(t, string(sdkaction.EffectRead), pending.request.Effect)
	require.True(t, pending.request.ProviderDeclared, "a custom read claim is not a host classification")
	sessionID := ""
	for native := range h.relay.gens.newestServer().Sessions() {
		sessionID = native.ID()
	}
	require.NotEmpty(t, sessionID, "stateful HTTP must expose the host-issued SDK selector")
	deleteCtx, cancelDelete := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelDelete()
	// The SDK consumes Header.Get; reject duplicates rather than bypassing
	// authority retirement while the SDK drains the first selected session.
	duplicate, err := http.NewRequestWithContext(deleteCtx, http.MethodDelete, h.url, nil)
	require.NoError(t, err)
	duplicate.Header.Set("Authorization", "Bearer "+h.token)
	duplicate.Header.Add("Mcp-Session-Id", sessionID)
	duplicate.Header.Add("Mcp-Session-Id", sessionID)
	rejected, err := http.DefaultClient.Do(duplicate)
	require.NoError(t, err)
	rejected.Body.Close()
	require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
	require.NoError(t, pending.ctx.Err(), "rejected selector must not revoke pending consent")
	request, err := http.NewRequestWithContext(deleteCtx, http.MethodDelete, h.url, nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+h.token)
	request.Header.Set("Mcp-Session-Id", sessionID)
	deleteDone := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				err = fmt.Errorf("DELETE returned %d", response.StatusCode)
			}
		}
		deleteDone <- err
	}()
	receiveRelay(t, pending.ctx.Done())
	pending.decide <- true // A reply after close-start must not reach dispatch.
	select {
	case err := <-deleteDone:
		require.NoError(t, err)
	case <-deleteCtx.Done():
		t.Fatal("DELETE waited for consent instead of canceling it")
	}
	select {
	case <-callDone:
	case <-callCtx.Done():
		t.Fatal("deleted session retained its accepted RPC")
	}
	h.tools.mu.Lock()
	defer h.tools.mu.Unlock()
	require.Empty(t, h.tools.calls, "deleted consent must not dispatch native tools")
}

func TestActualHTTPRejectsNullObjectArguments(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "kubernetes_list_connections", Arguments: json.RawMessage(`null`),
	})
	require.Error(t, err)
}

func TestActualHTTPNativeFailureIsSafeToolErrorNotCancellation(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	h.tools.mu.Lock()
	h.tools.callErr = errors.New("private native diagnostic")
	h.tools.mu.Unlock()
	result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}}, true)
	require.NoError(t, err, "authority cleanup cancellation must not replace a native error")
	require.True(t, result.IsError)
	require.Len(t, result.Content, 1)
	require.Equal(t, "tool invocation failed", result.Content[0].(*mcp.TextContent).Text)
	h.tools.mu.Lock()
	firstCalls := len(h.tools.calls)
	h.tools.callErr = nil
	h.tools.mu.Unlock()
	require.Equal(t, 1, firstCalls, "regression must reach real provider dispatch")
	next, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}}, true)
	require.NoError(t, err, "a provider error must not retire the actual MCP session")
	require.False(t, next.IsError)
	require.Equal(t, map[string]any{"pong": true}, next.StructuredContent)
	h.tools.mu.Lock()
	defer h.tools.mu.Unlock()
	require.Len(t, h.tools.calls, 2)
}

func TestActualHTTPCallerCancellationStillCancelsNativeWork(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	entered, cancelled := make(chan struct{}), make(chan struct{})
	h.tools.mu.Lock()
	h.tools.callHook = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}
	h.tools.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := asyncRelayTool(ctx, session, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}})
	h.presenter.next(t).decide <- true
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("native dispatch did not start")
	}
	cancel()
	select {
	case reply := <-done:
		require.Error(t, reply.err)
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not end the RPC")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not reach native work")
	}
}

type laneHTTPConnections struct {
	*fakeConnections
	observer catalogObserver
}

func (s *laneHTTPConnections) ObserveCatalog(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute,
) (resourcev2.Catalog, resource.Observation, error) {
	return s.observer.ObserveCatalog(ctx, pluginID, route)
}

func (s *laneHTTPConnections) ObserveActions(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string,
) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return s.observer.ObserveActions(ctx, pluginID, route, typ)
}

func (s *laneHTTPConnections) ResolveToolTarget(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string,
) (resourcev2.ReadTarget, error) {
	return s.observer.ResolveToolTarget(ctx, pluginID, route, resourceType)
}

func TestResourceReadLanesAndConsentThroughHTTP(t *testing.T) {
	h := newHarness(t)
	controller, source := generatedController(t)
	source.gets = true
	source.actions = true
	service := newLaneService(t, controller)
	metrics := &fakeMetricReader{}
	h.relay.connections = &laneHTTPConnections{
		fakeConnections: &fakeConnections{
			Service:     service,
			connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
		},
		observer: service,
	}
	h.relay.metrics = metrics
	h.relay.resync()
	session := h.connect(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tools := laneTools(t, service, ResourceReaders{Metrics: metrics})
	events := findGenerated(t, tools, "route-a", opGetResourceEvents)
	telemetry := func(operation string, arguments map[string]any) (*mcp.CallToolResult, error) {
		return session.CallTool(ctx, &mcp.CallToolParams{
			Name: "fixture_resource_telemetry",
			Arguments: map[string]any{
				"connection_id": "route-a", "operation": operation, "resource_type": "opaque/items", "arguments": arguments,
			},
		})
	}
	result, err := telemetry("events", map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 257})
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Zero(t, service.eventCalls)
	result, err = telemetry("events", map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 20})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, uint32(20), service.eventLimit)
	metric := findGenerated(t, tools, "route-a", opMetricQuery)
	result, err = telemetry("metrics", map[string]any{
		"reference": laneReference(metric, "opaque/items"), "metricIDs": []string{"foreign"}, "shape": "current",
	})
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Nil(t, metrics.request)
	metrics.response = &sdkmetric.QueryResponse{
		Success: true,
		Results: []sdkmetric.MetricResult{{CurrentValue: &sdkmetric.CurrentValue{MetricID: "cpu", Value: 0.25}}},
	}
	result, err = telemetry("metrics", map[string]any{
		"reference": laneReference(metric, "opaque/items"), "metricIDs": []string{"cpu"}, "shape": "current",
	})
	require.NoError(t, err)
	require.False(t, result.IsError)
	payload, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var metricResult ResourceMetricsResult
	require.NoError(t, json.Unmarshal(payload, &metricResult))
	require.Equal(t, "cpu", metricResult.Results[0].CurrentValue.MetricID)
	require.InDelta(t, 0.25, metricResult.Results[0].CurrentValue.Value, 1e-10)
	action := findGenerated(t, tools, "route-a", "resource.Action")
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "fixture_resource_action", ToolOverride{Enabled: new(true)}))
	input := map[string]any{
		"kind": "map", "value": map[string]any{"amount": map[string]any{"kind": "int64", "value": "7"}},
	}
	// The group asks first, and the action it resolves to asks again: consent is bound to the exact operation.
	result, err = h.presenter.call(ctx, t, session, &mcp.CallToolParams{
		Name: "fixture_resource_action",
		Arguments: map[string]any{
			"connection_id": "route-a", "operation": "action", "resource_type": action.Resource.Type, "action": action.Resource.Action,
			"arguments": map[string]any{"input": input},
		},
	}, true, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, 1, source.actionCalls)
	require.Empty(t, h.activity.Snapshot().Records, "a mixed group resolving to a read must stay quiet")
}

// A person, and their own AI client, are told the name the person gave a connection wherever the relay says one: the connections it
// lists and the policy a person edits, for a plugin's own connections and for the ones it borrows from another plugin. The connection ID
// stays the key.
func TestRelayTellsAPersonTheNameTheyGaveAConnection(t *testing.T) {
	h := newHarness(t)
	fake, ok := h.relay.connections.(*fakeConnections)
	require.True(t, ok)
	fake.shown = map[string]string{"kubernetes/prod": "Live"}
	session := h.connect(t, nil)

	text, isError := callText(t, session, "kubernetes_list_connections", nil)
	require.False(t, isError, text)
	var listing struct {
		Connections []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"connections"`
	}
	require.NoError(t, json.Unmarshal([]byte(dataIn(t, text)), &listing))
	listed := map[string]string{}
	for _, connection := range listing.Connections {
		listed[connection.ID] = connection.Name
	}
	require.Equal(t, map[string]string{"prod": "Live", "test": "Test cluster"}, listed)
	// The state the host reads the connections from says the source's name of "prod" as well (LH8): it is a window's, and the relay says none of it.
	require.NotContains(t, text, "Production")

	policies, err := h.service.ListConnectionPolicies()
	require.NoError(t, err)
	policed := map[string]string{}
	for _, policy := range policies {
		policed[policy.PluginID+"/"+policy.ConnectionID] = policy.ConnectionName
	}
	require.Equal(t, map[string]string{"kubernetes/prod": "Live", "kubernetes/test": "Test cluster"}, policed)

	// The connections another plugin borrows say the names too, though the owner gives the plugin's backend the source's.
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = PresetAll
	tool := ToolInfo{MCPName: "flux_status", PluginID: "flux", PluginName: "Flux", Name: "status", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK}
	lending := &fakeConnections{shown: fake.shown, plugins: []string{"flux", "kubernetes"}, connections: fake.connections}
	relay := &Relay{cfg: cfg, catalog: []ToolInfo{tool}, connections: lending, registered: map[string]bool{"flux_status": true},
		discoveredBorrowed: map[string][]string{lentKey("flux", "kubernetes"): {"prod"}}}
	relay.borrowedConnections = func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
		return []sdktypes.Connection{{ID: "prod", Name: "Production"}}, nil
	}
	require.NoError(t, cfg.SetConnectionAccess(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"}, AccessAllowed))
	result, err := relay.listConnections(context.Background(), &cfg, ToolInfo{PluginID: "flux"})
	require.NoError(t, err)
	payload, ok := result.StructuredContent.(json.RawMessage)
	require.True(t, ok)
	var answer struct {
		Connections []connectionListing `json:"connections"`
	}
	require.NoError(t, json.Unmarshal(payload, &answer))
	borrowed := answer.Connections
	require.Len(t, borrowed, 1)
	require.Equal(t, "prod", borrowed[0].ID)
	require.Equal(t, "Live", borrowed[0].Name)

	borrowedPolicies, err := (&ServiceWrapper{Relay: relay}).ListConnectionPolicies()
	require.NoError(t, err)
	rows := map[string]string{}
	for _, policy := range borrowedPolicies {
		rows[policy.PluginID+"/"+policy.ConnectionID] = policy.ConnectionName
	}
	require.Equal(t, "Live", rows["flux/prod"])

	// The name a confirmation or a denial says is read from the plugin whose connection it is: the owner's for a borrowed one.
	ctx := context.Background()
	connection := sdktypes.Connection{ID: "prod", Name: "Production"}
	require.Equal(t, "Live", relay.shownName(ctx, ToolInfo{PluginID: "flux", ConnectionOwner: "kubernetes"}, connection))
	require.Equal(t, "Live", relay.shownName(ctx, ToolInfo{PluginID: "kubernetes"}, connection))
	require.Equal(t, "Production", relay.shownName(ctx, ToolInfo{PluginID: "flux"}, connection), "a plugin that has no such connection keeps the name it has")
	require.Equal(t, "Dev", relay.shownName(ctx, ToolInfo{PluginID: "kubernetes"}, sdktypes.Connection{ID: "dev", Name: "Dev"}), "and so does a connection nobody named")
}

// A denial names a connection only when the client may target it. For one the policy blocks, own or borrowed, the text holds the ID the
// client gave and neither the name a person gave it nor the source's: a client that guesses an ID learns nothing of the connection.
func TestRelayDenialOfABlockedConnectionNamesOnlyTheIDTheClientGave(t *testing.T) {
	h := newHarness(t)
	fake, ok := h.relay.connections.(*fakeConnections)
	require.True(t, ok)
	fake.shown = map[string]string{"kubernetes/prod": "Live line"}
	h.tools.mu.Lock()
	h.tools.plugins["flux"] = tools.PluginTools{
		Meta: config.PluginMeta{ID: "flux", Name: "Flux"},
		Tools: []sdkaction.Descriptor{{
			ID: "reconcile", Scope: sdkaction.ScopeConnection, ConnectionOwner: "kubernetes", Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil),
		}},
	}
	h.tools.mu.Unlock()
	h.relay.borrowedConnections = func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
		return []sdktypes.Connection{{ID: "prod", Name: "kind-prod"}, {ID: "test", Name: "kind-test"}}, nil
	}
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = PresetAll
	h.relay.mu.Unlock()
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "prod", AccessBlocked))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "flux", "kubernetes", "prod", AccessBlocked))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "flux", "kubernetes", "test", AccessAllowed))
	rediscover(h.relay)
	session := h.connect(t, nil)

	for _, tool := range []string{"kubernetes_list_namespaces", "flux_reconcile"} {
		text, isError := callText(t, session, tool, map[string]any{"connection_id": "prod"})
		require.True(t, isError, tool)
		if tool == "flux_reconcile" {
			// A connection that is borrowed and blocked (under its owner or for the borrower) answers as one that does not exist, so that
			// a client that guesses an ID learns nothing of whether it is blocked, not shared or not there.
			ghost, _ := callText(t, session, tool, map[string]any{"connection_id": "no-such"})
			require.Equal(t, ghost, text)
			require.Equal(t, grantDenied, text)
		} else {
			require.Equal(t, "tool "+tool+` is not permitted on connection "prod" by the Omniview AI Tools policy`, text)
		}
		for _, name := range []string{"Live line", "Production", "kind-prod"} {
			require.NotContains(t, text, name, tool)
		}
	}
}
