package viewdata

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// changeWatcherFake is the hub as a follow of changes sees it: it answers the deltas a test scripts, one for each read, and then waits for the next, as the hub does when a watch is quiet.
type changeWatcherFake struct {
	mu        sync.Mutex
	watched   []graphquery.WatchChanges
	cursors   []string
	deltas    chan graphquery.Delta
	failures  chan error
	unwatched []string
	watchErr  error
}

func newChangeWatcher() *changeWatcherFake {
	return &changeWatcherFake{deltas: make(chan graphquery.Delta), failures: make(chan error)}
}

func (w *changeWatcherFake) Watch(_ context.Context, changes graphquery.WatchChanges) (graphquery.Watch, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.watchErr != nil {
		return graphquery.Watch{}, w.watchErr
	}
	w.watched = append(w.watched, changes)
	return graphquery.Watch{Token: "token", Cursor: "begin"}, nil
}

func (w *changeWatcherFake) Next(ctx context.Context, token, cursor string) (graphquery.Delta, error) {
	w.mu.Lock()
	w.cursors = append(w.cursors, token+":"+cursor)
	w.mu.Unlock()
	select {
	case delta := <-w.deltas:
		return delta, nil
	case err := <-w.failures:
		return graphquery.Delta{}, err
	case <-ctx.Done():
		return graphquery.Delta{}, ctx.Err()
	}
}

func (w *changeWatcherFake) Unwatch(_ context.Context, token string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unwatched = append(w.unwatched, token)
	return nil
}

func TestFollowChangesTellsOnlyDeltasThatSayAChangeAndReadsOnFromTheCursorItWasGiven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		watcher := newChangeWatcher()
		var mu sync.Mutex
		var told []error
		changes := graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: "acme", Connection: "c1", Types: []string{"widgets"}, Scope: nil}}, Root: nil}
		stop, err := FollowChanges(t.Context(), watcher, changes, func(err error) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, err)
		})
		require.NoError(t, err)
		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			return len(told)
		}

		watcher.deltas <- graphquery.Delta{Cursor: "one"}
		synctest.Wait()
		assert.Zero(t, count(), "a quiet delta tells nobody")
		watcher.deltas <- graphquery.Delta{Cursor: "two", Nodes: []graphquery.NodeChange{{}}}
		synctest.Wait()
		assert.Equal(t, 1, count(), "a change of a resource")
		watcher.deltas <- graphquery.Delta{Cursor: "three", Reset: &graphquery.Reset{Cause: graphquery.ResetReach}}
		synctest.Wait()
		assert.Equal(t, 2, count(), "a reset says that the watcher must read what it follows again, which owes a read")
		watcher.deltas <- graphquery.Delta{Cursor: "four", Runs: []graphquery.RunChange{{}}}
		synctest.Wait()
		assert.Equal(t, 3, count(), "a run of an action that touched what is followed")
		watcher.deltas <- graphquery.Delta{Cursor: "", More: true, Keys: []graphquery.KeyChange{{}}}
		synctest.Wait()
		assert.Equal(t, 4, count())

		watcher.mu.Lock()
		assert.Equal(t, []string{"token:begin", "token:one", "token:two", "token:three", "token:four", "token:four"}, watcher.cursors,
			"each read goes on from the cursor the last delta gave, and a delta that gives none leaves it where it was")
		assert.Equal(t, changes, watcher.watched[0])
		watcher.mu.Unlock()

		stop()
		stop()
		watcher.mu.Lock()
		assert.Equal(t, []string{"token"}, watcher.unwatched, "the watch is let go of once, however often the follow is stopped")
		watcher.mu.Unlock()
		assert.Equal(t, 4, count(), "a follow that was stopped tells nothing of the end of its read")
	})
}

func TestFollowChangesTellsTheErrorThatEndsItOnceAndReadsNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		watcher := newChangeWatcher()
		var mu sync.Mutex
		var told []error
		stop, err := FollowChanges(t.Context(), watcher, graphquery.WatchChanges{Connections: nil, Root: nil}, func(err error) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, err)
		})
		require.NoError(t, err)
		ended := errors.New("no such graph watch")
		watcher.failures <- ended
		synctest.Wait()
		mu.Lock()
		assert.Equal(t, []error{ended}, told)
		mu.Unlock()
		stop()
		watcher.mu.Lock()
		assert.Len(t, watcher.cursors, 1, "no read is made after the watch ended")
		assert.Equal(t, []string{"token"}, watcher.unwatched, "and what is left of it is let go of")
		watcher.mu.Unlock()
	})
}

func TestFollowChangesRefusedAtTheStartHoldsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		watcher := newChangeWatcher()
		watcher.watchErr = errors.New("refused")
		stop, err := FollowChanges(t.Context(), watcher, graphquery.WatchChanges{Connections: nil, Root: nil}, func(error) { t.Error("nothing is told") })
		require.Error(t, err)
		assert.Nil(t, stop)
		synctest.Wait()
		assert.Empty(t, watcher.cursors)
	})
}
