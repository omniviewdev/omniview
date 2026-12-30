package bundle

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/require"
)

func fixtureCapture() *Capture {
	return &Capture{
		ID: "ovc_fixture", Mode: CaptureRecord, TakenAt: time.Now().UTC(), Window: 10 * time.Second,
		Profiles: []CaptureFile{{Name: "host-cpu", Data: fixtureProfileBytes()}},
		Flight: []CaptureFile{
			{Name: "flight-retro", Data: []byte("trace bytes with no local text")},
			{Name: "flight-record", Data: []byte("trace bytes of " + strings.ToUpper(homeCanary) + "/go/src/x.go")},
		},
		ProfileNotes: []string{"plugin kubernetes: the plugin's profiler is not running"},
	}
}

// fixtureProfileBytes is a CPU profile of one function in a file under the canary home folder.
func fixtureProfileBytes() []byte {
	fn := &profile.Function{ID: 1, Name: "main.spin", SystemName: "main.spin", Filename: homeCanary + "/go/src/spin.go"}
	loc := &profile.Location{ID: 1, Line: []profile.Line{{Function: fn, Line: 3}}}
	m := &profile.Mapping{ID: 1, File: homeCanary + "/bin/omniview", BuildID: "abc", HasFunctions: true}
	loc.Mapping = m
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		Sample: []*profile.Sample{{Location: []*profile.Location{loc}, Value: []int64{7, 70_000_000},
			Label: map[string][]string{"ctx": {ctxCanary}}}},
		Mapping: []*profile.Mapping{m}, Location: []*profile.Location{loc}, Function: []*profile.Function{fn},
		PeriodType: &profile.ValueType{Type: "cpu", Unit: "nanoseconds"}, Period: 10_000_000,
	}
	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func TestCaptureItemsAreRedactedAndTraceUnsafeFilesLeftOut(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	opts.Category, opts.Include = CategorySlow, []ItemID{ItemPerf, ItemProfiles, ItemFlight}
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)

	profiles := b.Item(ItemProfiles)
	require.Len(t, profiles.Files, 1)
	require.Equal(t, "profiles/host-cpu.pb.gz", profiles.Files[0].Name)
	p, err := profile.ParseData(profiles.Files[0].Data)
	require.NoError(t, err, "a redacted profile stays a profile")
	require.Equal(t, "main.spin", p.Function[0].Name)
	require.Equal(t, "/home/<user>/go/src/spin.go", p.Function[0].Filename)
	require.Equal(t, "<redacted>", p.Sample[0].Label["ctx"][0])
	require.EqualValues(t, 70_000_000, p.Sample[0].Value[1], "values stay as taken")
	require.Contains(t, profiles.Note, "profiler is not running")

	flight := b.Item(ItemFlight)
	require.Len(t, flight.Files, 1, "the trace that holds the home folder is left out, in any letter case")
	require.Equal(t, "flight/flight-retro.trace", flight.Files[0].Name)
	require.Contains(t, flight.Note, "flight-record left out")

	perf := b.Item(ItemPerf)
	require.Len(t, perf.Files, 1)
	require.Equal(t, "perf.jsonl", perf.Files[0].Name)
	require.Contains(t, string(perf.Files[0].Data), "omniview.ui.frame.duration")
	require.NotContains(t, string(perf.Files[0].Data), "omniview.span.duration", "only the performance series")
	require.NotContains(t, string(perf.Files[0].Data), nsCanary)
}

func TestCaptureItemsWithoutACaptureSaySo(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	opts.Capture, opts.Include = nil, []ItemID{ItemProfiles, ItemFlight}
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	for _, id := range []ItemID{ItemProfiles, ItemFlight} {
		require.Empty(t, b.Item(id).Files)
		require.Equal(t, "no slowness capture was taken", b.Item(id).Note)
	}
	require.Nil(t, b.Manifest().Capture)
}

func TestPerfSeriesFollowTheFifteenMinuteWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	opts.Include = []ItemID{ItemPerf}
	opts.Since = time.Minute // the frame series is 3 minutes old
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	require.Empty(t, b.Item(ItemPerf).Files)
	require.Equal(t, now.Add(-time.Minute), b.Item(ItemPerf).Since)

	opts.Since = 0
	b, err = Build(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, now.Add(-WindowPerf), b.Item(ItemPerf).Since)
	require.NotEmpty(t, b.Item(ItemPerf).Files)
}
