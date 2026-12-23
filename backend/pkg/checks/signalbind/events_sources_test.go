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
