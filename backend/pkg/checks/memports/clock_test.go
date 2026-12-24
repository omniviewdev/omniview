package memports_test

import (
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
)

var (
	_ checks.Clock       = (*memports.Clock)(nil)
	_ checks.FindingSink = (*memports.Sink)(nil)
)

func start() time.Time { return time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC) }

// fired reports what a timer's channel holds, without waiting.
func fired(timer <-chan time.Time) (time.Time, bool) {
	select {
	case at := <-timer:
		return at, true
	default:
		return time.Time{}, false
	}
}

func TestClockFiresTimersWhenAdvancedPastThemAndCountsTheArmedOnes(t *testing.T) {
	clock := memports.NewClock(start())
	late := clock.After(2 * time.Minute)
	early := clock.After(time.Minute)
	same := clock.After(time.Minute)
	if got := clock.Timers(); got != 3 {
		t.Fatalf("%d timers armed, want 3", got)
	}

	clock.Advance(59 * time.Second)
	if _, ok := fired(early); ok || clock.Timers() != 3 {
		t.Fatalf("a timer fired before its time")
	}

	clock.Advance(time.Hour)
	for name, timer := range map[string]<-chan time.Time{"early": early, "same": same} {
		if at, ok := fired(timer); !ok || !at.Equal(start().Add(time.Minute)) {
			t.Fatalf("%s timer fired at %v, %v; want it to fire with the time it was armed for", name, at, ok)
		}
	}
	if at, ok := fired(late); !ok || !at.Equal(start().Add(2*time.Minute)) {
		t.Fatalf("late timer fired at %v, %v", at, ok)
	}
	if clock.Timers() != 0 || !clock.Now().Equal(start().Add(time.Hour+59*time.Second)) {
		t.Fatalf("%d timers armed, clock reads %v", clock.Timers(), clock.Now())
	}
}

func TestClockTimerOfNoDelayFiresAtOnceAndArmsNothing(t *testing.T) {
	clock := memports.NewClock(start())
	for _, delay := range []time.Duration{0, -time.Second} {
		if at, ok := fired(clock.After(delay)); !ok || !at.Equal(start()) {
			t.Fatalf("a timer of %v fired at %v, %v", delay, at, ok)
		}
	}
	if got := clock.Timers(); got != 0 {
		t.Fatalf("%d timers armed by timers that fired at once", got)
	}
}

func TestSystemClockReadsTheTimeAndFiresAZeroTimer(t *testing.T) {
	clock := checks.SystemClock()
	if clock.Now().IsZero() {
		t.Fatal("the system clock reads the zero time")
	}
	<-clock.After(0)
}
