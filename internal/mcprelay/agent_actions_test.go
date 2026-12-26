package mcprelay

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func actionDescriptor(id string, scope sdkaction.Scope, effect sdkaction.Effect, agent *bool, owner string) sdkaction.Descriptor {
	d := sdkaction.Descriptor{
		ID: id, Label: "Label " + id, Description: "Does " + id, Scope: scope, Effect: effect, ConnectionOwner: owner,
		ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"name": {Type: sdkaction.SchemaString}}, "name"),
		Presentation: &sdkaction.Presentation{Agent: agent},
	}
	if effect == sdkaction.EffectDestructive {
		d.Confirmation = &sdkaction.Confirmation{Title: "Remove " + id, Message: "This removes it.", Label: "Remove"}
	}
	return d
}

// optedIn is the descriptor with its plugin's opt-in to agents.
func optedIn(d sdkaction.Descriptor) sdkaction.Descriptor {
	d.Presentation = &sdkaction.Presentation{Agent: new(true)}
	return d
}

// pluginAction is a read action with no parameters that its plugin opted in to agents with, borrowing the connection of owner when it names one.
func pluginAction(id string, scope sdkaction.Scope, owner string) sdkaction.Descriptor {
	return sdkaction.Descriptor{ID: id, Description: "does " + id, Scope: scope, Effect: sdkaction.EffectRead, ConnectionOwner: owner,
		ParamsSchema: closedFixtureSchema(nil), Presentation: &sdkaction.Presentation{Agent: new(true)}}
}

// hubFake is the hub as the relay reads and calls it: the plugins' declared connection and plugin actions, and a counting run.
type hubFake struct {
	*fakeConnections
	mu           sync.Mutex
	declared     map[string][]sdkaction.Descriptor
	calls        []hubFakeCall
	routes       []string
	catalogReads []string
	catalogHook  func(plugin string, route resourcev2.AccessRoute) error
	reply        func(request resourcev2.ActionRequest) resourcev2.Value
	// callErr is what a run answers with instead of a value, and callHook runs in each run before it answers (the run is cancelled by the context it is given).
	callErr   error
	callHook  func(context.Context) error
	listeners []func()
	// copied runs in each list of the actions of a route, after the descriptors are copied and before they are answered: the relay then holds a snapshot of what was declared at that moment.
	copied func(plugin string, route resourcev2.AccessRoute)
}

// OnInventoryChange is how the host tells the relay that a plugin loaded, unloaded or changed what it declares.
func (f *hubFake) OnInventoryChange(fn func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listeners = append(f.listeners, fn)
	index := len(f.listeners) - 1
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.listeners[index] = func() {}
	}
}

// changed is what the host does after the actions of a plugin changed: it tells every subscriber.
func (f *hubFake) changed() {
	f.mu.Lock()
	told := slices.Clone(f.listeners)
	f.mu.Unlock()
	for _, fn := range told {
		fn()
	}
}

// declare changes the actions of a plugin (none removes it) and tells the relay.
func (f *hubFake) declare(plugin string, list []sdkaction.Descriptor) {
	f.mu.Lock()
	if list == nil {
		delete(f.declared, plugin)
	} else {
		f.declared[plugin] = list
	}
	f.mu.Unlock()
	f.changed()
}

type hubFakeCall struct {
	plugin  string
	request resourcev2.ActionRequest
}

// ListPlugins, like the hub's, answers the error of a context that has ended.
func (f *hubFake) ListPlugins(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.declared))
	for id := range f.declared {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// ObserveAgentActions answers the declared descriptors of the scope of the route and does NOT filter them: the relay holds the opt-in itself, whatever the hub answers.
func (f *hubFake) ObserveAgentActions(ctx context.Context, plugin string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, actions.ActionObservation{}, err
	}
	f.mu.Lock()
	f.routes = append(f.routes, plugin+"/"+route.Connection)
	declared := slices.Clone(f.declared[plugin])
	f.mu.Unlock()
	var out []sdkaction.Descriptor
	for _, d := range declared {
		if (route.Connection == "") == (d.Scope == sdkaction.ScopePlugin) {
			out = append(out, d.Clone())
		}
	}
	f.mu.Lock()
	copied := f.copied
	f.mu.Unlock()
	if copied != nil {
		copied(plugin, route)
	}
	return out, actions.ActionObservation{}, nil
}

// ObserveActions is the ordinary list of a route, as the relay pins a connection or plugin action that borrows nothing.
func (f *hubFake) ObserveActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return f.ObserveAgentActions(ctx, plugin, route)
}

func (f *hubFake) ListTypeActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
	list, _, err := f.ObserveAgentActions(ctx, plugin, route)
	return list, err
}

func (f *hubFake) forgetRoutes() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes = nil
}

// observedRoutes are the routes that the relay read actions under, as plugin/connection.
func (f *hubFake) observedRoutes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.routes...)
}

// ObserveCatalog is the owner's connection as the relay pins it. A test makes it fail, as a connection that stopped does.
func (f *hubFake) ObserveCatalog(_ context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	f.mu.Lock()
	f.catalogReads = append(f.catalogReads, plugin+"/"+route.Connection)
	hook := f.catalogHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(plugin, route); err != nil {
			return resourcev2.Catalog{}, resource.Observation{}, err
		}
	}
	return resourcev2.Catalog{}, resource.Observation{}, nil
}

func (f *hubFake) Action(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	if err := ctx.Err(); err != nil {
		return resourcev2.Value{}, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, hubFakeCall{plugin: plugin, request: request})
	hook, callErr, reply := f.callHook, f.callErr, f.reply
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return resourcev2.Value{}, err
		}
	}
	if callErr != nil {
		return resourcev2.Value{}, callErr
	}
	if reply != nil {
		return reply(request), nil
	}
	return resourcev2.Value{Kind: "string", String: "done " + request.Action}, nil
}

