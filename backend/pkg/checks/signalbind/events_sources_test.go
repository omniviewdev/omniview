package signalbind_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const elsewhere = "source.events"

// The hub leaves a saved source that is not connected out of its catalog without a word.
func TestASavedSourceThatIsNotConnectedKeepsItsEventsUnknown(t *testing.T) {
	watcher := access.Key{Plugin: "source-plugin", Connection: "watcher"}
	for name, told := range map[string]func(*world){
		"the hub only leaves it out":  func(*world) {},
		"and tells of its retirement": func(w *world) { w.binder.Retired(watcher.Plugin, watcher.Connection) },
		"and of the whole plugin":     func(w *world) { w.binder.Retired(watcher.Plugin, "") },
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				both := []signals.Descriptor{eventsSignal(happened), eventsSignal(elsewhere)}
				w.hub.set(func() {
					w.hub.descriptors = both
					w.hub.providers = map[string]access.Key{elsewhere: watcher}
				})
				w.saved = []hubsignals.Binding{{Subject: access.Key{Plugin: plugin, Connection: "one"}, Provider: watcher}}
				c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
				pass(time.Second)
				w.session("one", happened).ready()
				w.session("one", elsewhere).ready()
				w.wantMessages(c, "a", seen(quarter, nil, nil))

				w.host.set(func() { w.host.off[watcher] = true })
				w.hub.set(func() { w.hub.descriptors = both[:1] })
				told(w)
				// The sessions that are left are ready, however often they were opened again.
				for range 3 {
					pass(time.Minute)
					w.session("one", happened).ready()
					w.wantUnknown(c, "a")
				}

				w.host.set(func() { w.host.off[watcher] = false })
				w.hub.set(func() { w.hub.descriptors = both })
				pass(2 * time.Minute)
				w.session("one", happened).ready()
				w.session("one", elsewhere).ready()
				w.wantMessages(c, "a", seen(quarter, nil, nil))
			})
		})
	}
}

func TestARetirementOfAnotherConnectionKeepsTheSessions(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		s := w.session("one", happened)
		s.ready()
		w.binder.Retired(plugin, "two")
		synctest.Wait()
		if s.ctx.Err() != nil {
			t.Fatal("the session of a connection that was not retired ended")
		}
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

func TestTheBinderSaysThatTheReasonsOfAConnectionChangedAndNotTheirCounts(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.listens("a")
		s := w.session("one", happened)
		s.ready()
		pass(2 * time.Second)
		before := w.worded.Load()
		s.status(signals.StatusDenied)
		synctest.Wait()
		if got := w.worded.Load(); got != before+1 {
			t.Fatalf("told %d times of a source that refuses, want once", got-before)
		}
		s.status(signals.StatusDenied)
		pass(3 * time.Minute)
		if got := w.worded.Load(); got != before+1 {
			t.Errorf("told %d times of the same reasons", got-before)
		}
	})
}

// saving is a world whose connection "one" has a saved source that may serve events, and one signal of its own.
func saving(w *world, descriptors ...signals.Descriptor) access.Key {
	watcher := access.Key{Plugin: "source-plugin", Connection: "watcher"}
	w.hub.set(func() {
		w.hub.descriptors = descriptors
		w.hub.providers = map[string]access.Key{elsewhere: watcher}
	})
	w.saved = []hubsignals.Binding{{Subject: access.Key{Plugin: plugin, Connection: "one"}, Provider: watcher}}
	return watcher
}

func (w *world) reading() checks.Connection {
	c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
	pass(time.Second)
	return c
}

// A list is not known while a saved source that may report events is away, whether or not it ever had a session.
func TestASavedSourceThatWasNeverSeenKeepsTheEventsUnknown(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened))
		w.host.set(func() { w.host.off[watcher] = true })
		c := w.reading()
		w.session("one", happened).ready()
		w.wantUnknown(c, "a")
		if got := w.reasons(c); got != "map[not-connected:1]" {
			t.Errorf("sources %v", got)
		}
	})
}

func TestChecksTurnedOffAndOnWhileASourceIsAwayDoNotClear(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened), eventsSignal(elsewhere))
		c := w.reading()
		w.session("one", happened).ready()
		w.session("one", elsewhere).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
		w.host.set(func() { w.host.off[watcher] = true })
		w.hub.set(func() { w.hub.descriptors = w.hub.descriptors[:1] })
		pass(time.Minute)

		w.binder.Stopped(c.ID)
		w.binder.Changed(c.ID)
		pass(2 * time.Minute)
		w.session("one", happened).ready()

		w.wantUnknown(c, "a")
	})
}

