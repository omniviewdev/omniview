package signalbind_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

const slower = "slow.usage"

func slow(typ string) checks.Read {
	return metric(plugin+"/widget.slow", typ, slower, check.AggregateLast, quarter)
}

// twoSignals serves cpu.usage and a second signal, each with its interval.
func (w *world) twoSignals(cpu, other time.Duration) {
	w.hub.set(func() {
		w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, cpu), descriptor(slower, unit.Ratio, other)}
	})
}

func (w *world) unread(c checks.Connection, read checks.Read, keys []string) int {
	n := 0
	for _, key := range keys {
		if w.ask(c, key, read).Reason != "" {
			n++
		}
	}
	return n
}

// A source that takes two seconds a read is not read to the end in a round: what is left is named, and read first in
// the next one.
func TestASlowSourceIsReadToTheEndOfTheQueue(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.delay = 2 * time.Second })
		keys := keysOf(48 * 256)
		c := w.connect("one", []checks.Read{avg()}, keys...)
		// The first round is over, and the second has had no answer yet.
		pass(61 * time.Second)
		left := w.unread(c, avg(), keys)
		if got := w.reasons(c); left == 0 || got != fmt.Sprintf("map[over-limit:%d]", left) {
			t.Errorf("sources %v with %d subjects unread", got, left)
		}
		pass(60 * time.Second)
		if left = w.unread(c, avg(), keys); left != 0 {
			t.Errorf("%d subjects unread after two rounds", left)
		}
		// What the second round did not read again was read by the first, and still answers.
		if got := w.reasons(c); got != "map[]" {
			t.Errorf("sources %v while every subject has a value", got)
		}
	})
}

func TestABatchWhosePopulationWasReplacedIsReadAgainAtOnce(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 10*time.Minute)} })
		release := w.hub.hold()
		c := w.connect("one", []checks.Read{avg()}, "a")
		synctest.Wait()
		w.host.set(func() { w.host.generation[c.ID+"/"+widgets]++ })
		release()
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		pass(61 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}

func TestARetiredSourceResetsTheReadsThatItCancels(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.twoSignals(10*time.Minute, 0)
		w.hub.set(func() {
			w.hub.providers = map[string]access.Key{slower: {Plugin: "source-plugin", Connection: "metrics"}}
		})
		w.hub.set(func() { w.hub.delay = 5 * time.Second })
		c := w.connect("one", []checks.Read{avg(), slow(widgets)}, "a")
		pass(time.Second)
		w.binder.Retired("source-plugin", "")
		pass(90 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}

func TestAReboundSourceDropsWhatTheOldOneSaid(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 10*time.Minute)} })
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		w.engine.taken(c.ID)
		w.hub.set(func() {
			w.hub.provider = access.Key{Plugin: plugin, Connection: "another"}
			w.hub.sample = func(string, string) sample { return sample{value: 0.7} }
		})
		pass(time.Minute)
		w.wantValue(c, "a", avg(), 0.7)
		if got := w.engine.taken(c.ID); len(got) == 0 {
			t.Error("not judged again")
		}
	})
}

func TestARouteToAnotherConnectionKeepsNothing(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.host.set(func() {
			w.host.routes[c.ID] = signalbind.Route{Connection: c, Key: access.Key{Plugin: plugin, Connection: "rebound"}}
		})
		w.change(c.ID, []checks.Read{avg()})
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
	})
}

func TestAStoppedConnectionKeepsNothingOfBeforeIt(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.binder.Stopped(c.ID)
		// Nothing is waited for: the reading is gone when Stopped returns, also when the connection is back at once.
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		w.change(c.ID, []checks.Read{avg()})
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		pass(11 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		if n := len(w.hub.reads()); n != 2 {
			t.Errorf("%d reads, want one before the stop and one after", n)
		}
	})
}

// A refusal is of the type: it is held once, and answers for every object.
func TestARefusedTypeKeepsOneReason(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = nil })
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantReason(c, "a", avg(), check.ReasonMissing)
		w.wantReason(c, "never-listed", avg(), check.ReasonMissing)
	})
}

func TestEachGroupTakesABatchInTurn(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		keys := keysOf(20_000)
		hour := metric(plugin+"/widget.hourly", widgets, usage, check.AggregateMax, time.Hour)
		c := w.connect("one", []checks.Read{avg(), hour}, keys...)
		pass(55 * time.Second)
		w.wantValue(c, keys[0], avg(), 0.5)
		w.wantValue(c, keys[0], hour, 0.5)
	})
}

