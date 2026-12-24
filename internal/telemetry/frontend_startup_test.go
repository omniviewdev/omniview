package telemetry

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// startupRecord is the page's startup record with its time origin at originMs.
func startupRecord(originMs float64, marks map[string]any) map[string]any {
	return map[string]any{"kind": "startup", "name": "app.startup", "timeOriginMs": originMs, "marks": marks}
}

func pageMarks(main, commit, interactive float64) map[string]any {
	return map[string]any{"js.main.start": main, "js.first.commit": commit, "ui_interactive": interactive}
}

// startupService is a hub service whose startup join waits for runtime_ready and ui_interactive,
// with runtime_ready already in.
func startupService(t *testing.T, level privacy.Level) (*Service, *startup.Join) {
	t.Helper()
	svc, _ := startHubService(t, Config{UserLevel: level})
	join := svc.StartStartup(startup.RuntimeReady, startup.UIInteractive)
	require.NotNil(t, join)
	t.Cleanup(join.Close)
	join.Observe(startup.RuntimeReady, time.Now().Add(-2*time.Second))
	return svc, join
}

// sinceLaunch is now less ago, in epoch milliseconds, once the join's launch began at least ago
// before now: it waits, if the test process is younger than that, so that a page origin ago in
// the past lies inside the launch.
func sinceLaunch(t *testing.T, join *startup.Join, ago time.Duration) float64 {
	t.Helper()
	launch := join.Origin()
	require.False(t, launch.IsZero(), "the join has an origin")
	if wait := time.Until(launch.Add(ago)); wait > 0 {
		time.Sleep(wait)
	}
	return math.Floor(nowMs()) - float64(ago/time.Millisecond)
}

func TestIngestFrontendStartupJoinsTheHostStartup(t *testing.T) {
	svc, join := startupService(t, privacy.LevelLocal)
	origin := sinceLaunch(t, join, 1500*time.Millisecond)
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, startupRecord(origin, pageMarks(12.5, 240, 980.25)))))

	reached := join.Reached()
	require.Contains(t, reached, startup.UIInteractive, "ui_interactive reaches the join")
	assert.Equal(t, time.UnixMicro(int64((origin+980.25)*1000)), reached[startup.UIInteractive],
		"the mark is the page's time origin plus its offset, on the wall clock")
	select {
	case <-join.Done():
	default:
		t.Fatal("the join did not finish with every expected phase in")
	}
	assert.Empty(t, svc.Hub().Status().Rejected)

	// The app.startup trace, with the page's marks as its events, is in the local store.
	require.NoError(t, svc.Hub().Flush(context.Background()))
	roots, err := svc.Hub().Store().Spans(context.Background(), store.SpanQuery{Name: telemetrykeys.SpanAppStartup, Full: true})
	require.NoError(t, err)
	require.Len(t, roots, 1)
	events := map[string]uint64{}
	for _, e := range roots[0].Span.GetEvents() {
		events[e.GetName()] = e.GetTimeUnixNano()
	}
	assert.Equal(t, uint64(time.UnixMilli(int64(origin)).UnixNano()), events[pageMarkNavigationStart])
	assert.Equal(t, uint64(time.UnixMicro(int64((origin+12.5)*1000)).UnixNano()), events[pageMarkMainStart])
	assert.Equal(t, uint64(time.UnixMicro(int64((origin+240)*1000)).UnixNano()), events[pageMarkFirstCommit])
}

func TestIngestFrontendStartupKeepsTheFirstRecord(t *testing.T) {
	svc, join := startupService(t, privacy.LevelLocal)
	binding := NewTelemetryBinding(svc)
	origin := sinceLaunch(t, join, 3000*time.Millisecond)
	first := startupRecord(origin, map[string]any{"ui_interactive": 500.0})
	second := startupRecord(origin, map[string]any{"ui_interactive": 900.0})
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, first, second)))
	assert.Equal(t, uint64(1), svc.Hub().Status().Rejected[rejectRecord], "one startup record counts per envelope")
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, second)))
	assert.Equal(t, time.UnixMicro(int64((origin+500)*1000)), join.Reached()[startup.UIInteractive],
		"a later window's record changes nothing")
}