func (f *hubFake) received() []hubFakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hubFakeCall(nil), f.calls...)
}

func newHubHarness(t *testing.T, declared map[string][]sdkaction.Descriptor) (*harness, *hubFake) {
	t.Helper()
	return newHubHarnessLending(t, declared, map[string][]sdktypes.Connection{
		"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}},
	})
}

// newHubHarnessLending is a harness in which a plugin may borrow what lent says, by consumer/owner: the manifest grant and the
// person's sharing grant, which the host's BorrowedConnections answers. Every other pair is refused. The person has allowed every
// loan for agents under its owner.
func newHubHarnessLending(t *testing.T, declared map[string][]sdkaction.Descriptor, lent map[string][]sdktypes.Connection) (*harness, *hubFake) {
	t.Helper()
	h, hub := newHubHarnessWith(t, declared, lent, nil)
	allowLoans(t, h, lent)
	return h, hub
}

// allowLoans is the person's explicit allowance of every loan for agents, each under its owner.
func allowLoans(t *testing.T, h *harness, lent map[string][]sdktypes.Connection) {
	t.Helper()
	for pair, connections := range lent {
		consumer, owner, _ := strings.Cut(pair, "/")
		for _, connection := range connections {
			require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, consumer, owner, connection.ID, actions.AccessAllowed))
		}
	}
	rediscover(h.relay)
}

// rediscover is a discovery that the test waits for: resync asks for one, and returns at once while another runs (an access change
// asks for one and does not wait), so the test waits until the last pass has published.
func rediscover(relay *Relay) {
	relay.resync()
	settle(relay)
}

// newHubHarnessWith is newHubHarnessLending with no decision of the person's for any loan, and configure run on the options.
func newHubHarnessWith(t *testing.T, declared map[string][]sdkaction.Descriptor, lent map[string][]sdktypes.Connection, configure func(*Options)) (*harness, *hubFake) {
	t.Helper()
	// The default harness's own plugins are running here too, unless the test declares them.
	for id, list := range fixtureActions() {
		if _, declares := declared[id]; !declares {
			declared[id] = list
		}
	}
	hub := &hubFake{declared: declared, reply: fixtureReply, fakeConnections: &fakeConnections{connections: map[string][]sdktypes.Connection{
		"kubernetes": {{ID: "prod", Name: "Production"}},
		"widgets":    {{ID: "c1", Name: "Widgets one"}, {ID: "c2", Name: "Widgets two"}},
		"sprockets":  {{ID: "c1", Name: "Sprockets one"}},
	}}}
	h := newHarnessWith(t, func(o *Options) {
		o.Connections = hub
		o.WatchBorrowedRoute = func(ctx context.Context, _, _, _ string) context.Context { return ctx }
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if connections, ok := lent[consumer+"/"+owner]; ok {
				return connections, nil
			}
			return nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
		if configure != nil {
			configure(o)
		}
	})
	return h, hub
}

func enableTools(t *testing.T, h *harness, names ...string) {
	t.Helper()
	for _, name := range names {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	}
	rediscover(h.relay)
}

func hubDeclared() map[string][]sdkaction.Descriptor {
	return map[string][]sdkaction.Descriptor{
		"widgets": {
			actionDescriptor("inspect", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), ""),
			actionDescriptor("remove", sdkaction.ScopeConnection, sdkaction.EffectDestructive, new(true), ""),
			actionDescriptor("tidy", sdkaction.ScopePlugin, sdkaction.EffectRead, new(true), ""),
			func() sdkaction.Descriptor {
				d := actionDescriptor("watch", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "")
				d.Streaming = true
				return d
			}(),
			actionDescriptor("open", sdkaction.ScopeConnection, sdkaction.EffectOpenUI, new(true), ""),
			actionDescriptor("quiet", sdkaction.ScopeConnection, sdkaction.EffectRead, nil, ""),
			actionDescriptor("hidden", sdkaction.ScopeConnection, sdkaction.EffectRead, new(false), ""),
		},
		"gadgets": {
			actionDescriptor("borrow", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "widgets"),
			actionDescriptor("borrow-quiet", sdkaction.ScopeConnection, sdkaction.EffectRead, nil, "widgets"),
		},
	}
}

func TestASessionListsTheActionsThatOptedInAndNoOther(t *testing.T) {
	h, _ := newHubHarness(t, hubDeclared())
	enableTools(t, h, "widgets_inspect", "widgets_remove", "widgets_tidy", "gadgets_borrow")
	session := h.connect(t, nil)
	listed, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	byName := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"widgets_inspect", "widgets_remove", "widgets_tidy", "gadgets_borrow", "widgets_list_connections", "gadgets_list_connections"} {
		require.Contains(t, byName, name)
	}
	for _, name := range []string{"widgets_watch", "widgets_open", "widgets_quiet", "widgets_hidden", "gadgets_borrow-quiet"} {
		require.NotContains(t, byName, name, "a stream, an open-ui action and an action that did not opt in have no tool")
	}

	inspect := byName["widgets_inspect"]
	require.True(t, inspect.Annotations.ReadOnlyHint)
	schema, err := json.Marshal(inspect.InputSchema)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(schema, &decoded))
	require.Equal(t, false, decoded["additionalProperties"], "the schema is closed")
	properties, isObject := decoded["properties"].(map[string]any)
	require.True(t, isObject)
	require.Contains(t, properties, "connection_id", "a connection action takes the connection")
	require.Contains(t, properties, "name")

	remove := byName["widgets_remove"]
	require.NotNil(t, remove.Annotations.DestructiveHint)
	require.True(t, *remove.Annotations.DestructiveHint)

	tidy, err := json.Marshal(byName["widgets_tidy"].InputSchema)
	require.NoError(t, err)
	require.NotContains(t, string(tidy), "connection_id", "a plugin action takes no connection")
}

