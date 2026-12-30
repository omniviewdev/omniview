package actions

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type commandTestWindow struct {
	application.Window
	id      uint
	closing func(*application.WindowEvent)
	mu      sync.Mutex
	events  []any
}

func (w *commandTestWindow) ID() uint { return w.id }

func (w *commandTestWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, event.Data)
}

// said is what the window was told, in order.
func (w *commandTestWindow) said() []any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.events)
}

func (w *commandTestWindow) OnWindowEvent(_ events.WindowEventType, closeWindow func(*application.WindowEvent)) func() {
	w.closing = closeWindow
	return func() {}
}

func commandWindow(t *testing.T, windows invocation.AuthenticatedWindows, id uint) (context.Context, *commandTestWindow) {
	t.Helper()
	window := &commandTestWindow{Window: nil, id: id, closing: nil, mu: sync.Mutex{}, events: nil}
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), id)
	_, scope, err := windows.AdmitCaller(ctx)
	require.NoError(t, err)
	return scope.Context(ctx), window
}

type commandResolverFunc func(CommandRequest) (CommandContract, bool)

func (f commandResolverFunc) ResolveExtensionCommand(_ context.Context, req CommandRequest) (CommandContract, bool) {
	return f(req)
}

func testCommandRequest() CommandRequest {
	return CommandRequest{
		Point: "owner/tasks", Offer: "peer/purge", OwnerGeneration: "owner-load", ContributorGeneration: "peer-load",
		Target: CommandTarget{Subject: "workload", ScopeKey: "object-uid", Connection: "west", Label: "Task one"},
		Input:  map[string]json.RawMessage{"rank": json.RawMessage(`7`), "tags": json.RawMessage(`["active"]`)},
	}
}

func testCommandContract(owner, contributor context.Context) CommandContract {
	return CommandContract{
		Title: "Purge task?", Body: "This removes queued work.", Verb: "Purge", Label: "Purge task",
		ContributorName: "Peer plugin", Destructive: true, ManifestDigest: [2][32]byte{{1}, {2}},
		OwnerLife: owner, ContributorLife: contributor,
	}
}

func TestExtensionCommandAsksForOneExactChoice(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx, _ := commandWindow(t, windows, 1)
	request := testCommandRequest()
	contract := testCommandContract(t.Context(), t.Context())
	resolver := commandResolverFunc(func(req CommandRequest) (CommandContract, bool) {
		return contract, req.Point == request.Point && req.Offer == request.Offer
	})
	shown := make(chan access.Confirmation, 2)
	answer := true
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, prompt access.Confirmation) (bool, error) {
		shown <- prompt
		return answer, nil
	})))

	approved, err := hub.ConfirmExtensionCommand(ctx, windows, resolver, "peer", request)
	require.NoError(t, err)
	require.True(t, approved)
	first := receiveConsentTest(t, shown)
	require.Equal(t, "command", first.Stage)
	require.Equal(t, "peer", first.PluginID)
	require.Equal(t, contract.ContributorName, first.PluginName)
	require.Equal(t, string(invocation.KindWindow), first.Kind)
	require.Equal(t, contract.Title, first.Title)
	require.Equal(t, contract.Body, first.Message)
	require.Equal(t, contract.Verb, first.Label)
	require.Equal(t, "destructive", first.Effect)
	require.Equal(t, request.Offer, first.Target.Action)
	require.Equal(t, request.Target.Connection, first.Target.Connection)
	require.Equal(t, request.ContributorGeneration, first.Generation)
	require.NotEmpty(t, first.SessionID)
	require.NotEmpty(t, first.InvocationID)
	require.JSONEq(t, `{"point":"owner/tasks","offer":"peer/purge","label":"Purge task","target":{"subject":"workload","scopeKey":"object-uid","connection":"west","label":"Task one"},"input":{"rank":7,"tags":["active"]}}`, first.ArgumentsJSON)

	answer = false
	request.Target.ScopeKey = "replacement-uid"
	approved, err = hub.ConfirmExtensionCommand(ctx, windows, resolver, "peer", request)
	require.NoError(t, err)
	require.False(t, approved, "an approval cannot be used to answer another choice")
	second := receiveConsentTest(t, shown)
	require.NotEqual(t, first.ID, second.ID)
	require.NotEqual(t, first.InvocationID, second.InvocationID)
	require.NotEqual(t, first.DescriptorDigest, second.DescriptorDigest, "target identity must bind the prompt even when its visible label is unchanged")
	require.Equal(t, first.SessionID, second.SessionID)
}

func TestExtensionCommandRefusesAnythingButTheAdmittedCaller(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	admitted, first := commandWindow(t, windows, 1)
	_, other := commandWindow(t, windows, 2)
	resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) {
		t.Error("unadmitted caller reached manifest resolution")
		return CommandContract{}, false
	})
	borrowed := context.WithValue(admitted, application.WindowKey, other)
	for name, ctx := range map[string]context.Context{
		"host":                invocation.HostContext(t.Context()),
		"inherited principal": invocation.NewScope(invocation.KindWindow).Context(t.Context()),
		"Wails fallback":      invocation.WithNativeWindowID(admitted, 0),
		"mismatched stamp":    invocation.WithNativeWindowID(admitted, first.ID()+1),
		"borrowed principal":  invocation.WithNativeWindowID(borrowed, other.ID()),
	} {
		t.Run(name, func(t *testing.T) {
			approved, err := hub.ConfirmExtensionCommand(ctx, windows, resolver, "peer", testCommandRequest())
			require.False(t, approved)
			requireActionBindingCode(t, err, "FORBIDDEN")
		})
	}
}

