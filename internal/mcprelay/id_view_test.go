package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// listedAs is the view of plugins that state no former ids and list these connections.
func listedAs(ids map[string][]string) idView {
	listed := make(map[string][]resource.ConnectionIdentity, len(ids))
	for pluginID, connections := range ids {
		for _, id := range connections {
			listed[pluginID] = append(listed[pluginID], resource.ConnectionIdentity{ID: id})
		}
	}
	return viewOf(listed)
}

// renaming is a harness whose plugin widgets lists the connections that a test says, and lends each of them to gadgets. A
// connection that is listed under another id is a new connection to the host.
type renaming struct {
	*harness
	hub  *hubFake
	lent map[string][]sdktypes.Connection
}

func newRenaming(t *testing.T, configure func(*Options), ids ...string) renaming {
	t.Helper()
	lent := map[string][]sdktypes.Connection{}
	h, hub := newHubHarnessWith(t, hubDeclared(), lent, configure)
	r := renaming{harness: h, hub: hub, lent: lent}
	enableTools(t, h, "widgets_inspect", "gadgets_borrow")
	r.list(t, ids...)
	return r
}

// list makes ids the connections of widgets, and waits for the discovery that reads them.
func (r renaming) list(t *testing.T, ids ...string) {
	t.Helper()
	settle(r.relay)
	connections := make([]sdktypes.Connection, len(ids))
	for i, id := range ids {
		connections[i] = sdktypes.Connection{ID: id, Name: "Widgets " + id}
	}
	r.hub.connections["widgets"] = connections
	r.lent["gadgets/widgets"] = connections
	rediscover(r.relay)
}

func (r renaming) access(t *testing.T, consumer, owner, id, level string) {
	t.Helper()
	require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, consumer, owner, id, level))
}

// lentAllowed saves that gadgets may use a connection of widgets as a document can hold it for one that agents are kept out of:
// the person allowed the loan before the connection was closed, which the settings no longer let them do after.
func (r renaming) lentAllowed(t *testing.T, id string) {
	t.Helper()
	publishPolicy(r.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: id}, actions.AccessAllowed))
	})
}

// graphReadable is what the graph reads of an agent's session ask of the policy for a connection.
func graphReadable(r *Relay, plugin, connection string) bool {
	r.authority.mu.Lock()
	defer r.authority.mu.Unlock()
	return r.authority.connectionReadableLocked(plugin, connection)
}

func inspectArgs(connection string) map[string]any {
	return map[string]any{actions.MCPConnectionID: connection, "name": "a"}
}

func TestABlockedConnectionStaysBlockedWhenItIsListedUnderANewID(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.access(t, "widgets", "", "beta", actions.AccessAllowed)

	r.list(t, "alpha-1111111111", "beta")
	r.lentAllowed(t, "alpha-1111111111")
	rediscover(r.relay)
	session := r.connect(t, nil)

	listed := listedConnections(t, session, "widgets")
	require.Len(t, listed, 1)
	require.Equal(t, "beta", listed[0].ID)
	require.NotContains(t, toolNames(t, session), "gadgets_borrow", "the owner's block holds for a borrower")
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"), "graph reads")
	require.True(t, graphReadable(r.relay, "widgets", "beta"), "what the person allows on a connection lifts the rule")
	cfg := relaySettingsConfig(r.relay)
	require.False(t, BoundRead{config: &cfg}.Sees("widgets", "alpha-1111111111"), "bound reads")
	text, failed := callText(t, session, "widgets_inspect", inspectArgs("alpha-1111111111"))
	require.True(t, failed, text)
	require.Contains(t, text, "not permitted on connection")
	require.Empty(t, r.hub.received())

	r.list(t, "alpha-1111111111")
	require.NotContains(t, toolNames(t, session), "widgets_inspect", "no connection is left that the tool may run on")

	require.Error(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "alpha-1111111111", actions.AccessInherit))
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"), "Default does not lift an inherited block")
}

// A row of a connection that is listed is that connection's alone.
func TestARuleOfAListedConnectionIsNoOtherConnections(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	require.False(t, graphReadable(r.relay, "widgets", "alpha"))
	require.True(t, graphReadable(r.relay, "widgets", "beta"))
}

