package telemetry

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	otelpyroscope "github.com/grafana/otel-profiling-go"
	"github.com/grafana/pyroscope-go"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Continuous profiling of the host (plan 06 section 2.5, mode cohort). An install is in the cohort for the ISO
// week when HMAC(install id, week) falls in the lowest 2 % of the range, so membership holds for a week and
// changes the next. The install id never leaves the machine: only the profiles of a member do, and only at level
// all, through the Pyroscope endpoint the settings or the build name (a release build names none).
const (
	// CohortRate is the share of installs in the profiling cohort in any one week.
	CohortRate = 0.02
	// cohortKind separates the cohort's HMAC from every other ref made with the same key.
	cohortKind = "profiling.cohort"
	// cohortUploadRate is how often a cohort member pushes its profiles.
	cohortUploadRate = 60 * time.Second
	daysInWeek       = 7
)

// cohortThreshold is the largest ref value (64 bits) of a member.
var cohortThreshold = uint64(math.Floor(CohortRate * float64(math.MaxUint64))) //nolint:gochecknoglobals // a constant

// cohortWeek names the ISO week of at, in UTC.
func cohortWeek(at time.Time) string {
	year, week := at.UTC().ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
}

// nextCohortWeek is the start of the ISO week after the one of at: when membership is drawn again.
func nextCohortWeek(at time.Time) time.Time {
	at = at.UTC()
	daysSinceMonday := (int(at.Weekday()) + daysInWeek - 1) % daysInWeek
	monday := time.Date(at.Year(), at.Month(), at.Day()-daysSinceMonday, 0, 0, 0, 0, time.UTC)
	return monday.AddDate(0, 0, daysInWeek)
}

// InCohort reports whether the install is in the profiling cohort in the ISO week of at. The draw is a
// pseudonym of the week, keyed by the install id (privacy.Pseudonymizer: HMAC-SHA-256, 64 bits), so it is
// the same for the whole week, independent between weeks, and cannot be turned back into the install id.
func InCohort(installID string, at time.Time) bool {
	if installID == "" {
		return false
	}
	key := sha256.Sum256([]byte(installID))
	p, err := privacy.NewPseudonymizer(key[:])
	if err != nil {
		return false
	}
	draw, err := strconv.ParseUint(p.RefKind(cohortKind, cohortWeek(at)), 16, 64)
	return err == nil && draw < cohortThreshold
}

// profilingConfig builds a Pyroscope configuration for the given version and endpoint. A cohort member
// profiles cpu, alloc_space and goroutines with no forced GCs, and pushes once a minute.
func profilingConfig(version, endpoint, clientID string, cohort bool) pyroscope.Config {
	addr := endpoint
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	tags := map[string]string{"version": version}
	if clientID != "" {
		tags["omniview_client_id"] = clientID
	}
	cfg := pyroscope.Config{
		ApplicationName: "omniview",
		ServerAddress:   addr,
		Tags:            tags,
		ProfileTypes: []pyroscope.ProfileType{
			pyroscope.ProfileCPU,
			pyroscope.ProfileAllocSpace,
			pyroscope.ProfileGoroutines,
		},
	}
	if cohort {
		cfg.DisableGCRuns = true
		cfg.UploadRate = cohortUploadRate
	}
	return cfg
}

// startProfiling starts the Pyroscope profiler with the given version and endpoint.
func startProfiling(version, endpoint, clientID string, cohort bool) (*pyroscope.Profiler, error) {
	return pyroscope.Start(profilingConfig(version, endpoint, clientID, cohort))
}

// profilingTracerProvider wraps tp so that the profiler labels samples with the name of the root span
// they ran in. A cohort member labels no span id: a span id names one trace, and the profile of a member
// is matched to a trace by span name and time range. A development build keeps the span id, which the
// local lab opens traces by.
func profilingTracerProvider(tp trace.TracerProvider, dev bool) trace.TracerProvider {
	if dev {
		return otelpyroscope.NewTracerProvider(tp)
	}
	return otelpyroscope.NewTracerProvider(tp, otelpyroscope.WithSpanIDLabelScope(otelpyroscope.ScopeNone))
}
