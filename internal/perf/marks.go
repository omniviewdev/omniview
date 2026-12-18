// Package perf keeps the host's startup checkpoints in every build.
//
// Mark records a named checkpoint into a fixed table: no allocation, no lock, safe from any
// goroutine. The telemetry hub reads the table to time the startup phases (plans/06 section
// 2.3); the opt-in wkperf recorder writes the same checkpoints to its own trace as well.
package perf

import (
	"sync/atomic"
	"time"
)

// Capacity is how many marks the table holds. A launch makes about twenty; marks past the
// capacity are counted and dropped.
const Capacity = 64

// Checkpoint names that the startup phases are read from.
const (
	// MainEntry is the first mark of main, the runtime_ready phase.
	MainEntry = "host.main.entry"
	// WindowShown is the first time the main window is shown, the window_shown phase.
	WindowShown = "host.window.shown"
)

// Entry is one recorded mark. At carries the monotonic clock reading of the mark.
type Entry struct {
	Name string
	At   time.Time
}

type slot struct {
	entry Entry
	ready atomic.Bool
}

// table is the process-wide mark table. Tests use their own.
type table struct {
	slots   [Capacity]slot
	next    atomic.Int32
	dropped atomic.Int64
}

//nolint:gochecknoglobals // the one process-wide table every mark goes to
var global table

// Mark records the checkpoint name with the current time.
func Mark(name string) { global.mark(name, time.Now()) }

// MarkAt records the checkpoint name with the given time.
func MarkAt(name string, at time.Time) { global.mark(name, at) }

// Snapshot returns the marks recorded so far, in the order they were taken.
func Snapshot() []Entry { return global.snapshot() }

// First returns the earliest mark with the given name.
func First(name string) (time.Time, bool) { return global.first(name) }

// Dropped is how many marks did not fit in the table.
func Dropped() int64 { return global.dropped.Load() }

func (t *table) mark(name string, at time.Time) {
	i := t.next.Add(1) - 1
	if i >= Capacity {
		t.dropped.Add(1)
		return
	}
	s := &t.slots[i]
	s.entry = Entry{Name: name, At: at}
	s.ready.Store(true)
}

func (t *table) snapshot() []Entry {
	n := min(int(t.next.Load()), Capacity)
	out := make([]Entry, 0, n)
	for i := range n {
		s := &t.slots[i]
		// A slot claimed but not yet written is skipped; its writer is between the two steps.
		if s.ready.Load() {
			out = append(out, s.entry)
		}
	}
	return out
}

func (t *table) first(name string) (time.Time, bool) {
	n := min(int(t.next.Load()), Capacity)
	for i := range n {
		s := &t.slots[i]
		if s.ready.Load() && s.entry.Name == name {
			return s.entry.At, true
		}
	}
	return time.Time{}, false
}
