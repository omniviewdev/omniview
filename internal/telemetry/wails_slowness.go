package telemetry

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
)

// errNoSlowness: this host has no slowness capture, so the report window cannot take one.
var errNoSlowness = errors.New("this Omniview cannot capture slowness")

// stopRecordWait bounds how long StopSlownessRecording waits for the capture to be stored.
const stopRecordWait = 30 * time.Second

// NewSlownessCapture makes the slowness capture service (package capture) on the service's
// providers. flight takes the flight-recorder snapshots (the stall monitor; a nil monitor is
// fine, the capture then says it holds no snapshot) and plugins finds the profiler of a plugin.
// The caller gives it to [WireSlowness] and closes it at shutdown.
func (s *Service) NewSlownessCapture(flight capture.Flight, plugins capture.PluginProfiler) *capture.Service {
	s.mu.RLock()
	tracer := s.globalTracerProvider()
	s.mu.RUnlock()
	return capture.New(capture.Options{
		Flight: flight, Plugins: plugins, Tracer: tracer, SessionID: identity.SessionID(),
		Window: 0, Client: nil, Now: nil,
	})
}

// WireSlowness gives the binding the slowness capture service. Call it before the app serves. It is not a
// method, so that it is not bound to the page.
func WireSlowness(b *TelemetryBinding, c *capture.Service) { b.slowness.Store(c) }

// TakeSlownessRetro is the first step of Report slowness ("it was slow just now"): it takes a
// flight-recorder snapshot of about the last 10 s and a goroutine profile of the host, at once,
// and returns what it holds. It replaces the capture made before it. It fails while a recording
// runs.
func (b *TelemetryBinding) TakeSlownessRetro() (capture.Status, error) {
	c := b.slowness.Load()
	if c == nil {
		return capture.Status{}, errNoSlowness
	}
	return c.Retro(context.Background())
}

// StartSlownessRecording starts the 10 s window of Report slowness and returns at once, with
// the time the window ends. It profiles the host and, when pluginID names the plugin behind the
// active surface, that plugin if its profiler runs (a plugin started without plugin profiling
// has none, and the capture says so). Mutex and block profiling of the host are on for the
// window only. Poll SlownessStatus, or call StopSlownessRecording, for the end. It fails while
// a recording runs.
func (b *TelemetryBinding) StartSlownessRecording(pluginID string) (capture.Status, error) {
	c := b.slowness.Load()
	if c == nil {
		return capture.Status{}, errNoSlowness
	}
	return c.StartRecord(context.Background(), pluginID)
}

// StopSlownessRecording ends the window now and returns the capture's status once the capture
// is stored. A window that runs to its end stores itself: StopSlownessRecording is for the person
// who is done sooner. It fails when no recording runs.
func (b *TelemetryBinding) StopSlownessRecording() (capture.Status, error) {
	c := b.slowness.Load()
	if c == nil {
		return capture.Status{}, errNoSlowness
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopRecordWait)
	defer cancel()
	return c.StopRecord(ctx)
}

// SlownessStatus says whether a recording runs and what the latest capture holds: its state
// (idle, recording or done), id, mode (retro or record), the files and the notes that say why a
// part is absent. A capture is in the diagnostics bundle once its state is done.
func (b *TelemetryBinding) SlownessStatus() capture.Status {
	c := b.slowness.Load()
	if c == nil {
		return capture.IdleStatus()
	}
	return c.Status()
}
