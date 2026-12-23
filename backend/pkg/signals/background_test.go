package signals_test

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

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
		// The first pair has both classes of waiter. The background read got there first.
		first := start(t.Context(), h, host(), background("0"))
		synctest.Wait()
		joined := start(t.Context(), h, window, query("0"))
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