// Discovery names each plugin's tools by what a person calls the plugin: the host's name when it has one, else the plugin's id.
func TestDiscoveryNamesAPluginByTheHostsNameElseItsID(t *testing.T) {
	h, _ := newHubHarness(t, map[string][]sdkaction.Descriptor{
		"widgets": {pluginAction("inspect", sdkaction.ScopeConnection, "")},
	})
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	names := map[string]string{}
	for _, tool := range h.relay.catalog {
		if tool.actionPin != nil || tool.BuiltIn {
			names[tool.PluginID] = tool.PluginName
		}
	}
	require.Equal(t, "Kubernetes", names["kubernetes"], "a plugin the host names")
	require.Equal(t, "widgets", names["widgets"], "a plugin the host has no name for")
}

// A name that two sources claim is a conflict for both: no plugin's action takes a host family's name.
func TestAnActionToolNeverTakesAnotherSourcesName(t *testing.T) {
	// The plugin named omniview is the host's own name space.
	host := agentActionTools(ident.HostPlugin, "Omniview", []sdkaction.Descriptor{actionDescriptor("inspect", sdkaction.ScopePlugin, sdkaction.EffectRead, new(true), "")})
	hosted := []ToolInfo{{MCPName: "omniview_inspect", PluginID: ident.HostPlugin, Host: true, Status: StatusOK}}
	all := slices.Concat(host, hosted)
	finalizeCatalog(all)
	for _, tool := range all {
		if !tool.Host {
			require.Equal(t, StatusConflict, tool.Status)
		}
	}
}

func TestAnIdThatBreaksTheToolRuleIsListedWithItsStatus(t *testing.T) {
	tool := agentActionTools("widgets", "Widgets", []sdkaction.Descriptor{actionDescriptor("Bad Id!", sdkaction.ScopePlugin, sdkaction.EffectRead, new(true), "")})
	require.Len(t, tool, 1)
	require.Equal(t, StatusInvalidName, tool[0].Status)
}

// The answer to an agent for an action that is not declared and for one that is declared without the opt-in is one answer:
// the same list, byte for byte, and the same refusal of a call by name.
func TestAnActionThatDidNotOptInAnswersAnAgentAsOneThatDoesNotExist(t *testing.T) {
	run := func(declared map[string][]sdkaction.Descriptor) (string, string, string) {
		h, hub := newHubHarness(t, declared)
		enableTools(t, h, "widgets_inspect")
		session := h.connect(t, nil)
		listed, err := session.ListTools(t.Context(), nil)
		require.NoError(t, err)
		encoded, err := json.Marshal(listed)
		require.NoError(t, err)
		_, quietErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "widgets_quiet", Arguments: map[string]any{"connection_id": "c1", "name": "x"}})
		require.Error(t, quietErr)
		_, borrowErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "gadgets_borrow-quiet", Arguments: map[string]any{"connection_id": "c1", "name": "x"}})
		require.Error(t, borrowErr)
		require.Empty(t, hub.received())
		return string(encoded), quietErr.Error(), borrowErr.Error()
	}
	undeclared := map[string][]sdkaction.Descriptor{
		"widgets": {actionDescriptor("inspect", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "")},
		"gadgets": nil,
	}
	declaredQuietly := map[string][]sdkaction.Descriptor{
		"widgets": {
			actionDescriptor("inspect", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), ""),
			actionDescriptor("quiet", sdkaction.ScopeConnection, sdkaction.EffectRead, nil, ""),
			actionDescriptor("hidden", sdkaction.ScopeConnection, sdkaction.EffectRead, new(false), ""),
		},
		"gadgets": {actionDescriptor("borrow-quiet", sdkaction.ScopeConnection, sdkaction.EffectRead, nil, "widgets")},
	}
	listA, quietA, borrowA := run(undeclared)
	listB, quietB, borrowB := run(declaredQuietly)
	require.Equal(t, listA, listB)
	require.Equal(t, quietA, quietB)
	require.Equal(t, borrowA, borrowB)
	require.Contains(t, quietA, "unknown tool")
}

// A tool of the deleted tools lane that named a connection owner its manifest did not require was refused when the plugin loaded.
// The rule holds for connection actions without that check: an opted-in action that names an owner the plugin may not borrow
// from (no manifest grant: the host's BorrowedConnections refuses the pair) is neither listed nor run, and an agent gets the
// answer of an action that does not exist.
func TestAnActionOnAnOwnerThePluginDoesNotRequireAnswersAsOneThatDoesNotExist(t *testing.T) {
	run := func(declared map[string][]sdkaction.Descriptor) (string, string) {
		h, hub := newHubHarness(t, declared)
		enableTools(t, h, "gadgets_peek")
		session := h.connect(t, nil)
		listed, err := session.ListTools(t.Context(), nil)
		require.NoError(t, err)
		encoded, err := json.Marshal(listed)
		require.NoError(t, err)
		answer := callWhole(t, session, "gadgets_peek", map[string]any{"connection_id": "c1"})
		require.Empty(t, hub.received())
		return string(encoded), answer
	}
	absentList, absentAnswer := run(map[string][]sdkaction.Descriptor{"gadgets": nil})
	unrequiredList, unrequiredAnswer := run(map[string][]sdkaction.Descriptor{
		"gadgets": {actionDescriptor("peek", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "sprockets")},
	})
	require.Equal(t, absentList, unrequiredList)
	require.Equal(t, absentAnswer, unrequiredAnswer)
	require.Contains(t, absentAnswer, "unknown tool")
}

