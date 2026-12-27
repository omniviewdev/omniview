package mcprelay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// coldRig is entriesRig as after a start of the application: no connection is connected.
func coldRig(t *testing.T) (*harness, *lazyCatalogProvider) {
	t.Helper()
	h, provider, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true}, nil, func(p *lazyCatalogProvider) any { return twoRoutes{p} })
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	h.relay.resync()
	t.Cleanup(h.relay.Catalog().HoldResources())
	h.relay.Catalog().Wait()
	return h, provider
}

func onRouteA(args map[string]any) map[string]any {
	args[actions.MCPConnectionID] = "route-a"
	return args
}

// A search that names no connection connects none, and says which are not connected.
func TestASearchThatNamesNoConnectionConnectsNone(t *testing.T) {
	h, provider := coldRig(t)
	session := h.connect(t, nil)
	starts := provider.starts.Load()
	for _, args := range []map[string]any{{}, {"query": "enumerate"}, {argPlugin: "alpha"}} {
		answer, text, _ := search(t, session, args)
		assert.False(t, answer.Complete, text)
		if answer.Overview != nil {
			assert.False(t, answer.Overview.Complete, "the overview says no more than the reply")
		}
		assert.Equal(t, noteUnconnected+"route-a, route-b. "+noteNameToConnect, answer.Note)
		assert.Empty(t, answer.Rows)
	}
	require.Equal(t, starts, provider.starts.Load())

	// Where the list of the connections is given only after a question, none is named, and nobody is asked.
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_list_connections", ToolOverride{Enabled: new(true), Confirm: new(true)}))
	answer, _, _ := search(t, session, map[string]any{})
	assert.Equal(t, noteSomeUnconnected, answer.Note)
	silent(t, h)
}

// Naming a connection connects it, for a search, a description and a call, as a direct call would.
func TestNamingAConnectionConnectsIt(t *testing.T) {
	connected, _ := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	digest := entryDigest(t, connected, enumerateEntry)
	for name, params := range map[string]*mcp.CallToolParams{
		"a search":      {Name: searchToolName, Arguments: onRouteA(map[string]any{"query": "enumerate"})},
		"a description": {Name: describeToolName, Arguments: onRouteA(map[string]any{argIDs: []string{enumerateEntry}})},
		"a call": {Name: callReadToolName, Arguments: onRouteA(map[string]any{
			argEntryID: enumerateEntry, argDigest: digest, argArguments: map[string]any{},
		})},
	} {
		t.Run(name, func(t *testing.T) {
			h, provider := coldRig(t)
			session := h.connect(t, nil)
			starts := provider.starts.Load()
			text, failed := callNow(t, session, params)
			require.False(t, failed, text)
			assert.NotContains(t, text, codeNotFound)
			assert.Contains(t, text, map[string]string{"a search": enumerateEntry, "a description": "input_schema", "a call": "records"}[name])
			assert.Greater(t, provider.starts.Load(), starts)
			silent(t, h)
		})
	}
}

// The question of the discover tool comes before a connection is connected, and a no connects nothing.
func TestAConnectionIsNotConnectedWithoutItsYes(t *testing.T) {
	h, provider := coldRig(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_discover", ToolOverride{Enabled: new(true), Confirm: new(true)}))
	session := h.connect(t, nil)
	starts := provider.starts.Load()
	asked, result := answeredCall(t, h, &mcp.CallToolParams{Name: describeToolName, Arguments: onRouteA(map[string]any{argIDs: []string{enumerateEntry}})}, session, false)
	require.Len(t, asked, 1)
	assert.Contains(t, blockText(t, result.Content[0]), noteNeedsYes)
	require.Equal(t, starts, provider.starts.Load())

	// And an id that is described with no connection is said to be perhaps of one that is not connected.
	entries, _ := describeEntries(t, session, map[string]any{argIDs: []string{enumerateEntry, "alpha/op/opaque/items/nothing"}})
	for _, entry := range entries {
		assert.Equal(t, codeNotFound, entry.Error)
		assert.Equal(t, noteNoEntry+" "+noteUnconnected+"route-a, route-b. "+noteNameToConnect, entry.Note)
	}
	require.Equal(t, starts, provider.starts.Load())
}

// A search says which of its words nothing matches.
func TestASearchSaysWhichWordsMatchNothing(t *testing.T) {
	h := catalogHarness(t, 0)
	session := h.connect(t, nil)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: searchToolName, Arguments: map[string]any{"query": "namespaces drainzzz"}})
	require.NoError(t, err)
	var answer struct {
		Total     int      `json:"total"`
		Unmatched []string `json:"unmatched_words"`
	}
	require.NoError(t, json.Unmarshal([]byte(body(t, blockText(t, result.Content[0]))), &answer))
	assert.Positive(t, answer.Total)
	assert.Equal(t, []string{"drainzzz"}, answer.Unmatched)
}

