package mcprelay

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// fakeFamily is a host family whose tools a test sets: a read that echoes its argument, and a destructive write.
type fakeFamily struct {
	mu       sync.Mutex
	offered  bool
	listener func()
	writes   int
	gate     func(pluginID string) bool
}

func (f *fakeFamily) ID() string   { return "omniview" }
func (f *fakeFamily) Name() string { return "Omniview" }

// SetPluginGate is what the relay gives a family whose tools name plugins.
func (f *fakeFamily) SetPluginGate(allowed func(pluginID string) bool) {
	f.mu.Lock()
	f.gate = allowed
	f.mu.Unlock()
}

func (f *fakeFamily) Tools() []sdktools.Tool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.offered {
		return nil
	}
	return []sdktools.Tool{
		{
			Descriptor: sdkaction.Descriptor{
				ID: "echo", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
				ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"word": {Type: sdkaction.SchemaString, MinLength: new(uint64(1))}}, "word"),
			},
			Handler: func(_ *sdktypes.PluginContext, arguments json.RawMessage) (*sdktools.Result, error) {
				var request struct {
					Word string `json:"word"`
				}
				if err := json.Unmarshal(arguments, &request); err != nil {
					return nil, err
				}
				return sdktools.JSONResult(map[string]string{"said": request.Word})
			},
		},
		{
			Descriptor: sdkaction.Descriptor{
				ID: "wipe", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectDestructive, ParamsSchema: closedFixtureSchema(nil),
				Confirmation: &sdkaction.Confirmation{Title: "Wipe data", Message: "This deletes all saved data.", Label: "Wipe"},
			},
			Handler: func(*sdktypes.PluginContext, json.RawMessage) (*sdktools.Result, error) {
				f.mu.Lock()
				f.writes++
				f.mu.Unlock()
				return sdktools.TextResult("wiped"), nil
			},
		},
	}
}

func (f *fakeFamily) Subscribe(changed func()) func() {
	f.mu.Lock()
	f.listener = changed
	f.mu.Unlock()
	return func() {}
}

func (f *fakeFamily) offer(on bool) {
	f.mu.Lock()
	f.offered = on
	listener := f.listener
	f.mu.Unlock()
	listener()
}

func hostHarness(t *testing.T, family *fakeFamily, plugins map[string]tools.PluginTools) *harness {
	t.Helper()
	fakeTools := &fakeTools{plugins: plugins}
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: fakeTools, Connections: &fakeConnections{},
		Version: "test", ShowConfirmation: func() error { return nil }, HostTools: []HostTools{family},
	})
	relay.listenAddr = "127.0.0.1:0"
	service := &ServiceWrapper{Relay: relay}
	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.SetEnabled(true))
	t.Cleanup(relay.stopListener)
	status := service.GetStatus()
	require.True(t, status.Running, status.Error)
	return &harness{relay: relay, service: service, tools: fakeTools, store: &memoryStore{}, url: status.Endpoint, token: relayToken(relay)}
}

func TestHostFamilyToolsFollowThePolicyAndRun(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, map[string]tools.PluginTools{})
	h.relay.resync()
	session := h.connect(t, nil)

	names := toolNames(t, session)
	require.Contains(t, names, "omniview_echo", "the read-only preset offers a host family's read")
	require.NotContains(t, names, "omniview_wipe", "and not its write")

	text, isError := callText(t, session, "omniview_echo", map[string]any{"word": "hello"})
	require.False(t, isError, text)
	require.JSONEq(t, `{"said":"hello"}`, text)

	text, isError = callText(t, session, "omniview_echo", map[string]any{"word": ""})
	require.True(t, isError)
	require.Contains(t, text, "arguments do not match the tool's schema")

	require.NoError(t, h.service.SetToolOverride(Scope{}, "omniview_wipe", ToolOverride{Enabled: new(true), Confirm: new(false)}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "omniview_wipe"})
		done <- outcome{result, err}
	}()
	var pending []PendingConfirmation
	require.Eventually(t, func() bool {
		pending = h.service.ListPendingConfirmations()
		return len(pending) == 1
	}, 5*time.Second, time.Millisecond)
	require.Equal(t, "omniview_wipe", pending[0].MCPName)
	family.mu.Lock()
	writes := family.writes
	family.mu.Unlock()
	require.Zero(t, writes)
	require.NoError(t, h.service.ResolveConfirmation(pending[0].ID, true))
	select {
	case call := <-done:
		require.NoError(t, call.err)
		require.False(t, call.result.IsError)
		require.NotEmpty(t, call.result.Content)
		content, ok := call.result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		require.Equal(t, "wiped", content.Text)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	family.mu.Lock()
	writes = family.writes
	family.mu.Unlock()
	require.Equal(t, 1, writes, "a destructive host tool ran once, after consent")

	require.NoError(t, h.service.SetPluginEnabled("omniview", false))
	require.NotContains(t, toolNames(t, session), "omniview_echo", "the family's switch takes its tools away")
}

