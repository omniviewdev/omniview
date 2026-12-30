package mcprelay

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

const (
	// The ids of the fake family's tools, and their names in MCP.
	fakeEchoID   = "omniview/fixture.echo.v1"
	fakeWipeID   = "omniview/fixture.wipe.v1"
	fakeEchoName = "omniview_fixture_echo"
	fakeWipeName = "omniview_fixture_wipe"
)

// fakeFamily is a host family whose tools a test sets: a read that echoes its argument, and a destructive write.
type fakeFamily struct {
	mu        sync.Mutex
	offered   bool
	listener  func()
	writes    int
	wipeFails bool
	wiping    func(context.Context) // runs in each wipe
	gate      func(pluginID string) bool
	// running is called with the context of a call of the echo tool.
	running func(context.Context)
}

func (f *fakeFamily) ID() string   { return ident.HostPlugin }
func (f *fakeFamily) Name() string { return "Omniview" }

// SetPluginGate is what the relay gives a family whose tools name plugins.
func (f *fakeFamily) SetPluginGate(allowed func(pluginID string) bool) {
	f.mu.Lock()
	f.gate = allowed
	f.mu.Unlock()
}

func (f *fakeFamily) Tools() []toolcatalog.HostTool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.offered {
		return nil
	}
	return []toolcatalog.HostTool{
		{
			Descriptor: sdkaction.Descriptor{
				ID: fakeEchoID, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
				ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"word": {Type: sdkaction.SchemaString, MinLength: new(uint64(1))}}, "word"),
			},
			Handler: func(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
				f.mu.Lock()
				running := f.running
				f.mu.Unlock()
				if running != nil {
					running(ctx)
				}
				var request struct {
					Word string `json:"word"`
				}
				if err := json.Unmarshal(arguments, &request); err != nil {
					return toolcatalog.HostResult{}, err
				}
				reply, err := toolcatalog.JSONReply(map[string]string{"said": request.Word})
				return toolcatalog.HostResult{Reply: reply, Outcome: sdkaction.OutcomeSucceeded}, err
			},
		},
		{
			Descriptor: sdkaction.Descriptor{
				ID: fakeWipeID, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectDestructive, ParamsSchema: closedFixtureSchema(nil),
				Confirmation: &sdkaction.Confirmation{Title: "Wipe data", Message: "This deletes all saved data.", Label: "Wipe"},
			},
			Handler: func(ctx context.Context, _ json.RawMessage) (toolcatalog.HostResult, error) {
				f.mu.Lock()
				f.writes++
				failed, wiping := f.wipeFails, f.wiping
				f.mu.Unlock()
				if wiping != nil {
					wiping(ctx)
				}
				if failed {
					reply, err := toolcatalog.JSONReply(map[string]string{"diagnostic": "could not complete the wipe"})
					return toolcatalog.HostResult{Reply: reply, Outcome: sdkaction.OutcomeFailed}, err
				}
				return toolcatalog.HostResult{Reply: textReply("wiped"), Outcome: sdkaction.OutcomeSucceeded}, nil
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

func (f *fakeFamily) during(running func(context.Context)) {
	f.mu.Lock()
	f.running = running
	f.mu.Unlock()
}

func (f *fakeFamily) offer(on bool) {
	f.mu.Lock()
	f.offered = on
	listener := f.listener
	f.mu.Unlock()
	listener()
}

// hostHarness is a relay over the family, and over the connection and plugin actions that plugins declare (none for nil).
func hostHarness(t *testing.T, family toolcatalog.HostTools, plugins map[string][]sdkaction.Descriptor, configure ...func(*Options)) *harness {
	t.Helper()
	if plugins == nil {
		plugins = map[string][]sdkaction.Descriptor{}
	}
	hub := &hubFake{declared: plugins, fakeConnections: &fakeConnections{}, reply: fixtureReply}
	presenter := newControlledConsent()
	activity := newRelayActivity(t)
	options := Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Connections: hub,
		Version: "test", Broker: actions.NewBroker(withSettingsApproval(presenter)), HostTools: []toolcatalog.HostTools{family},
		Recorder: actions.NewAgentRecorder(activity, nil),
	}
	for _, apply := range configure {
		apply(&options)
	}
	relay := New(options)
	relay.listenAddr = "127.0.0.1:0"
	service, settingsCtx := testSettingsService(t, relay)
	require.NoError(t, relay.loadConfig())
	require.NoError(t, service.SetEnabled(settingsCtx, true))
	t.Cleanup(relay.stopListener)
	status := service.statusView()
	require.True(t, status.Running, status.Error)
	return &harness{relay: relay, service: service, settingsCtx: settingsCtx, hub: hub, store: &memoryStore{}, url: status.Endpoint,
		token: relayToken(relay), presenter: presenter, activity: activity}
}

func TestHostFamilyToolsFollowThePolicyAndRun(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, nil)
	h.relay.resync()
	session := h.connect(t, nil)

	names := toolNames(t, session)
	require.Contains(t, names, fakeEchoName, "the read-only preset offers a host family's read")
	require.NotContains(t, names, fakeWipeName, "and not its write")

	text, isError := callText(t, session, fakeEchoName, map[string]any{"word": "hello"})
	require.False(t, isError, text)
	require.JSONEq(t, `{"said":"hello"}`, dataIn(t, text), "the relay frames a host family's reply")

	text, isError = callText(t, session, fakeEchoName, map[string]any{"word": ""})
	require.True(t, isError)
	require.Contains(t, text, "arguments do not match the tool's schema")

	require.Empty(t, h.activity.Snapshot().Records, "host reads are quiet even on business error")
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeWipeName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, &mcp.CallToolParams{Name: fakeWipeName})
	shown := h.presenter.next(t)
	require.Equal(t, fakeWipeName, shown.request.MCPName)
	require.Equal(t, "exact", shown.request.Stage)
	require.Equal(t, fakeWipeID, shown.request.Target.Action, "a record names a host tool by its id, and the agent by its name in MCP")
	require.False(t, shown.request.ProviderDeclared)
	require.Equal(t, "Wipe data", shown.request.Title)
	require.Equal(t, "This deletes all saved data.", shown.request.Message)
	require.Equal(t, "Wipe", shown.request.Label)
	require.NotEmpty(t, shown.request.DescriptorDigest)
	require.Len(t, h.activity.Snapshot().Records, 1, "a change has a durable row before consent")
	family.mu.Lock()
	writes := family.writes
	family.mu.Unlock()
	require.Zero(t, writes)
	shown.decide <- true
	call := receiveRelay(t, done)
	text, failed := toolText(t, call.result, call.err)
	require.False(t, failed)
	require.Equal(t, "wiped", dataIn(t, text))
	family.mu.Lock()
	writes = family.writes
	family.mu.Unlock()
	require.Equal(t, 1, writes, "a destructive host tool ran once, after consent")

	records := h.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
	require.Equal(t, fakeWipeName, records[0].Presentation.Title, "the row uses the full name the agent called")

	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, ident.HostPlugin, false))
	require.NotContains(t, toolNames(t, session), fakeEchoName, "the family's switch takes its tools away")
}

