package invocation

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheEndOfAPageIsToldOfItsWindowAloneAndTheWindowKeepsItsScope(t *testing.T) {
	realm := NewWindowRealm(nil)
	reloading, other := &realmWindow{id: 1}, &realmWindow{id: 2}
	scope, untouched := realm.ScopeForWindow(reloading), realm.ScopeForWindow(other)
	var ended, retired []WindowIdentity
	realm.OnPageEnd(func(key WindowIdentity, given *Scope) {
		ended = append(ended, key)
		require.Same(t, scope, given)
	})
	realm.OnRetire(func(key WindowIdentity) { retired = append(retired, key) })

	realm.EndPage(reloading)

	require.Equal(t, []WindowIdentity{IdentityOf(reloading)}, ended)
	require.Empty(t, retired, "the window stays")
	require.Same(t, scope, realm.ScopeForWindow(reloading))
	require.Same(t, untouched, realm.ScopeForWindow(other))
}

func TestAPageOfABrowserEndsWithItsSocketAndNotAsAPageOfAWindow(t *testing.T) {
	realm := NewWindowRealm(nil)
	realm.OnPageEnd(func(WindowIdentity, *Scope) { t.Error("a page of a browser is a window of its own") })
	realm.EndPage(&pageWindow{id: 1, client: "page"})
	realm.EndPage(nil)
}
