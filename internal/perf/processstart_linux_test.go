//go:build linux

package perf

import (
	"testing"
	"time"
)

func TestStartFromProc(t *testing.T) {
	// Field 22 is 5000 ticks (50 s after boot); the command name holds spaces and a ')'.
	stat := "1234 (my (odd) cmd) S 1 1234 1234 0 -1 4194560 100 0 0 0 1 2 0 0 20 0 1 0 5000 1000 10 rest"
	now := time.Unix(10_000, 0)
	got, err := startFromProc(stat, "62.50 100.00\n", now)
	if err != nil {
		t.Fatal(err)
	}
	// Uptime 62.5 s minus a start at 50 s: the process is 12.5 s old.
	if want := now.Add(-12500 * time.Millisecond); !got.Equal(want) {
		t.Fatalf("start = %v, want %v", got, want)
	}
	for _, bad := range []string{"", "1 (x) S", "1 (x) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 0 0 0 0 nope"} {
		if _, badErr := startFromProc(bad, "1.0 1.0", now); badErr == nil {
			t.Fatalf("startFromProc(%q) gave no error", bad)
		}
	}
	if _, upErr := startFromProc(stat, "", now); upErr == nil {
		t.Fatal("empty uptime gave no error")
	}
}
