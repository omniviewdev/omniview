package signals_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func reload(t *testing.T, store hub.SavedStore) *hub.Saved {
	t.Helper()
	saved, err := hub.NewSaved(store)
	require.NoError(t, err)
	return saved
}

func TestAnErasureThatCouldNotBeSavedIsSavedByTheRetry(t *testing.T) {
	for name, erase := range map[string]func(*routed) error{
		"an uninstall":         func(r *routed) error { return r.hub.EraseSaved(beta) },
		"a removed connection": func(r *routed) error { return r.hub.EraseConnection(told().Plugin, told().Connection) },
		"a removed binding":    func(r *routed) error { return r.hub.RemoveBinding(context.Background(), window(), bound()) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			require.NoError(t, r.bind(t, bound()))
			r.store.fail = errors.New("disk")
			require.Error(t, erase(r))
			require.Error(t, erase(r), "nothing is left to remove, and the disk still holds it")
			r.store.fail = nil
			require.NoError(t, erase(r))
			assert.Empty(t, reload(t, r.store).Bindings(about()))
		})
	}
}

func TestNoChangeSucceedsWhileMemoryIsAheadOfTheStore(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	r.store.fail = errors.New("disk")
	require.Error(t, r.hub.RemoveBinding(t.Context(), window(), bound()))
	other := bound()
	other.Datasource = ""
	require.Error(t, r.bind(t, other))
	require.Error(t, r.hub.SetPreference(t.Context(), window(), preferred()))
	r.store.fail = nil
	require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
	assert.Empty(t, reload(t, r.store).Bindings(about()))
}

func TestChangesWaitForAnOwedErasureToBeSaved(t *testing.T) {
	for _, failing := range []string{"routes", "erased"} {
		t.Run(failing, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			require.NoError(t, r.bind(t, bound()))
			written := r.store.all()["routes"]
			r.store.held["routes"] = []byte("{")
			broken, err := hub.NewSaved(r.store)
			require.Error(t, err)
			require.NoError(t, configured(t, hub.Config{Providers: hubtest.Providers{}, Policy: r.policy, Saved: broken}).EraseSaved(beta))
			r.store.held["routes"] = written

			r.store.failName = failing
			saved, err := hub.NewSaved(r.store)
			require.Error(t, err)
			again := configured(t, hub.Config{Providers: r.providers, Policy: r.policy, Approver: r.person, Saved: saved})
			require.Error(t, again.AddBinding(t.Context(), window(), r.call(bound())))
			r.store.failName = ""
			require.NoError(t, again.AddBinding(t.Context(), window(), r.call(bound())))
			assert.Equal(t, []hub.Binding{bound()}, reload(t, r.store).Bindings(about()), "no stale erasure takes what was bound after it")
		})
	}
}

// A removal stops what reads the connection before it is on the disk, and also while another change is being written.
func TestARemovalStopsBeforeItIsSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &held{documents: newDocuments(), entered: make(chan struct{}), release: make(chan struct{})}
		r := newRouted(t, store.documents)
		require.NoError(t, r.bind(t, bound()))
		saved := reload(t, store)
		h := configured(t, hub.Config{Providers: r.providers, Policy: r.policy, Saved: saved})
		watch, err := h.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("memory")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)
		advance(time.Second)

		written := make(chan error, 2)
		go func() { written <- h.SetPreference(context.Background(), window(), preferred()) }()
		<-store.entered
		go func() { written <- h.RemoveBinding(context.Background(), window(), bound()) }()
		synctest.Wait()
		assert.Empty(t, saved.Sources(about()))
		select {
		case <-watch.Done():
		default:
			t.Error("the watch goes on while the store is slow")
		}
		close(store.release)
		go func() {
			for range store.entered {
			}
		}()
		require.NoError(t, <-written)
		require.NoError(t, <-written)
		close(store.entered)
		synctest.Wait()
		assert.Empty(t, reload(t, store.documents).Bindings(about()))
	})
}

