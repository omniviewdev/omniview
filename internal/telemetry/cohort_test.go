package telemetry

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func members(week time.Time, n int) map[string]bool {
	out := map[string]bool{}
	for i := range n {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		if InCohort(id, week) {
			out[id] = true
		}
	}
	return out
}

func TestCohortIsStableWithinAWeekAndDrawnAgainTheNext(t *testing.T) {
	const installs = 20000
	monday := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	sunday := time.Date(2026, 3, 8, 23, 59, 59, 0, time.UTC)
	nextMonday := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)
	week := members(monday, installs)

	// Membership holds from the first second of the ISO week to the last, in any zone.
	require.Equal(t, week, members(sunday, installs))
	require.Equal(t, week, members(sunday.In(time.FixedZone("far east", 14*3600)), installs))
	require.Equal(t, week, members(monday.Add(3*24*time.Hour), installs))

	// About 2 % are in. The bounds are about 6 standard deviations wide.
	require.InDelta(t, CohortRate*installs, len(week), 6*20)

	// The next week is a new draw: not the same set, and a member of one is not more likely a member of the other.
	next := members(nextMonday, installs)
	require.NotEqual(t, week, next)
	both := 0
	for id := range week {
		if next[id] {
			both++
		}
	}
	require.Less(t, both, len(week)/4, "two weeks drew %d of %d installs again", both, len(week))
}

func TestCohortNeedsAnInstallID(t *testing.T) {
	require.False(t, InCohort("", time.Now()))
}

func TestNextCohortWeekIsTheNextMondayInUTC(t *testing.T) {
	for _, tc := range []struct{ at, want time.Time }{
		{time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 3, 8, 23, 59, 59, 0, time.UTC), time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 3, 8, 23, 0, 0, 0, time.FixedZone("west", -5*3600)), time.Date(2026, 3, 16, 0, 0, 0, 0, time.UTC)}, // Monday 04:00 in UTC
	} {
		require.Equal(t, tc.want, nextCohortWeek(tc.at), tc.at.String())
		require.NotEqual(t, cohortWeek(tc.at), cohortWeek(nextCohortWeek(tc.at)))
	}
}

// profilingServiceFor returns a service with a hub directory and a Pyroscope endpoint, at the given consent level.
func profilingServiceFor(t *testing.T, level privacy.Level) (*Service, Config, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig(false)
	cfg.UserLevel, cfg.Profiling, cfg.PyroscopeEndpoint = level, true, "pyroscope.test:4040"
	s := New(cfg, "test", "", "", false, t.TempDir())
	s.SetHubDir(dir)
	return s, cfg, filepath.Join(dir, "state.json")
}

func TestCohortProfilingNeedsLevelAllAndCreatesNoIdentityBelow(t *testing.T) {
	for _, level := range []privacy.Level{privacy.LevelOff, privacy.LevelLocal, privacy.LevelCrash, privacy.LevelError} {
		s, cfg, state := profilingServiceFor(t, level)
		require.False(t, s.profilingOn(cfg), level)
		_, err := os.Stat(state)
		require.ErrorIs(t, err, os.ErrNotExist, "level %s read or made the install id", level)
	}
}

func TestCohortProfilingAtLevelAllFollowsTheDraw(t *testing.T) {
	s, cfg, _ := profilingServiceFor(t, privacy.LevelAll)
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	s.cohort.now = func() time.Time { return at }
	st, err := s.Identity()
	require.NoError(t, err)
	// A new record says local; the draw records all, which retires an id made before. Record all first.
	_, err = st.SetLevel(privacy.LevelAll, identity.SourceUser)
	require.NoError(t, err)
	id, err := st.InstallID()
	require.NoError(t, err)
	require.Equal(t, InCohort(id, at), s.profilingOn(cfg))

	// Settings and policy keep the last word.
	off := cfg
	off.Profiling = false
	require.False(t, s.profilingOn(off))
	noEndpoint := cfg
	noEndpoint.PyroscopeEndpoint = ""
	require.False(t, s.profilingOn(noEndpoint), "a build with no endpoint has nowhere to send profiles")
	policy := cfg.WithInputs(LevelInputs{Policy: &Policy{Profiling: false, AllowReportUpload: true, ConsentPrompt: true}})
	require.False(t, s.profilingOn(policy))
}

func TestCohortProfilerSettings(t *testing.T) {
	c := profilingConfig("v", "pyroscope.test:4040", "", true)
	require.True(t, c.DisableGCRuns)
	require.Equal(t, 60*time.Second, c.UploadRate)
	require.Len(t, c.ProfileTypes, 3)
	require.False(t, profilingConfig("v", "pyroscope.test:4040", "", false).DisableGCRuns)
}

// The draw records the effective level before it reads the install id, so the level that the consent flow records
// next does not retire the id the draw was made with.
func TestCohortDrawDoesNotLeaveAnIdThatTheNextLevelRecordRetires(t *testing.T) {
	s, cfg, _ := profilingServiceFor(t, privacy.LevelAll)
	_ = s.profilingOn(cfg)
	st, err := s.Identity()
	require.NoError(t, err)
	before, err := st.InstallID()
	require.NoError(t, err)
	retired, err := st.SetLevel(privacy.LevelAll, identity.SourceUser)
	require.NoError(t, err)
	require.False(t, retired)
	after, err := st.InstallID()
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// A development build profiles itself but is no cohort member, so its plugins are not told to profile.
func TestDevBuildIsNoCohortMember(t *testing.T) {
	cfg := DefaultConfig(true)
	cfg.UserLevel = privacy.LevelAll
	s := New(cfg, "test", "", "", true, t.TempDir())
	require.True(t, s.profilingOn(cfg))
	require.False(t, s.cohortMember())
}

func TestNextCohortCheckIsTheBoundaryWhenItIsNearer(t *testing.T) {
	monday := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	require.Equal(t, cohortCheckEvery, nextCohortCheck(monday.Add(24*time.Hour)), "far from the boundary, the bound")
	near := monday.AddDate(0, 0, 7).Add(-10 * time.Minute)
	require.Equal(t, 10*time.Minute+time.Second, nextCohortCheck(near), "the boundary, not an hour later")
}