// One whose catalog was seen with no live events signal reports none, and is nothing the list waits for.
func TestASavedSourceThatServesNoEventsIsNotWaitedFor(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened))
		c := w.reading()
		w.session("one", happened).ready()
		w.host.set(func() { w.host.off[watcher] = true })
		pass(2 * time.Minute)
		w.wantMessages(c, "a", seen(quarter, nil, nil))
		// And so after checks are turned off and on.
		w.binder.Stopped(c.ID)
		w.binder.Changed(c.ID)
		pass(2 * time.Minute)
		w.session("one", happened).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}

// What is away is read again once the catalog is there: it may have left while the catalog was asked.
func TestASourceThatLeavesWhileTheCatalogIsAskedKeepsTheEventsUnknown(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened), eventsSignal(elsewhere))
		c := w.reading()
		w.session("one", happened).ready()
		w.session("one", elsewhere).ready()
		held := make(chan struct{})
		w.hub.set(func() { w.hub.held = held })
		pass(time.Minute)
		w.host.set(func() { w.host.off[watcher] = true })
		w.hub.set(func() { w.hub.held, w.hub.descriptors = nil, w.hub.descriptors[:1] })
		close(held)
		synctest.Wait()

		w.wantUnknown(c, "a")
	})
}

// What was not seen of a saved source says nothing of what it reports: once it is away, the list is not known.
func TestASavedSourceThatWasNotSeenToReportNoEventsIsWaitedFor(t *testing.T) {
	for name, meanwhile := range map[string]func(w *world, watcher access.Key){
		"its description failed": func(w *world, watcher access.Key) {
			w.hub.set(func() {
				w.hub.failures = []hubsignals.CatalogFailure{{Provider: watcher, Class: hubsignals.ClassUnavailable}}
			})
		},
		"its plugin served nothing": func(w *world, watcher access.Key) {
			w.host.set(func() { w.host.silent[watcher.Plugin] = true })
		},
		"it claimed events only as an alternative": func(w *world, watcher access.Key) {
			w.hub.set(func() { w.hub.alternatives = map[string]access.Key{happened: watcher} })
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				watcher := saving(w, eventsSignal(happened))
				meanwhile(w, watcher)
				c := w.reading()
				w.host.set(func() { w.host.off[watcher] = true })
				w.hub.set(func() { w.hub.failures, w.hub.alternatives = nil, nil })
				pass(2 * time.Minute)
				w.session("one", happened).ready()
				w.wantUnknown(c, "a")
			})
		})
	}
}

// The catalog was asked while the source was away, so it says nothing of the source, though it is back once it answers.
func TestASourceThatWasAwayWhenTheRoundWasPlannedIsNotSeen(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened))
		w.host.set(func() { w.host.off[watcher] = true })
		held := make(chan struct{})
		w.hub.set(func() { w.hub.held = held })
		c := w.reading()
		w.host.set(func() { w.host.off[watcher] = false })
		w.hub.set(func() { w.hub.held = nil })
		close(held)
		synctest.Wait()
		w.host.set(func() { w.host.off[watcher] = true })
		pass(2 * time.Minute)
		w.session("one", happened).ready()
		w.wantUnknown(c, "a")
	})
}

// A judgement rests on the age of the list, which a round gives it: one is brought forward for a list that has none.
func TestAListThatBecomesWholeIsGivenItsAgeSoon(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.listens("a")
		w.session("one", happened).ready()
		pass(10 * time.Second)
		if got := w.binder.LastRound(c.ID, restarts); got.IsZero() {
			t.Error("a list that is whole has no age")
		}
	})
}

func TestASourceThatConnectsIsReadSoon(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		watcher := saving(w, eventsSignal(happened))
		w.host.set(func() { w.host.off[watcher] = true })
		c := w.reading()
		w.session("one", happened).ready()
		pass(20 * time.Second)
		w.host.set(func() { w.host.off[watcher] = false })
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{eventsSignal(happened), eventsSignal(elsewhere)} })
		w.binder.Retired(watcher.Plugin, watcher.Connection)
		pass(10 * time.Second)
		w.session("one", happened).ready()
		w.session("one", elsewhere).ready()
		w.wantMessages(c, "a", seen(quarter, nil, nil))
	})
}