func TestAChangeThatLosesToAnUninstallSavesNothing(t *testing.T) {
	for name, erase := range map[string]func(*hub.Hub) error{
		"the source uninstalled":  func(h *hub.Hub) error { return h.EraseSaved(beta) },
		"the subject uninstalled": func(h *hub.Hub) error { return h.EraseSaved(hubtest.Alpha) },
		"the source removed":      func(h *hub.Hub) error { return h.EraseConnection(told().Plugin, told().Connection) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			var asked atomic.Int32
			r.policy.onAsk(func() {
				// The second rule asked is the source's: the caller is admitted to both by then.
				if asked.Add(1) == 2 {
					require.NoError(t, erase(r.hub))
				}
			})
			require.Error(t, r.hub.SetPreference(t.Context(), window(), preferred()))
			assert.Equal(t, -1, reload(t, r.store).Prefer(about(), "cpu", []signals.Source{{PluginID: beta, ConnectionID: "b1"}}))
		})
	}
}

func TestARemovedConnectionIsErasedOnEitherSide(t *testing.T) {
	r := newRouted(t, newDocuments())
	back := hub.Binding{Subject: told(), Provider: about(), Datasource: ""}
	sibling := hub.Binding{Subject: access.Key{Plugin: hubtest.Alpha, Connection: "c2"}, Provider: told(), Datasource: ""}
	r.names[sibling.Subject] = [2]string{"Alpha", "second"}
	for _, binding := range []hub.Binding{bound(), back, sibling} {
		require.NoError(t, r.bind(t, binding))
	}
	require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))

	require.NoError(t, r.hub.EraseConnection(about().Plugin, about().Connection))
	saved := reload(t, r.store)
	assert.Empty(t, saved.Bindings(about()), "named as the subject")
	assert.Empty(t, saved.Bindings(told()), "named as the provider")
	assert.Equal(t, -1, saved.Prefer(about(), "cpu", []signals.Source{{PluginID: beta, ConnectionID: "b1"}}))
	assert.Equal(t, []hub.Binding{sibling}, saved.Bindings(sibling.Subject), "another connection of the plugin keeps its own")
}

func TestARemovedConnectionIsOwedWhileTheDocumentCannotBeRead(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	written := r.store.all()["routes"]
	r.store.held["routes"] = []byte("{")
	broken, err := hub.NewSaved(r.store)
	require.Error(t, err)
	h := configured(t, hub.Config{Providers: hubtest.Providers{}, Policy: r.policy, Saved: broken})
	require.NoError(t, h.EraseConnection(told().Plugin, told().Connection))
	r.store.held["routes"] = written
	assert.Empty(t, reload(t, r.store).Bindings(about()))
}

func TestARemovedConnectionIsGoneFromMemoryBeforeItIsWritten(t *testing.T) {
	r := newRouted(t, newDocuments())
	require.NoError(t, r.bind(t, bound()))
	written := r.store.writes
	persist := r.hub.ForgetConnection(told().Plugin, told().Connection)
	assert.Empty(t, r.saved.Sources(about()))
	assert.Equal(t, written, r.store.writes, "nothing is written until it is asked")
	require.NoError(t, persist())
	assert.Empty(t, reload(t, r.store).Bindings(about()))
}

// lockingSink is a sink whose end needs a lock that the caller of a removal holds, as a sink that reaches the resource controller does.
type lockingSink struct {
	*recorder
	profile *sync.Mutex
	under   atomic.Bool
}

func (s *lockingSink) End(cause hub.EndCause) {
	if s.profile.TryLock() {
		s.profile.Unlock()
	} else {
		s.under.Store(true) // A sink that waited for the lock here would never be let go.
	}
	s.recorder.End(cause)
}

