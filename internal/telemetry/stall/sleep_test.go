package stall

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// awakeClock stands in for the Windows awake clock: it runs with the monotonic clock, and
// falls behind it by the length of each sleep, as the monotonic clock there counts the sleep
// and the awake clock does not.
type awakeClock struct {
	mu    sync.Mutex
	base  time.Time
	slept time.Duration
}

func (c *awakeClock) read() reading {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	return reading{at: now, wall: now.Round(0), awake: now.Sub(c.base) - c.slept, hasAwake: true}
}

func (c *awakeClock) sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept += d
}

// armedWatch starts a monitor with an armed flight recorder that watches loop.
func armedWatch(t *testing.T, clock func() reading) (*harness, *mainLoop, string) {
	t.Helper()
	dir := t.TempDir()
	h := newHarness(t, Options{FlightDir: dir, Getenv: func(string) string { return "" }})
	if clock != nil {
		h.mon.clock = clock
	}
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	loop := newMainLoop(t)
	h.mon.WatchMainThread(loop.invoke)
	waitRecorder(t, h.mon.flight, true)
	time.Sleep(3 * Interval) // let the beats settle
	return h, loop, dir
}

func snapshots(t *testing.T, dir string) []string {
	t.Helper()
	snaps, err := filepath.Glob(filepath.Join(dir, "flight-*.trace"))
	if err != nil {
		t.Fatal(err)
	}
	return snaps
}

// On Windows a resume from sleep reaches the detector as one late beat: the monotonic clock
// counted the sleep. The awake clock did not, so the stall is dropped, and takes no snapshot.
func TestResumeFromSleepIsNotAStall(t *testing.T) {
	clock := &awakeClock{mu: sync.Mutex{}, base: time.Now(), slept: 0}
	h, loop, dir := armedWatch(t, clock.read)

	// The system sleeps between two beats: inside the main thread's work, here.
	loop.invoke(func() {
		clock.sleep(5 * time.Second)
		time.Sleep(400 * time.Millisecond)
	})
	time.Sleep(400*time.Millisecond + 3*Interval)
	if got := h.stalls(t)[telemetrykeys.StallSourceMainThread]; got != 0 {
		t.Fatalf("main_thread stalls across a sleep = %d, want 0", got)
	}
	if snaps := snapshots(t, dir); len(snaps) != 0 {
		t.Fatalf("snapshots across a sleep = %v, want none", snaps)
	}

	// The next stall, with no sleep in it, counts and takes the snapshot.
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
	h.mon.Close()
	if snaps := snapshots(t, dir); len(snaps) != 1 {
		t.Fatalf("snapshots = %v, want one", snaps)
	}
}

// The system's sleep and wake notices drop a stall that overlaps the sleep or comes just
// after the wake, wherever the clocks cannot tell.
func TestStallAroundTheSystemsSleepNoticesIsDropped(t *testing.T) {
	h, loop, dir := armedWatch(t, nil)

	h.mon.SystemSleep()
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	time.Sleep(200 * time.Millisecond)
	h.mon.SystemWake()
	time.Sleep(200*time.Millisecond + 3*Interval)
	// Within the grace after the wake: the host catching up.
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	time.Sleep(400*time.Millisecond + 3*Interval)
	h.mon.Close()
	if got := h.stalls(t); len(got) != 0 {
		t.Fatalf("stalls around a sleep = %v, want none", got)
	}
	if snaps := snapshots(t, dir); len(snaps) != 0 {
		t.Fatalf("snapshots around a sleep = %v, want none", snaps)
	}
}

