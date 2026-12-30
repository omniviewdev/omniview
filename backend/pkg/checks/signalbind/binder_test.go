package signalbind_test

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

func avg() checks.Read {
	return metric(busy, widgets, usage, check.AggregateAvg, quarter)
}

func now() checks.Read {
	return metric(busy, widgets, usage, check.AggregateCurrent, 0)
}

func keysOf(n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("w-%05d", i)
	}
	return keys
}

func TestAReadOfAWindowReducesItsSummary(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.sample = func(string, string) sample { return sample{value: 0.1, slope: 0.01} }
		})
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		for _, test := range []struct {
			aggregate check.Aggregate
			want      float64
		}{{check.AggregateLast, 0.4}, {check.AggregateMin, 0.1}, {check.AggregateMax, 0.4}, {check.AggregateAvg, 0.25}} {
			w.wantValue(c, "a", metric(busy, widgets, usage, test.aggregate, quarter), test.want)
		}
		// The grid ends at the newest step of 30 seconds that is over.
		if got := w.ask(c, "a", avg()); got.Metric.Unit != "ratio" || !got.Metric.At.Equal(time.Now().Add(-31*time.Second)) {
			t.Errorf("unit %q at %v, want ratio at the end of the grid", got.Metric.Unit, got.Metric.At)
		}
		reads := w.hub.reads()
		if len(reads) != 1 {
			t.Fatalf("%d reads, want 1", len(reads))
		}
		r := reads[0]
		grid := r.query.Window.Range
		points := (grid.To-grid.From)/grid.Step + 1
		if r.mode != hubsignals.ReadSummary || !r.background || !r.host || r.query.Current == nil ||
			grid.To-grid.From != quarter.Microseconds() || points != 31 {
			t.Errorf("read %+v over %d points of %+v", r, points, grid)
		}
	})
}

func TestACurrentReadAsksForARecentSample(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.None, 0)} })
		c := w.connect("one", []checks.Read{now()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", now(), 0.5)
		if got := w.ask(c, "a", now()); got.Metric.Unit != "" {
			t.Errorf("unit %q of a signal with none", got.Metric.Unit)
		}
		current := w.hub.reads()[0].query.Window.Current
		if current == nil || current.MaxSampleAge != 3*time.Minute {
			t.Errorf("current read %+v", current)
		}
	})
}

func TestARateIsOfBytesOrCounts(t *testing.T) {
	for _, test := range []struct {
		of   unit.ID
		want string
	}{{unit.Bytes, "bytes_per_second"}, {unit.Count, "count_per_second"}, {unit.Ratio, ""}} {
		of, want := test.of, test.want
		t.Run(string(of), func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.hub.set(func() {
					w.hub.descriptors = []signals.Descriptor{descriptor(usage, of, 0)}
					w.hub.sample = func(string, string) sample { return sample{value: 100, slope: 30} }
				})
				rate := metric(busy, widgets, usage, check.AggregateRate, quarter)
				c := w.connect("one", []checks.Read{rate}, "a")
				pass(time.Second)
				if want == "" {
					w.wantReason(c, "a", rate, check.ReasonInvalid)
					return
				}
				// 30 points of 30 each, over 900 seconds.
				w.wantValue(c, "a", rate, 1)
				if got := w.ask(c, "a", rate); got.Metric.Unit != want {
					t.Errorf("unit %q, want %q", got.Metric.Unit, want)
				}
			})
		})
	}
}

