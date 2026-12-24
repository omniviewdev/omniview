package invocation

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestAuthenticatedWindowsRefusesFallbackAndForeignDocument(t *testing.T) {
	realm, sockets, _ := pageRealm(t, stepped)
	windows := NewAuthenticatedWindows(realm)
	native := &realmWindow{id: 7}
	browser, browserScope := openPage(t, realm, sockets, 7)
	other, otherScope := openPage(t, realm, sockets, 8)
	nativeCtx := realmWindowContext(native)
	nativeScope := realm.ScopeForWindow(native)
	boundary := NewBoundary(nil)

	_, err := boundary.Admit(windows.Context(NewScope(KindWindow).Context(t.Context())), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "an unrelated trusted principal cannot stand in for the caller")
	_, err = boundary.Admit(windows.Context(nativeCtx), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "an unmarked fallback window is not a native caller")
	_, err = boundary.Admit(windows.Context(WithPage(nativeCtx, browser.client)), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "a browser caller cannot use a native fallback even if the IDs collide")
	_, err = boundary.Admit(windows.Context(WithPage(realmWindowContext(other), browser.client)), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "a page must not borrow another browser window")
	_, err = boundary.Admit(windows.Context(WithNativeWindowID(nativeCtx, other.ID())), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "the selected native window must match the transport ID")

	_, admittedNative, err := windows.AdmitCaller(WithNativeWindowID(nativeCtx, native.ID()))
	require.NoError(t, err)
	require.Same(t, nativeScope, admittedNative)
	browserCtx := WithPage(realmWindowContext(browser), browser.client)
	_, admittedPage, err := windows.AdmitCaller(browserCtx)
	require.NoError(t, err)
	require.Same(t, browserScope, admittedPage)
	require.NotSame(t, admittedPage, otherScope)
	require.NotSame(t, admittedPage, admittedNative)
	sockets.drop(browser.client)
	_, err = boundary.Admit(windows.Context(browserCtx), "resource.SearchObservedResources", Target{})
	require.Error(t, err, "a selected browser window after it lost its events socket is not current")
}

func TestAuthenticatedWindowsRefuseANativeWindowClosedBeforeItsFirstCall(t *testing.T) {
	var create func(application.Window)
	realm := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	windows := NewAuthenticatedWindows(realm)
	window := &realmWindow{id: 1}
	create(window)
	ctx := WithNativeWindowID(realmWindowContext(window), window.ID())
	window.onClose(nil)
	_, _, err := windows.AdmitCaller(ctx)
	require.ErrorIs(t, err, ErrWindowUnavailable, "a stale Wails selection cannot create an orphaned window scope")
}