func TestSuspensionOverlaps(t *testing.T) {
	base := time.Now()
	at := base.Add
	none := suspension{asleep: false, slept: time.Time{}, woke: time.Time{}}
	if none.overlaps(at(0), at(time.Second)) {
		t.Fatal("no notice overlaps nothing")
	}
	asleep := suspension{asleep: true, slept: at(10 * time.Second), woke: time.Time{}}
	if asleep.overlaps(at(0), at(9*time.Second)) || !asleep.overlaps(at(9*time.Second), at(11*time.Second)) {
		t.Fatal("going to sleep: only what reaches the sleep notice overlaps")
	}
	woke := suspension{asleep: false, slept: at(10 * time.Second), woke: at(20 * time.Second)}
	for _, tc := range []struct {
		start, end time.Duration
		want       bool
	}{
		{0, 9 * time.Second, false},                            // before the sleep
		{9 * time.Second, 11 * time.Second, true},              // into the sleep
		{19 * time.Second, 21 * time.Second, true},             // across the wake
		{24 * time.Second, 26 * time.Second, true},             // within the grace
		{20*time.Second + resumeGrace + 1, time.Minute, false}, // after it
	} {
		if got := woke.overlaps(at(tc.start), at(tc.end)); got != tc.want {
			t.Errorf("overlaps(%v, %v) = %v, want %v", tc.start, tc.end, got, tc.want)
		}
	}
	// A wake with no sleep notice before it counts from the wake.
	wakeOnly := suspension{asleep: false, slept: time.Time{}, woke: at(20 * time.Second)}
	if wakeOnly.overlaps(at(0), at(19*time.Second)) || !wakeOnly.overlaps(at(19*time.Second), at(21*time.Second)) {
		t.Fatal("a wake without a sleep notice")
	}
}

func TestSleptBetween(t *testing.T) {
	now := time.Now()
	from := reading{at: now, wall: now.Round(0), awake: 0, hasAwake: false}
	awake := reading{at: now.Add(2 * time.Second), wall: now.Round(0).Add(2 * time.Second), awake: 0, hasAwake: false}
	if sleptBetween(from, awake) {
		t.Fatal("two seconds on both clocks is no sleep")
	}
	// Linux and macOS: the wall clock ran on while the monotonic clock stood still.
	wallAhead := reading{at: now.Add(time.Second), wall: now.Round(0).Add(time.Minute), awake: 0, hasAwake: false}
	if !sleptBetween(from, wallAhead) {
		t.Fatal("the wall clock running a minute ahead is a sleep")
	}
	// Windows: the monotonic clock counted the sleep and the awake clock did not.
	fromW := reading{at: now, wall: now.Round(0), awake: time.Hour, hasAwake: true}
	toW := reading{at: now.Add(time.Minute), wall: now.Round(0).Add(time.Minute), awake: time.Hour + time.Second, hasAwake: true}
	if !sleptBetween(fromW, toW) {
		t.Fatal("the awake clock standing still for a minute is a sleep")
	}
}

// A stall's span runs from when its beat was due to when the beat came, as the detector saw
// them, however late its end is reported.
func TestStallSpanUsesTheDetectionTime(t *testing.T) {
	h := newHarness(t, Options{})
	var mu sync.Mutex
	now := time.Now()
	h.mon.clock = func() reading {
		mu.Lock()
		defer mu.Unlock()
		return reading{at: now, wall: now.Round(0), awake: 0, hasAwake: false}
	}
	r := newReport(h.mon, telemetrykeys.StallSourceGoScheduler)
	detectedAt := now
	r.onStall(flight.Stall{Source: r.source, Late: 300 * time.Millisecond})
	mu.Lock()
	now = now.Add(5 * time.Second) // the end is reported late
	mu.Unlock()
	r.onStall(flight.Stall{Source: r.source, Late: 300 * time.Millisecond, Duration: 900 * time.Millisecond})

	spans := h.spans.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(spans))
	}
	wantStart := detectedAt.Add(-300 * time.Millisecond)
	if !spans[0].StartTime.Equal(wantStart) || !spans[0].EndTime.Equal(wantStart.Add(800*time.Millisecond)) {
		t.Fatalf("span %v to %v, want %v for 800ms", spans[0].StartTime, spans[0].EndTime, wantStart)
	}
	if got := attrs(spans[0].Attributes)[telemetrykeys.AttrStallDurationClass]; got != telemetrykeys.StallDurationClass500To1000 {
		t.Fatalf("duration class %q", got)
	}
}

