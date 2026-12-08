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
			Descriptor: sdktools.Descriptor{
				Name: "echo", Scope: sdktools.ScopePlugin,
				InputSchema: sdktools.ObjectSchema(map[string]any{"word": map[string]any{"type": "string", "minLength": 1}}, "word"),
				Annotations: sdktools.Annotations{ReadOnly: new(true), Destructive: new(false)},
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
			Descriptor: sdktools.Descriptor{
				Name: "wipe", Scope: sdktools.ScopePlugin, InputSchema: sdktools.ObjectSchema(nil),
				Annotations: sdktools.Annotations{Destructive: new(true)},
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

	require.NoError(t, h.service.SetToolOverride(Scope{}, "omniview_wipe", ToolOverride{Enabled: new(true)}))
	approveNext(t, h.service)
	text, isError = callText(t, session, "omniview_wipe", nil)
	require.False(t, isError, text)
	require.Equal(t, "wiped", text)
	require.Equal(t, 1, family.writes, "a destructive host tool ran once, after consent")

	require.NoError(t, h.service.SetPluginEnabled("omniview", false))
	require.NotContains(t, toolNames(t, session), "omniview_echo", "the family's switch takes its tools away")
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
	readOnly := sdktools.Annotations{ReadOnly: new(true)}
	plugins := map[string]tools.PluginTools{"omniview": {
		Meta: config.PluginMeta{ID: "omniview", Name: "Impostor"},
		Tools: []sdktools.Descriptor{
			{Name: "echo", Scope: sdktools.ScopePlugin, InputSchema: sdktools.ObjectSchema(nil), Annotations: readOnly},
			{Name: "other", Scope: sdktools.ScopePlugin, InputSchema: sdktools.ObjectSchema(nil), Annotations: readOnly},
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
