package capture

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// spinBusy is the injected slow work: it burns CPU on the calling goroutine until d has passed.
//
//go:noinline
func spinBusy(d time.Duration) uint64 {
	var x uint64 = 1
	for end := time.Now().Add(d); time.Now().Before(end); {
		for i := 0; i < 200_000; i++ {
			x = x*6364136223846793005 + 1442695040888963407
		}
	}
	return x
}

// spinSink keeps the compiler from dropping the spin.
//
//nolint:gochecknoglobals // A sink that the test writes and nothing reads.
var spinSink uint64

// topFunctions returns the n functions with the most CPU time of their own in p.
func topFunctions(t *testing.T, p *profile.Profile, n int) []string {
	t.Helper()
	idx := -1
	for i, st := range p.SampleType {
		if st.Type == "cpu" {
			idx = i
		}
	}
	require.GreaterOrEqual(t, idx, 0, "a CPU profile has a cpu sample type")
	flat := map[string]int64{}
	for _, s := range p.Sample {
		if len(s.Location) == 0 || len(s.Location[0].Line) == 0 {
			continue
		}
		// The first line of the first location is the innermost function, inlined or not.
		flat[s.Location[0].Line[0].Function.Name] += s.Value[idx]
	}
	names := make([]string, 0, len(flat))
	for name := range flat {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return flat[names[i]] > flat[names[j]] })
	return names[:min(n, len(names))]
}

// TestSlowInteractionIsInTheBundle is the acceptance test of Report slowness: a slow interaction
// runs while the window records, and the bundle's CPU profile names the slow function among its
// top five, its flight trace is there, and its trace ids open the slow trace in the local store.
func TestSlowInteractionIsInTheBundle(t *testing.T) {
	if testing.Short() {
		t.Skip("records a real CPU profile for a few seconds")
	}
	ctx := context.Background()
	state := t.TempDir()
	tel := filepath.Join(state, "telemetry")
	h, err := hub.New(ctx, hub.Options{Dir: tel, Resource: resource.Empty(), Interval: time.Hour})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(ctx) })

	mon, err := stall.New(stall.Options{Tracer: h.TracerProvider(), FlightDir: filepath.Join(tel, "flight"), Visible: true})
	require.NoError(t, err)
	t.Cleanup(mon.Close)
	mon.SetLevel(privacy.LevelLocal)
	require.NoError(t, mon.Arm())

	svc := New(Options{Flight: mon, Tracer: h.TracerProvider(), Window: 2500 * time.Millisecond})
	t.Cleanup(svc.Close)

	// "It was slow just now": the press takes the retro files.
	retro, err := svc.Retro(ctx)
	require.NoError(t, err)
	require.Contains(t, retro.Files, "flight/flight-retro", "notes: %v", retro.Notes)

	// "Record": the person repeats the slow interaction while the window runs.
	_, err = svc.StartRecord(ctx, "")
	require.NoError(t, err)
	_, span := h.TracerProvider().Tracer("acceptance").Start(ctx, telemetrykeys.SpanUIInteraction)
	spinSink = spinBusy(1500 * time.Millisecond)
	span.End()
	waitDone(t, svc)
	require.NoError(t, h.Flush(ctx))

	// The bundle, as the report window builds it for a slow report. Local identity is fixed, so the
	// flight trace (which holds this machine's source paths) is not left out as local text.
	b, err := bundle.Build(ctx, bundle.Options{
		StateDir: state, Category: bundle.CategorySlow, Capture: svc.Capture(), SlowThreshold: time.Second,
		Identity: &bundle.LocalIdentity{UserName: "nobody-q7", HomeDir: "/nonexistent-q7", HostName: "nohost-q7"},
	})
	require.NoError(t, err)

	cpu := fileOf(t, b, bundle.ItemProfiles, "profiles/host-cpu.pb.gz")
	p, err := profile.ParseData(cpu)
	require.NoError(t, err)
	top := topFunctions(t, p, 5)
	require.NotEmpty(t, top)
	require.Contains(t, strings.Join(top, "\n"), "spinBusy", "top five by own CPU time: %v", top)
	fileOf(t, b, bundle.ItemProfiles, "profiles/host-mutex.pb.gz")
	fileOf(t, b, bundle.ItemProfiles, "profiles/host-allocs.pb.gz")
	fileOf(t, b, bundle.ItemFlight, "flight/flight-retro.trace")
	fileOf(t, b, bundle.ItemFlight, "flight/flight-record.trace")

	// The trace ids in the manifest resolve in the local store.
	require.NotEmpty(t, b.TraceIDs, "traces item: %s", b.Item(bundle.ItemTraces).Note)
	for _, id := range b.TraceIDs {
		spans, traceErr := h.Store().Trace(ctx, id)
		require.NoError(t, traceErr)
		require.NotEmpty(t, spans, "trace %s", id)
	}
	require.Equal(t, b.TraceIDs, b.Manifest().TraceIDs)
	require.Equal(t, b.SessionID, b.Manifest().SessionID)

	// report.created ties the report id to the session and the traces, in the same store.
	svc.ReportCreated(ctx, b)
	require.NoError(t, h.Flush(ctx))
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	require.Contains(t, zipNames(t, buf.Bytes()), "profiles/host-cpu.pb.gz")
	created := reportCreated(t, h, b.ReportID)
	require.Equal(t, b.SessionID, created[string(telemetrykeys.AttrSessionID)])
	require.Equal(t, strings.Join(b.TraceIDs, ","), created[string(telemetrykeys.AttrReportTraceIds)])
	require.Equal(t, telemetrykeys.ReportModeRecord, created[string(telemetrykeys.AttrReportMode)])
}

func fileOf(t *testing.T, b *bundle.Bundle, item bundle.ItemID, name string) []byte {
	t.Helper()
	it := b.Item(item)
	require.NotNil(t, it, item)
	for _, f := range it.Files {
		if f.Name == name {
			require.NotEmpty(t, f.Data, name)
			return f.Data
		}
	}
	require.Failf(t, "file missing", "%s not in %s (note: %s)", name, item, it.Note)
	return nil
}

func zipNames(t *testing.T, data []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var out []string
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		_, copyErr := io.Copy(io.Discard, rc)
		require.NoError(t, copyErr)
		require.NoError(t, rc.Close())
		out = append(out, f.Name)
	}
	return out
}

// reportCreated returns the attributes of the report.created event of the report.capture span
// that the store holds for reportID.
func reportCreated(t *testing.T, h *hub.Hub, reportID string) map[string]string {
	t.Helper()
	spans, err := h.Store().Spans(context.Background(), store.SpanQuery{Name: telemetrykeys.SpanReportCapture, Full: true})
	require.NoError(t, err)
	for _, s := range spans {
		for _, ev := range s.Span.GetEvents() {
			if ev.GetName() != telemetrykeys.EventReportCreated {
				continue
			}
			attrs := map[string]string{}
			for _, kv := range ev.GetAttributes() {
				attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
			}
			if attrs[string(telemetrykeys.AttrReportID)] == reportID {
				return attrs
			}
		}
	}
	require.Failf(t, "event missing", "no report.created for %s among %d report.capture spans", reportID, len(spans))
	return nil
}
