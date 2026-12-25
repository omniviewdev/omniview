package mcprelay

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestRelaySettingsDenyPrivilegeIncreasesWithoutBroker(t *testing.T) {
	h := newHarness(t)
	h.relay.broker = nil
	s, ctx := h.service, h.settingsCtx
	scope := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	require.NoError(t, s.SetEnabled(ctx, false))
	require.NoError(t, s.SetBlockConnectionsByDefault(ctx, true))
	require.NoError(t, s.SetPluginEnabled(ctx, scope.PluginID, false))
	require.NoError(t, s.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessBlocked))
	require.NoError(t, s.SetToolOverride(ctx, scope, "kubernetes_resource_write", ToolOverride{Enabled: new(false), Confirm: new(true)}))
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetNone))
	require.NoError(t, s.SetContextSharing(ctx, SharingOff))
	require.NoError(t, s.SetAgentContent(ctx, fixturePlugin, false))

	before := relaySettingsConfig(h.relay)
	copied := false
	notifierOf(h.relay).setClipboard(func(string) bool { copied = true; return true })
	for _, attempt := range []struct {
		name string
		edit func() error
	}{
		{"enable relay", func() error { return s.SetEnabled(ctx, true) }},
		{"enable graph reads", func() error { return s.SetGraphReads(ctx, true) }},
		{"open connection default", func() error { return s.SetBlockConnectionsByDefault(ctx, false) }},
		{"enable plugin", func() error { return s.SetPluginEnabled(ctx, scope.PluginID, true) }},
		{"allow connection", func() error {
			return s.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessAllowed)
		}},
		{"remove explicit block under blocking default", func() error {
			return s.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessInherit)
		}},
		{"enable absent tool", func() error {
			return s.SetToolOverride(ctx, scope, "kubernetes_future_tool", ToolOverride{Enabled: new(true), Confirm: nil})
		}},
		{"clear restrictive override", func() error {
			return s.SetToolOverride(ctx, scope, "kubernetes_resource_write", ToolOverride{})
		}},
		{"waive confirmation", func() error {
			return s.SetToolOverride(ctx, scope, "kubernetes_resource_write", ToolOverride{Enabled: new(false), Confirm: new(false)})
		}},
		{"widen preset", func() error { return s.ApplyPreset(ctx, Scope{}, actions.PresetAll) }},
		{"raise context sharing", func() error { return s.SetContextSharing(ctx, SharingPage) }},
		{"include search text", func() error { return s.SetContextSearchText(ctx, true) }},
		{"raise the size of a reply", func() error { return s.SetResponseBytes(ctx, 65536) }},
		{"turn on the content of a plugin that is on", func() error { return s.SetAgentContent(ctx, fixturePlugin, true) }},
		{"copy credential", func() error { return s.CopyClientSetup(ctx, ClientSetupJSON) }},
	} {
		t.Run(attempt.name, func(t *testing.T) {
			require.ErrorContains(t, attempt.edit(), "approval unavailable")
			require.Equal(t, before, relaySettingsConfig(h.relay))
			require.False(t, s.statusView().Running)
			require.False(t, copied)
		})
	}
}

func TestGraphReadConsentAndPersistence(t *testing.T) {
	const saved = `{"enabled":true,"port":9590,"token":"old","global":{"preset":"read-only","toolOverrides":{"omniview_graph_find":{"enabled":true}}}}`
	store := &memoryStore{data: []byte(saved)}
	r, service, ctx := keysRelayWith(t, store, nil)
	require.False(t, service.configView().GraphReads)
	person := &askedBroker{answer: true}
	r.broker = person.broker()
	require.NoError(t, service.SetGraphReads(ctx, true))
	var stored Config
	require.NoError(t, json.Unmarshal(store.data, &stored))
	require.True(t, stored.GraphReads)
	scope := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	require.NoError(t, service.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessBlocked))
	require.NoError(t, service.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessAllowed))
	require.NoError(t, service.SetBlockConnectionsByDefault(ctx, true))
	require.NoError(t, service.SetBlockConnectionsByDefault(ctx, false))
	require.NoError(t, service.SetPluginEnabled(ctx, scope.PluginID, false))
	require.NoError(t, service.SetPluginEnabled(ctx, scope.PluginID, true))
	require.NoError(t, service.ApplyPreset(ctx, scope, actions.PresetNone))
	require.NoError(t, service.ApplyPreset(ctx, scope, actions.PresetReadOnly))
	require.NoError(t, service.SetToolOverride(ctx, scope, "kubernetes_resource_read", ToolOverride{Enabled: new(false)}))
	require.NoError(t, service.SetToolOverride(ctx, scope, "kubernetes_resource_read", ToolOverride{}))
	require.NoError(t, service.SetEnabled(ctx, false))
	require.NoError(t, service.SetEnabled(ctx, true))
	require.NoError(t, service.SetGraphReads(ctx, false))
	require.False(t, service.configView().GraphReads)
	questions := person.questions()
	require.Len(t, questions, 7)
	for _, request := range questions {
		open, _, _ := strings.Cut(request.Message, "\n\n")
		require.Contains(t, open, "Graph reads are on: agents can read what is recorded of the connections they may read.", request.MCPName)
		require.Contains(t, request.Message, "resources, relationships, the facts recorded of them and counts of them, changes, trimmed action runs and the rows of read-only statements", request.MCPName)
	}
}