func TestNoSinkRunsWhileARemovalHoldsTheCallersLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		alpha := streamer(hubtest.Alpha)
		r.providers[hubtest.Alpha] = alpha
		require.NoError(t, r.bind(t, bound()))
		var profile sync.Mutex
		sink := &lockingSink{recorder: &recorder{}, profile: &profile, under: atomic.Bool{}}
		_, err := r.hub.Open(t.Context(), window(), liveLogs(connection), sink)
		require.NoError(t, err)
		at := alpha.Sessions()[0]
		require.NoError(t, send(t, at, "before"))
		watch, err := r.hub.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("memory")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)

		profile.Lock()
		persist := r.hub.ForgetConnection(told().Plugin, told().Connection)
		select {
		case <-watch.Done():
		default:
			t.Error("a watch of the removed binding goes on")
		}
		require.ErrorIs(t, send(t, at, "after"), signals.ErrSessionEnded, "nothing is delivered once the removal is made in memory")
		assert.Equal(t, 1, sink.taken())
		assert.Empty(t, sink.ended(), "the sink is told after the lock")
		profile.Unlock()

		require.NoError(t, persist())
		synctest.Wait()
		assert.Equal(t, []hub.EndCause{hub.EndReconfigured}, sink.ended())
		assert.False(t, sink.under.Load(), "the sink ran under the caller's lock")
	})
}

// Where neither the routes nor the owed erasure can be written, the erasure is kept and made at the next change or flush.
func TestAnErasureThatNothingCouldWriteIsKept(t *testing.T) {
	for name, damaged := range map[string]bool{"a readable document": false, "a damaged document": true} {
		t.Run(name, func(t *testing.T) {
			r := newRouted(t, newDocuments())
			require.NoError(t, r.bind(t, bound()))
			written := r.store.all()["routes"]
			h := r.hub
			if damaged {
				r.store.held["routes"] = []byte("{")
				saved, err := hub.NewSaved(r.store)
				require.Error(t, err)
				h = configured(t, hub.Config{Providers: r.providers, Policy: r.policy, Saved: saved})
			}
			r.store.fail = errors.New("disk")
			require.Error(t, h.ForgetConnection(told().Plugin, told().Connection)())
			require.Error(t, h.FlushSaved())
			r.store.fail = nil
			require.NoError(t, h.FlushSaved())
			if damaged {
				r.store.held["routes"] = written // A later host reads it again.
			}
			assert.Empty(t, reload(t, r.store).Bindings(about()))
		})
	}
}

func TestAPreferenceTakesEffectAtTheNextReadAndEndsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		require.NoError(t, r.bind(t, bound()))
		watch, err := r.hub.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("cpu")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)
		advance(time.Second)
		require.NoError(t, r.hub.SetPreference(t.Context(), window(), preferred()))
		synctest.Wait()
		select {
		case <-watch.Done():
			t.Fatal("a preference ended a watch")
		default:
		}
		assert.Equal(t, beta, r.selected(t, "cpu"))
		watch.Close()
	})
}

// snapshots is the preferences of a test: a read is to take one snapshot and ask that alone.
type snapshots struct {
	t     *testing.T
	taken atomic.Int32
}

func (s *snapshots) Snapshot() hub.Preferences {
	s.taken.Add(1)
	return hub.NativeFirst{}
}

func (s *snapshots) Prefer(access.Key, string, []signals.Source) int {
	s.t.Error("a read asked the preferences as they are now")
	return -1
}

func TestEachReadTakesOneSnapshotOfThePreferences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		require.NoError(t, r.bind(t, bound()))
		r.alpha.SetCatalog(catalogOf(hubtest.Alpha, "cpu", "memory"))
		preferences := &snapshots{t: t}
		h := configured(t, hub.Config{Providers: r.providers, Policy: r.policy, Saved: r.saved, Preferences: preferences})
		_, err := h.Catalog(t.Context(), window(), catalogRequest(connection))
		require.NoError(t, err)
		assert.Equal(t, int32(1), preferences.taken.Load())
		_, err = h.Query(t.Context(), window(), ofThing("cpu", "memory"))
		require.NoError(t, err)
		assert.Equal(t, int32(2), preferences.taken.Load())
	})
}

func TestABindingThatCouldNotWorkIsNotAsked(t *testing.T) {
	r := newRouted(t, newDocuments())
	h := configured(t, hub.Config{
		Providers: hubtest.Providers{beta: r.providers[beta]}, Policy: r.policy, Approver: r.person, Saved: r.saved,
	})
	err := h.AddBinding(t.Context(), window(), r.call(bound()))
	require.ErrorIs(t, err, hub.ErrNoSignals)
	require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
	assert.Empty(t, r.person.got)
	assert.Empty(t, r.store.all())
}