// One row for each row of the table of answers.
func TestWhatKeepsAValueFromACheck(t *testing.T) {
	refuse := func(class hubsignals.Class) func(*fakeHub) {
		return func(h *fakeHub) { h.readErr = func([]string) error { return hubsignals.NewError(class) } }
	}
	say := func(s sample) func(*fakeHub) {
		return func(h *fakeHub) { h.sample = func(string, string) sample { return s } }
	}
	last := metric(busy, widgets, usage, check.AggregateLast, quarter)
	for name, test := range map[string]struct {
		hub  func(*fakeHub)
		read checks.Read
		want check.Reason
	}{
		"status missing":             {hub: say(sample{status: signals.StatusMissing}), read: avg(), want: check.ReasonMissing},
		"status missing of now":      {hub: say(sample{status: signals.StatusMissing}), read: now(), want: check.ReasonMissing},
		"status denied":              {hub: say(sample{status: signals.StatusDenied}), read: avg(), want: check.ReasonForbidden},
		"status ambiguous":           {hub: say(sample{status: signals.StatusAmbiguous}), read: avg(), want: check.ReasonInvalid},
		"status failed":              {hub: say(sample{status: signals.StatusFailed}), read: now(), want: check.ReasonUnavailable},
		"read denied":                {hub: refuse(hubsignals.ClassDenied), read: avg(), want: check.ReasonForbidden},
		"read unsupported":           {hub: refuse(hubsignals.ClassUnsupported), read: avg(), want: check.ReasonMissing},
		"read unavailable":           {hub: refuse(hubsignals.ClassUnavailable), read: avg(), want: check.ReasonUnavailable},
		"read too large at one":      {hub: refuse(hubsignals.ClassTooLarge), read: avg(), want: check.ReasonUnavailable},
		"sample too old":             {hub: say(sample{value: 1, age: 3*time.Minute + time.Second}), read: now(), want: check.ReasonMissing},
		"two series of now":          {hub: say(sample{value: 1, series: 1}), read: now(), want: check.ReasonInvalid},
		"two series of a window":     {hub: say(sample{value: 1, series: 1}), read: avg(), want: check.ReasonInvalid},
		"cut by bytes":               {hub: say(sample{value: 1, cut: []signals.Cause{signals.CauseBytes}}), read: avg(), want: check.ReasonUnavailable},
		"cut by rows of now":         {hub: say(sample{value: 1, cut: []signals.Cause{signals.CauseRows}}), read: now(), want: check.ReasonUnavailable},
		"no value at the start":      {hub: say(sample{value: 1, missing: []int{0}}), read: avg(), want: check.ReasonMissing},
		"no value at the end":        {hub: say(sample{value: 1, missing: []int{-1}}), read: avg(), want: check.ReasonMissing},
		"a tenth and more missing":   {hub: say(sample{value: 1, missing: []int{3, 4, 5, 6}}), read: avg(), want: check.ReasonMissing},
		"no value at all":            {hub: say(sample{value: 1, missing: allPoints()}), read: last, want: check.ReasonMissing},
		"the last value is long ago": {hub: say(sample{value: 1, missing: []int{-1, -2, -3, -4, -5}}), read: last, want: check.ReasonMissing},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(_ *testing.T, w *world) {
				w.hub.set(func() { test.hub(w.hub) })
				c := w.connect("one", []checks.Read{test.read}, "a")
				pass(3 * time.Second)
				w.wantReason(c, "a", test.read, test.want)
			})
		})
	}
}

func allPoints() []int {
	points := make([]int, 31)
	for i := range points {
		points[i] = i
	}
	return points
}

func TestAWindowWithFewGapsAndASkewedClockStillHasAValue(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.sample = func(string, string) sample {
				return sample{value: 0.5, missing: []int{3, 4, 5}, cut: []signals.Cause{signals.CauseClockSkew}}
			}
		})
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}

func TestNothingIsKnownBeforeARead(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		release := w.hub.hold()
		defer release()
		c := w.connect("one", []checks.Read{avg()}, "a")
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		if got := w.reasons(c); got != "map[waiting:1]" {
			t.Errorf("sources %v, want waiting", got)
		}
	})
}

func TestAReadThatIsOldIsNotAValue(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		release := w.hub.hold()
		defer release()
		pass(2*time.Minute - time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		pass(2 * time.Second)
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
	})
}