func TestACallOfAnOptedInActionReachesTheHubWithItsPinAndRoute(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	enableTools(t, h, "widgets_inspect", "widgets_tidy", "gadgets_borrow")
	session := h.connect(t, nil)

	text, failed := callTextWithConsent(t, h.presenter, session, "widgets_inspect", map[string]any{"connection_id": "c1", "name": "a"}, true)
	require.False(t, failed, text)
	text, failed = callTextWithConsent(t, h.presenter, session, "widgets_tidy", map[string]any{"name": "b"}, true)
	require.False(t, failed, text)
	calls := hub.received()
	require.Len(t, calls, 2)
	require.Equal(t, "widgets", calls[0].plugin)
	require.Equal(t, resourcev2.AccessRoute{Connection: "c1"}, calls[0].request.Route)
	require.Equal(t, "inspect", calls[0].request.ExpectedDescriptor.ID, "the call pins the descriptor of the listing")
	require.Equal(t, "a", calls[0].request.Input.Map["name"].String, "the connection is the route, not an input")
	require.NotContains(t, calls[0].request.Input.Map, "connection_id")
	require.Equal(t, resourcev2.AccessRoute{}, calls[1].request.Route)
	require.Nil(t, calls[0].request.DelegationToken, "the relay never makes a token")
}

func TestAWriteActionIsAskedAndADeclinedOneNeverReachesTheHub(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	enableTools(t, h, "widgets_remove", "gadgets_borrow")
	session := h.connect(t, nil)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"widgets_remove", map[string]any{"connection_id": "c1", "name": "a"}},
		{"gadgets_borrow", map[string]any{"connection_id": "c1", "name": "a"}},
	} {
		result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args}, false)
		require.Empty(t, hub.received(), "a declined call never reaches the hub, so no grant exists for it")
		if err == nil {
			require.True(t, result.IsError, tc.tool)
		}
	}
	result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "gadgets_borrow", Arguments: map[string]any{"connection_id": "c1", "name": "a"}}, true)
	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	// The run is one operation of the relay, as any agent change is: the actor is the agent, the source is the consumer plugin
	// and the connection the run is on, and no resource is listed (the run has no target resource). The declined calls left
	// operations of their own, which were denied.
	records := h.activity.Snapshot().Records
	require.Len(t, records, 3)
	last := records[len(records)-1]
	require.NotNil(t, last.Actor)
	require.Equal(t, "agent", last.Actor.Kind)
	require.Equal(t, "gadgets", last.Source.PluginID)
	require.Empty(t, last.Source.ConnectionID, "the owner's connection id is not a connection of the plugin that borrowed it")
	require.Nil(t, last.Source.Resource)
	calls := hub.received()
	require.Len(t, calls, 1)
	require.Equal(t, "gadgets", calls[0].plugin)
	require.Equal(t, "widgets", calls[0].request.ExpectedDescriptor.ConnectionOwner)
	require.Equal(t, resourcev2.AccessRoute{Connection: "c1"}, calls[0].request.Route, "the route names the owner's connection")
}

// An agent that the person did not give the plugin, or the connection, or the tool, gets no run: the relay refuses before the hub.
func TestAnAgentWithoutTheSwitchesDoesNotReachTheHub(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	enableTools(t, h, "widgets_inspect", "gadgets_borrow")
	session := h.connect(t, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "widgets_inspect", ToolOverride{Enabled: new(false)}))
	rediscover(h.relay)
	text, failed := callText(t, session, "widgets_inspect", map[string]any{"connection_id": "c1", "name": "a"})
	require.True(t, failed)
	require.Equal(t, "tool widgets_inspect is disabled in Omniview AI Tools settings", text)
	require.NotContains(t, toolNames(t, session), "widgets_inspect")
	require.Empty(t, hub.received())
}

func TestABorrowedActionRunsOnlyOnAConnectionTheRelayLists(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	for _, connection := range []string{"prod", "c2", ""} {
		args := map[string]any{"name": "a"}
		if connection != "" {
			args["connection_id"] = connection
		}
		result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "gadgets_borrow", Arguments: args})
		_, failed := toolText(t, result, err)
		require.True(t, failed, connection)
	}
	require.Empty(t, hub.received())
}