func TestHostBusinessFailureUsesTypedOutcomeWithoutChangingReply(t *testing.T) {
	h := hostHarness(t, &fakeFamily{offered: true, wipeFails: true}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeWipeName, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	events := captureRelayAudit(h.relay)
	done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: fakeWipeName})
	shown := h.presenter.next(t)
	shown.decide <- true

	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.False(t, reply.result.IsError, "normal diagnostic replies remain MCP answers")
	require.Equal(t, map[string]any{"diagnostic": "could not complete the wipe"}, reply.result.StructuredContent)
	requireAgentActivity(t, h, sdkaction.OutcomeFailed)
	outcomes := auditOutcomes(t, events, shown.request.InvocationID, shown.request.SessionID)
	require.Contains(t, outcomes, "failed")
	require.NotContains(t, outcomes, "succeeded")
}

func TestHostToolSchemaRejectsRoundedInputAndInvalidOutput(t *testing.T) {
	schema := closedFixtureSchema(map[string]sdkaction.SchemaProperty{
		"n": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740993")},
	}, "n")
	d := sdkaction.Descriptor{ID: "omniview/fixture.count.v1", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: schema, OutputSchema: schema}
	tool := toolInfo(ident.HostPlugin, "Omniview", d, toolcatalog.HostKind)
	calls := 0
	call, ok := compileHostCall(toolcatalog.HostTool{
		Descriptor: d,
		Handler: func(context.Context, json.RawMessage) (toolcatalog.HostResult, error) {
			calls++
			reply, err := toolcatalog.JSONReply(map[string]any{"n": json.Number("9007199254740992")})
			return toolcatalog.HostResult{Reply: reply, Outcome: sdkaction.OutcomeSucceeded}, err
		},
	}, tool.descriptorDigest, tool.outputValidator)
	require.True(t, ok)
	declared := toolcatalog.HostTool{Descriptor: d, Handler: func(context.Context, json.RawMessage) (toolcatalog.HostResult, error) {
		return toolcatalog.HostResult{}, nil
	}}
	relay := &Relay{hostCalls: map[string]hostCall{tool.MCPName: call}, builder: indexOf(t, idFamily{declared: []toolcatalog.HostTool{declared}})}
	tool.offering, _ = relay.builder.Snapshot().Offered(tool.Name, tool.descriptorDigest)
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
	h := hostHarness(t, family, nil)
	h.relay.resync()
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), fakeEchoName)

	family.offer(false)
	settle(h.relay)
	require.NotContains(t, toolNames(t, session), fakeEchoName)
	text, failed := callText(t, session, fakeEchoName, map[string]any{"word": "late"})
	require.True(t, failed)
	require.Equal(t, "tool omniview_fixture_echo is disabled in Omniview AI Tools settings", text)
}

