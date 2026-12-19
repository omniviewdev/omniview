package telemetry

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
)

// cohortState is what the service keeps for the profiling cohort (profiling.go).
type cohortState struct {
	// wrapped is whether the global tracer provider is wrapped to label profiler samples with span names.
	wrapped bool

	mu        sync.Mutex
	listeners []func(bool)
	published bool
	started   bool
	timer     *time.Timer
	closed    bool

	identMu sync.Mutex
	dir     string
	store   *identity.Store
}

// Identity returns the identity store of the telemetry root (install id, consent), opened once for the
// whole host: one store means one cached state, so no writer undoes another's. It fails when the service has
// no hub directory or the directory cannot be created.
func (s *Service) Identity() (*identity.Store, error) {
	s.cohort.identMu.Lock()
	defer s.cohort.identMu.Unlock()
	if s.cohort.store != nil {
		return s.cohort.store, nil
	}
	if s.cohort.dir == "" {
		return nil, errNoConsentStore
	}
	st, err := identity.Open(s.cohort.dir, identity.Options{Now: nil})
	if err != nil {
		return nil, err
	}
	s.cohort.store = st
	return st, nil
}

// inCohort reports whether this install is in the profiling cohort in the current week. An install with no
// id is not.
func (s *Service) inCohort(at time.Time) bool {
	st, err := s.Identity()
	if err != nil {
		return false
	}
	id, err := st.InstallID()
	return err == nil && InCohort(id, at)
}

// profilingOn reports whether the host's profiler should run under cfg: the settings and the machine policy allow
// profiling, the level uploads (all) to a Pyroscope endpoint, and the install is in this week's cohort. A
// development build profiles always, to its local lab. The install id is read only once the level uploads.
func (s *Service) profilingOn(cfg Config) bool {
	if !cfg.Exporting() || !cfg.Profiling || cfg.PyroscopeEndpoint == "" {
		return false
	}
	return s.isDev || s.inCohort(time.Now())
}

// ProfilingOn reports whether the host profiles itself now, as a member of the cohort.
func (s *Service) ProfilingOn() bool { return s.profilingOn(s.Config()) }

// OnProfilingCohort calls fn with whether the host profiles itself now, and again each time that
// changes after an ApplyConfig or a new week's draw. fn must not block.
func (s *Service) OnProfilingCohort(fn func(bool)) {
	on := s.ProfilingOn()
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	s.cohort.listeners = append(s.cohort.listeners, fn)
	if !s.cohort.started {
		s.cohort.published, s.cohort.started = on, true
	}
	fn(s.cohort.published)
}

// publishCohort tells the listeners when the cohort state changed. It runs outside the service's lock.
func (s *Service) publishCohort() {
	on := s.ProfilingOn()
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	if !s.cohort.started || on == s.cohort.published {
		return
	}
	s.cohort.published = on
	for _, fn := range s.cohort.listeners {
		fn(on)
	}
}

// scheduleCohortDraw sets a timer for the start of the next ISO week, when the cohort is drawn again: the
// profiler then starts or stops with no change in the settings. Callers hold s.mu.
func (s *Service) scheduleCohortDraw() {
	if s.isDev {
		return
	}
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	if s.cohort.closed {
		return
	}
	now := time.Now()
	s.cohort.timer = time.AfterFunc(time.Until(nextCohortWeek(now))+time.Second, func() {
		// The settings are the same; the draw is not.
		_ = s.ApplyConfig(context.Background(), s.Config())
		s.mu.Lock()
		s.scheduleCohortDraw()
		s.mu.Unlock()
	})
}

// stopCohortDraw stops the weekly draw for good.
func (s *Service) stopCohortDraw() {
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	s.cohort.closed = true
	if s.cohort.timer != nil {
		s.cohort.timer.Stop()
	}
}