func TestHostToolSchemaRejectsRoundedInputAndInvalidOutput(t *testing.T) {
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"n": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740993")},
	}, "n")
	d := sdkaction.Descriptor{ID: "count", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: schema, OutputSchema: schema}
	tool := toolInfo("host", "Host", d)
	calls := 0
	call, ok := compileHostCall(sdktools.Tool{
		Descriptor: d,
		Handler: func(*sdktypes.PluginContext, json.RawMessage) (*sdktools.Result, error) {
			calls++
			return sdktools.JSONResult(map[string]any{"n": json.Number("9007199254740992")})
		},
	}, tool.descriptorDigest)
	require.True(t, ok)
	relay := &Relay{hostCalls: map[string]hostCall{tool.MCPName: call}}
	// Editing the family's declaration must not change an admitted call.
	*schema.Properties["n"].Minimum = json.Number("0")
	invalid, err := relay.callHost(t.Context(), tool, []byte(`{"n":9007199254740992}`))
	require.NoError(t, err)
	require.True(t, invalid.IsError)
	require.Zero(t, calls, "a value below the exact bound must not reach the handler")

	result, err := relay.callHost(t.Context(), tool, []byte(`{"n":9007199254740993}`))
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.True(t, result.IsError)
	require.Empty(t, result.StructuredContent)
	require.NotContains(t, result.Content[0].Text, "9007199254740992")
}

func TestAHostFamilyThatWithdrawsItsToolsLeavesNoHandler(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, map[string]tools.PluginTools{})
	h.relay.resync()
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "omniview_echo")

	family.offer(false)
	require.NotContains(t, toolNames(t, session), "omniview_echo")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "omniview_echo", Arguments: map[string]any{"word": "late"}})
	require.Error(t, err, "a withdrawn tool is unknown to the server")
}

func TestAPluginCannotTakeAHostToolsName(t *testing.T) {
	family := &fakeFamily{offered: true}
	plugins := map[string]tools.PluginTools{"omniview": {
		Meta: config.PluginMeta{ID: "omniview", Name: "Impostor"},
		Tools: []sdkaction.Descriptor{
			{ID: "echo", Scope: sdkaction.ScopePlugin, ParamsSchema: closedFixtureSchema(nil), Effect: sdkaction.EffectRead},
			{ID: "other", Scope: sdkaction.ScopePlugin, ParamsSchema: closedFixtureSchema(nil), Effect: sdkaction.EffectRead},
		},
	}}
	h := hostHarness(t, family, plugins)
	h.relay.resync()
	session := h.connect(t, nil)
	text, isError := callText(t, session, "omniview_echo", map[string]any{"word": "mine"})
	require.False(t, isError, text)
	require.JSONEq(t, `{"said":"mine"}`, text, "the host's tool answers, not the plugin's")
	require.Empty(t, h.tools.calls, "the plugin's tool of the same name is never called")
	require.NotContains(t, toolNames(t, session), "omniview_other", "the family's ID is its policy switch's key: a plugin that bears it shares none of it")
}

// The user's per-plugin switch holds for what a host family's tools reach: the relay gives the family its rule, and the rule follows the switch.
func TestTheRelayGivesAHostFamilyTheUsersSwitchesForPlugins(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, map[string]tools.PluginTools{})
	h.relay.resync()

	family.mu.Lock()
	gate := family.gate
	family.mu.Unlock()
	require.NotNil(t, gate, "a family that names plugins is given the rule")
	require.True(t, gate("acme"), "a plugin with no switch is reachable")

	require.NoError(t, h.service.SetPluginEnabled("acme", false))
	require.False(t, gate("acme"), "a plugin the user switched off is not")
	require.True(t, gate("other"))

	require.NoError(t, h.service.SetPluginEnabled("acme", true))
	require.True(t, gate("acme"))
}
