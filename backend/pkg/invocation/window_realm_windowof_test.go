package invocation

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWindowOfNamesTheNativeWindowThatServesTheOwnerAndNoOtherOnceItIsRetired(t *testing.T) {
	realm := NewWindowRealm(nil)
	first, second := &realmWindow{id: 1}, &realmWindow{id: 2}
	owner, other := admittedWindowOwner(t, realm, first), admittedWindowOwner(t, realm, second)

	window, err := realm.WindowOf(owner)
	require.NoError(t, err)
	require.Same(t, first, window)
	window, err = realm.WindowOf(other)
	require.NoError(t, err)
	require.Same(t, second, window, "each owner has its own window")

	_, err = realm.WindowOf("an owner this realm never issued")
	require.ErrorIs(t, err, ErrWindowUnavailable)

	first.onClose(nil)
	_, err = realm.WindowOf(owner)
	require.ErrorIs(t, err, ErrWindowUnavailable, "a window that closed is not told anything in the place of one that is gone")
	window, err = realm.WindowOf(other)
	require.NoError(t, err)
	require.Same(t, second, window)

	var none *WindowRealm
	_, err = none.WindowOf(owner)
	require.ErrorIs(t, err, ErrWindowUnavailable)
}

func TestWindowOfAPageIsTheWindowOfItsSocketNowAndOfNoOtherWhenTheSocketIsGoneOrReplaced(t *testing.T) {
	realm, sockets, _ := pageRealm(t, stepped)
	page, scope := openPage(t, realm, sockets, 1)
	other, _ := openPage(t, realm, sockets, 2)
	owner := scope.Principal().Owner()

	window, err := realm.WindowOf(owner)
	require.NoError(t, err)
	require.Same(t, page, window)

	sockets.drop(page.client)
	_, err = realm.WindowOf(owner)
	require.ErrorIs(t, err, ErrBrowserWindowPending, "a page whose socket is gone is reached by no one, and the window of another page is not given in its place")

	replaced := &pageWindow{realmWindow: realmWindow{Window: nil, id: 1, onClose: nil}, client: page.client}
	sockets.connect(replaced)
	_, err = realm.WindowOf(owner)
	require.ErrorIs(t, err, ErrBrowserWindowPending, "a socket that another window now holds is not the window the page was admitted with")

	sockets.connect(page)
	window, err = realm.WindowOf(owner)
	require.NoError(t, err)
	require.Same(t, page, window, "the page is reached again when its own socket is")
	require.NotSame(t, other, window)
}
