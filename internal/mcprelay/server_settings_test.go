package mcprelay

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The server's own settings: who may ask for a change or a reading of them, what the person is asked, and what holds.

// strangers are the callers that are not the person's own window.
func strangers(t *testing.T, h *harness) map[string]context.Context {
	t.Helper()
	_, scope, err := h.service.Windows.AdmitCaller(h.settingsCtx)
	require.NoError(t, err)
	return map[string]context.Context{
		"no caller":                         t.Context(),
		"a scope that has no window":        scope.Context(t.Context()),
		"a window that is not the caller's": invocation.WithNativeWindowID(h.settingsCtx, 2),
		"a browser page":                    invocation.WithPage(h.settingsCtx, "browser-document"),
	}
}

// server is what a refused change must leave alone: the document, its revision and the listener with its sessions.
func server(relay *Relay) (int, string, uint64, net.Listener, bool) {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	return relay.cfg.Port, relay.cfg.Token, relay.configRevision, relay.listener, relay.cfg.Enabled
}

func requireUntouched(t *testing.T, relay *Relay, change func() error, want func(error)) {
	t.Helper()
	port, token, revision, listener, enabled := server(relay)
	want(change())
	gotPort, gotToken, gotRevision, gotListener, gotEnabled := server(relay)
	require.Equal(t, port, gotPort)
	require.Equal(t, token, gotToken)
	require.Equal(t, revision, gotRevision, "nothing is saved")
	require.Same(t, listener, gotListener, "no session is dropped")
	require.Equal(t, enabled, gotEnabled)
}

func TestEveryServerChangeAndReadingIsRefusedToACallerThatIsNotThePersonsWindow(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "Mine"))
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetReadOnly))
	calls := map[string]func(context.Context) error{
		"turn off":         func(ctx context.Context) error { return h.service.SetEnabled(ctx, false) },
		"turn on again":    func(ctx context.Context) error { return h.service.SetEnabled(ctx, true) },
		"port":             func(ctx context.Context) error { return h.service.SetPort(ctx, 9601) },
		"rotate":           h.service.RotateToken,
		"block by default": func(ctx context.Context) error { return h.service.SetBlockConnectionsByDefault(ctx, true) },
		"plugin off":       func(ctx context.Context) error { return h.service.SetPluginEnabled(ctx, "kubernetes", false) },
		"save a preset":    func(ctx context.Context) error { return h.service.SaveUserPreset(ctx, "Other") },
		"delete a preset":  func(ctx context.Context) error { return h.service.DeleteUserPreset(ctx, "Mine") },
		"reset the tools":  h.service.ResetAgentTools,
		"read the config":  func(ctx context.Context) error { _, err := h.service.GetConfig(ctx); return err },
		"read the status":  func(ctx context.Context) error { _, err := h.service.GetStatus(ctx); return err },
		"read the tools":   func(ctx context.Context) error { _, err := h.service.ListTools(ctx, Scope{}); return err },
		"read the presets": func(ctx context.Context) error { _, err := h.service.ListPresets(ctx); return err },
	}
	for name, call := range calls {
		for who, ctx := range strangers(t, h) {
			t.Run(name+" by "+who, func(t *testing.T) {
				person := &askedBroker{answer: true}
				h.relay.broker = person.broker()

				requireUntouched(t, h.relay, func() error { return call(ctx) }, func(err error) { require.ErrorIs(t, err, errSettingsWindow) })

				require.Empty(t, person.questions(), "the person is asked of nothing")
			})
		}
	}
}

func TestANewPortAndANewTokenAreAskedOfThePerson(t *testing.T) {
	h := newHarness(t)
	for operation, change := range map[string]func() error{
		"port":         func() error { return h.service.SetPort(h.settingsCtx, 9601) },
		"rotate-token": func() error { return h.service.RotateToken(h.settingsCtx) },
	} {
		t.Run(operation, func(t *testing.T) {
			person := &askedBroker{answer: false}
			h.relay.broker = person.broker()

			requireUntouched(t, h.relay, change, func(err error) { require.ErrorContains(t, err, "settings approval denied") })

			asked := person.questions()
			require.Len(t, asked, 1)
			require.Equal(t, settingsConfirmationPrefix+operation, asked[0].MCPName)
		})
	}

	person := &askedBroker{answer: true}
	h.relay.broker = person.broker()
	before, _, _, _, _ := server(h.relay)
	require.NoError(t, h.service.SetPort(h.settingsCtx, 9601))
	asked := person.questions()
	require.Len(t, asked, 1)
	open, _, _ := strings.Cut(asked[0].Message, "\n\n")
	require.Contains(t, open, "Every client is cut off.")
	require.Contains(t, open, "still use the old port send their token there", "a credential that is handed over is said in the open")
	require.Equal(t, strconv.Itoa(before), asked[0].Target.Scope[settingsBeforeKey])
	require.Equal(t, "9601", asked[0].Target.Scope[settingsAfterKey])
}