func TestRelaySettingsPresetProtectsDisabledUndiscoveredTool(t *testing.T) {
	h := newHarness(t)
	s, ctx := h.service, h.settingsCtx
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetAll))
	require.NoError(t, s.SetToolOverride(ctx, Scope{}, "kubernetes_future_tool", ToolOverride{Enabled: new(false), Confirm: nil}))
	h.relay.broker = nil

	// “read-only” looks narrower than “all”, but applying it drops the
	// named deny. A later host-classified read tool could use that name.
	require.ErrorContains(t, s.ApplyPreset(ctx, Scope{}, actions.PresetReadOnly), "approval unavailable")
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetNone))
	require.Equal(t, actions.PresetNone, s.configView().GlobalPreset)
}

func TestRelaySettingsCannotInheritOverDormantConnectionRestrictions(t *testing.T) {
	h := newHarness(t)
	s, ctx := h.service, h.settingsCtx
	byPreset := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	byOverride := Scope{PluginID: "kubernetes", ConnectionID: "test"}
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetNone))
	require.NoError(t, s.ApplyPreset(ctx, byPreset, actions.PresetNone))
	require.NoError(t, s.SetToolOverride(ctx, byOverride, "kubernetes_future_tool", ToolOverride{Enabled: new(false), Confirm: nil}))
	h.relay.broker = nil

	require.ErrorContains(t, s.ApplyPreset(ctx, byPreset, ""), "approval unavailable")
	require.ErrorContains(t, s.ApplyPreset(ctx, byOverride, ""), "approval unavailable")
	cfg := relaySettingsConfig(h.relay)
	require.Equal(t, actions.PresetNone, cfg.scopedPolicy(byPreset).Preset)
	require.Equal(t, new(false), scopedToolOverride(&cfg, byOverride, "kubernetes_future_tool").Enabled)
}

func TestRelaySettingsSavedPresetCannotWidenExistingConnectionWithoutApproval(t *testing.T) {
	h := newHarness(t)
	s, ctx := h.service, h.settingsCtx
	const name = "Shared preset"
	scope := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetNone))
	require.NoError(t, s.SaveUserPreset(ctx, name))
	require.NoError(t, s.ApplyPreset(ctx, scope, name))
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetAll))
	h.relay.broker = nil

	// Applying the replacement globally is restrictive; the expansion is
	// only in the connection that already references the saved preset.
	require.ErrorContains(t, s.SaveUserPreset(ctx, name), "approval unavailable")
	cfg := relaySettingsConfig(h.relay)
	require.Empty(t, cfg.UserPresets[name].Tools)
	require.Equal(t, name, cfg.scopedPolicy(scope).Preset)
}

func TestRelaySettingsDeniedGrantNamesOperationWithoutCredential(t *testing.T) {
	h := newHarness(t)
	s, ctx := h.service, h.settingsCtx
	require.NoError(t, s.SetConnectionAccess(ctx, "kubernetes", "", "prod", actions.AccessBlocked))
	shown := make(chan access.Confirmation, 1)
	h.relay.broker = actions.NewBroker(settingsApproverFunc(func(_ context.Context, req access.Confirmation) (bool, error) {
		shown <- req
		return false, nil
	}))

	require.ErrorContains(t, s.SetConnectionAccess(ctx, "kubernetes", "", "prod", actions.AccessAllowed), "approval denied")
	req := awaitSettingsEvent(t, shown)
	_, caller, err := s.Windows.AdmitCaller(ctx)
	require.NoError(t, err)
	require.Equal(t, string(invocation.KindWindow), req.Kind)
	require.Equal(t, caller.Principal().Owner(), req.SessionID)
	require.NotEmpty(t, req.InvocationID)
	require.Equal(t, "settings", req.Stage)
	require.Equal(t, "relay.settings.connection-access", req.MCPName)
	require.Equal(t, "kubernetes", req.Target.Provider)
	require.Equal(t, "prod", req.Target.Connection)
	require.JSONEq(t, `{"plugin":"kubernetes","connection":"prod","scope":"Kubernetes · Production","before":"blocked","after":"allowed"}`, req.ArgumentsJSON)
	wire, err := json.Marshal(req)
	require.NoError(t, err)
	require.NotContains(t, string(wire), relayToken(h.relay))
	cfg := relaySettingsConfig(h.relay)
	require.False(t, cfg.ConnectionAccess("kubernetes", "prod"))
}