func TestTheSubjectsOfAGroupAreReadInBatchesInKeyOrder(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		keys := keysOf(1000)
		c := w.connect("one", []checks.Read{avg(), metric(busy, widgets, usage, check.AggregateMax, quarter)}, keys...)
		pass(10 * time.Second)
		reads := w.hub.reads()
		var sizes []int
		var read []string
		for i, r := range reads {
			sizes, read = append(sizes, len(r.ids)), append(read, r.ids...)
			if i > 0 && r.at.Sub(reads[i-1].at) < time.Second {
				t.Errorf("read %d started %v after the one before it", i, r.at.Sub(reads[i-1].at))
			}
		}
		if !slices.Equal(sizes, []int{256, 256, 256, 232}) || !slices.Equal(read, keys) {
			t.Errorf("batches %v of %d subjects, want 4 batches in key order", sizes, len(read))
		}
		if n := len(w.hub.log()) - len(reads); n != 1 {
			t.Errorf("%d catalog calls, want 1", n)
		}
		w.wantValue(c, "w-00999", avg(), 0.5)
		if got := w.engine.taken(c.ID); !slices.Equal(got, []string{busy}) {
			t.Errorf("judged again %v, want the check once", got)
		}
	})
}

func TestARoundStartsAMinuteAfterTheLastAndAChangeBringsItForward(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		start := time.Now()
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(3 * time.Second)
		// A change that leaves the groups as they are brings no round.
		w.change(c.ID, []checks.Read{avg()})
		pass(time.Minute)
		w.change(c.ID, []checks.Read{avg(), now()})
		pass(70 * time.Second)
		var at []time.Duration
		for _, r := range w.hub.reads() {
			at = append(at, r.at.Sub(start))
		}
		// The second group is read a second after the first of its round.
		want := []time.Duration{0, time.Minute, 70 * time.Second, 71 * time.Second, 130 * time.Second, 131 * time.Second}
		if !slices.Equal(at, want) {
			t.Errorf("reads at %v, want %v", at, want)
		}
	})
}

func TestASignalIsNotReadMoreOftenThanItAllows(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 5*time.Minute)} })
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(4*time.Minute + 30*time.Second)
		if n := len(w.hub.reads()); n != 1 {
			t.Fatalf("%d reads in the first five rounds, want 1", n)
		}
		w.wantValue(c, "a", avg(), 0.5)
		pass(time.Minute)
		if n := len(w.hub.reads()); n != 2 {
			t.Fatalf("%d reads after five minutes, want 2", n)
		}
	})
}

func TestARoundCutsTheSameSubjectsAndKeepsTwoReadsInFlight(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		keys := keysOf(20_000)
		c := w.connect("one", []checks.Read{avg()}, keys...)
		pass(55 * time.Second)
		first := idsOf(w.hub.reads())
		if calls := len(w.hub.reads()); calls != 48 || len(first) != 48*256 {
			t.Fatalf("%d reads of %d subjects in a round", calls, len(first))
		}
		cut := len(keys) - 48*256
		if got := w.reasons(c); got != fmt.Sprintf("map[over-limit:%d]", cut) {
			t.Errorf("sources %v, want %d over the limit", got, cut)
		}
		w.wantReason(c, keys[len(keys)-1], avg(), check.ReasonUnavailable)
		w.hub.forget()
		pass(60 * time.Second)
		if second := idsOf(w.hub.reads()); !slices.Equal(second, first) {
			t.Errorf("the second round read %d subjects, not the same ones", len(second))
		}
	})
}

func idsOf(reads []call) []string {
	var ids []string
	for _, r := range reads {
		ids = append(ids, r.ids...)
	}
	return ids
}

