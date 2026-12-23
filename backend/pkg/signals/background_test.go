package signals_test

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// What a window reads is a person's from then on: background inserts no longer take it, though a background read put it
// there.
func TestAWindowsHitMakesABackgroundEntryOrdinary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		window := invocation.NewScope(invocation.KindWindow).Principal()
		background := func(id string) hub.QueryRequest {
			q := query(id)
			q.Background = true
			return q
		}
		_, err := h.Query(t.Context(), host(), background("0"))
		require.NoError(t, err)
		require.Less(t, hub.CacheBytes/2/h.Diagnostics().CacheBytes, 9, "the reads below fill the background half")
		_, err = h.Query(t.Context(), window, query("0"))
		require.NoError(t, err)
		require.Len(t, f.Queries(), 1, "a hit")
		for i := 1; i < 10; i++ {
			_, err = h.Query(t.Context(), host(), background(strconv.Itoa(i)))
			require.NoError(t, err)
		}
		_, err = h.Query(t.Context(), window, query("0"))
		require.NoError(t, err)
		require.Len(t, f.Queries(), 10, "what the window read is still held")
	})
}

// Only the host says its own reads are background ones. Agents and automations are cached so whatever they say.
func TestOnlyTheHostMayAskForABackgroundRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		q := query("0")
		q.Background = true
		for _, caller := range []invocation.Principal{
			invocation.NewScope(invocation.KindWindow).Principal(), invocation.ForAgent("session").Principal(),
			invocation.ForPlugin("fixture-plugin").Principal(),
		} {
			_, err := h.Query(t.Context(), caller, q)
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied), "%s", caller.Kind())
		}
		require.Empty(t, f.Queries())
	})
}

// A read the host makes on its own, and says so, is cached as an agent's is.

func TestABackgroundReadOfTheHostTakesAtMostHalfTheCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		background := func(id string) hub.QueryRequest {
			q := query(id)
			q.Background = true
			return q
		}
		for i := range 10 {
			_, err := h.Query(t.Context(), host(), background(strconv.Itoa(i)))
			require.NoError(t, err)
			require.LessOrEqual(t, h.Diagnostics().CacheBytes, hub.CacheBytes/2)
		}
		_, err := h.Query(t.Context(), host(), background("9"))
		require.NoError(t, err)
		require.Len(t, f.Queries(), 10, "the newest is still held")
	})
}

func TestABackgroundReadEvictsNoOrdinaryEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		warm(t, h)
		window := invocation.NewScope(invocation.KindWindow).Principal()
		background := func(id string) hub.QueryRequest {
			q := query(id)
			q.Background = true
			return q
		}
		// The first pair has both classes of waiter. The window got there first, and the last to join does not decide.
		first := start(t.Context(), h, window, query("0"))
		synctest.Wait()
		joined := start(t.Context(), h, host(), background("0"))
		synctest.Wait()
		require.NoError(t, (<-first).err)
		require.NoError(t, (<-joined).err)
		entries := hub.CacheBytes / h.Diagnostics().CacheBytes
		for i := 1; i < entries; i++ {
			_, err := h.Query(t.Context(), window, query(strconv.Itoa(i)))
			require.NoError(t, err)
		}
		for range 2 {
			answer, err := h.Query(t.Context(), host(), background("9"))
			require.NoError(t, err)
			require.Empty(t, answer.NoData)
		}
		require.Len(t, f.Queries(), entries+2, "the answer is returned and not cached when no room is its own")
		_, err := h.Query(t.Context(), window, query("0"))
		require.NoError(t, err)
		require.Len(t, f.Queries(), entries+2, "the pair a window shared stayed ordinary")
	})
}