func TestIngestFrontendStartupRejectsGarbage(t *testing.T) {
	now := math.Floor(nowMs())
	origin := now - 2000
	cases := []struct {
		name   string
		record map[string]any
		reason string
	}{
		{"another name", with(startupRecord(origin, pageMarks(1, 2, 3)), "name", "frontend.startup"), rejectUndeclared},
		{"no marks", startupRecord(origin, map[string]any{}), rejectRecord},
		{"no ui_interactive", startupRecord(origin, map[string]any{"js.main.start": 1.0}), rejectRecord},
		{"an unknown mark", startupRecord(origin, map[string]any{"ui_interactive": 3.0, "js.other": 1.0}), rejectRecord},
		{"attributes", with(startupRecord(origin, pageMarks(1, 2, 3)), "attrs", map[string]any{"operation": "get"}), rejectRecord},
		{"local fields", with(startupRecord(origin, pageMarks(1, 2, 3)), "local", map[string]any{"resource_type": "x"}), rejectRecord},
		{"a mark that is not a number", startupRecord(origin, map[string]any{"ui_interactive": "soon"}), rejectRecord},
		{"a negative mark", startupRecord(origin, pageMarks(-1, 2, 3)), rejectTime},
		{"a mark too far from the origin", startupRecord(now-11*60*1000, map[string]any{"ui_interactive": 11 * 60 * 1000.0}), rejectTime},
		{"marks out of order", startupRecord(origin, pageMarks(5, 2, 3)), rejectTime},
		{"a commit after ui_interactive", startupRecord(origin, pageMarks(1, 4, 3)), rejectTime},
		{"an origin before 2000", startupRecord(1000, pageMarks(1, 2, 3)), rejectTime},
		{"an origin in the future", startupRecord(now+time.Hour.Seconds()*1000, pageMarks(1, 2, 3)), rejectTime},
		{"an origin two days old", startupRecord(now-48*time.Hour.Seconds()*1000, pageMarks(1, 2, 3)), rejectTime},
		{"no origin", with(startupRecord(origin, pageMarks(1, 2, 3)), "timeOriginMs", nil), rejectTime},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, join := startupService(t, privacy.LevelLocal)
			require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, tc.record)))
			assert.Equal(t, uint64(1), svc.Hub().Status().Rejected[tc.reason], "rejects: %v", svc.Hub().Status().Rejected)
			assert.NotContains(t, join.Reached(), startup.UIInteractive)
		})
	}
}

// TestIngestFrontendStartupStaysInsideTheLaunch: a page cannot place its startup before the
// process existed or its ui_interactive after now, which would record a bogus duration, finish
// the join at once, arm the stall recorder early and, with OMNIVIEW_STARTUP_EXIT=1, quit.
func TestIngestFrontendStartupStaysInsideTheLaunch(t *testing.T) {
	cases := []struct {
		name   string
		record func(launchMs, nowMs float64) map[string]any
		reason string // "" when the record is accepted
	}{
		{"a navigation start before the process", func(launchMs, _ float64) map[string]any {
			return startupRecord(launchMs-5000, pageMarks(1, 2, 3))
		}, rejectTime},
		{"an origin 23 hours ago", func(_, nowMs float64) map[string]any {
			return startupRecord(nowMs-23*time.Hour.Seconds()*1000, map[string]any{"ui_interactive": 3.0})
		}, rejectTime},
		{"ui_interactive 4 minutes ahead", func(_, nowMs float64) map[string]any {
			return startupRecord(nowMs-1000, map[string]any{"ui_interactive": 1000 + 4*60*1000.0})
		}, rejectTime},
		{"an origin 4 minutes ahead", func(_, nowMs float64) map[string]any {
			return startupRecord(nowMs+4*60*1000, map[string]any{"ui_interactive": 3.0})
		}, rejectTime},
		{"clocks apart by less than the slack", func(launchMs, nowMs float64) map[string]any {
			return startupRecord(launchMs-500, map[string]any{"ui_interactive": nowMs + 500 - (launchMs - 500)})
		}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, join := startupService(t, privacy.LevelLocal)
			now := sinceLaunch(t, join, 0)
			launch := float64(join.Origin().UnixMicro()) / 1000
			require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, tc.record(launch, now))))
			if tc.reason == "" {
				assert.Empty(t, svc.Hub().Status().Rejected)
				assert.Contains(t, join.Reached(), startup.UIInteractive)
				return
			}
			assert.Equal(t, uint64(1), svc.Hub().Status().Rejected[tc.reason], "rejects: %v", svc.Hub().Status().Rejected)
			assert.NotContains(t, join.Reached(), startup.UIInteractive)
			select {
			case <-join.Done():
				t.Fatal("a rejected record finished the join")
			case <-join.Reaching(startup.UIInteractive):
				t.Fatal("a rejected record signalled ui_interactive")
			default:
			}
		})
	}
}

