package invocation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// A window the host created itself is the one marked, and only by the realm that saw it created: a window that the realm did not see created is not admitted, a
// realm of the server build, which creates no window, marks none, and a browser page never carries the marker, in any realm.
func TestOnlyAWindowTheRealmSawTheHostCreateIsAHostWindowOfThatRealm(t *testing.T) {
	var create func(application.Window)
	desktop := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	created := &realmWindow{id: 1}
	create(created)
	require.True(t, desktop.HostWindow(desktop.ScopeForWindow(created).Principal()), "a window the host created and the realm saw")
	require.Nil(t, desktop.ScopeForWindow(&realmWindow{id: 2}), "a window that the realm did not see created is not admitted")

	server := NewWindowRealm(nil)
	require.False(t, server.HostWindow(server.ScopeForWindow(&realmWindow{id: 3}).Principal()), "a realm that creates no window marks none")

	sockets := newPageSockets()
	pages := NewWindowRealm(nil, WithPageSweep(sockets.window, time.Hour), WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	page := &pageWindow{realmWindow: realmWindow{id: 4}, client: "page-1"}
	sockets.connect(page)
	require.False(t, pages.HostWindow(pages.ScopeForWindow(page).Principal()), "a browser page, whichever realm serves it")

	for _, kind := range []Kind{KindHost, KindWindow, KindAgent} {
		require.False(t, desktop.HostWindow(NewScope(kind).Principal()), "a scope that no window made: %v", kind)
	}
	require.False(t, desktop.HostWindow(ForWindow(nil, "", nil).Principal()), "ForWindow marks nothing")
	require.False(t, desktop.HostWindow(ForWindow(sockets.window, "page-1", page).Principal()), "nor does it for a page")
	require.False(t, desktop.HostWindow(Principal{}), "the zero principal is no window")
	require.False(t, (*WindowRealm)(nil).HostWindow(desktop.ScopeForWindow(created).Principal()), "no realm says nothing of a principal")
}

// The realm says a window is the host's while it is open. A service may keep the principal of a window after the window closes (the activity list keeps one for each of its
// subscriptions), and the principal of a window that has closed is no window of the host: what a service decides by the answer is decided for a window that is there.
func TestAHostWindowThatHasClosedIsNoHostWindowAnyMore(t *testing.T) {
	var create func(application.Window)
	realm := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	open, closing := &realmWindow{id: 1}, &realmWindow{id: 2}
	create(open)
	create(closing)
	kept, other := realm.ScopeForWindow(closing).Principal(), realm.ScopeForWindow(open).Principal()
	require.True(t, realm.HostWindow(kept), "the window is open")

	closing.onClose(nil)

	require.False(t, realm.HostWindow(kept), "the principal that a service kept is the one of a window that closed")
	require.True(t, realm.HostWindow(other), "and the window that is still open is the host's")
}

// The marker belongs to the realm that issued it: a realm that is made elsewhere with a creation hook marks windows of its own, and the principal of one of them is
// a host window of that realm and of no other. The services of the graph ask the realm they were built with, so that it cannot be made to accept what another issued.
func TestAHostWindowIsOneOfTheRealmThatIssuedItAndOfNoOther(t *testing.T) {
	var create, createElsewhere func(application.Window)
	host := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	elsewhere := NewWindowRealm(nil, WithNativeWindowCreation(func(fn func(application.Window)) { createElsewhere = fn }))
	own, foreign := &realmWindow{id: 1}, &realmWindow{id: 1}
	create(own)
	createElsewhere(foreign)

	issued := host.ScopeForWindow(own).Principal()
	minted := elsewhere.ScopeForWindow(foreign).Principal()

	require.True(t, host.HostWindow(issued))
	require.True(t, elsewhere.HostWindow(minted), "a window of the realm that made it")
	require.False(t, host.HostWindow(minted), "the host's realm does not take a window that another realm marked")
	require.False(t, elsewhere.HostWindow(issued))

	var asked HostWindows = host
	require.True(t, asked.HostWindow(issued), "a service asks through the interface, and the realm answers for the principals it issued")
	require.False(t, asked.HostWindow(minted))
}
