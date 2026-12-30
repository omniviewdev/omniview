package telemetry

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// cohortState is what the service keeps for the profiling cohort (profiling.go).
type cohortState struct {
	// wrapped is whether the global tracer provider is wrapped to label profiler samples with span names.
	wrapped bool

	// mu orders the publications of the cohort state; the state is read under it. It is taken before the service's
	// lock, never after.
	mu        sync.Mutex
	listeners []func(bool)
	published bool
	started   bool

	// drawMu guards the weekly draw's worker. It is a lock of its own because Init starts the worker while it holds
	// the service's lock.
	drawMu sync.Mutex
	stop   chan struct{} // closed to end the weekly draw
	closed bool
	// now is the clock of the draw; nil is time.Now.
	now func() time.Time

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
func (s *Service) inCohort(cfg Config, at time.Time) bool {
	st, err := s.Identity()
	if err != nil {
		return false
	}
	// The effective level goes into the identity record first, as the crash upload does: a level that moves
	// from local to all later would retire an id made while the record still said local.
	state := cfg.Level()
	if _, err = st.SetLevel(privacy.Level(state.Level), identitySource(state.Source)); err != nil {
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
	return s.isDev || s.inCohort(cfg, s.cohortNow())
}

func (s *Service) cohortNow() time.Time {
	if s.cohort.now != nil {
		return s.cohort.now()
	}
	return time.Now()
}

// identitySource maps what decided the effective level to the identity record's name for it.
func identitySource(source string) identity.LevelSource {
	switch source {
	case LevelSourcePolicy:
		return identity.SourcePolicy
	case LevelSourceEnv:
		return identity.SourceEnv
	case LevelSourceRemote:
		return identity.SourceRemote
	default:
		return identity.SourceUser
	}
}

// cohortMember reports whether the host is in the profiling cohort now. A development build profiles always,
// to its local lab, but it is no member: its plugins are not told to profile.
func (s *Service) cohortMember() bool { return !s.isDev && s.profilingOn(s.Config()) }

// OnProfilingCohort calls fn with whether the host is a member of the profiling cohort now, and again each
// time that changes after an ApplyConfig or a new week's draw. fn must not block.
func (s *Service) OnProfilingCohort(fn func(bool)) {
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	on := s.cohortMember()
	s.cohort.listeners = append(s.cohort.listeners, fn)
	if !s.cohort.started {
		s.cohort.published, s.cohort.started = on, true
	}
	fn(s.cohort.published)
}

// publishCohort tells the listeners when the cohort state changed. It runs outside the service's lock.
func (s *Service) publishCohort() {
	s.cohort.mu.Lock()
	defer s.cohort.mu.Unlock()
	on := s.cohortMember()
	if !s.cohort.started || on == s.cohort.published {
		return
	}
	s.cohort.published = on
	for _, fn := range s.cohort.listeners {
		fn(on)
	}
}

// cohortCheckEvery bounds the time between two looks at the wall clock. A monotonic timer would not count the time a
// laptop sleeps and would miss the week boundary by days, so the worker looks again at least this often.
const cohortCheckEvery = time.Hour

// nextCohortCheck is when the draw looks at the clock next: at the week boundary if that comes before the bound.
func nextCohortCheck(now time.Time) time.Duration {
	return min(cohortCheckEvery, nextCohortWeek(now).Sub(now)+time.Second)
}

// startCohortDraw draws the cohort again when the ISO week changes: the profiler then starts or stops with
// no change in the settings. A development build has no cohort.
func (s *Service) startCohortDraw() {
	if s.isDev {
		return
	}
	s.cohort.drawMu.Lock()
	defer s.cohort.drawMu.Unlock()
	if s.cohort.closed || s.cohort.stop != nil {
		return
	}
	stop := make(chan struct{})
	s.cohort.stop = stop
	go func() {
		week := cohortWeek(time.Now())
		for {
			t := time.NewTimer(nextCohortCheck(time.Now()))
			select {
			case <-stop:
				t.Stop()
				return
			case <-t.C:
				if now := cohortWeek(time.Now()); now != week {
					week = now
					_ = s.reapplyConfig(context.Background())
				}
			}
		}
	}()
}

// stopCohortDraw stops the weekly draw for good.
func (s *Service) stopCohortDraw() {
	s.cohort.drawMu.Lock()
	defer s.cohort.drawMu.Unlock()
	s.cohort.closed = true
	if s.cohort.stop != nil {
		close(s.cohort.stop)
		s.cohort.stop = nil
	}
}
