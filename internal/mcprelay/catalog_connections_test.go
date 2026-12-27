package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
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

type connectionsAnswer struct {
	Connections []catalogConnection `json:"connections"`
	Complete    bool                `json:"complete"`
	Note        string              `json:"note"`
	NotOffered  int                 `json:"notOffered"`
}

func connectionsOf(t *testing.T, session *mcp.ClientSession, args map[string]any) (connectionsAnswer, string) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: connectionsToolName, Arguments: args})
	require.NoError(t, err)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	assert.Nil(t, result.StructuredContent, "a reply is its text")
	data := body(t, blockText(t, result.Content[0]))
	var out connectionsAnswer
	require.NoError(t, json.Unmarshal([]byte(data), &out))
	return out, data
}

// listings are the rows of the plugin's own list_connections.
func listings(t *testing.T, session *mcp.ClientSession, plugin string) []connectionListing {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: plugin + "_" + listConnectionsTool, Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var out struct {
		Connections []connectionListing `json:"connections"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	return out.Connections
}

// listedOfPlugin are the rows of the plugin's own list_connections, as "owner/id name".
func listedOfPlugin(t *testing.T, session *mcp.ClientSession, plugin string) []string {
	t.Helper()
	var rows []string
	for _, listing := range listings(t, session, plugin) {
		rows = append(rows, listing.Owner+"/"+listing.ID+" "+listing.Name)
	}
	return rows
}

// usableOfPlugin are those of them with a tool on the connection that does something there: an action, or a grouped tool
// beside the discover tool that it needs.
func usableOfPlugin(t *testing.T, session *mcp.ClientSession, plugin string) []string {
	t.Helper()
	discover := plugin + "_resource_discover"
	var rows []string
	for _, listing := range listings(t, session, plugin) {
		if slices.ContainsFunc(listing.EnabledTools, func(tool string) bool {
			return !strings.HasPrefix(tool, plugin+"_resource_") || tool != discover && slices.Contains(listing.EnabledTools, discover)
		}) {
			rows = append(rows, listing.Owner+"/"+listing.ID+" "+listing.Name)
		}
	}
	return rows
}

func rowsOfPlugin(answer connectionsAnswer, plugin string) []string {
	var rows []string
	for _, row := range answer.Connections {
		if row.Plugin == plugin {
			rows = append(rows, row.Owner+"/"+row.ID+" "+row.Name)
		}
	}
	return rows
}

// lendingHarness is a harness in which flux borrows the connections of kubernetes, which a person named.
func lendingHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		hub.declared["flux"] = []sdkaction.Descriptor{
			pluginAction("status", sdkaction.ScopeConnection, "kubernetes"), pluginAction("check", sdkaction.ScopeConnection, ""),
		}
		hub.plugins = []string{"alpha", "flux", "kubernetes"}
		hub.connections["flux"] = []sdktypes.Connection{{ID: "own", Name: "Flux own"}}
		hub.shown = map[string]string{"kubernetes/prod": "The live one"}
		o.BorrowedConnections = func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
			return []sdktypes.Connection{{ID: "prod", Name: "Production"}, {ID: "test", Name: "Test cluster"}}, nil
		}
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"}, actions.AccessAllowed))
	})
	return h
}

// The list says the connections that list_connections says, of every plugin, borrowed ones included, under the names a
// person gave them.
func TestTheConnectionsAreThoseThatEachPluginLists(t *testing.T) {
	h := lendingHarness(t)
	session := h.connect(t, nil)
	answer, data := connectionsOf(t, session, nil)
	assert.True(t, answer.Complete, data)
	for _, plugin := range []string{"flux", "kubernetes"} {
		want := listedOfPlugin(t, session, plugin)
		require.NotEmpty(t, want, plugin)
		assert.ElementsMatch(t, want, rowsOfPlugin(answer, plugin), plugin)
	}
	assert.Contains(t, rowsOfPlugin(answer, "flux"), "kubernetes/prod The live one")
	assert.Empty(t, rowsOfPlugin(answer, "alpha"), "a plugin with no tool on a connection lists none")

	one, _ := connectionsOf(t, session, map[string]any{"plugin": "flux"})
	assert.Equal(t, rowsOfPlugin(answer, "flux"), rowsOfPlugin(one, "flux"))
	assert.Len(t, one.Connections, len(rowsOfPlugin(answer, "flux")))
	for _, hidden := range []string{"alpha", "no-such-plugin"} {
		none, reply := connectionsOf(t, session, map[string]any{"plugin": hidden})
		assert.Empty(t, none.Connections)
		assert.JSONEq(t, `{"connections":[],"complete":true}`, reply)
	}
}

// A connection that the person blocked, or did not lend, is no row: not its id and not its name.
func TestABlockedOrUnlentConnectionIsNoRow(t *testing.T) {
	h := lendingHarness(t)
	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
	})
	session := h.connect(t, nil)
	answer, data := connectionsOf(t, session, nil)
	assert.Equal(t, []string{"kubernetes/prod The live one"}, filterBorrowed(rowsOfPlugin(answer, "flux")))
	assert.Equal(t, []string{"/prod The live one"}, rowsOfPlugin(answer, "kubernetes"))
	assert.NotContains(t, data, `"test"`)
	assert.NotContains(t, data, "Test cluster")
}

func filterBorrowed(rows []string) []string {
	return slices.DeleteFunc(rows, func(row string) bool { return strings.HasPrefix(row, "/") })
}

func TestTheConnectionsAreReadWithNoProviderCallAndNoStart(t *testing.T) {
	h := lendingHarness(t)
	session := h.connect(t, nil)
	routes, reads := h.hub.observedRoutes(), len(h.hub.catalogReadsOf())
	h.hub.stateHook = func() { t.Error("a list read connection states") }
	t.Cleanup(func() { h.hub.stateHook = nil })
	connectionsOf(t, session, nil)
	assert.Equal(t, routes, h.hub.observedRoutes())
	assert.Len(t, h.hub.catalogReadsOf(), reads)
	assert.Zero(t, h.hub.callCount())
}

// What each connection allows is what the published tools may do there.
func TestAConnectionAllowsWhatItsPublishedToolsMayDoThere(t *testing.T) {
	rig := newAccessRig(t)
	allowed := func(cfg Config) map[string][]string {
		rig.publish(cfg)
		view := rig.relay.catalogAccess()
		rows, notOffered, complete := rig.relay.catalogConnections(invocation.HostContext(t.Context()), view, map[string][]string{accessPlugin: {"c1"}}, accessPlugin)
		require.True(t, complete)
		assert.Equal(t, 1, notOffered, "an id that cannot be shown is counted")
		out := map[string][]string{}
		for _, row := range rows {
			state := stateConfigured
			if row.Owner == "" && row.ID == "c1" {
				state = stateConnected
			}
			assert.Equal(t, state, row.State, row.ID)
			out[row.Owner+"/"+row.ID] = row.Allowed
		}
		return out
	}
	rows := accessRows(t)
	every := []string{"read", "write", "action", "telemetry", "connection-action"}
	assert.Equal(t, map[string][]string{
		"/c1": every, "/c2": every,
		accessOwner + "/l1": {"connection-action"}, accessOwner + "/l2": {"connection-action"},
	}, allowed(rows["all"]))
	assert.Equal(t, []string{"read", "telemetry"}, allowed(rows["writes off on one"])["/c2"])
	got := allowed(rows["tools off everywhere"])
	assert.Equal(t, []string{"telemetry"}, got["/c1"])
	assert.Equal(t, []string{"connection-action"}, got[accessOwner+"/l1"])
}

// failingLists is a host that cannot list the connections of one plugin.
type failingLists struct {
	resource.Service
	plugin string
}

func (s failingLists) ListConnections(ctx context.Context, plugin string) ([]sdktypes.Connection, error) {
	if plugin == s.plugin {
		return nil, errors.New("not now: secret-in-an-error")
	}
	return s.Service.ListConnections(ctx, plugin)
}

// A list that cannot be read is not said to be empty.
func TestAListThatCannotBeReadIsSaidToBeIncomplete(t *testing.T) {
	h := lendingHarness(t)
	session := h.connect(t, nil)
	h.relay.connections = failingLists{Service: h.relay.connections, plugin: "flux"}
	answer, data := connectionsOf(t, session, nil)
	assert.False(t, answer.Complete)
	assert.Equal(t, noteConnectionsUnread, answer.Note)
	assert.NotContains(t, data, "secret-in-an-error")
	assert.NotEmpty(t, rowsOfPlugin(answer, "kubernetes"))
}

func TestAListOverTheReplySizeKeepsEveryID(t *testing.T) {
	rows := make([]catalogConnection, 100)
	for i := range rows {
		rows[i] = catalogConnection{
			ID: fmt.Sprintf("connection-%03d", i), Plugin: "fixture-plugin", Name: "Connection " + strconv.Itoa(i), State: stateConnected,
			Allowed: []string{"read", "write", "action", "telemetry", "connection-action"},
		}
	}
	frame := newReplyFrame(context.Background(), "omniview", kindConnections, "")
	frame.size, frame.identifies, frame.textOnly = 3*agentout.MinPersonBytes/2, connectionIdentifier, true
	result, err := connectionsReply(frame, rows, stoppedList{}, 0, "")
	require.NoError(t, err)
	assert.LessOrEqual(t, len(wireTextOf(t, result)), frame.size)
	text := body(t, blockText(t, result.Content[0]))
	var out connectionsAnswer
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	require.Len(t, out.Connections, len(rows))
	assert.NotEmpty(t, out.Connections[0].Allowed)
	assert.Empty(t, out.Connections[99].Allowed)
}

// Over the controller and the relay's own authority, the agent's session may read the lists, as a call of
// list_connections may.
func TestTheConnectionsAreReadUnderTheSessionOverTheController(t *testing.T) {
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	provider := &lazyCatalogProvider{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one"}}
	authority := NewAuthority()
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(authority))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})))
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("alpha", config.PluginMeta{}))
		shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
		require.True(t, ok)
		require.NoError(t, shutdown.ServiceShutdown())
	})
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: ctrl, Authority: authority, Version: "test",
		Broker: actions.NewBroker(withSettingsApproval(newControlledConsent()))})
	relay.listenAddr = "127.0.0.1:0"
	service, settingsCtx := testSettingsService(t, relay)
	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.SetEnabled(settingsCtx, true))
	cleanupRelayListener(t, relay)
	h := &harness{relay: relay, url: service.statusView().Endpoint, token: relayToken(relay)}
	session := h.connect(t, nil)
	started := provider.starts.Load()

	answer, data := connectionsOf(t, session, nil)
	assert.True(t, answer.Complete, data)
	require.NotEmpty(t, answer.Connections, data)
	assert.ElementsMatch(t, listedOfPlugin(t, session, "alpha"), rowsOfPlugin(answer, "alpha"))
	assert.Equal(t, started, provider.starts.Load(), "no connection is started")
}

// A plugin whose list_connections a person switched off is left out, and is answered as a plugin that is not there.
func TestAPluginWhoseListIsOffIsAnsweredAsOneThatIsNotThere(t *testing.T) {
	h := lendingHarness(t)
	publishPolicy(h.relay, func(c *Config) {
		c.Global.ToolOverrides = map[string]ToolOverride{"kubernetes_list_connections": {Enabled: new(false)}}
	})
	session := h.connect(t, nil)
	answer, data := connectionsOf(t, session, nil)
	assert.Empty(t, rowsOfPlugin(answer, "kubernetes"))
	assert.NotEmpty(t, rowsOfPlugin(answer, "flux"), "a borrower's list is its own switch")
	assert.NotContains(t, data, `"plugin":"kubernetes"`)
	_, off := connectionsOf(t, session, map[string]any{"plugin": "kubernetes"})
	_, unknown := connectionsOf(t, session, map[string]any{"plugin": "no-such-plugin"})
	assert.Equal(t, unknown, off)
}

// Never means never: a connection on which no tool is on is no row, however the person said it.
func TestAConnectionThatIsSetToNeverIsNoRow(t *testing.T) {
	off := map[string]ToolOverride{}
	for _, name := range []string{
		"resource_discover", "resource_read", "resource_write", "resource_action", "resource_telemetry", "delete_resource",
		"list_namespaces",
	} {
		off["kubernetes_"+name] = ToolOverride{Enabled: new(false)}
	}
	for name, policy := range map[string]Policy{"preset none": {Preset: actions.PresetNone}, "every tool off": {ToolOverrides: off}} {
		t.Run(name, func(t *testing.T) {
			h := lendingHarness(t)
			publishPolicy(h.relay, func(c *Config) {
				c.Connections["kubernetes"] = map[string]ConnectionPolicy{"test": {Access: actions.AccessInherit, Policy: policy}}
				require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "test"}, actions.AccessInherit))
			})
			session := h.connect(t, nil)
			answer, data := connectionsOf(t, session, map[string]any{"plugin": "kubernetes"})
			assert.Equal(t, []string{"/prod The live one"}, rowsOfPlugin(answer, "kubernetes"))
			assert.NotContains(t, data, `"test"`)
			assert.NotContains(t, data, "Test cluster")
			assert.True(t, answer.Complete)
			assert.Zero(t, answer.NotOffered)
		})
	}
}

// A connection whose id cannot be shown is counted only where it would be a row.
func TestAConnectionThatIsNeverIsNotCounted(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(func(c *Config) {
		c.Connections[accessPlugin] = map[string]ConnectionPolicy{hiddenID: {Access: actions.AccessInherit, Policy: Policy{Preset: actions.PresetNone}}}
	}))
	rows, notOffered, complete := rig.relay.catalogConnections(invocation.HostContext(t.Context()), rig.relay.catalogAccess(), nil, accessPlugin)
	assert.NotEmpty(t, rows)
	assert.Zero(t, notOffered)
	assert.True(t, complete)
}

// A plugin's own list is not read where no tool of it can be used on a connection of its own: a failure of it says nothing.
// A grouped tool can be used on none where its plugin's discover tool is off.
func TestAListThatHoldsNoRowIsNotRead(t *testing.T) {
	for name, off := range map[string][]string{
		"every tool is off":        {"resource_discover", "resource_read", "resource_write", "resource_action", "resource_telemetry", "check"},
		"the discover tool is off": {"resource_discover", "check"},
	} {
		t.Run(name, func(t *testing.T) {
			h := lendingHarness(t)
			publishPolicy(h.relay, func(c *Config) {
				c.Global.ToolOverrides = map[string]ToolOverride{}
				for _, tool := range off {
					c.Global.ToolOverrides["flux_"+tool] = ToolOverride{Enabled: new(false)}
				}
			})
			session := h.connect(t, nil)
			h.relay.connections = failingLists{Service: h.relay.connections, plugin: "flux"}
			answer, _ := connectionsOf(t, session, map[string]any{"plugin": "flux"})
			assert.True(t, answer.Complete)
			assert.NotEmpty(t, rowsOfPlugin(answer, "flux"), "what it borrows is read")
		})
	}
}

// What a connection allows of a type is what its discover tool lets an agent learn of.
func TestAConnectionAllowsNoGroupThatItsDiscoverToolHides(t *testing.T) {
	h := lendingHarness(t)
	publishPolicy(h.relay, func(c *Config) {
		c.Connections["kubernetes"] = map[string]ConnectionPolicy{"test": {Access: actions.AccessInherit, Policy: Policy{
			ToolOverrides: map[string]ToolOverride{"kubernetes_resource_discover": {Enabled: new(false)}},
		}}}
	})
	session := h.connect(t, nil)
	answer, _ := connectionsOf(t, session, map[string]any{"plugin": "kubernetes"})
	allowed := map[string][]string{}
	for _, row := range answer.Connections {
		allowed[row.ID] = row.Allowed
	}
	assert.Equal(t, []string{"connection-action"}, allowed["test"])
	assert.Contains(t, allowed["prod"], "read")
}

// What plugins and people wrote is data to the agent that reads it, and each tool says so.
func TestTheCatalogToolsSayWhoseWordsTheyShow(t *testing.T) {
	assert.Contains(t, searchCatalogTool().Description, "Titles and summaries are what plugins wrote")
	assert.Contains(t, connectionsCatalogTool().Description, "Names are what people and plugins wrote")
}