func TestACounterThatStartedAgainHasNoRate(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Count, 0)}
			w.hub.sample = func(string, string) sample { return sample{value: 1000, slope: -30} }
		})
		rate := metric(busy, widgets, usage, check.AggregateRate, quarter)
		c := w.connect("one", []checks.Read{rate}, "a")
		pass(time.Second)
		w.wantReason(c, "a", rate, check.ReasonMissing)
	})
}

// A source may date a value at the start of a period of five minutes.
func TestACurrentValueMayBeThreeCadencesOld(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.sample = func(string, string) sample { return sample{value: 0.5, age: 2*time.Minute + 30*time.Second} }
		})
		c := w.connect("one", []checks.Read{now()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", now(), 0.5)
		if age := w.hub.reads()[0].query.Window.Current.MaxSampleAge; age != 3*time.Minute {
			t.Errorf("samples of %v are asked for", age)
		}
	})
}

func TestAConnectionAddedDuringARoundIsWaiting(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		release := w.hub.hold()
		defer release()
		w.connect("one", []checks.Read{avg()}, "a")
		synctest.Wait()
		c := w.connect("two", []checks.Read{avg()}, "a")
		synctest.Wait()
		if got := w.reasons(c); got != "map[waiting:0]" {
			t.Errorf("sources %v", got)
		}
	})
}

// A verification waits for a last round after what it did, so the time is that of the read and not of its answer: for
// a window the end of its grid, which is what the data reaches to. Each check has its own.
func TestTheLastRoundOfACheckIsTheOldestDataItHolds(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.delay = 3 * time.Second })
		start := time.Now()
		current := metric(plugin+"/widget.now", widgets, usage, check.AggregateCurrent, 0)
		never := metric(plugin+"/widget.never", widgets, "a.signal.no.source.serves", check.AggregateCurrent, 0)
		c := w.connect("one", []checks.Read{avg(), current, never}, "a")
		pass(2 * time.Second)
		if got := w.binder.LastRound(c.ID, busy); !got.IsZero() {
			t.Errorf("a round at %v of reads that have not landed", got.Sub(start))
		}
		pass(10 * time.Second)
		// The current value was read first, and the window once it had landed, to the end of its grid.
		for check, want := range map[string]time.Duration{busy: -30 * time.Second, current.Check: 0} {
			if got := w.binder.LastRound(c.ID, check); !got.Equal(start.Add(want)) {
				t.Errorf("a round of %s at %v, want %v", check, got.Sub(start), want)
			}
		}
		if got := w.binder.LastRound(c.ID, never.Check); !got.IsZero() {
			t.Errorf("a round at %v of a check that nothing was read for", got.Sub(start))
		}
	})
}

func TestASignalOfAboutAMinuteIsReadEveryRound(t *testing.T) {
	for _, interval := range []time.Duration{time.Minute, 50 * time.Second} {
		t.Run(interval.String(), func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, interval)} })
				keys := keysOf(20 * 256)
				c := w.connect("one", []checks.Read{avg()}, keys...)
				pass(3*time.Minute + 30*time.Second)
				if n := len(w.hub.reads()); n != 4*20 {
					t.Errorf("%d reads in four rounds of 20 batches", n)
				}
				w.wantValue(c, keys[len(keys)-1], avg(), 0.5)
			})
		})
	}
}

func TestABatchThatHalvesPushOutKeepsItsValues(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		keys := keysOf(48 * 256)
		c := w.connect("one", []checks.Read{avg()}, keys...)
		pass(59 * time.Second)
		w.hub.set(func() {
			w.hub.readErr = func(ids []string) error {
				if len(ids) > 128 && ids[0] == keys[0] {
					return hubsignals.NewError(hubsignals.ClassTooLarge)
				}
				return nil
			}
		})
		pass(56 * time.Second)
		w.wantValue(c, keys[len(keys)-1], avg(), 0.5)
		if got := w.reasons(c); got != "map[]" {
			t.Errorf("sources %v while every subject has a value", got)
		}
	})
}

// A stop that comes while the loop asks the engine about the connection is not undone by what the loop then holds.
func TestAStopWhileAConnectionIsTakenHolds(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.host.set(func() { w.host.routing = func() { w.binder.Stopped(engineID("one")) } })
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Minute)
		if calls := w.hub.log(); len(calls) != 0 {
			t.Errorf("%d calls for a connection that stopped", len(calls))
		}
		w.change(c.ID, []checks.Read{avg()})
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}

func TestAWindowShorterThanTheSourcesStepIsUnsupported(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, time.Hour)} })
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantReason(c, "a", avg(), check.ReasonMissing)
		if got := w.reasons(c); got != "map[unsupported:1]" {
			t.Errorf("sources %v", got)
		}
		if n := len(w.hub.reads()); n != 0 {
			t.Errorf("%d reads", n)
		}
	})
}