func TestConnectionsTakeTurnsAndNoneHasTwoReadsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := worldUnstarted(t, nil)
		release := w.hub.hold()
		for _, name := range []string{"one", "three", "two"} {
			w.connect(name, []checks.Read{avg()}, keysOf(600)...)
		}
		w.binder.Start(w.engine)
		pass(5 * time.Second)
		w.hub.set(func() {
			if w.hub.most != 2 || w.hub.mostOfOne != 1 {
				t.Errorf("%d calls in flight, %d of one connection", w.hub.most, w.hub.mostOfOne)
			}
		})
		release()
		pass(20 * time.Second)
		var order []string
		for _, r := range w.hub.reads() {
			order = append(order, r.connection)
		}
		// Which catalog comes first is not decided, so each turn is told by who is in it.
		if len(order) != 9 {
			t.Fatalf("reads of %v", order)
		}
		for turn := range slices.Chunk(order, 3) {
			if got := slices.Sorted(slices.Values(turn)); !slices.Equal(got, []string{"one", "three", "two"}) {
				t.Errorf("reads in the order %v, want one of each connection in each turn", order)
			}
		}
	})
}

func TestABatchThatIsTooLargeIsHalved(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.readErr = func(ids []string) error {
				if len(ids) > 100 {
					return hubsignals.NewError(hubsignals.ClassTooLarge)
				}
				return nil
			}
		})
		keys := keysOf(256)
		c := w.connect("one", []checks.Read{avg()}, keys...)
		pass(20 * time.Second)
		var sizes []int
		for _, r := range w.hub.reads() {
			sizes = append(sizes, len(r.ids))
		}
		if want := []int{256, 128, 64, 64, 128, 64, 64}; !slices.Equal(sizes, want) {
			t.Errorf("batches %v, want %v", sizes, want)
		}
		for _, key := range keys {
			w.wantValue(c, key, avg(), 0.5)
		}
	})
}

func TestAReadThatIsHeldHoldsNothing(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		release := w.hub.hold()
		defer release()
		c := w.connect("one", []checks.Read{avg()}, "a")
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		w.change(c.ID, []checks.Read{avg()})
		_ = w.binder.Sources(c.ID)
		// The round gives up what it has not been answered for after a minute, and the next one starts.
		pass(61 * time.Second)
		if n := len(w.hub.log()); n != 2 {
			t.Errorf("%d calls, want one for each of two rounds", n)
		}
		w.binder.Close()
	})
}

func TestACheckTurnedOffReadsNothingAndItsReadingsAreGone(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		other := metric(plugin+"/widget.idle", widgets, usage, check.AggregateLast, time.Hour)
		c := w.connect("one", []checks.Read{avg(), other}, "a")
		pass(5 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		w.change(c.ID, []checks.Read{other})
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
		w.wantValue(c, "a", other, 0.5)
		w.hub.forget()
		pass(3 * time.Minute)
		for _, r := range w.hub.reads() {
			if r.query.Window.Range.To-r.query.Window.Range.From < time.Hour.Microseconds() {
				t.Fatalf("a read of the check that is off: %+v", r.query.Window.Range)
			}
		}
		w.change(c.ID, nil)
		synctest.Wait()
		w.hub.forget()
		pass(3 * time.Minute)
		w.wantReason(c, "a", other, check.ReasonUnavailable)
		if calls := w.hub.log(); len(calls) != 0 {
			t.Errorf("%d calls with every check off", len(calls))
		}
	})
}

func TestAHeldReadOfACheckThatGoesOffIsDropped(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		release := w.hub.hold()
		c := w.connect("one", []checks.Read{avg()}, keysOf(600)...)
		synctest.Wait()
		w.change(c.ID, nil)
		synctest.Wait()
		release()
		pass(3 * time.Minute)
		w.wantReason(c, "w-00000", avg(), check.ReasonUnavailable)
		if n := len(w.hub.log()); n != 1 {
			t.Errorf("%d calls, want the held one only", n)
		}
		if got := w.engine.taken(c.ID); len(got) != 0 {
			t.Errorf("judged again %v", got)
		}
	})
}