func TestDetectorsPauseWhileNoWindowIsVisible(t *testing.T) {
	synctest.Test(t, detectorsPauseWhileHidden)
}

func detectorsPauseWhileHidden(t *testing.T) {
	h := newHarness(t, Options{})
	loop := newMainLoop(t)
	h.mon.WatchMainThread(loop.invoke)
	h.mon.SetLevel(privacy.LevelLocal)
	h.mon.SetVisible(false)
	h.mon.mu.Lock()
	running := h.mon.done != nil
	h.mon.mu.Unlock()
	if running {
		t.Fatal("the detectors run with no window on screen")
	}
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	time.Sleep(400*time.Millisecond + 3*Interval)
	if got := h.stalls(t); len(got) != 0 {
		t.Fatalf("stalls while hidden = %v", got)
	}

	h.mon.SetVisible(true)
	time.Sleep(3 * Interval)
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
}

// The level dropping below local and coming back starts a new runtime recorder; the 5-minute
// spacing between snapshots holds across it.
func TestSnapshotSpacingHoldsAcrossALevelChange(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(string) string { return "" }})
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	rec := h.mon.flight
	waitRecorder(t, rec, true)
	if _, err := rec.Snapshot("stall_go_scheduler"); err != nil {
		t.Fatal(err)
	}
	h.mon.SetLevel(privacy.LevelOff)
	waitRecorder(t, rec, false)
	h.mon.SetLevel(privacy.LevelLocal)
	waitRecorder(t, rec, true)
	if _, err := rec.Snapshot("stall_go_scheduler"); !errors.Is(err, flight.ErrRateLimited) {
		t.Fatalf("snapshot after the recorder restarted = %v, want ErrRateLimited", err)
	}
}

// A snapshot is taken while the stall runs, before a sleep at its end can show. When the
// stall is dropped for the sleep, its snapshot is deleted and its place within the caps given
// back.
func TestStallDroppedAtItsEndForASleepKeepsNoSnapshot(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, Options{FlightDir: dir, Getenv: func(string) string { return "" }})
	h.mon.SetVisible(false) // no detectors of its own: the test reports the stall
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	base := time.Now()
	// The wall clock stands a minute behind the monotonic one until the stall's recovery beat,
	// which carries the clocks as they are: a sleep during the stall, as far as the readings
	// before the recovery beat can tell.
	behind := base.Round(0).Add(-time.Minute)
	now := reading{at: base, wall: behind, awake: 0, hasAwake: false}
	h.mon.clock = func() reading {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	set := func(r reading) {
		mu.Lock()
		defer mu.Unlock()
		now = r
	}
	r := newReport(h.mon, telemetrykeys.StallSourceGoScheduler) // its first beat is at base
	// Detected awake, 300 ms late on the beat due at base+Interval.
	set(reading{at: base.Add(400 * time.Millisecond), wall: behind.Add(400 * time.Millisecond), awake: 0, hasAwake: false})
	r.onStall(flight.Stall{Source: r.source, Late: 300 * time.Millisecond})
	d := r.cur
	if d == nil || d.asleep || d.snapped == nil {
		t.Fatalf("stall detected as %+v, want awake with a snapshot requested", d)
	}
	<-d.snapped
	if d.path == "" {
		t.Fatalf("no snapshot taken during the stall: %v", d.err)
	}
	// The system sleeps before the stall ends: the recovery beat's wall clock is a minute ahead
	// of where the readings before it put it.
	r.onStall(flight.Stall{
		Source: r.source, Late: 300 * time.Millisecond, Duration: 600 * time.Millisecond,
		End: base.Add(600 * time.Millisecond),
	})
	h.mon.Close() // waits for the drop

	if got := h.stalls(t); len(got) != 0 {
		t.Fatalf("stalls = %v, want none across a sleep", got)
	}
	if snaps := snapshots(t, dir); len(snaps) != 0 {
		t.Fatalf("snapshots = %v, want none across a sleep", snaps)
	}
	if h.mon.flight.taken != 0 || !h.mon.flight.last.IsZero() {
		t.Fatalf("taken %d, last %v after the drop; want the place given back", h.mon.flight.taken, h.mon.flight.last)
	}
}

