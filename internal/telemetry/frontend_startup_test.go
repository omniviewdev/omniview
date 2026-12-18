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

func TestIngestFrontendStartupJoinsTheHostStartup(t *testing.T) {
	svc, join := startupService(t, privacy.LevelLocal)
	origin := math.Floor(nowMs()) - 1500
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
	origin := math.Floor(nowMs()) - 3000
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