// TestIngestFrontendStartupBoundByRuntimeReady: with no process start, the join times the launch
// from runtime_ready, and that mark bounds the page's navigation start.
func TestIngestFrontendStartupBoundByRuntimeReady(t *testing.T) {
	for _, tc := range []struct {
		name      string
		beforeMs  float64 // the page's origin, milliseconds before runtime_ready
		wantInUI  bool
		rejectsAt uint64
	}{
		{"an origin well before runtime_ready", 5000, false, 1},
		{"an origin after runtime_ready", -500, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
			join, err := startup.New(startup.Options{
				Kind: telemetrykeys.StartupKindNormal, Expect: []startup.Phase{startup.RuntimeReady, startup.UIInteractive},
			})
			require.NoError(t, err)
			t.Cleanup(join.Close)
			ready := time.Now().Add(-2 * time.Second)
			join.Observe(startup.RuntimeReady, ready)
			require.Equal(t, ready, join.Origin(), "runtime_ready is the origin")
			svc.mu.Lock()
			svc.startup = join
			svc.mu.Unlock()

			origin := float64(ready.UnixMilli()) - tc.beforeMs
			require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, startupRecord(origin, pageMarks(1, 2, 3)))))
			assert.Equal(t, tc.rejectsAt, svc.Hub().Status().Rejected[rejectTime])
			_, inUI := join.Reached()[startup.UIInteractive]
			assert.Equal(t, tc.wantInUI, inUI)
		})
	}
}

// At level off no join runs, and a join whose level drops to off is discarded: the page's record
// reaches neither.
func TestIngestFrontendStartupDoesNothingAtOff(t *testing.T) {
	off, _ := startHubService(t, Config{UserLevel: privacy.LevelOff})
	require.Nil(t, off.StartStartup(startup.RuntimeReady, startup.UIInteractive))
	require.NoError(t, NewTelemetryBinding(off).IngestFrontend(envelope(t, 0, startupRecord(math.Floor(nowMs())-1000, pageMarks(1, 2, 3)))))

	svc, join := startupService(t, privacy.LevelLocal)
	require.NoError(t, svc.ApplyConfig(context.Background(), Config{UserLevel: privacy.LevelOff}))
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, startupRecord(math.Floor(nowMs())-1000, pageMarks(1, 2, 3)))))
	assert.NotContains(t, join.Reached(), startup.UIInteractive)
	select {
	case <-join.Reaching(startup.UIInteractive):
	default:
		t.Fatal("a discarded join's ui_interactive channel is open")
	}
}

func TestIngestFrontendStartupWithoutAJoin(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, startupRecord(math.Floor(nowMs())-1000, pageMarks(1, 2, 3)))))
	assert.Empty(t, svc.Hub().Status().Rejected, "a valid record is accepted even when no join runs")
}