// twoDefaults is a harness in which two plugins each have a connection "default", whose lists are given after a question.
// Each case has its own: after three noes an agent is asked nothing for a while.
func twoDefaults(t *testing.T) *harness {
	t.Helper()
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		hub.connections = map[string][]sdktypes.Connection{"kubernetes": {{ID: "default", Name: "Cluster"}}, "flux": {{ID: "default", Name: "Own"}}}
		hub.declared["flux"] = []sdkaction.Descriptor{optedIn(actionDescriptor("check", sdkaction.ScopeConnection, sdkaction.EffectRead, nil, ""))}
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	for _, tool := range []string{"kubernetes_list_connections", "flux_list_connections"} {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, tool, ToolOverride{Enabled: new(true), Confirm: new(true)}))
	}
	return h
}

// A connection of the same id in two plugins: a search that rules one out asks nothing of it and connects nothing of it.
func TestASearchAsksNothingOfAPluginThatItRulesOut(t *testing.T) {
	for name, tc := range map[string]struct {
		args  map[string]any
		asked []string
	}{
		"by the argument": {map[string]any{argPlugin: "kubernetes", actions.MCPConnectionID: "default"}, []string{"kubernetes"}},
		"by a key":        {map[string]any{"query": "plugin:kubernetes conn:default"}, []string{"kubernetes"}},
		"left out":        {map[string]any{"query": "-plugin:flux conn:default"}, []string{"kubernetes"}},
		"neither":         {map[string]any{"query": "conn:default"}, []string{"flux", "kubernetes"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := twoDefaults(t)
			session := h.connect(t, nil)
			asked, _ := answeredCall(t, h, &mcp.CallToolParams{Name: searchToolName, Arguments: tc.args}, session, false)
			var plugins []string
			for _, question := range asked {
				plugins = append(plugins, question.PluginID)
			}
			assert.Equal(t, tc.asked, plugins)
		})
	}
}

// A person who asks to be asked about a second connection while the question about a first is open is not passed over: a
// search does not connect it.
func TestAChoiceThatMovesWhileASearchAsksConnectsNothingUnasked(t *testing.T) {
	h, _ := coldRig(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{PluginID: "alpha", ConnectionID: "route-a"}, "alpha_resource_discover",
		ToolOverride{Confirm: new(true)}))
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: searchToolName, Arguments: map[string]any{"query": "conn:route-a conn:route-b"}})
	shown := h.presenter.next(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{PluginID: "alpha", ConnectionID: "route-b"}, "alpha_resource_discover",
		ToolOverride{Confirm: new(true)}))
	shown.decide <- true
	receiveRelay(t, done)
	h.relay.resync()
	h.relay.Catalog().Wait()
	require.NotContains(t, h.relay.Catalog().Snapshot().Inventory.Connected["alpha"], "route-b")
	silent(t, h)
}

func onRouteB(args map[string]any) map[string]any {
	args[actions.MCPConnectionID] = "route-b"
	return args
}

// unreachableB is the two routes of which the second cannot be reached.
type unreachableB struct{ twoRoutes }

func (p unreachableB) StartConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	if id == "route-b" {
		return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusError}, nil
	}
	return p.twoRoutes.StartConnection(ctx, id)
}

// Every tool of the catalog says the same of a connection that cannot be started.
func TestAnUnreachableConnectionIsSaidByEveryTool(t *testing.T) {
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true}, nil,
		func(p *lazyCatalogProvider) any { return unreachableB{twoRoutes{p}} })
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	// The other connection is up, so that the entries are there to be described and called.
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
	require.NoError(t, err)
	h.relay.resync()
	t.Cleanup(h.relay.Catalog().HoldResources())
	h.relay.Catalog().Wait()
	session := h.connect(t, nil)

	answer, text, _ := search(t, session, onRouteB(map[string]any{"query": "enumerate"}))
	assert.Equal(t, noteStartFailed, answer.Note, text)
	entries, described := describeEntries(t, session, onRouteB(map[string]any{argIDs: []string{enumerateEntry}}))
	assert.Equal(t, noteStartFailed, entries[0].Note, described)
	reply, failed := callNow(t, session, &mcp.CallToolParams{Name: callReadToolName, Arguments: onRouteB(map[string]any{
		argEntryID: enumerateEntry, argDigest: entries[0].Digest, argArguments: map[string]any{},
	})})
	require.True(t, failed)
	assert.Equal(t, codeNotConnected+": "+noteStartFailed, reply)
}

func (p unreachableB) GetConnectionStatus(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	if id == "route-b" {
		return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusDisconnected}, nil
	}
	return p.twoRoutes.GetConnectionStatus(ctx, id)
}