// Before any read of the inventory, and for a connection that no read listed, every other saved row of the plugin restricts
// it: the connection answers as the one the person ruled, and an allowance of that one is not its own.
func TestAnUnknownConnectionAnswersAsTheSavedRowsOfItsPluginDo(t *testing.T) {
	tools := resourceGroupTools("widgets", "Widgets")
	for name, row := range map[string]ConnectionPolicy{
		"a block":                  {Access: actions.AccessBlocked},
		"the preset none":          {Policy: Policy{Preset: actions.PresetNone}},
		"a read-only preset":       {Policy: Policy{Preset: actions.PresetReadOnly}},
		"a preset of the person's": {Policy: Policy{Preset: "mine"}},
		"a disabled tool":          {Policy: Policy{ToolOverrides: map[string]ToolOverride{"widgets_resource_read": {Enabled: new(false)}}}},
		"a confirmation":           {Policy: Policy{ToolOverrides: map[string]ToolOverride{"widgets_resource_read": {Confirm: new(true)}}}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig("token")
			cfg.GraphReads = true
			cfg.Global.Preset = actions.PresetAll
			cfg.UserPresets["mine"] = UserPreset{Tools: []string{"widgets_resource_read"}}
			cfg.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": row}
			for _, tool := range tools {
				require.Equal(t, cfg.ConnectionEnabled("widgets", "alpha", tool),
					cfg.ConnectionEnabled("widgets", "alpha-1111111111", tool), tool.MCPName)
				require.Equal(t, cfg.Confirm("widgets", "alpha", tool), cfg.Confirm("widgets", "alpha-1111111111", tool), tool.MCPName)
			}
			require.Equal(t, cfg.ConnectionAccess("widgets", "alpha"), cfg.ConnectionAccess("widgets", "alpha-1111111111"))
			require.Equal(t, cfg.effectivePreset(Scope{PluginID: "widgets", ConnectionID: "alpha"}) == actions.PresetNone,
				cfg.effectivePreset(Scope{PluginID: "widgets", ConnectionID: "alpha-1111111111"}) == actions.PresetNone)
			require.True(t, cfg.ConnectionAccess("sprockets", "alpha-1111111111"), "another plugin has no rows")
		})
	}
}

// What the person set on the connection itself wins over what it inherits, and no allowance is inherited.
func TestOnlyTheConnectionsOwnRowLiftsAnInheritedRestriction(t *testing.T) {
	read := resourceGroupTools("widgets", "Widgets")[0]
	require.True(t, read.ReadOnly)
	own := Scope{PluginID: "widgets", ConnectionID: "alpha-1111111111"}
	restricted := func() Config {
		cfg := DefaultConfig("token")
		cfg.Global.Preset = actions.PresetAll
		cfg.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": {Access: actions.AccessBlocked, Policy: Policy{
			Preset:        actions.PresetNone,
			ToolOverrides: map[string]ToolOverride{read.MCPName: {Enabled: new(false), Confirm: new(true)}},
		}}}
		return cfg
	}

	cfg := restricted()
	require.NoError(t, cfg.SetConnectionAccess(own, actions.AccessAllowed))
	require.True(t, cfg.ConnectionAccess("widgets", own.ConnectionID))
	require.False(t, cfg.ConnectionEnabled("widgets", own.ConnectionID, read), "access lifts no preset or override")
	require.True(t, cfg.Confirm("widgets", own.ConnectionID, read))
	require.NoError(t, cfg.ApplyPreset(own, actions.PresetAll))
	require.True(t, cfg.ConnectionEnabled("widgets", own.ConnectionID, read))
	require.NoError(t, cfg.SetToolOverride(own, read.MCPName, ToolOverride{Confirm: new(false)}))
	require.False(t, cfg.Confirm("widgets", own.ConnectionID, read))

	cfg = restricted()
	require.NoError(t, cfg.SetConnectionAccess(own, actions.AccessAllowed))
	require.NoError(t, cfg.SetToolOverride(own, read.MCPName, ToolOverride{Enabled: new(true)}))
	require.True(t, cfg.ConnectionEnabled("widgets", own.ConnectionID, read), "an override of the tool")

	cfg = DefaultConfig("token")
	cfg.BlockConnectionsByDefault = true
	cfg.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": {Access: actions.AccessAllowed, Policy: Policy{
		Preset: actions.PresetAll, ToolOverrides: map[string]ToolOverride{},
	}}}
	require.False(t, cfg.ConnectionAccess("widgets", own.ConnectionID), "an allowance is not inherited")
}

// unlistable is a host whose list of the connections fails while failing is set.
type unlistable struct {
	*hubFake
	failing *atomic.Bool
}

func (u unlistable) ListConnectionIdentities(ctx context.Context) (map[string][]resource.ConnectionIdentity, error) {
	if u.failing.Load() {
		return nil, errors.New("the connections cannot be listed")
	}
	return u.hubFake.ListConnectionIdentities(ctx)
}

