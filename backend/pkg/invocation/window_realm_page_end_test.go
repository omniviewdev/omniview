package invocation

import (
	"sync"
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

func TestThePageThatBeganLastIsNeverEndedByTheWordOfAnother(t *testing.T) {
	realm := NewWindowRealm(nil)
	window := &realmWindow{id: 1}
	ends := 0
	realm.OnPageEnd(func(WindowIdentity, *Scope) { ends++ })

	realm.StartPage(window, 100)
	realm.StartPage(window, 200)
	require.Equal(t, 2, ends)
	realm.StartPage(window, 100)
	realm.StartPage(window, 200)
	require.Equal(t, 2, ends, "a late word of the page before, and a second word of the page that is there")

	realm.EndPage(window)
	require.Equal(t, 3, ends, "its process ended")
	realm.StartPage(window, 150)
	require.Equal(t, 4, ends, "after that every page is a new one")
}

func TestAPageIsANewOneThoughTheClockWasSetBack(t *testing.T) {
	realm := NewWindowRealm(nil)
	window := &realmWindow{id: 1}
	ends := 0
	realm.OnPageEnd(func(WindowIdentity, *Scope) { ends++ })
	const hour = 3_600_000

	realm.StartPage(window, 2*hour)
	realm.StartPage(window, 2*hour-lateWordMillis)
	require.Equal(t, 1, ends, "a late word")
	realm.StartPage(window, hour)
	require.Equal(t, 2, ends)
	realm.StartPage(window, hour)
	require.Equal(t, 2, ends, "a second word of the page that is there")
	realm.StartPage(window, hour+1)
	require.Equal(t, 3, ends)
}

func TestTheEndsOfTheSameWindowComeOneAfterTheOther(t *testing.T) {
	realm := NewWindowRealm(nil)
	window, other := &realmWindow{id: 1}, &realmWindow{id: 2}
	realm.ScopeForWindow(other)
	var mu sync.Mutex
	running, most := 0, 0
	entered, hold := make(chan struct{}, 3), make(chan struct{})
	realm.OnPageEnd(func(key WindowIdentity, _ *Scope) {
		if key != IdentityOf(window) {
			return
		}
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		entered <- struct{}{}
		<-hold
		mu.Lock()
		running--
		mu.Unlock()
	})
	var words sync.WaitGroup
	words.Go(func() { realm.StartPage(window, 1) })
	<-entered
	words.Go(func() { realm.StartPage(window, 2) })
	words.Go(func() { realm.EndPage(window) })
	realm.EndPage(other)
	close(hold)
	words.Wait()
	require.Equal(t, 1, most, "and another window waits for none of them")
	require.Len(t, entered, 2, "each of the others came after")
}