func TestAConnectionWhoseCatalogTimedOutIsAskedOnceARound(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.refuses = func(string) error { return hubsignals.NewError(hubsignals.ClassDeadline) }
		})
		c := w.connect("one", []checks.Read{avg(), slow(gadgets), slow("levers")}, "a")
		pass(2*time.Minute + time.Second)
		if n := len(w.hub.log()); n != 3 {
			t.Errorf("%d catalogs in three rounds, want one each", n)
		}
		if got := w.reasons(c); got != "map[unavailable:3]" {
			t.Errorf("sources %v", got)
		}
	})
}

func TestACatalogThatCouldNotDescribeASourceIsUnavailable(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.descriptors = nil
			w.hub.failures = []hubsignals.CatalogFailure{{Class: hubsignals.ClassUnavailable}}
		})
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		if got := w.reasons(c); got != "map[unavailable:1]" {
			t.Errorf("sources %v", got)
		}
	})
}

func TestTheReadingsOfAnObjectThatIsGoneAreDropped(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 10*time.Minute)} })
		c := w.connect("one", []checks.Read{avg()}, "a", "b")
		pass(time.Second)
		w.inputs.Remove(c, widgets, "b")
		pass(time.Minute)
		w.wantValue(c, "a", avg(), 0.5)
		w.wantReason(c, "b", avg(), check.ReasonUnavailable)
	})
}

func TestABatchThatIsNotDueKeepsItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := worldUnstarted(t, nil)
		w.twoSignals(0, 10*time.Minute)
		c := w.connect("one", []checks.Read{avg()}, keysOf(48*256)...)
		w.inputs.Put(c, gadgets, memports.Object{Key: "g", Durable: true})
		w.change(c.ID, []checks.Read{avg(), slow(gadgets)})
		w.binder.Start(w.engine)
		pass(55 * time.Second)
		w.hub.forget()
		pass(time.Minute)
		if n := len(w.hub.reads()); n != 47 {
			t.Errorf("%d reads in the second round, want the 47 of the group that is due", n)
		}
	})
}

func TestHalvedBatchesStayWithinTheBudget(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.readErr = func(ids []string) error {
				if len(ids) > 200 {
					return hubsignals.NewError(hubsignals.ClassTooLarge)
				}
				return nil
			}
		})
		w.connect("one", []checks.Read{avg()}, keysOf(48*256)...)
		pass(59 * time.Second)
		if n := len(w.hub.reads()); n != 48 {
			t.Errorf("%d reads in a round of 48", n)
		}
	})
}

func TestAPopulationThatIsReplacedWhileItIsListedKeepsNothing(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.onListing(func(connection, typ string) error {
			w.host.set(func() { w.host.generation[connection+"/"+typ]++ })
			return nil
		})
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
	})
}

func TestTheCatalogIsAskedWithThePopulation(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		current := w.hub.log()[0].current
		if current == nil || current() != nil {
			t.Fatal("the catalog call has no current population")
		}
		w.host.set(func() { w.host.generation[c.ID+"/"+widgets]++ })
		if current() == nil {
			t.Error("a replaced population is still current")
		}
	})
}

func TestTheChecksJudgeAgainAfterATypeCannotBeListedAndAfterARoundThatRanOut(t *testing.T) {
	for name, breaks := range map[string]func(w *world){
		"a type that cannot be listed": func(w *world) {
			w.onListing(func(string, string) error { return errors.New("not listed") })
		},
		"a round that ran out": func(w *world) { w.hub.hold() },
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				c := w.connect("one", []checks.Read{avg()}, "a")
				pass(time.Second)
				w.engine.taken(c.ID)
				breaks(w)
				pass(2 * time.Minute)
				if got := w.engine.taken(c.ID); !slices.Contains(got, busy) {
					t.Errorf("judged again %v", got)
				}
			})
		})
	}
}

func TestAConnectionWithNoRouteIsNotRead(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := checks.Connection{ID: engineID("one"), Provider: plugin}
		w.inputs.Put(c, widgets, memports.Object{Key: "a", Durable: true})
		w.change(c.ID, []checks.Read{avg()})
		pass(time.Minute)
		if calls := w.hub.log(); len(calls) != 0 {
			t.Errorf("%d calls for a connection that is not connected", len(calls))
		}
		// Nothing is held of it, so no one waiting for a round of it takes one to have been made.
		if got := w.binder.LastRound(c.ID, busy); !got.IsZero() {
			t.Errorf("a round of a connection that is not connected, at %v", got)
		}
	})
}