// The snapshot's spacing is reserved before it is written, so a runtime recorder started in
// the meantime cannot take a second one inside FlightMinInterval.
func TestSnapshotSpacingIsReservedWhileWriting(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(string) string { return "" }})
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	rec := h.mon.flight
	waitRecorder(t, rec, true)
	// A refused write gives the reservation back.
	rec.mu.Lock()
	running := rec.rec
	rec.mu.Unlock()
	running.Stop()
	if _, err := rec.Snapshot("x"); !errors.Is(err, flight.ErrNotRunning) {
		t.Fatalf("snapshot from a stopped recorder = %v, want ErrNotRunning", err)
	}
	if rec.taken != 0 || !rec.last.IsZero() {
		t.Fatalf("taken %d, last %v after a refused write; want nothing reserved", rec.taken, rec.last)
	}
}

// Slept checks a delay measured outside the detectors against the same clocks and notices.
func TestSleptChecksTheNotices(t *testing.T) {
	var nilMon *Monitor
	from := time.Now()
	if nilMon.Slept(from, from.Add(2*time.Second)) {
		t.Fatal("two seconds on both clocks is no sleep")
	}
	h := newHarness(t, Options{})
	if h.mon.Slept(from, from.Add(2*time.Second)) {
		t.Fatal("no notice, no sleep")
	}
	h.mon.SystemSleep()
	if !h.mon.Slept(from, time.Now()) {
		t.Fatal("a delay that reaches the sleep notice is a sleep")
	}
	h.mon.SystemWake()
	woke := time.Now()
	if !h.mon.Slept(woke, woke.Add(time.Second)) {
		t.Fatal("a delay within the grace after the wake is part of the wake")
	}
	if h.mon.Slept(woke.Add(resumeGrace+time.Second), woke.Add(resumeGrace+2*time.Second)) {
		t.Fatal("a delay after the grace is no sleep")
	}
}

// A stall is checked for a sleep up to the detector's reading at the recovery beat. A sleep
// after that beat, before the report is handled, is not part of the stall; one between the
// beat before the stall and the recovery beat is.
func TestStallSleepCheckUsesTheRecoveryBeatReading(t *testing.T) {
	const length = 500 * time.Millisecond
	for _, tc := range []struct {
		name string
		// wallShift moves the wall clock of the readings before the recovery beat, which
		// leaves them alone and so puts a sleep between them and the recovery beat.
		wallShift time.Duration
		// laterSleep is how far the host's clock runs ahead when the report is handled.
		laterSleep time.Duration
		want       int64
	}{
		{name: "sleep after the recovery beat", wallShift: 0, laterSleep: time.Minute, want: 1},
		{name: "sleep before the recovery beat", wallShift: -time.Minute, laterSleep: 0, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Options{Getenv: func(string) string { return "" }})
			base := time.Now()
			var clockNow time.Time
			var clockShift time.Duration
			h.mon.clock = func() reading {
				return reading{at: clockNow, wall: clockNow.Round(0).Add(clockShift), awake: 0, hasAwake: false}
			}
			clockNow, clockShift = base.Add(-10*time.Second), tc.wallShift
			r := newReport(h.mon, "test")
			// Detected 200 ms late, 10 s after the beat before it was logged.
			clockNow = base
			r.onStall(flight.Stall{Source: "test", Late: 200 * time.Millisecond})
			// The report is handled after a later sleep; the recovery beat was read before it.
			clockNow, clockShift = base.Add(time.Hour), tc.laterSleep
			r.onStall(flight.Stall{
				Source: "test", Duration: length + Interval, End: base.Add(length), Late: 200 * time.Millisecond,
			})
			if got := h.stalls(t)["test"]; got != tc.want {
				t.Fatalf("stalls = %d, want %d", got, tc.want)
			}
		})
	}
}
