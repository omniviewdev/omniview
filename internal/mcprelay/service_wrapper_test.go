package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type settingsTestWindow struct {
	application.Window

	onClose func(*application.WindowEvent)
}

func (*settingsTestWindow) ID() uint { return 1 }

func (w *settingsTestWindow) OnWindowEvent(_ events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.onClose = fn
	return func() {}
}

func newSettingsTestWindow(t testing.TB) (invocation.AuthenticatedWindows, context.Context, func()) {
	t.Helper()
	var onCreate func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) { onCreate = register }))
	window := &settingsTestWindow{Window: nil, onClose: nil}
	onCreate(window)
	closeWindow := func() { window.onClose(nil) }
	t.Cleanup(closeWindow)
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	return invocation.NewAuthenticatedWindows(realm), invocation.WithNativeWindowID(ctx, window.ID()), closeWindow
}

// newStopWindow is a window of the host, and the realm that knows it.
func newStopWindow(t testing.TB) (*invocation.WindowRealm, context.Context) {
	t.Helper()
	window := &settingsTestWindow{Window: nil, onClose: nil}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) { register(window) }))
	return realm, invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
}

func testSettingsService(t testing.TB, relay *Relay) (*ServiceWrapper, context.Context) {
	t.Helper()
	windows, ctx, _ := newSettingsTestWindow(t)
	notifierOf(relay) // a window is the person's: the settings page's relay has an application
	return &ServiceWrapper{Relay: relay, Windows: windows}, ctx
}

type settingsApproverFunc func(context.Context, access.Confirmation) (bool, error)

func (f settingsApproverFunc) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	return f(ctx, req)
}

// Settings approvals are independent of any agent approval a fixture presents.
func withSettingsApproval(p access.Approver) access.Approver {
	return settingsApproverFunc(func(ctx context.Context, req access.Confirmation) (bool, error) {
		if (req.Stage == "settings" && strings.HasPrefix(req.MCPName, settingsConfirmationPrefix)) ||
			(req.Stage == "credential" && req.MCPName == settingsConfirmationPrefix+"copy-credential") {
			return true, nil
		}
		if p == nil {
			return false, nil
		}
		return p.Approve(ctx, req)
	})
}

// GetConfig is bound to every page of the window, plugin code included, and
// Wails sends its result to JavaScript as JSON. The bearer token is the relay's
// only credential, so no field of that result may carry it.
func TestGetConfigDoesNotHandTheBearerTokenToJavaScript(t *testing.T) {
	h := newHarness(t)
	h.relay.mu.Lock()
	token := h.relay.cfg.Token
	h.relay.mu.Unlock()
	require.NotEmpty(t, token)

	view := h.service.configView()
	wire, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(wire), token)

	// The rest of the settings page still gets what it renders.
	require.True(t, view.Enabled)
	require.Equal(t, h.url, view.Endpoint)
}

func TestCopyClientSetupPutsTheSetupOnTheClipboard(t *testing.T) {
	h := newHarness(t)
	token := relayToken(h.relay)
	var copied []string
	notifierOf(h.relay).setClipboard(func(text string) bool {
		copied = append(copied, text)
		return true
	})
	copyOf := func(kind string) string {
		t.Helper()
		copied = nil
		require.NoError(t, h.service.CopyClientSetup(h.settingsCtx, kind), kind)
		require.Len(t, copied, 1, kind)
		return copied[0]
	}

	require.Equal(t, token, copyOf(ClientSetupToken))
	require.Equal(t,
		fmt.Sprintf(`claude mcp add --transport http omniview %s --header "Authorization: Bearer %s"`, h.url, token),
		copyOf(ClientSetupClaude))
	require.Equal(t, fmt.Sprintf(`{
  "mcpServers": {
    "omniview": {
      "type": "http",
      "url": "%s",
      "headers": {
        "Authorization": "Bearer %s"
      }
    }
  }
}`, h.url, token), copyOf(ClientSetupJSON))

	// The copied document is valid JSON a client can read as it is.
	var document map[string]map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(copyOf(ClientSetupJSON)), &document))
	require.Equal(t, h.url, document["mcpServers"]["omniview"]["url"])

	// A rotated token is what is copied next.
	require.NoError(t, h.service.RotateToken(h.settingsCtx))
	rotated := copyOf(ClientSetupToken)
	require.Equal(t, relayToken(h.relay), rotated)
	require.NotEqual(t, token, rotated)
}