func TestAPluginCannotTakeAHostToolsName(t *testing.T) {
	family := &fakeFamily{offered: true}
	plugins := map[string][]sdkaction.Descriptor{ident.HostPlugin: {
		pluginAction("fixture_echo", sdkaction.ScopePlugin, ""),
		pluginAction("other", sdkaction.ScopePlugin, ""),
	}}
	h := hostHarness(t, family, plugins)
	h.relay.resync()
	session := h.connect(t, nil)
	text, isError := callText(t, session, fakeEchoName, map[string]any{"word": "mine"})
	require.False(t, isError, text)
	require.JSONEq(t, `{"said":"mine"}`, dataIn(t, text), "the host's tool answers, not the plugin's")
	require.Zero(t, h.hub.callCount(), "the plugin's action of the same name is never run")
	require.NotContains(t, toolNames(t, session), "omniview_other", "the family's ID is its policy switch's key: a plugin that bears it shares none of it")
}

// The user's per-plugin switch holds for what a host family's tools reach: the relay gives the family its rule, and the rule follows the switch.
func TestTheRelayGivesAHostFamilyTheUsersSwitchesForPlugins(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := hostHarness(t, family, nil)
	h.relay.resync()

	family.mu.Lock()
	gate := family.gate
	family.mu.Unlock()
	require.NotNil(t, gate, "a family that names plugins is given the rule")
	require.True(t, gate("acme"), "a plugin with no switch is reachable")

	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "acme", false))
	require.False(t, gate("acme"), "a plugin the user switched off is not")
	require.True(t, gate("other"))

	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "acme", true))
	require.True(t, gate("acme"))
}

func TestAWriteOfAHostToolOutlivesItsAgent(t *testing.T) {
	began, finish := make(chan context.Context, 1), make(chan struct{})
	family := &fakeFamily{offered: true, wiping: func(ctx context.Context) {
		began <- ctx
		<-finish
	}}
	h := hostHarness(t, family, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeWipeName, ToolOverride{Enabled: new(true)}))
	cut, _ := h.rawConnect(t).call(t, 7, fakeWipeName, `{}`)
	h.presenter.next(t).decide <- true
	sent := receiveRelay(t, began)
	cut()
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, sent.Err())
	close(finish)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), h.endedRecords(t, 1)[0].Task.State)
}
