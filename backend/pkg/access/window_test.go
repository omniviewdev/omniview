package access_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestAWindowThatTheTransportMarkedIsAuthenticatedAndNoOtherCall(t *testing.T) {
	windows := accesstest.NewWindows()
	policy := access.New(estate(), access.WithWindows(windows))

	principal, authenticated := policy.AuthenticatedWindow(windows.Authenticate(t.Context()))
	require.True(t, authenticated)
	require.Equal(t, windows.Principal(), principal)
	require.Equal(t, invocation.KindWindow, principal.Kind())

	_, authenticated = policy.AuthenticatedWindow(t.Context())
	require.False(t, authenticated, "a call the transport did not mark is not a window, whatever principal it carries")
	_, authenticated = policy.AuthenticatedWindow(invocation.HostContext(t.Context()))
	require.False(t, authenticated, "the host's own call is not a window")
	_, authenticated = policy.AuthenticatedWindow(accesstest.NewWindows().Authenticate(t.Context()))
	require.False(t, authenticated, "nor is a call another transport marked")
}

func TestAPolicyWithNoTransportAuthenticatesNoWindow(t *testing.T) {
	windows := accesstest.NewWindows()

	_, authenticated := access.New(estate()).AuthenticatedWindow(windows.Authenticate(t.Context()))

	require.False(t, authenticated)
}

type nativeWindow struct {
	application.Window
	id uint
}

func (w *nativeWindow) ID() uint { return w.id }

func (w *nativeWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// The transport of the host is the one that answers: a native window is authenticated by the id the transport stamps on the
// call, and a window that Wails picked in the place of the caller, or a call with no window, is not.
func TestTheHostsTransportAuthenticatesANativeWindowByTheIDItStamps(t *testing.T) {
	realm := invocation.NewWindowRealm(nil)
	policy := access.New(estate(), access.WithWindows(invocation.NewAuthenticatedWindows(realm)))
	native := &nativeWindow{Window: nil, id: 7}
	picked := context.WithValue(t.Context(), application.WindowKey, native)

	principal, authenticated := policy.AuthenticatedWindow(invocation.WithNativeWindowID(picked, native.ID()))

	require.True(t, authenticated)
	require.Equal(t, invocation.KindWindow, principal.Kind())
	_, authenticated = policy.AuthenticatedWindow(picked)
	require.False(t, authenticated, "a window Wails chose without the transport's stamp is a fallback")
	_, authenticated = policy.AuthenticatedWindow(invocation.WithNativeWindowID(picked, native.ID()+1))
	require.False(t, authenticated, "the stamp must name the window the call selected")
	_, authenticated = policy.AuthenticatedWindow(t.Context())
	require.False(t, authenticated, "a call with no window, a remote audit session among them, is not one")
}