func TestExtensionCommandChecksLifetimesAndManifestAfterApproval(t *testing.T) {
	for _, change := range []string{"owner retired", "contributor retired", "request cancelled", "window closed", "binding disappeared", "question changed"} {
		t.Run(change, func(t *testing.T) {
			hub := newDiagnosticHub(t, nil)
			windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
			admitted, window := commandWindow(t, windows, 1)
			caller, cancelCaller := context.WithCancel(admitted)
			defer cancelCaller()
			owner, cancelOwner := context.WithCancel(t.Context())
			defer cancelOwner()
			contributor, cancelContributor := context.WithCancel(t.Context())
			defer cancelContributor()
			contract := testCommandContract(owner, contributor)
			available := true
			resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, available })
			hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				switch change {
				case "owner retired":
					cancelOwner()
				case "contributor retired":
					cancelContributor()
				case "request cancelled":
					cancelCaller()
				case "window closed":
					window.closing(nil)
				case "binding disappeared":
					available = false
				case "question changed":
					contract.Body = "Now it deletes the whole queue."
				}
				return true, nil
			})))

			approved, err := hub.ConfirmExtensionCommand(caller, windows, resolver, "peer", testCommandRequest())
			require.False(t, approved)
			requireActionBindingCode(t, err, "CANCELLED")
		})
	}
}

func TestExtensionCommandCannotAnswerAReconnectedBrowser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sweep = time.Millisecond
		first := &wailsTestPage{Window: nil, id: 1, client: "document"}
		replacement := &wailsTestPage{Window: nil, id: 2, client: first.client}
		var socket atomic.Pointer[wailsTestPage]
		socket.Store(first)
		windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(client string) application.Window {
			if window := socket.Load(); window != nil && window.client == client {
				return window
			}
			return nil
		}, sweep)))
		defer func() {
			socket.Store(nil)
			time.Sleep(3 * sweep)
			synctest.Wait()
		}()
		ctx := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, first), first.client)
		_, scope, err := windows.AdmitCaller(ctx)
		require.NoError(t, err)
		hub := newDiagnosticHub(t, nil)
		contract := testCommandContract(t.Context(), t.Context())
		resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, true })
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			socket.Store(replacement)
			return true, nil
		})))

		approved, err := hub.ConfirmExtensionCommand(scope.Context(ctx), windows, resolver, "peer", testCommandRequest())
		require.False(t, approved)
		requireActionBindingCode(t, err, "CANCELLED")
	})
}

func TestExtensionCommandCannotUseForeignOrUnboundedInput(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx, _ := commandWindow(t, windows, 1)
	resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) {
		t.Error("invalid request reached manifest resolution")
		return CommandContract{}, false
	})
	for _, test := range []struct {
		name   string
		plugin string
		change func(*CommandRequest)
	}{
		{name: "wrong contributor", plugin: "owner", change: nil},
		{name: "no subject", plugin: "peer", change: func(req *CommandRequest) { req.Target.Subject = "" }},
		{name: "no scope key", plugin: "peer", change: func(req *CommandRequest) { req.Target.ScopeKey = "" }},
		{name: "no input", plugin: "peer", change: func(req *CommandRequest) { req.Input = nil }},
		{name: "too much input", plugin: "peer", change: func(req *CommandRequest) {
			req.Input["rank"] = json.RawMessage(`"` + strings.Repeat("x", 16<<10) + `"`)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := testCommandRequest()
			if test.change != nil {
				test.change(&request)
			}
			approved, err := hub.ConfirmExtensionCommand(ctx, windows, resolver, test.plugin, request)
			require.False(t, approved)
			requireActionBindingCode(t, err, "INVALID_REQUEST")
		})
	}
}

// Where the host has a name of its own for what a command is chosen on, the question says that one and not the window's.
func TestTheQuestionNamesTheResourceByTheHostsName(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx, _ := commandWindow(t, windows, 1)
	contract := testCommandContract(t.Context(), t.Context())
	contract.TargetLabel = "Wheel"
	shown := make(chan access.Confirmation, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, prompt access.Confirmation) (bool, error) {
		shown <- prompt
		return true, nil
	})))

	approved, err := hub.ConfirmExtensionCommand(ctx, windows, commandResolverFunc(func(CommandRequest) (CommandContract, bool) {
		return contract, true
	}), "peer", testCommandRequest())
	require.NoError(t, err)
	require.True(t, approved)
	require.Contains(t, receiveConsentTest(t, shown).ArgumentsJSON, `"label":"Wheel"}`)
}