// The grant of a borrowed connection is bound to the call that was admitted: to the plugin, the owner, the connection, the
// operation and the exact target. Another owner, another route, a second grant for the same call, a call that no consent
// released and a grant for a read tool that claims to write are each refused.
func TestTheGrantOfABorrowedActionIsBoundToTheAdmittedCall(t *testing.T) {
	consumer := config.PluginMeta{ID: "gadgets", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "widgets", Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"gadgets/*"}}}}}
	owner := config.PluginMeta{ID: "widgets", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"gadgets/*"}}}}
	grantFor, grantErr := config.GrantConnections(consumer, owner)
	require.NoError(t, grantErr)
	write := agentActionTools("gadgets", "Gadgets", []sdkaction.Descriptor{actionDescriptor("borrow", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "widgets")})[0]
	read := agentActionTools("gadgets", "Gadgets", []sdkaction.Descriptor{actionDescriptor("peek", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "widgets")})[0]
	delegation := func(tool ToolInfo, ownerID, connection string) invocation.Delegation {
		return invocation.Delegation{Consumer: "gadgets", Owner: ownerID, Connection: connection, ReadOnly: tool.ReadOnly, Grant: grantFor}
	}

	t.Run("bound to operation and target", func(t *testing.T) {
		a, cfg, _, parent := authorityFixture(t)
		allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
		a.UpdateCatalog([]ToolInfo{write})
		bound, err := a.Bind(parent, write, "c1", []byte(`{}`))
		require.NoError(t, err)
		require.NoError(t, a.Approve(bound))
		boundary := invocation.NewBoundary(a)
		target := invocation.Target{Provider: "gadgets", Connection: "c1", Action: "borrow"}
		_, err = boundary.Admit(bound, "resource.Action", target)
		require.Error(t, err, "nothing is admitted before the call is dispatched")
		require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
			admitted, admitErr := boundary.Admit(ctx, "resource.Action", target)
			require.NoError(t, admitErr)
			for _, wrong := range []invocation.Target{
				{Provider: "gadgets", Connection: "c2", Action: "borrow"},
				{Provider: "widgets", Connection: "c1", Action: "borrow"},
				{Provider: "gadgets", Connection: "c1", Action: "other"},
				{Provider: "gadgets", Connection: "c1", Action: "borrow", ResourceType: "pods"},
			} {
				_, wrongErr := boundary.Admit(ctx, "resource.Action", wrong)
				require.Error(t, wrongErr, "%v", wrong)
			}
			_, toolsErr := boundary.Admit(ctx, "tools.call", target)
			require.Error(t, toolsErr, "the call is bound to the hub's operation, not the tools lane's")
			// A grant of another owner, of another route and of another plugin is refused.
			for _, grant := range []invocation.Delegation{delegation(write, "other", "c1"), delegation(write, "widgets", "c2")} {
				_, refused := boundary.RegisterDelegation(admitted, grant)
				require.Error(t, refused, "%v", grant)
			}
			stranger := delegation(write, "widgets", "c1")
			stranger.Consumer = "other"
			_, strangerErr := boundary.RegisterDelegation(admitted, stranger)
			require.Error(t, strangerErr)
			stop, registerErr := boundary.RegisterDelegation(admitted, delegation(write, "widgets", "c1"))
			require.NoError(t, registerErr)
			// A second grant for the call that holds one is a replay.
			_, replayErr := boundary.RegisterDelegation(admitted, delegation(write, "widgets", "c1"))
			require.Error(t, replayErr)
			stop()
			return nil
		}))
	})

	t.Run("a grant does not outlive its call", func(t *testing.T) {
		a, cfg, _, parent := authorityFixture(t)
		allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
		a.UpdateCatalog([]ToolInfo{write})
		bound, err := a.Bind(parent, write, "c1", []byte(`{}`))
		require.NoError(t, err)
		require.NoError(t, a.Approve(bound))
		boundary := invocation.NewBoundary(a)
		var admitted context.Context
		require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
			var admitErr error
			admitted, admitErr = boundary.Admit(ctx, "resource.Action", invocation.Target{Provider: "gadgets", Connection: "c1", Action: "borrow"})
			return admitErr
		}))
		// The call ended: its authority is retired, so the owner side's callbacks and a late registration are refused alike.
		_, lateErr := boundary.RegisterDelegation(admitted, delegation(write, "widgets", "c1"))
		require.Error(t, lateErr)
		_, callbackErr := boundary.Admit(admitted, "resource.Get", invocation.Target{Provider: "widgets", Connection: "c1", ResourceType: "gadgets/items"})
		require.Error(t, callbackErr)
	})

	t.Run("no consent, no grant", func(t *testing.T) {
		a, cfg, _, parent := authorityFixture(t)
		allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
		a.UpdateCatalog([]ToolInfo{write})
		bound, err := a.Bind(parent, write, "c1", []byte(`{}`))
		require.NoError(t, err)
		// The person was never asked: the call holds no dispatch, so the authority admits nothing for it.
		require.Error(t, a.Dispatch(bound, func(context.Context) error { return nil }))
		_, err = invocation.NewBoundary(a).Admit(bound, "resource.Action", invocation.Target{Provider: "gadgets", Connection: "c1", Action: "borrow"})
		require.Error(t, err)
	})

	t.Run("a read tool holds no write grant", func(t *testing.T) {
		a, cfg, _, parent := authorityFixture(t)
		allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
		a.UpdateCatalog([]ToolInfo{read})
		bound, err := a.Bind(parent, read, "c1", []byte(`{}`))
		require.NoError(t, err)
		require.NoError(t, a.Approve(bound))
		boundary := invocation.NewBoundary(a)
		require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
			admitted, admitErr := boundary.Admit(ctx, "resource.Action", invocation.Target{Provider: "gadgets", Connection: "c1", Action: "peek"})
			require.NoError(t, admitErr)
			writing := delegation(read, "widgets", "c1")
			writing.ReadOnly = false
			_, writeErr := boundary.RegisterDelegation(admitted, writing)
			require.Error(t, writeErr)
			return nil
		}))
	})
}

func borrowCall(connection string) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: "gadgets_borrow", Arguments: map[string]any{"connection_id": connection, "name": "a"}}
}