func (p unreachableB) CheckConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	return p.GetConnectionStatus(ctx, id)
}

// answering is the two routes of which the second answers a start as told.
type answering struct {
	twoRoutes
	start func(context.Context) (sdktypes.ConnectionStatus, error)
}

func (p answering) StartConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	if id == "route-b" {
		return p.start(ctx)
	}
	return p.twoRoutes.StartConnection(ctx, id)
}

func (p answering) GetConnectionStatus(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	if id == "route-b" {
		return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusDisconnected}, nil
	}
	return p.twoRoutes.GetConnectionStatus(ctx, id)
}

func (p answering) CheckConnection(ctx context.Context, id string) (sdktypes.ConnectionStatus, error) {
	return p.GetConnectionStatus(ctx, id)
}

// What a connection that is not up waits for is said, and a policy that moved while it started is no failure to start it.
func TestAStartThatEndsOtherwiseSaysWhy(t *testing.T) {
	status := func(code sdktypes.ConnectionStatusCode, waits sdktypes.ConnectionWait) func(context.Context, *harness) (sdktypes.ConnectionStatus, error) {
		return func(context.Context, *harness) (sdktypes.ConnectionStatus, error) {
			return sdktypes.ConnectionStatus{Status: code, WaitsFor: waits}, nil
		}
	}
	for name, tc := range map[string]struct {
		start func(context.Context, *harness) (sdktypes.ConnectionStatus, error)
		reply string
	}{
		"pending":      {status(sdktypes.ConnectionStatusPending, ""), codeNotConnected + ": " + noteStillStarting},
		"a login":      {status(sdktypes.ConnectionStatusPending, sdktypes.ConnectionWaitsForLogin), codeNotConnected + ": " + noteAwaitsSignIn},
		"unauthorized": {status(sdktypes.ConnectionStatusUnauthorized, ""), codeNotConnected + ": " + noteNeedsSignIn},
		"too slow":     {status(sdktypes.ConnectionStatusTimeout, ""), codeNotConnected + ": " + noteStartSlow},
		"an error":     {status(sdktypes.ConnectionStatusError, ""), codeNotConnected + ": " + noteStartFailed},
		"the policy moved": {func(_ context.Context, h *harness) (sdktypes.ConnectionStatus, error) {
			err := h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_write", ToolOverride{Enabled: new(true), Confirm: new(true)})
			return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected}, err
		}, codeUnavailable + ": " + notePolicyMoved},
	} {
		t.Run(name, func(t *testing.T) {
			var h *harness
			h, _, _ = newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true}, nil, func(p *lazyCatalogProvider) any {
				return answering{twoRoutes{p}, func(ctx context.Context) (sdktypes.ConnectionStatus, error) { return tc.start(ctx, h) }}
			})
			publishPolicy(h.relay, func(c *Config) {
				c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
			})
			session := h.connect(t, nil)
			reply, failed := callNow(t, session, &mcp.CallToolParams{Name: callReadToolName, Arguments: onRouteB(map[string]any{
				argEntryID: enumerateEntry, argDigest: strings.Repeat("0", digestBytes), argArguments: map[string]any{},
			})})
			require.True(t, failed)
			assert.Equal(t, tc.reply, reply)
		})
	}
}

// A start can outlive the call that asked for it. It ends when the person takes the access away, and goes on after any other change.
func TestAStartEndsWithTheAccessOfTheAgent(t *testing.T) {
	entered, ended := make(chan context.Context, 1), make(chan struct{})
	h, _, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true}, nil, func(p *lazyCatalogProvider) any {
		return answering{twoRoutes{p}, func(ctx context.Context) (sdktypes.ConnectionStatus, error) {
			entered <- ctx
			<-ctx.Done()
			close(ended)
			return sdktypes.ConnectionStatus{}, ctx.Err()
		}}
	})
	allow := func(preset string) {
		publishPolicy(h.relay, func(c *Config) { c.Global.Preset, c.Global.ToolOverrides = preset, map[string]ToolOverride{} })
	}
	allow(actions.PresetAll)
	h.relay.resync()
	t.Cleanup(h.relay.Catalog().HoldResources())
	h.relay.Catalog().Wait()
	session := h.connect(t, nil)
	call, over := context.WithCancel(t.Context())
	go func() {
		_, _ = session.CallTool(call, &mcp.CallToolParams{Name: searchToolName, Arguments: onRouteB(map[string]any{"query": "enumerate"})})
	}()
	start := <-entered
	over()

	allow(actions.PresetReadOnly)
	require.NoError(t, start.Err(), "it may read still, which is all that a start needs")
	allow(actions.PresetNone)
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the start went on without the access")
	}
}