func TestAConnectionThatStopsLosesItsReadingsAlone(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.hub.set(func() {
			w.hub.sample = func(connection, _ string) sample {
				return sample{value: float64(len(connection))}
			}
		})
		// The same keys on two connections.
		one := w.connect("one", []checks.Read{avg()}, "a")
		three := w.connect("three", []checks.Read{avg()}, "a")
		pass(15 * time.Second)
		w.wantValue(one, "a", avg(), 3)
		w.wantValue(three, "a", avg(), 5)
		w.host.set(func() { delete(w.host.routes, one.ID) })
		w.change(one.ID, nil)
		synctest.Wait()
		w.wantReason(one, "a", avg(), check.ReasonUnavailable)
		w.wantValue(three, "a", avg(), 5)
		w.hub.forget()
		pass(3 * time.Minute)
		for _, r := range w.hub.log() {
			if r.connection != "three" {
				t.Fatalf("a call for the connection that stopped: %+v", r)
			}
		}
	})
}

// working counts the goroutines that are in a binder. The count of the process takes in goroutines of the runtime.
func working() int {
	stacks := make([]byte, 1<<20)
	return strings.Count(string(stacks[:runtime.Stack(stacks, true)]), "signalbind.(*Binder).")
}

func TestAnIdleBinderHasNoGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		if n := working(); n != 0 {
			t.Fatalf("%d goroutines for a binder with nothing to read", n)
		}
		c := w.connect("one", nil, "a")
		synctest.Wait()
		if n := working(); n != 0 {
			t.Fatalf("%d goroutines for checks that read no metric", n)
		}
		w.change(c.ID, []checks.Read{avg()})
		pass(time.Second)
		if working() == 0 {
			t.Fatal("nothing runs the reads of a check")
		}
		w.change(c.ID, nil)
		synctest.Wait()
		if n := working(); n != 0 {
			t.Fatalf("%d goroutines once the reads ended", n)
		}
	})
}

func TestARetiredPluginsReadingsAreDroppedAndReadAgain(t *testing.T) {
	for name, retired := range map[string]string{"the plugin of the source": "source-plugin", "the plugin of the connection": plugin} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.hub.set(func() { w.hub.provider = access.Key{Plugin: "source-plugin", Connection: "metrics"} })
				w.hub.set(func() { w.hub.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 10*time.Minute)} })
				c := w.connect("one", []checks.Read{avg()}, "a")
				pass(time.Second)
				w.wantValue(c, "a", avg(), 0.5)
				w.engine.taken(c.ID)
				w.hub.set(func() { w.hub.sample = func(string, string) sample { return sample{value: 0.7} } })
				w.binder.Retired(retired, "")
				w.wantReason(c, "a", avg(), check.ReasonUnavailable)
				if got := w.engine.taken(c.ID); !slices.Equal(got, []string{busy}) {
					t.Errorf("judged again %v", got)
				}
				// MinInterval does not hold for a source that was let go of.
				pass(11 * time.Second)
				w.wantValue(c, "a", avg(), 0.7)
			})
		})
	}
}

func TestAnotherPluginRetiredKeepsTheReadings(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.binder.Retired("source-plugin", "")
		w.wantValue(c, "a", avg(), 0.5)
	})
}

func TestAReplacedObjectIsNotGivenTheValueOfTheOld(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		subject := subjectOf(c, widgets, "a")
		incarnation := "the-next-one"
		subject.Reference.Incarnation = &incarnation
		got, err := w.binder.Binding(t.Context(), subject, bindingRequest(avg()))
		if err != nil || got.Reason != check.ReasonUnavailable {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestABatchOfARetiredPopulationIsDropped(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		release := w.hub.hold()
		pass(time.Minute)
		w.host.set(func() { w.host.retired[c.ID+"/"+widgets] = true })
		release()
		synctest.Wait()
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
	})
}

