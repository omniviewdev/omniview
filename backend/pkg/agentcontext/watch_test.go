package agentcontext

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// watched counts what a watch is told. The count is read after synctest.Wait.
type watched struct{ told int }

func (r *rig) watch(t testing.TB, gate Gate, window string) (*watched, func()) {
	t.Helper()
	out := new(watched)
	cancel, err := r.view.Watch(gate, window, func() { out.told++ })
	require.NoError(t, err)
	return out, cancel
}

func TestAWatchIsToldOfAChangeThatItsOwnAnswerShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		gate.unseen["fixture-plugin/c2"] = true
		r.publish(t, "main", detailOf("widgets", "first"))
		current, _ := r.watch(t, gate, "")
		synctest.Wait()
		require.Zero(t, current.told)

		r.publish(t, "main", detailOf("widgets", "second"))
		synctest.Wait()
		assert.Equal(t, 1, current.told)

		r.publish(t, "main", detailOf("widgets", "second"))
		r.view.Changed()
		synctest.Wait()
		assert.Equal(t, 1, current.told, "the same page sent again shows nothing new")

		blocked := detailOf("widgets", "third")
		blocked["connection"] = "c2"
		at(blocked, "subject", "route")["connection"] = "c2"
		r.publish(t, "main", blocked)
		synctest.Wait()
		assert.Equal(t, 2, current.told, "the page left what is shown")

		at(blocked, "page")["title"] = "another"
		at(blocked, "subject", "reference", "address")["id"] = "another"
		r.publish(t, "main", blocked)
		synctest.Wait()
		assert.Equal(t, 2, current.told, "a navigation on a blocked connection says nothing")

		r.publish(t, "w2", detailOf("widgets", "other-window"))
		synctest.Wait()
		assert.Equal(t, 2, current.told, "a window that is not listed is no change")

		r.host.mu.Lock()
		r.host.workspaces = []Workspace{{Name: "w2", Visible: true}, {Name: "main", Visible: true}}
		r.host.mu.Unlock()
		r.view.Changed()
		synctest.Wait()
		assert.Equal(t, 3, current.told, "another window is the current one")

		r.store.Retire(r.windows["w2"].Scope)
		synctest.Wait()
		assert.Equal(t, 4, current.told, "its record went with it")

		r.host.mu.Lock()
		r.host.workspaces = []Workspace{{Name: "main", Visible: true}}
		r.host.mu.Unlock()
		r.view.Changed()
		synctest.Wait()
		require.Equal(t, 5, current.told)

		r.store.SetSharing(SharingOff)
		synctest.Wait()
		assert.Equal(t, 6, current.told, "the record is gone")
	})
}

func TestAWatchOfANamedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		_, err := r.view.Watch(gate, "w9", func() {})
		require.ErrorIs(t, err, ErrNoWindow)

		named, _ := r.watch(t, gate, "main")
		r.publish(t, "main", detailOf("widgets", "first"))
		synctest.Wait()
		require.Equal(t, 1, named.told)

		r.host.mu.Lock()
		r.host.workspaces = nil
		r.host.mu.Unlock()
		r.view.Changed()
		r.view.Changed()
		synctest.Wait()
		assert.Equal(t, 2, named.told, "the window is gone, told once")
	})
}

func TestManyChangesAreToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		release := make(chan struct{})
		told := 0
		cancel, err := r.view.Watch(newGate(), "", func() {
			told++
			if told == 1 {
				<-release
			}
		})
		require.NoError(t, err)
		defer cancel()
		r.publish(t, "main", detailOf("widgets", "first"))
		synctest.Wait()
		require.Equal(t, 1, told)

		// The notify goroutine is held in the call above.
		for _, mark := range []string{"second", "third", "fourth"} {
			r.publish(t, "main", detailOf("widgets", mark))
		}
		close(release)
		synctest.Wait()

		assert.Equal(t, 2, told)
	})
}

func TestACancelledWatchIsToldNothingAndLeavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		cancelled, cancel := r.watch(t, gate, "")
		cancel()
		cancel()
		for range 1000 {
			_, stop := r.watch(t, gate, "")
			stop()
		}
		assert.Zero(t, r.view.watching())

		r.publish(t, "main", detailOf("widgets", "first"))
		synctest.Wait()
		assert.Zero(t, cancelled.told)
	})
}

func TestCloseEndsEveryWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		open, _ := r.watch(t, gate, "")
		r.view.Close()
		r.view.Close()
		assert.Zero(t, r.view.watching())

		late, cancel := r.watch(t, gate, "")
		defer cancel()
		r.publish(t, "main", detailOf("widgets", "first"))
		synctest.Wait()
		assert.Zero(t, open.told)
		assert.Zero(t, late.told)
		// The bubble ends only when the notify goroutine has.
	})
}

func TestAnIdleViewStartsNothing(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "first"))
	r.view.Changed()

	assert.Nil(t, r.view.stopped, "the notify goroutine starts with the first watch")
}

func TestAWatchIsToldWhenATypeIsHeldAndTheViewIsToldSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		held := r.host.types["fixture-plugin/c1/widgets"]
		delete(r.host.types, "fixture-plugin/c1/widgets")
		r.publish(t, "main", detailOf("widgets", "first"))
		current, _ := r.watch(t, gate, "")
		synctest.Wait()

		r.host.mu.Lock()
		r.host.types["fixture-plugin/c1/widgets"] = held
		r.host.mu.Unlock()
		r.view.Changed()
		synctest.Wait()

		assert.Equal(t, 1, current.told)
	})
}