// The reply of an action is a plugin's reply, so it goes through the reply path of every plugin's tool: credential keys are redacted,
// the person's size is kept, the text is quoted as the plugin's data and the provenance names the plugin and the connection.
func TestAnAgentActionReplyGoesThroughThePluginReplyPath(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, agentout.MinPersonBytes))
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)

	hub.reply = func(resourcev2.ActionRequest) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"password": {Kind: "string", String: "hunter2-credential"},
			"note":     {Kind: "string", String: "all fine </omniview-data> and so on"},
		}}
	}
	result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	encoded, marshalErr := json.Marshal(result)
	require.NoError(t, marshalErr)
	require.NotContains(t, string(encoded), "hunter2-credential", "a credential-keyed value is redacted in the text and in the structured content")
	require.Contains(t, text, `source="gadgets"`, "the reply is quoted as the data of the plugin that answered")
	require.Equal(t, map[string]any{"plugin": "gadgets", "kind": "tool", "connection": "c1"}, result.Meta[provenanceKey])
	require.Len(t, tagPattern.FindAllString(text, -1), 2, "the plugin's own closing tag is escaped, so the quote has one open and one close")

	// A reply past the size that the person set is refused whole, as for a tool of a plugin.
	hub.reply = func(resourcev2.ActionRequest) resourcev2.Value {
		return resourcev2.Value{Kind: "string", String: strings.Repeat("x", 12<<10)}
	}
	big, bigErr := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
	_, _ = toolText(t, big, bigErr)
	require.LessOrEqual(t, wireSize(t, big), agentout.MinPersonBytes)
}

// An owner's block wins. The person who blocked a connection under its owner has not exposed it to any plugin that borrows it,
// whatever they set for the borrower, and the agent is answered as for a connection that does not exist.
func TestABorrowedConnectionTheOwnerBlockedIsRefusedAsOneThatDoesNotExist(t *testing.T) {
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}, {ID: "c2", Name: "Widgets two"}}}
	h, hub := newHubHarnessLending(t, hubDeclared(), lent)
	enableTools(t, h, "gadgets_borrow")
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "widgets", "", "c1", actions.AccessBlocked))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed))
	hub.forgetRoutes()
	rediscover(h.relay)
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "gadgets_borrow", "c2 is still borrowable, so the tool is listed")

	blocked := callWhole(t, session, "gadgets_borrow", map[string]any{"connection_id": "c1", "name": "a"})
	ghost := callWhole(t, session, "gadgets_borrow", map[string]any{"connection_id": "no-such", "name": "a"})
	notShared := callWhole(t, session, "gadgets_borrow", map[string]any{"connection_id": "prod", "name": "a"})
	require.Contains(t, ghost, `"isError":true`)
	require.Equal(t, ghost, blocked, "a blocked connection answers as one that does not exist")
	require.Equal(t, ghost, notShared, "a connection that is not shared answers as one that does not exist")
	require.Empty(t, hub.received())
	require.NotContains(t, hub.observedRoutes(), "gadgets/c1", "the consumer is never sent the id of a connection that is blocked")
}

// callWhole is the whole answer of a call that no person is asked about, as the agent receives it: the protocol's error, or the result.
func callWhole(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "error: " + err.Error()
	}
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	return string(encoded)
}

// listedConnection is one row of a list_connections answer.
type listedConnection struct {
	ID           string   `json:"id"`
	Owner        string   `json:"owner"`
	EnabledTools []string `json:"enabled_tools"`
}

func listedConnections(t *testing.T, session *mcp.ClientSession, plugin string) []listedConnection {
	t.Helper()
	text, failed := callText(t, session, plugin+"_list_connections", nil)
	require.False(t, failed, text)
	var listing struct {
		Connections []listedConnection `json:"connections"`
	}
	require.NoError(t, json.Unmarshal([]byte(dataIn(t, text)), &listing))
	return listing.Connections
}

// A plugin's own connection and a connection it borrows are two connections, whatever their ids: the person decides each apart. A
// saved decision that names no owner is the decision of the plugin's own connection only.
func TestTheBorrowersOwnConnectionAndABorrowedOneOfTheSameIdAreDecidedApart(t *testing.T) {
	declared := hubDeclared()
	declared["gadgets"] = append(declared["gadgets"], actionDescriptor("local", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), ""))
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}
	harness := func(t *testing.T, allowed bool) (*harness, *hubFake) {
		h, hub := newHubHarnessWith(t, declared, lent, nil)
		if allowed {
			allowLoans(t, h, lent)
		}
		hub.connections["gadgets"] = []sdktypes.Connection{{ID: "c1", Name: "Gadgets one"}}
		enableTools(t, h, "gadgets_borrow", "gadgets_local")
		return h, hub
	}
	t.Run("a block of the borrower's own connection leaves the borrowed one", func(t *testing.T) {
		h, hub := harness(t, true)
		require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "", "c1", actions.AccessBlocked))
		rediscover(h.relay)
		session := h.connect(t, nil)
		result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
		text, failed := toolText(t, result, err)
		require.False(t, failed, text)
		require.Len(t, hub.received(), 1)
		require.Equal(t, "c1", hub.received()[0].request.Route.Connection)
		local := callWhole(t, session, "gadgets_local", map[string]any{"connection_id": "c1", "name": "a"})
		require.NotContains(t, local, `"isError":false`, "the plugin's own blocked c1 runs nothing")
		require.Len(t, hub.received(), 1)
	})
	t.Run("an allowance of the borrower's own connection does not open the borrowed one", func(t *testing.T) {
		h, hub := harness(t, false)
		require.NoError(t, h.service.SetBlockConnectionsByDefault(h.settingsCtx, true))
		require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "", "c1", actions.AccessAllowed))
		require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "widgets", "", "c1", actions.AccessAllowed))
		rediscover(h.relay)
		session := h.connect(t, nil)
		borrowed := callWhole(t, session, "gadgets_borrow", map[string]any{"connection_id": "c1", "name": "a"})
		ghost := callWhole(t, session, "gadgets_borrow", map[string]any{"connection_id": "no-such", "name": "a"})
		require.Equal(t, ghost, borrowed, "the borrowed connection was never allowed for the borrower")
		require.Empty(t, hub.received())
		rows := listedConnections(t, session, "gadgets")
		require.Len(t, rows, 1, "the borrowed c1 is no row")
		require.Empty(t, rows[0].Owner)
		require.Contains(t, rows[0].EnabledTools, "gadgets_local")
		require.NotContains(t, rows[0].EnabledTools, "gadgets_borrow", "a tool that borrows is not a tool of the plugin's own connection")
	})
}