func TestAFailedReadOfTheConnectionsOpensNothing(t *testing.T) {
	saved := DefaultConfig("saved-token")
	saved.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": {Access: actions.AccessBlocked}}
	document, err := json.Marshal(saved)
	require.NoError(t, err)
	failing := new(atomic.Bool)
	failing.Store(true)
	h, hub := newHubHarnessWith(t, hubDeclared(), nil, func(o *Options) {
		o.Store = &memoryStore{data: document}
		listing, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		o.Connections = unlistable{hubFake: listing, failing: failing}
	})
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	rediscover(h.relay)
	require.False(t, graphReadable(h.relay, "widgets", "alpha-1111111111"), "nothing was read yet")
	require.True(t, graphReadable(h.relay, "sprockets", "c1"))

	failing.Store(false)
	hub.connections["widgets"] = []sdktypes.Connection{{ID: "alpha"}}
	rediscover(h.relay)
	failing.Store(true)
	hub.connections["widgets"] = []sdktypes.Connection{{ID: "alpha-1111111111"}}
	rediscover(h.relay)
	require.False(t, graphReadable(h.relay, "widgets", "alpha-1111111111"), "the read that failed listed nothing new")
}

// A preset or a tool turned on for a connection over a restriction that it inherits shows an agent more, so it asks in the
// native window, and a refusal saves nothing.
func TestAnEditThatLiftsAnInheritedRestrictionAsks(t *testing.T) {
	var asked []string
	allow := true
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return allow, nil
	})
	r := newRenaming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{}, actions.PresetAll))
	former := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	// Only the row that is inherited names widgets_remove.
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, former, "widgets_remove", ToolOverride{Enabled: new(false)}))
	r.list(t, "alpha-1111111111")
	own := Scope{PluginID: "widgets", ConnectionID: "alpha-1111111111"}

	asked, allow = nil, false
	require.Error(t, r.service.ApplyPreset(r.settingsCtx, own, actions.PresetAll))
	require.Error(t, r.service.SetToolOverride(r.settingsCtx, own, "widgets_remove", ToolOverride{Enabled: new(true)}))
	require.Equal(t, []string{"relay.settings.apply-preset", "relay.settings.tool-override"}, asked)
	cfg := relaySettingsConfig(r.relay)
	require.False(t, cfg.hasRow(own), "nothing is saved without the person")

	asked, allow = nil, true
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, own, actions.PresetAll))
	require.Equal(t, []string{"relay.settings.apply-preset"}, asked)
}

// heldCall starts a call of widgets_inspect on connection that stays in the hub until release is closed or the relay ends it.
func heldCall(t *testing.T, r renaming, connection string) (chan<- struct{}, <-chan relayToolReply) {
	t.Helper()
	release := make(chan struct{})
	started := make(chan struct{})
	r.hub.callHook = func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	session := r.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: "widgets_inspect", Arguments: inspectArgs(connection)})
	r.presenter.nextForCall(t.Context(), t, done).decide <- true
	receiveRelay(t, started)
	return release, done
}

func TestARunningCallEndsWhenAReadBlocksItsConnection(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	_, done := heldCall(t, r, "beta")

	// alpha is listed under a new id: its block now stands for every connection that has no rule of its own.
	r.list(t, "alpha-1111111111", "beta")
	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.True(t, reply.result.IsError)
}

func TestARunningCallOutlivesAReadThatAddsAConnection(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	release, done := heldCall(t, r, "beta")

	r.list(t, "alpha", "beta", "gamma")
	close(release)
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, text)
}

// reachChanges counts what the access policy is told of the reach of agents' sessions.
type reachChanges struct{ told atomic.Int32 }

func (c *reachChanges) AgentReachChanged(string) { c.told.Add(1) }

// The graph's watches are told of a read that takes a connection away from agents, and of none that only adds one.
func TestAReadThatBlocksAConnectionIsToldToTheGraphsWatches(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	changes := new(reachChanges)
	t.Cleanup(r.relay.authority.ObserveAgents(changes))

	r.list(t, "alpha", "beta", "gamma")
	require.Zero(t, changes.told.Load())
	r.list(t, "alpha-1111111111", "beta", "gamma")
	require.Equal(t, int32(1), changes.told.Load())
}

// A read that arrives while the person decides is not undone by what they approve.
func TestAReadDuringAQuestionIsNotUndoneByTheAnswer(t *testing.T) {
	var r renaming
	var during atomic.Bool
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		if during.CompareAndSwap(true, false) {
			r.list(t, "alpha", "beta", "gamma")
		}
		return true, nil
	})
	r = newRenaming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha", "beta")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	rediscover(r.relay)
	during.Store(true)
	r.access(t, "widgets", "", "beta", actions.AccessAllowed)
	require.False(t, during.Load(), "the list changed while the person decided")
	require.True(t, graphReadable(r.relay, "widgets", "gamma"), "gamma is listed, and the rule is alpha's")
}

// The view is what the last read listed, and no more, however many ids have come and gone.
func TestTheViewHoldsOnlyWhatTheLastReadListed(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	for i := range 100 {
		r.list(t, "alpha-"+strconv.Itoa(i), "beta")
	}
	cfg := relaySettingsConfig(r.relay)
	require.ElementsMatch(t, []string{"alpha-99", "beta"}, slices.Collect(maps.Keys(cfg.ids["widgets"])))
}
