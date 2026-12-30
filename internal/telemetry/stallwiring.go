package telemetry

import (
	"fmt"
	"os"
	"path/filepath"

	"go.opentelemetry.io/otel/metric"

	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// flightDir is the flight-recorder snapshot directory under the hub directory (contract
// section 8).
const flightDir = "flight"

// StartStalls starts the stall detectors on the service's providers (plans/06 section 2.4).
// They run while the consent level is local or above and a window is on screen: visible says
// whether one is now, and the caller tells the monitor of changes. The flight recorder writes
// snapshots under the hub directory once the caller arms it; with no hub directory there is
// none. Call it after Init. It returns nil if the monitor cannot start, and every caller
// tolerates that.
func (s *Service) StartStalls(visible bool) *stall.Monitor {
	s.mu.RLock()
	dir, tracer := s.hubs.dir, s.globalTracerProvider()
	var meter metric.MeterProvider
	if s.meterProvider != nil {
		meter = s.meterProvider
	}
	s.mu.RUnlock()

	flight := ""
	if dir != "" {
		flight = filepath.Join(dir, flightDir)
	}
	mon, err := stall.New(stall.Options{Meter: meter, Tracer: tracer, FlightDir: flight, Getenv: os.Getenv, Visible: visible,
		OnStall: s.windows.Stall})
	if err != nil {
		fmt.Fprintf(os.Stderr, "telemetry: stall detection: %v\n", err)
		return nil
	}
	s.OnLevel(func(state LevelState) { mon.SetLevel(privacy.Level(state.Level)) })
	pluginDiagnostics.Lock()
	pluginDiagnostics.monitor = mon
	pluginDiagnostics.Unlock()
	return mon
}