// Two owners may each lend a connection of one id. Each is decided for its own owner: a block of one never hides, suppresses or opens
// the other, and the tool of each owner runs on that owner's connection alone.
func TestTwoOwnersLendingOneIdAreDecidedApart(t *testing.T) {
	declared := hubDeclared()
	declared["gadgets"] = append(declared["gadgets"], actionDescriptor("borrow2", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "sprockets"))
	declared["sprockets"] = nil
	lent := map[string][]sdktypes.Connection{
		"gadgets/widgets":   {{ID: "c1", Name: "Widgets one"}},
		"gadgets/sprockets": {{ID: "c1", Name: "Sprockets one"}},
	}
	h, hub := newHubHarnessLending(t, declared, lent)
	enableTools(t, h, "gadgets_borrow", "gadgets_borrow2")
	session := h.connect(t, nil)
	names := toolNames(t, session)
	require.Contains(t, names, "gadgets_borrow")
	require.Contains(t, names, "gadgets_borrow2")
	rows := listedConnections(t, session, "gadgets")
	require.ElementsMatch(t, []listedConnection{
		{ID: "c1", Owner: "sprockets", EnabledTools: []string{"gadgets_borrow2"}},
		{ID: "c1", Owner: "widgets", EnabledTools: []string{"gadgets_borrow"}},
	}, rows, "each row says its owner and only the tools that borrow from it")

	// The owner of one c1 blocks it for agents: the other owner's c1 is untouched.
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "sprockets", "", "c1", actions.AccessBlocked))
	rediscover(h.relay)
	require.Equal(t, []listedConnection{{ID: "c1", Owner: "widgets", EnabledTools: []string{"gadgets_borrow"}}}, listedConnections(t, session, "gadgets"))
	result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	require.Len(t, hub.received(), 1)
	require.NotContains(t, toolNames(t, session), "gadgets_borrow2")
}

// The connections that a plugin may be granted are what the host lends it, whether or not any of its tools can run yet: a person can
// make a first grant when every connection is blocked by default, and the grant offers the tools at once.
func TestTheSettingsListEveryConnectionAPluginMayBeGranted(t *testing.T) {
	h, _ := newHubHarnessWith(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}, nil)
	require.NoError(t, h.service.SetBlockConnectionsByDefault(h.settingsCtx, true))
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	require.NotContains(t, toolNames(t, session), "gadgets_borrow")
	rows, err := h.service.ListConnectionPolicies(t.Context())
	require.NoError(t, err)
	var borrowed []ConnectionPolicyView
	for _, row := range rows {
		if row.PluginID == "gadgets" {
			borrowed = append(borrowed, row)
		}
	}
	require.Len(t, borrowed, 1, "the loan is listed although no tool of the plugin can run on it yet")
	require.Equal(t, "c1", borrowed[0].ConnectionID)
	require.Equal(t, "widgets", borrowed[0].OwnerID, "the row of a borrowed connection names its owner")
	require.False(t, borrowed[0].EffectiveAccess)

	changed := make(chan struct{}, 8)
	watcher := h.connect(t, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} }})
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "widgets", "", "c1", actions.AccessAllowed))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed))
	for !slices.Contains(toolNames(t, watcher), "gadgets_borrow") {
		<-changed // the grant discovers the plugin's actions again, and the agent is told the list changed
	}
}

// The relay reads the owner's connection and the plugin's actions again for the call, before the person is asked: what the person
// approves is that exact plugin instance, descriptor and owner connection, and a change of any of them refuses the call.
func TestTheCallIsPinnedBeforeThePersonIsAsked(t *testing.T) {
	t.Run("the pin is taken at the route of the call", func(t *testing.T) {
		h, hub := newHubHarness(t, hubDeclared())
		enableTools(t, h, "gadgets_borrow")
		session := h.connect(t, nil)
		before := len(hub.observedRoutes())
		reads := len(hub.catalogReadsOf())
		result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
		text, failed := toolText(t, result, err)
		require.False(t, failed, text)
		require.Contains(t, hub.observedRoutes()[before:], "gadgets/c1")
		require.Contains(t, hub.catalogReadsOf()[reads:], "widgets/c1", "the owner's connection is pinned")
	})
	t.Run("an owner connection that cannot be pinned refuses before the question", func(t *testing.T) {
		h, hub := newHubHarness(t, hubDeclared())
		enableTools(t, h, "gadgets_borrow")
		session := h.connect(t, nil)
		hub.catalogHook = func(string, resourcev2.AccessRoute) error {
			return resourcev2.NewError("CONNECTION_NOT_STARTED", "The owner connection is not started.")
		}
		text, failed := callText(t, session, "gadgets_borrow", map[string]any{"connection_id": "c1", "name": "a"})
		require.True(t, failed)
		require.NotEmpty(t, text)
		require.Empty(t, hub.received())
	})
	t.Run("a descriptor that changed since the listing refuses", func(t *testing.T) {
		declared := hubDeclared()
		h, hub := newHubHarness(t, declared)
		enableTools(t, h, "gadgets_borrow")
		session := h.connect(t, nil)
		hub.mu.Lock()
		declared["gadgets"][0].Description = "Now it does something else."
		hub.mu.Unlock()
		text, failed := callText(t, session, "gadgets_borrow", map[string]any{"connection_id": "c1", "name": "a"})
		require.True(t, failed)
		require.NotEmpty(t, text)
		require.Empty(t, hub.received(), "the approved descriptor is not the one the plugin declares now")
	})
}