func TestCopyClientSetupRefusesWhatItCannotCopy(t *testing.T) {
	h := newHarness(t)
	var copied []string
	notifier := notifierOf(h.relay)
	notifier.setClipboard(func(text string) bool {
		copied = append(copied, text)
		return true
	})

	require.ErrorContains(t, h.service.CopyClientSetup(t.Context(), "everything"), `unknown client setup "everything"`)
	require.Empty(t, copied)

	notifier.setClipboard(func(string) bool { return false })
	require.ErrorContains(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupToken), "clipboard")

	// With no application there is no clipboard either.
	notifier.setClipboard(nil)
	require.ErrorContains(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupToken), "clipboard")

	// The real Wails adapter with no application: nothing is copied, the caller gets the clipboard sentence, and an
	// event goes nowhere.
	h.relay.notifier = wailsNotifier{}
	require.EqualError(t, h.service.CopyClientSetup(h.settingsCtx, ClientSetupToken), "could not write to the system clipboard")
	require.False(t, wailsNotifier{}.CopyText("x"))
	require.NotPanics(t, func() { wailsNotifier{}.Emit(EventToolsChanged, "") })
	h.relay.notifier = notifier

	// Before the document is loaded there is no token to copy.
	notifier.setClipboard(func(text string) bool {
		copied = append(copied, text)
		return true
	})
	h.relay.mu.Lock()
	h.relay.loaded = false
	h.relay.mu.Unlock()
	require.ErrorContains(t, h.service.CopyClientSetup(t.Context(), ClientSetupToken), "not initialised")
	require.Empty(t, copied)
}

// relayToken reads the bearer token from the relay itself. No bound method
// returns it, so tests that need it go around the service.
func relayToken(r *Relay) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.Token
}

// wireOf is what JavaScript receives for one result of a bound method: the
// text of an error, or the JSON of anything else.
func wireOf(t *testing.T, result reflect.Value) string {
	t.Helper()
	if err, ok := result.Interface().(error); ok {
		return err.Error()
	}
	wire, err := json.Marshal(result.Interface())
	require.NoError(t, err)
	return string(wire)
}

// Wails sends every result of a bound method, and the text of every error, to
// JavaScript, and any script in the window can call any bound method. The
// bearer token is the relay's only credential, so no bound method may return
// it: the settings page shows a mask and asks Go to copy it.
//
// This walks the whole bound surface of the service (every exported method of
// *ServiceWrapper except the two lifecycle hooks Wails never binds), calls each
// method with zero arguments on a relay with a known token, and fails when the
// results or the error text carry the token. A method added later is covered
// without being listed here.
func TestNoBoundMethodReturnsTheBearerToken(t *testing.T) {
	service := reflect.TypeFor[*ServiceWrapper]()
	for i := range service.NumMethod() {
		method := service.Method(i)
		if method.Name == "ServiceStartup" || method.Name == "ServiceShutdown" {
			continue
		}
		t.Run(method.Name, func(t *testing.T) {
			h := newHarness(t)
			before := relayToken(h.relay)
			require.NotEmpty(t, before)

			arguments := []reflect.Value{reflect.ValueOf(h.service)}
			for in := 1; in < method.Type.NumIn(); in++ { // 0 is the receiver
				typ := method.Type.In(in)
				if typ == reflect.TypeFor[context.Context]() {
					arguments = append(arguments, reflect.ValueOf(h.settingsCtx))
					continue
				}
				arguments = append(arguments, reflect.Zero(typ))
			}
			var wire strings.Builder
			for _, result := range method.Func.Call(arguments) {
				wire.WriteString(wireOf(t, result))
				wire.WriteByte('\n')
			}

			// RotateToken replaces the token, so neither the old nor the new one may appear.
			for _, token := range []string{before, relayToken(h.relay)} {
				require.NotContains(t, wire.String(), token, "%s hands the bearer token to JavaScript", method.Name)
			}
		})
	}
}
