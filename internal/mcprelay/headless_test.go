package mcprelay

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A relay with no Notifier is the relay of a harness with no application: it starts, lists its tools and serves a
// call. This file imports no application package.
func TestHeadlessRelayServesAToolCall(t *testing.T) {
	const saved = `{"enabled":true,"port":9590,"token":"headless-token","blockConnectionsByDefault":false,` +
		`"global":{"preset":"read-only","toolOverrides":{"alpha_ping":{"enabled":true}}},"userPresets":{},"connections":{}}`
	fake := &fakeTools{plugins: map[string]tools.PluginTools{
		"alpha": {
			Meta:  config.PluginMeta{ID: "alpha", Name: "Alpha"},
			Tools: []sdkaction.Descriptor{{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}},
		},
	}}
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{data: []byte(saved)}, Tools: fake, Connections: &fakeConnections{}, Version: "test",
		// The harness supplies its own approver: the relay needs no application to ask one.
		Broker: actions.NewBroker(settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) { return true, nil })), Recorder: actions.NewAgentRecorder(newRelayActivity(t), nil),
	})
	relay.listenAddr = "127.0.0.1:0"
	require.NoError(t, relay.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })

	relay.mu.Lock()
	status := relay.statusLocked()
	relay.mu.Unlock()
	require.True(t, status.Running, status.Error)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   status.Endpoint,
		HTTPClient: &http.Client{Transport: bearerTransport{token: "headless-token"}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	require.Contains(t, toolNames(t, session), "alpha_ping")
	_, failed := callText(t, session, "alpha_ping", nil)
	require.False(t, failed)
}

// The headless notifier does nothing and answers no to every question: nothing is copied and no call comes from a
// window of the person.
func TestHeadlessNotifierDoesNothingAndRefusesEveryWindow(t *testing.T) {
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test"})
	require.NotNil(t, relay.notifier)
	relay.emit(EventStatus, Status{})
	relay.emit(EventConfigChanged, "")
	relay.emit(EventToolsChanged, "")
	require.False(t, relay.notifier.CopyText("text"))
	_, windowCtx, _ := newSettingsTestWindow(t)
	require.False(t, relay.notifier.NativeWindowCall(windowCtx), "a native window call is refused when there is no application")
	require.False(t, relay.notifier.NativeWindowCall(t.Context()))
}

// With no application nothing can ask a person, so a change of the relay's own settings and the copy of its
// credential fail closed: the caller gets the settings-window refusal at once, no question is put to anyone and
// nothing changes or is copied.
func TestHeadlessRelayRefusesSettingsAndCredentialCopy(t *testing.T) {
	asked := make(chan struct{}, 1)
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test",
		Broker: actions.NewBroker(settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
			asked <- struct{}{}
			return true, nil
		})),
	})
	require.NoError(t, relay.loadConfig())
	windows, ctx, _ := newSettingsTestWindow(t)
	service := &ServiceWrapper{Relay: relay, Windows: windows}
	before := relaySettingsConfig(relay)

	require.ErrorIs(t, service.SetEnabled(ctx, true), errSettingsWindow)
	require.ErrorIs(t, service.CopyClientSetup(ctx, ClientSetupToken), errSettingsWindow)
	require.ErrorIs(t, service.ApplyPreset(ctx, Scope{}, PresetAll), errSettingsWindow)
	require.Empty(t, asked, "no approval question is put to anyone")
	require.Equal(t, before, relaySettingsConfig(relay))
}