func TestAChangeThatChangesNothingSavesAndRestartsNothing(t *testing.T) {
	h := newHarness(t)
	port, _, _, _, _ := server(h.relay)
	for name, change := range map[string]func() error{
		"on again":            func() error { return h.service.SetEnabled(h.settingsCtx, true) },
		"the same port":       func() error { return h.service.SetPort(h.settingsCtx, port) },
		"not blocking":        func() error { return h.service.SetBlockConnectionsByDefault(h.settingsCtx, false) },
		"a plugin that is on": func() error { return h.service.SetPluginEnabled(h.settingsCtx, "kubernetes", true) },
	} {
		t.Run(name, func(t *testing.T) {
			person := &askedBroker{answer: true}
			h.relay.broker = person.broker()

			requireUntouched(t, h.relay, change, func(err error) { require.NoError(t, err) })

			require.Empty(t, person.questions())
		})
	}
}

// A full disk must not leave agents with access the person took away.
func TestWhatIsTakenAwayHoldsAlsoWhenItCannotBeSaved(t *testing.T) {
	h := newHarness(t)
	store := &documentStore{}
	store.failing.Store(true)
	h.relay.store = store
	h.relay.mu.Lock()
	h.relay.cfg.Context.Sharing, h.relay.cfg.Context.Seen = SharingSelection, true
	h.relay.mu.Unlock()

	require.ErrorContains(t, h.service.SetContextSharing(h.settingsCtx, SharingPage), "could not be saved")
	require.Equal(t, SharingPage, h.service.configView().ContextSharing)
	require.ErrorContains(t, h.service.SetContextSharing(h.settingsCtx, SharingOff), "could not be saved")
	require.Equal(t, SharingOff, h.service.configView().ContextSharing)
	require.ErrorContains(t, h.service.SetBlockConnectionsByDefault(h.settingsCtx, true), "could not be saved")
	require.True(t, h.service.configView().BlockConnectionsByDefault)
	require.ErrorContains(t, h.service.SetPluginEnabled(h.settingsCtx, "kubernetes", false), "could not be saved")
	// The catalog reads the connections of its own accord and stores the policy again, so it is read under the lock.
	h.relay.mu.Lock()
	on := h.relay.cfg.PluginOn("kubernetes")
	h.relay.mu.Unlock()
	require.False(t, on)
	require.ErrorContains(t, h.service.SetEnabled(h.settingsCtx, false), "could not be saved")
	require.False(t, h.service.statusView().Running)

	// What opens something is not in force unless it is saved.
	require.Error(t, h.service.SetBlockConnectionsByDefault(h.settingsCtx, false))
	require.True(t, h.service.configView().BlockConnectionsByDefault)
}

func TestACopiedCredentialLeavesTheClipboardAfterAMinute(t *testing.T) {
	h := newHarness(t)
	notifier := notifierOf(h.relay)
	var copied string
	notifier.setClipboard(func(text string) bool {
		copied = text
		return true
	})
	var waits []time.Duration
	var due []func()
	h.relay.after = func(wait time.Duration, run func()) func() {
		waits, due = append(waits, wait), append(due, run)
		return func() {}
	}
	person := &askedBroker{answer: true}
	h.relay.broker = person.broker()

	require.NoError(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupClaude))

	open, rest, _ := strings.Cut(person.questions()[0].Message, "\n\n")
	require.Equal(t, "Anyone with the copied credential can use the agent server as its policy allows.", open)
	require.Contains(t, rest, "after a minute")
	require.Equal(t, []time.Duration{time.Minute}, waits)
	require.Empty(t, notifier.clearedTexts())
	due[0]()
	require.Equal(t, []string{copied}, notifier.clearedTexts())
}

func TestResettingTheAgentToolsRemovesEverySavedChoice(t *testing.T) {
	h := newHarness(t)
	kubernetes := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetAll))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Confirm: new(false)}))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, kubernetes, "kubernetes_list_namespaces", ToolOverride{Enabled: new(true)}))
	require.Equal(t, 2, h.service.configView().SavedToolChoices)
	person := &askedBroker{answer: false}
	h.relay.broker = person.broker()
	require.Error(t, h.service.ResetAgentTools(h.settingsCtx))
	require.Equal(t, 2, h.service.configView().SavedToolChoices, "a no keeps them")

	person.answer = true
	require.NoError(t, h.service.ResetAgentTools(h.settingsCtx))

	view := h.service.configView()
	require.Zero(t, view.SavedToolChoices)
	require.Equal(t, actions.PresetReadOnly, view.GlobalPreset)
	require.Equal(t, "2", person.questions()[1].Target.Scope["tool choices removed"])

	// Graph reads alone are reason enough: the preset turns them off.
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.ResetAgentTools(h.settingsCtx))
	require.False(t, h.service.configView().GraphReads)
}

func TestAPortThatAnotherProgramHoldsIsSaidSoAndIsTriedAgain(t *testing.T) {
	h := newHarness(t)
	h.relay.listenAddr = ""
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	address, ok := taken.Addr().(*net.TCPAddr)
	require.True(t, ok)
	port := address.Port

	require.NoError(t, h.service.SetPort(h.settingsCtx, port))
	status := h.service.statusView()
	require.False(t, status.Running)
	require.Equal(t, "Another program uses port "+strconv.Itoa(port)+".", status.Error)

	require.NoError(t, taken.Close())
	require.NoError(t, h.service.SetPort(h.settingsCtx, port))
	require.True(t, h.service.statusView().Running)
}