func TestSourcesSayWhyNothingIsRead(t *testing.T) {
	saved := access.Key{Plugin: "source-plugin", Connection: "metrics"}
	for name, test := range map[string]struct {
		change func(w *world)
		want   string
		reads  int
	}{
		"the plugin serves no signals": {
			change: func(w *world) { w.host.silent[plugin] = true },
			want:   "map[no-provider:2]",
		},
		"no source claims the signal": {
			change: func(w *world) { w.hub.descriptors = nil },
			want:   "map[unsupported:2]",
		},
		"the claim is denied": {
			change: func(w *world) { w.hub.claim = signals.StatusDenied },
			want:   "map[denied:2]",
		},
		"the catalog fails": {
			change: func(w *world) { w.hub.catalogErr = errors.New("token=hunter2") },
			want:   "map[unavailable:2]",
		},
		"the read is refused": {
			change: func(w *world) {
				w.hub.readErr = func([]string) error { return hubsignals.NewError(hubsignals.ClassDenied) }
			},
			want:  "map[denied:2]",
			reads: 1,
		},
		"a saved source is not connected": {
			change: func(w *world) {
				w.saved = []hubsignals.Binding{{Subject: access.Key{Plugin: plugin, Connection: "one"}, Provider: saved}}
				w.host.off[saved] = true
			},
			want:  "map[not-connected:0]",
			reads: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				test.change(w)
				c := w.connect("one", []checks.Read{avg()}, "a", "b")
				pass(time.Second)
				start := time.Now().Add(-time.Second)
				pass(2 * time.Minute)
				if got := w.reasons(c); got != test.want {
					t.Errorf("sources %v, want %v", got, test.want)
				}
				for _, s := range w.binder.Sources(c.ID) {
					wantSource(t, s, start, saved)
				}
				if n := len(w.hub.reads()); n != 3*test.reads {
					t.Errorf("%d reads in three rounds, want %d a round", n, test.reads)
				}
			})
		})
	}
}

// wantSource checks what a source says besides its reason: the binding it keeps a value from, or the connection that
// is not connected, and since when, with nothing of what a provider said.
func wantSource(t *testing.T, s signalbind.Source, since time.Time, unconnected access.Key) {
	t.Helper()
	named := signalbind.Source{Check: busy, Binding: "cpu", Kind: check.KindMetric, Reason: s.Reason, Subjects: s.Subjects, Since: s.Since}
	if s.Reason == signalbind.ReasonNotConnected {
		named.Check, named.Binding, named.Source = "", "", unconnected
	}
	if s != named || !s.Since.Equal(since) {
		t.Errorf("source %+v, want %+v since %v", s, named, since)
	}
	if strings.Contains(fmt.Sprintf("%+v", s), "hunter2") {
		t.Errorf("provider text in %+v", s)
	}
}

// Changes, reads, retirements and questions at the same time.
func TestChangesAndQuestionsAtOnce(t *testing.T) {
	inWorld(t, func(_ *testing.T, w *world) {
		c := w.connect("one", []checks.Read{avg()}, keysOf(600)...)
		var wg sync.WaitGroup
		for _, work := range []func(int){
			func(int) { w.binder.Changed(c.ID) },
			func(int) { w.binder.Retired(plugin, "") },
			func(int) { w.ask(c, "w-00001", avg()) },
			func(int) { _ = w.binder.Sources(c.ID) },
			func(i int) {
				reads := []checks.Read{avg()}
				if i%2 == 0 {
					reads = []checks.Read{now()}
				}
				w.change(c.ID, reads)
			},
		} {
			wg.Go(func() {
				for i := range 50 {
					work(i)
					time.Sleep(700 * time.Millisecond)
				}
			})
		}
		wg.Wait()
		w.change(c.ID, []checks.Read{avg()})
		pass(2 * time.Minute)
		w.wantValue(c, "w-00599", avg(), 0.5)
		w.binder.Close()
		w.binder.Changed(c.ID)
		synctest.Wait()
		w.wantReason(c, "w-00599", avg(), check.ReasonUnavailable)
	})
}
