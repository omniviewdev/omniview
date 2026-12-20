package stall

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
)

// recorder is the flight recorder behind the detectors. The runtime recorder runs once armed,
// while the consent level allows it, until closed; it writes at most FlightMaxPerSession
// snapshots, FlightMinInterval apart. Both caps hold across the runtime recorder being stopped
// and started again with the level.
type recorder struct {
	dir string
	off bool

	// apply serialises starting and stopping the runtime recorder.
	apply sync.Mutex

	mu      sync.Mutex
	rec     *flight.Recorder
	armed   bool      // Arm was called
	blocked bool      // the consent level is below local, or not set yet
	closed  bool      // closed for good
	taken   int       // snapshots written or being written
	last    time.Time // when the last snapshot was taken; zero before the first
	// demandTaken and demandLast count the snapshots a person asked for, apart from the stalls'.
	demandTaken int
	demandLast  time.Time
}

func (r *recorder) arm() error {
	if r.off {
		return ErrFlightOff
	}
	r.mu.Lock()
	r.armed = true
	r.mu.Unlock()
	return r.reconcile()
}

// block stops the runtime recorder while the level is below local, and lets it run again
// after. It does not wait for the change.
func (r *recorder) block(blocked bool) {
	r.mu.Lock()
	changed := r.blocked != blocked
	r.blocked = blocked
	r.mu.Unlock()
	if changed {
		go func() {
			if err := r.reconcile(); err != nil {
				fmt.Fprintf(os.Stderr, "telemetry: %v\n", err)
			}
		}()
	}
}

func (r *recorder) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	_ = r.reconcile() // stopping cannot fail
}

// reconcile starts or stops the runtime recorder to match the state now. A change made while
// it runs is applied by the reconcile that change starts, which waits for this one.
func (r *recorder) reconcile() error {
	r.apply.Lock()
	defer r.apply.Unlock()
	r.mu.Lock()
	want := r.armed && !r.blocked && !r.closed && !r.off
	rec := r.rec
	if !want {
		r.rec = nil
	}
	r.mu.Unlock()
	switch {
	case want && rec == nil:
		started, err := flight.Start(r.dir, flight.Config{
			// The spacing is kept here, apart for stalls and for requests (capture, snapshotNow); the
			// runtime recorder's own is as short as it can be.
			MinAge: 0, MaxBytes: FlightMaxBytes, MinInterval: time.Nanosecond,
			MaxFiles: 0, MaxTotal: 0, MaxAge: 0, Now: nil,
		})
		if err != nil {
			return fmt.Errorf("stall: flight recorder: %w", err)
		}
		r.mu.Lock()
		r.rec = started
		r.mu.Unlock()
	case !want && rec != nil:
		rec.Stop() // waits for a snapshot in progress
	}
	return nil
}

// Snapshot writes a snapshot of the runtime recorder's window, within the caps.
func (r *recorder) Snapshot(reason string) (string, error) {
	path, _, err := r.capture(reason)
	return path, err
}

// capture is Snapshot that also returns discard, which deletes the snapshot and gives back its
// place within the caps; discard is nil when no snapshot was written.
func (r *recorder) capture(reason string) (string, func(), error) {
	now := time.Now()
	r.mu.Lock()
	rec := r.rec
	switch {
	case rec == nil:
		r.mu.Unlock()
		return "", nil, flight.ErrNotRunning
	case r.taken >= FlightMaxPerSession:
		r.mu.Unlock()
		return "", nil, ErrSessionCap
	case !r.last.IsZero() && now.Sub(r.last) < FlightMinInterval:
		// The runtime recorder keeps the spacing too, but a new one, after the level
		// dropped and came back, starts without it.
		r.mu.Unlock()
		return "", nil, flight.ErrRateLimited
	}
	// Reserve the snapshot's place now, so that a runtime recorder started while this one
	// writes cannot take a second snapshot within FlightMinInterval.
	prev := r.last
	r.taken++
	r.last = now
	r.mu.Unlock()
	path, err := rec.Snapshot(reason)
	if path == "" {
		r.release(now, prev)
		return "", nil, err
	}
	discard := func() {
		_ = os.Remove(path)
		r.release(now, prev)
	}
	return path, discard, err
}

// release gives back the place of the snapshot reserved at at: its count in the session, and
// the spacing unless a later snapshot holds it. The runtime recorder that wrote it keeps its
// own spacing; a new one starts without it.
func (r *recorder) release(at, prev time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.taken--
	if r.last.Equal(at) {
		r.last = prev
	}
}

// snapshotNow writes a snapshot a person asked for, within its own caps.
func (r *recorder) snapshotNow(reason string) (string, error) {
	if r.off {
		return "", ErrFlightOff
	}
	now := time.Now()
	r.mu.Lock()
	rec := r.rec
	if rec == nil {
		r.mu.Unlock()
		return "", flight.ErrNotRunning
	}
	if r.demandTaken >= FlightOnDemandMaxPerSession || (!r.demandLast.IsZero() && now.Sub(r.demandLast) < FlightOnDemandMinInterval) {
		r.mu.Unlock()
		return "", ErrOnDemandCap
	}
	prev := r.demandLast
	r.demandTaken++
	r.demandLast = now
	r.mu.Unlock()
	path, err := rec.Snapshot(reason)
	if path == "" {
		r.mu.Lock()
		r.demandTaken--
		if r.demandLast.Equal(now) {
			r.demandLast = prev
		}
		r.mu.Unlock()
	}
	return path, err
}