func TestRelaySettingsRejectsUnauthenticatedOrBrowserCallersBeforeConsent(t *testing.T) {
	h := newHarness(t)
	s := h.service
	require.NoError(t, s.SetEnabled(h.settingsCtx, false))
	_, scope, err := s.Windows.AdmitCaller(h.settingsCtx)
	require.NoError(t, err)
	var prompts atomic.Int32
	h.relay.broker = actions.NewBroker(settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		prompts.Add(1)
		return true, nil
	}))
	for _, ctx := range []context.Context{
		t.Context(),
		scope.Context(t.Context()),
		invocation.WithNativeWindowID(h.settingsCtx, 2),
		invocation.WithPage(h.settingsCtx, "browser-document"),
	} {
		require.ErrorIs(t, s.SetEnabled(ctx, true), errSettingsWindow)
		require.ErrorIs(t, s.CopyClientSetup(ctx, ClientSetupToken), errSettingsWindow)
	}
	require.Zero(t, prompts.Load())
	require.False(t, s.statusView().Running)
}

func TestRelaySettingsNativeWindowClosureRevokesPendingApproval(t *testing.T) {
	h := newHarness(t)
	started, revoked := blockSettingsApproval(h.relay)
	windows, ctx, closeWindow := newSettingsTestWindow(t)
	s := &ServiceWrapper{Relay: h.relay, Windows: windows}
	result := make(chan error, 1)
	go func() { result <- s.ApplyPreset(ctx, Scope{}, actions.PresetAll) }()
	awaitSettingsEvent(t, started)

	closeWindow()
	require.ErrorIs(t, awaitSettingsEvent(t, result), context.Canceled)
	awaitSettingsEvent(t, revoked)
	require.Equal(t, actions.PresetReadOnly, s.configView().GlobalPreset)
}

func TestRelaySettingsRevisionRevokesPendingApproval(t *testing.T) {
	t.Run("disable revokes a policy edit", func(t *testing.T) {
		h := newHarness(t)
		started, revoked := blockSettingsApproval(h.relay)
		ctx := h.settingsCtx
		result := make(chan error, 1)
		go func() { result <- h.service.ApplyPreset(ctx, Scope{}, actions.PresetAll) }()
		awaitSettingsEvent(t, started)

		disabled := make(chan error, 1)
		go func() { disabled <- h.service.SetEnabled(ctx, false) }()
		require.NoError(t, awaitSettingsEvent(t, disabled))
		require.ErrorIs(t, awaitSettingsEvent(t, result), errSettingsStale)
		awaitSettingsEvent(t, revoked)
		require.False(t, h.service.statusView().Running)
		require.Equal(t, actions.PresetReadOnly, h.service.configView().GlobalPreset)
	})

	t.Run("rotation revokes a clipboard copy", func(t *testing.T) {
		h := newHarness(t)
		before := relayToken(h.relay)
		copied := make(chan string, 1)
		notifierOf(h.relay).setClipboard(func(text string) bool { copied <- text; return true })
		started, revoked := blockSettingsApproval(h.relay)
		ctx := h.settingsCtx
		result := make(chan error, 1)
		go func() { result <- h.service.CopyClientSetup(ctx, ClientSetupClaude) }()
		req := awaitSettingsEvent(t, started)
		require.Equal(t, "credential", req.Stage)
		wire, err := json.Marshal(req)
		require.NoError(t, err)
		require.NotContains(t, string(wire), before)
		require.Contains(t, req.ArgumentsJSON, "Claude CLI command")

		h.relay.broker = (&askedBroker{answer: true}).broker() // the copy is waiting; the person agrees to the rotation
		rotated := make(chan error, 1)
		go func() { rotated <- h.service.RotateToken(h.settingsCtx) }()
		require.NoError(t, awaitSettingsEvent(t, rotated))
		require.ErrorIs(t, awaitSettingsEvent(t, result), errSettingsStale)
		awaitSettingsEvent(t, revoked)
		require.NotEqual(t, before, relayToken(h.relay))
		require.Empty(t, copied)
	})
}

func relaySettingsConfig(r *Relay) Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.clone()
}

func blockSettingsApproval(r *Relay) (<-chan access.Confirmation, <-chan struct{}) {
	started, revoked := make(chan access.Confirmation, 1), make(chan struct{})
	r.broker = actions.NewBroker(settingsApproverFunc(func(ctx context.Context, req access.Confirmation) (bool, error) {
		started <- req
		<-ctx.Done()
		close(revoked)
		return true, nil // An approval returned after revocation cannot succeed.
	}))
	return started, revoked
}

func awaitSettingsEvent[T any](t *testing.T, event <-chan T) T {
	t.Helper()
	select {
	case got := <-event:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for relay settings operation")
		var zero T
		return zero
	}
}
