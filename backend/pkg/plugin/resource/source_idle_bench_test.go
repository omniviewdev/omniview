package resource

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The memory of a list that its page left: in the hidden pause (viewdata.HiddenPause, 5 s), while the upstream is idle, and once the host closed it for its memory. Run it with
//
//	go test -run '^$' -bench ViewDataLinger -benchmem -benchtime=1x -count=5 ./backend/pkg/plugin/resource/
//
// It opens a list of 5,000 Pods in a window, tells the host that the panel is hidden, and moves the clock of the host by hand: nothing here waits for a timer on the
// machine's clock. After each step it reports what the host holds for the list (retained-B@<time since the panel was hidden>: the live heap and the stacks of the goroutines that serve it, after a
// collection, less what the host held before the list was opened).

// lingerClock is the clock of the host in the benchmark of an idle list: it runs only when the benchmark moves it, and fires the timers that fall due on the way, in the order of their times.
type lingerClock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []*lingerTimer
}

type lingerTimer struct {
	at   time.Duration
	call func()
	done bool
}

func (c *lingerClock) afterFunc(wait time.Duration, call func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &lingerTimer{at: c.now + wait, call: call, done: false}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		pending := !timer.done
		timer.done = true
		return pending
	}
}

func (c *lingerClock) after(wait time.Duration) <-chan time.Time {
	fired := make(chan time.Time, 1)
	c.afterFunc(wait, func() { fired <- time.Time{} })
	return fired
}

// held is how many timers wait to fire.
func (c *lingerClock) held() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := 0
	for _, timer := range c.timers {
		if !timer.done {
			held++
		}
	}
	return held
}

// advance moves the clock on by the time, and fires each timer that falls due before its end.
func (c *lingerClock) advance(by time.Duration) {
	c.mu.Lock()
	end := c.now + by
	for {
		var next *lingerTimer
		for _, timer := range c.timers {
			if !timer.done && timer.at <= end && (next == nil || timer.at < next.at) {
				next = timer
			}
		}
		if next == nil {
			break
		}
		next.done = true
		c.now = next.at
		c.mu.Unlock()
		next.call()
		c.mu.Lock()
	}
	c.now = end
	// The timers that fired or were stopped are let go of: the ones that wait are kept.
	c.timers = slices.DeleteFunc(c.timers, func(timer *lingerTimer) bool { return timer.done })
	c.mu.Unlock()
}

// BenchmarkViewDataLinger reports what the host holds for a list of 5,000 Pods through the lingers that follow its page leaving.
func BenchmarkViewDataLinger(b *testing.B) {
	b.Run("pods=5000", benchLinger)
}

const benchLingerPods = 5000

// lingerUsage is the live heap and the stacks of the goroutines, after a collection: what the host holds.
func lingerUsage() float64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return float64(stats.HeapAlloc + stats.StackInuse)
}

func benchLinger(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		r := newSourceBenchRig(b)
		clock := &lingerClock{mu: sync.Mutex{}, now: 0, timers: nil}
		r.ctrl.sources.after = clock.after
		r.ctrl.sources.runAfterFunc = clock.afterFunc
		target := r.target("conn-1", "")
		ctx := r.window()
		// The first pass warms what the host builds once and keeps (the catalog, the encoders, the stacks that grew, what its search and its history hold of the rows); the second is the one
		// that is measured, against what the host held when the first had closed.
		r.lingerPass(ctx, target, clock, false)
		r.lingerPass(ctx, target, clock, true)
	}
}

// lingerPass opens the list, tells the host that its panel is hidden and moves the clock through the lingers. It reports what the host holds at each step when it is asked to.
func (r *sourceBenchRig) lingerPass(ctx context.Context, target ResolvedTarget, clock *lingerClock, report bool) {
	r.b.Helper()
	before := lingerUsage()
	sample := func(at string) {
		if report {
			r.b.ReportMetric(lingerUsage()-before, "retained-B@"+at)
		}
	}
	opened, err := r.ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	if err != nil {
		r.b.Fatal(err)
	}
	if err = r.ctrl.syncView(ctx, "p1", opened.ViewID); err != nil {
		r.b.Fatal(err)
	}
	r.fillList(target, benchLingerPods)
	sample("open")

	if err = r.ctrl.visibleView(ctx, "p1", opened.ViewID, false); err != nil {
		r.b.Fatal(err)
	}
	clock.advance(viewdata.HiddenPause - time.Nanosecond)
	sample("hidden-4.99s")
	clock.advance(time.Nanosecond)
	r.waitFor("the view of the hidden panel to close", func() bool { return r.viewsHeld() == 0 })
	sample("idle-5s")
	if report {
		r.b.ReportMetric(float64(r.idleHeld()), "charged-B")
	}
	r.ctrl.sources.closeIdle("p1", "")
	r.waitFor("the upstream to close", func() bool { return r.sessionsHeld() == 0 })
	sample("closed")
}

// idleHeld is what the host charges the idle lists for.
func (r *sourceBenchRig) idleHeld() int {
	sc := r.ctrl.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	held := 0
	for _, s := range sc.sessions {
		if s.idle.Load() != 0 {
			held += s.idleBytes()
		}
	}
	return held
}

// fillList answers the upstream that the list opened with a snapshot of the given number of Pods, in the batches that the host asks for, and waits until the window has been told that its view
// has it.
func (r *sourceBenchRig) fillList(target ResolvedTarget, pods int) {
	r.b.Helper()
	want := r.ends.Load() + 1
	var open scriptedSourceOpen
	select {
	case open = <-r.provider.opens:
	case <-time.After(benchWait):
		r.b.Fatal("the upstream did not open")
	}
	for start := 0; start < pods; start += defaultSourceMaxBatchItems {
		observations := make([]resourcev2.SourceObservation, 0, defaultSourceMaxBatchItems)
		for i := start; i < min(start+defaultSourceMaxBatchItems, pods); i++ {
			observations = append(observations, hostSourceProfilePod(target.Target, i))
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	r.waitFor("the window to be told the snapshot", func() bool { return r.ends.Load() >= want })
}

// waitFor waits for the host to do what the benchmark expects of it, and says so when it does not.
func (r *sourceBenchRig) waitFor(what string, done func() bool) {
	r.b.Helper()
	for deadline := time.Now().Add(benchWait); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			r.b.Fatalf("the host did not finish: waiting for %s", what)
		}
	}
}

func (r *sourceBenchRig) viewsHeld() int {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return len(r.ctrl.sources.views)
}

func (r *sourceBenchRig) sessionsHeld() int {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return len(r.ctrl.sources.sessions)
}
