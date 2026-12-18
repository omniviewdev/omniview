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
	blocked bool      // the consent level is below local
	closed  bool      // closed for good
	taken   int       // snapshots written or being written
	last    time.Time // when the last snapshot was taken; zero before the first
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
			MinAge: 0, MaxBytes: FlightMaxBytes, MinInterval: FlightMinInterval,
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
	now := time.Now()
	r.mu.Lock()
	rec := r.rec
	switch {
	case rec == nil:
		r.mu.Unlock()
		return "", flight.ErrNotRunning
	case r.taken >= FlightMaxPerSession:
		r.mu.Unlock()
		return "", ErrSessionCap
	case !r.last.IsZero() && now.Sub(r.last) < FlightMinInterval:
		// The runtime recorder keeps the spacing too, but a new one, after the level
		// dropped and came back, starts without it.
		r.mu.Unlock()
		return "", flight.ErrRateLimited
	}
	r.taken++
	r.mu.Unlock()
	path, err := rec.Snapshot(reason)
	r.mu.Lock()
	defer r.mu.Unlock()
	if path == "" {
		r.taken--
	} else {
		r.last = now
	}
	return path, err
}
