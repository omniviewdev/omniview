package perf

import (
	"strings"
	"testing"
	"time"
)

func TestWithMonotonic(t *testing.T) {
	now := time.Now()
	wall := now.Round(0).Add(-1500 * time.Millisecond)
	got := withMonotonic(wall, now)
	if !strings.Contains(got.String(), " m=") {
		t.Fatalf("%v has no monotonic reading", got)
	}
	if !got.Equal(wall) {
		t.Fatalf("withMonotonic = %v, want the same instant as %v", got, wall)
	}
	// Measured on the monotonic clock: a later mark is the elapsed time from the origin.
	if d := now.Sub(got); d != 1500*time.Millisecond {
		t.Fatalf("now - origin = %v, want 1.5s", d)
	}
}

func TestProcessStartCarriesAMonotonicReading(t *testing.T) {
	start, err := ProcessStart()
	if err != nil {
		t.Skipf("no process start time here: %v", err)
	}
	if !strings.Contains(start.String(), " m=") {
		t.Fatalf("%v has no monotonic reading", start)
	}
	if age := time.Since(start); age < 0 || age > time.Hour {
		t.Fatalf("process age %v", age)
	}
}
