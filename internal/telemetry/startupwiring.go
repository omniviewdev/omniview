package telemetry

import (
	"fmt"
	"os"

	"go.opentelemetry.io/otel/metric"

	"github.com/omniviewdev/omniview/internal/perf"
	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// StartStartup starts timing this launch's startup phases (plans/06 section 2.3) on the
// service's providers, and gives it the runtime_ready mark that main took. Call it after
// Init. The launch kind comes from the version the last launch recorded in the hub directory;
// with no hub directory every launch counts as normal. The page's app.startup record reaches
// the join through IngestFrontend (frontend_startup.go). Like the stall detectors, it runs only
// at consent level local and above: at off it records nothing and writes no launch record,
// and a level that drops to off before startup finishes discards the join. It returns nil
// then, or if the join cannot start, and every caller tolerates that.
func (s *Service) StartStartup(expect ...startup.Phase) *startup.Join {
	if !privacy.Level(s.Config().Level().Level).AtLeast(privacy.LevelLocal) {
		return nil
	}
	s.mu.RLock()
	dir, earlier, version, tracer := s.hubs.dir, s.hubs.earlier, s.version, s.globalTracerProvider()
	var meter metric.MeterProvider
	if s.meterProvider != nil {
		meter = s.meterProvider
	}
	s.mu.RUnlock()

	kind := telemetrykeys.StartupKindNormal
	if dir != "" {
		var err error
		if kind, err = startup.Kind(dir, version, earlier); err != nil {
			fmt.Fprintf(os.Stderr, "telemetry: startup kind: %v\n", err)
		}
	}
	origin, err := perf.ProcessStart()
	if err != nil {
		// The join falls back to the runtime_ready mark as its origin.
		fmt.Fprintf(os.Stderr, "telemetry: %v\n", err)
	}
	join, err := startup.New(startup.Options{
		Origin: origin, Kind: kind, Meter: meter, Tracer: tracer, Deadline: 0, Expect: expect,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "telemetry: startup timing: %v\n", err)
		return nil
	}
	s.OnLevel(func(state LevelState) {
		if !privacy.Level(state.Level).AtLeast(privacy.LevelLocal) {
			join.Discard()
		}
	})
	if at, ok := perf.First(perf.MainEntry); ok {
		join.Observe(startup.RuntimeReady, at)
	}
	s.mu.Lock()
	s.startup = join
	s.mu.Unlock()
	return join
}

// startupJoin is the join StartStartup started, or nil.
func (s *Service) startupJoin() *startup.Join {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.startup
}