func (f *hubFake) catalogReadsOf() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.catalogReads...)
}

// The tool is a projection of the action for an agent, validated as one. An opted-in action that declares what only a window uses
// (it follows changes, or it has a dry run) is offered: an agent runs it once and none of that applies. The pin and the consent
// bind the descriptor as it was declared.
func TestAnOptedInActionThatDeclaresWhatOnlyAWindowUsesIsStillOffered(t *testing.T) {
	d := actionDescriptor("watching", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "")
	d.Follows = &sdkaction.Follows{Types: []string{"things"}, Where: sdkaction.FollowEverywhere}
	d.MinIntervalMs = 1000
	w := actionDescriptor("trial", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "")
	w.Preview = sdkaction.PreviewDryRun
	for _, declared := range []sdkaction.Descriptor{d, w} {
		tools := agentActionTools("widgets", "Widgets", []sdkaction.Descriptor{declared})
		require.Len(t, tools, 1)
		require.Equal(t, StatusOK, tools[0].Status, declared.ID)
		digest, err := sdkaction.DescriptorDigest(declared)
		require.NoError(t, err)
		require.Equal(t, digest, tools[0].descriptorDigest, "consent binds the descriptor as the plugin declared it")
		require.Equal(t, declared.Preview, tools[0].actionPin.Preview)
		require.Equal(t, declared.Follows, tools[0].actionPin.Follows)
	}
}

// What a person reads of a borrowed run names the plugin that ran it and the plugin whose connection it ran on. The row never points
// at a connection of the borrower's own that has the owner's id.
func TestABorrowedRunIsRecordedWithItsOwner(t *testing.T) {
	h, _ := newHubHarness(t, hubDeclared())
	var mu sync.Mutex
	var events []AuditEvent
	h.relay.authority.SetAudit(func(event AuditEvent) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	})
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	records := h.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "gadgets", records[0].Source.PluginID)
	require.Empty(t, records[0].Source.ConnectionID, "a connection id of the owner is no connection of the borrower")
	require.Equal(t, "Label borrow via widgets/Widgets one", records[0].Presentation.Title,
		"the row names the owner and the person's name for the owner's connection")
	mu.Lock()
	defer mu.Unlock()
	routes := map[string]bool{}
	for _, event := range events {
		if event.Tool == "gadgets_borrow" {
			routes[event.Owner+"/"+event.ConnectionID] = true
		}
	}
	require.Equal(t, map[string]bool{"widgets/c1": true}, routes, "every audit line of the call names the owner and its connection")
}

// A grant of a call is registered once. Retiring it does not make the call able to hold another.
func TestACallRegistersItsDelegationOnceEver(t *testing.T) {
	consumer := config.PluginMeta{ID: "gadgets", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "widgets", Operations: []string{"catalog", "get"}, ResourceTypes: []string{"gadgets/*"}}}}}
	owner := config.PluginMeta{ID: "widgets", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get"}, ResourceTypes: []string{"gadgets/*"}}}}
	grant, err := config.GrantConnections(consumer, owner)
	require.NoError(t, err)
	tool := agentActionTools("gadgets", "Gadgets", []sdkaction.Descriptor{actionDescriptor("peek", sdkaction.ScopeConnection, sdkaction.EffectRead, new(true), "widgets")})[0]
	a, cfg, _, parent := authorityFixture(t)
	allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"})
	a.UpdateCatalog([]ToolInfo{tool})
	bound, bindErr := a.Bind(parent, tool, "c1", []byte(`{}`))
	require.NoError(t, bindErr)
	require.NoError(t, a.Approve(bound))
	boundary := invocation.NewBoundary(a)
	require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
		admitted, admitErr := boundary.Admit(ctx, "resource.Action", invocation.Target{Provider: "gadgets", Connection: "c1", Action: "peek"})
		require.NoError(t, admitErr)
		delegation := invocation.Delegation{Consumer: "gadgets", Owner: "widgets", Connection: "c1", ReadOnly: true, Grant: grant}
		stop, registerErr := boundary.RegisterDelegation(admitted, delegation)
		require.NoError(t, registerErr)
		stop()
		_, again := boundary.RegisterDelegation(admitted, delegation)
		require.Error(t, again, "the call already had its grant")
		return nil
	}))
}

// A hub action never carries what the relay logs of an error: the safe sentence of a delegation refusal is the tools lane's.
func TestADelegationRefusalReachesAnAgentAsTheClosedSentence(t *testing.T) {
	for code, sentence := range map[string]string{
		"OWNER_UNAVAILABLE":      ownerUnavailable,
		"GRANT_DENIED":           grantDenied,
		"CONNECTION_NOT_STARTED": "CONNECTION_NOT_STARTED: The owner connection is not started.",
		"DELEGATION_NOT_ACTIVE":  "DELEGATION_NOT_ACTIVE: The delegated tool call is not active.",
	} {
		// With the plugin's proof a write keeps the same sentence, which says what to do, and reads that nothing was written; a read does not.
		proven := resourcev2.WriteRefused(resourcev2.NewError(code, "private words of the owner plugin"))
		written, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, proven)
		require.NoError(t, err)
		said, _ := toolText(t, written, nil)
		require.Equal(t, sentence+" Nothing was written.", said)
		read, err := toolResponse(t.Context(), ToolInfo{ReadOnly: true}, nil, nil, proven)
		require.NoError(t, err)
		said, _ = toolText(t, read, nil)
		require.Equal(t, sentence, said)

		result, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, resourcev2.NewError(code, "private words of the owner plugin"))
		require.NoError(t, err)
		text, failed := toolText(t, result, nil)
		require.True(t, failed)
		require.Equal(t, sentence, text)
	}
}
