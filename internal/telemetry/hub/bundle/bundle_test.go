package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// Canary strings: none may appear in any file of a bundle.
const (
	ctxCanary  = "ctx-canary-q7"
	nsCanary   = "ns-canary-q7"
	homeCanary = "/home/canaryuser"
	userCanary = "canaryuser"
	hostCanary = "canary-host-q7"
)

func canaries() []string {
	return []string{ctxCanary, nsCanary, homeCanary, userCanary, hostCanary}
}

func fakeIdentity() *LocalIdentity {
	return &LocalIdentity{UserName: userCanary, HomeDir: homeCanary, HostName: hostCanary + ".local"}
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// fixture builds a state directory with canary strings in logs, spans, events, metrics, crash
// text, the ledger and settings. It returns the directory and the install id it holds.
func fixture(t *testing.T, now time.Time) (string, string) {
	t.Helper()
	dir := t.TempDir()
	secs := func(d time.Duration) float64 { return float64(now.Add(-d).UnixNano()) / 1e9 }
	traceID := "0123456789abcdef0123456789abcdef"

	// Host and page logs.
	writeFile(t, filepath.Join(dir, "logs", "omniview.log"), strings.Join([]string{
		fmt.Sprintf(`{"level":"info","ts":%f,"msg":"old-line-marker"}`, secs(3*time.Hour)),
		fmt.Sprintf(`{"level":"debug","ts":%f,"msg":"debug-line-marker"}`, secs(4*time.Minute)),
		fmt.Sprintf(`{"level":"info","ts":%f,"msg":"opened %s/.kube/config on %s for %s","context":%q,"trace_id":%q}`,
			secs(5*time.Minute), homeCanary, hostCanary, ctxCanary, ctxCanary, traceID),
		fmt.Sprintf(`{"level":"error","ts":%f,"msg":"dial failed in namespace %s","user":%q}`, secs(2*time.Minute), nsCanary, userCanary),
		`not json at all ` + ctxCanary,
	}, "\n")+"\n")
	writeFile(t, filepath.Join(dir, "logs", "ui.log"),
		fmt.Sprintf(`{"level":"warn","ts":%q,"msg":"page warn %s"}`, now.Add(-time.Minute).Format("2006-01-02T15:04:05.000Z"), hostCanary)+"\n")
	writeFile(t, filepath.Join(dir, "logs", "plugin.kubernetes.log"), strings.Join([]string{
		now.Add(-6*time.Minute).Format("2006-01-02T15:04:05.000Z") + " [DEBUG] kubernetes: debug-plugin-marker",
		now.Add(-5*time.Minute).Format("2006-01-02T15:04:05.000Z") + " [ERROR] kubernetes: failed list ns=" + nsCanary + " home=" + homeCanary,
		"\tcontinuation " + ctxCanary,
		now.Add(-3*time.Hour).Format("2006-01-02T15:04:05.000Z") + " [INFO]  kubernetes: old-plugin-marker",
	}, "\n")+"\n")
	writeFile(t, filepath.Join(dir, "logs", "plugin.other.log"),
		now.Add(-time.Minute).Format("2006-01-02T15:04:05.000Z")+" [INFO]  other: unselected-plugin-marker\n")

	// Installed plugins.
	writeFile(t, filepath.Join(dir, "plugins", "kubernetes", "plugin.yaml"), "id: kubernetes\nversion: 0.21.2\nname: Kubernetes\n")
	writeFile(t, filepath.Join(dir, "plugin_state.json"), `[{"id":"kubernetes","phase":"Installed","enabled":true,"devMode":false,"errorCount":2,"metadata":{"id":"kubernetes","version":"0.21.2","name":"Kubernetes"}}]`)

	// The hub identity, with an install id that must stay out of every bundle.
	tel := filepath.Join(dir, "telemetry")
	ids, err := identity.Open(tel, identity.Options{})
	require.NoError(t, err)
	installID, err := ids.InstallID()
	require.NoError(t, err)

	// The local store.
	res := resource.NewSchemaless(attribute.String("service.name", "omniview"), attribute.String("host.name", hostCanary))
	st, err := store.Open(store.DefaultOptions(filepath.Join(tel, hub.StoreDirName)))
	require.NoError(t, err)
	span := func(name string, ago time.Duration, status codes.Code, attrs ...attribute.KeyValue) sdktrace.ReadOnlySpan {
		start := now.Add(-ago)
		return tracetest.SpanStub{
			Name: name,
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{1, 2, 3}, SpanID: trace.SpanID{byte(len(name)), 9}, TraceFlags: trace.FlagsSampled,
			}),
			StartTime: start, EndTime: start.Add(1500 * time.Millisecond), Attributes: attrs, Resource: res,
			InstrumentationScope: instrumentation.Scope{Name: "test"}, Status: sdktrace.Status{Code: status, Description: "failed for " + hostCanary},
		}.Snapshot()
	}
	st.WriteTraces(store.SpansToOTLP([]sdktrace.ReadOnlySpan{
		span("frontend.resource.call", 10*time.Minute, codes.Error,
			attribute.String("operation", "list at "+homeCanary+" on "+hostCanary),
			attribute.String("resource_type", nsCanary), // local class: dropped
			attribute.String("plugin_id", "kubernetes")),
		span("undeclared.span.q7", 9*time.Minute, codes.Unset, attribute.String("x", ctxCanary)),
	}))
	resProto := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{str("service.name", "omniview"), str("host.name", hostCanary)}}
	scope := &commonpb.InstrumentationScope{Name: "test"}
	ts := uint64(now.Add(-3 * time.Minute).UnixNano())
	st.WriteLogs(&collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: resProto, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{
		{TimeUnixNano: ts, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, EventName: "ui.error", Attributes: []*commonpb.KeyValue{
			str("omniview.error.raw_message", ctxCanary), str("omniview.error.message", "failed on "+hostCanary), str("plugin_id", "kubernetes")}},
		{TimeUnixNano: ts, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_ERROR,
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "boom for " + hostCanary + " at " + homeCanary}}},
		{TimeUnixNano: ts, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "plain info"}}},
	}}}}}})
	sum := 3.0
	st.WriteMetrics(&colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{Resource: resProto, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope, Metrics: []*metricspb.Metric{{
		Name: "omniview.span.duration", Unit: "ms",
		Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			DataPoints: []*metricspb.ExponentialHistogramDataPoint{{
				Attributes:        []*commonpb.KeyValue{str("omniview.span.operation", "op "+homeCanary), str("k8s.namespace", nsCanary)},
				StartTimeUnixNano: uint64(now.Add(-30 * time.Minute).UnixNano()), TimeUnixNano: uint64(now.Add(-29 * time.Minute).UnixNano()),
				Count: 2, Sum: &sum, Scale: 3, Positive: &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: 4, BucketCounts: []uint64{1, 1}},
			}},
		}},
	}, {
		Name: "omniview.ui.frame.duration", Unit: "ms",
		Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			DataPoints: []*metricspb.HistogramDataPoint{{
				Attributes:        []*commonpb.KeyValue{str("omniview.ui.surface", "logs"), str("omniview.ui.measure.source", nsCanary)},
				StartTimeUnixNano: uint64(now.Add(-4 * time.Minute).UnixNano()), TimeUnixNano: uint64(now.Add(-3 * time.Minute).UnixNano()),
				Count: 2, Sum: &sum, ExplicitBounds: []float64{8, 12}, BucketCounts: []uint64{0, 1, 1},
			}},
		}},
	}}}}}}})
	require.NoError(t, st.Close(context.Background()))

	// A crash that nobody has looked at yet.
	crashes := filepath.Join(tel, crashDirName)
	sid := crash.NewSessionID()
	meta, err := json.Marshal(crash.Meta{
		SessionID: sid, Service: "omniview", AppVersion: "9.9.9", StartTime: now.Add(-20 * time.Minute), OS: "linux", Arch: "amd64",
		GoVersion: "go1.test", PID: 2147483000, Mode: "file",
	})
	require.NoError(t, err)
	writeFile(t, filepath.Join(crashes, sid+".json"), string(meta))
	writeFile(t, filepath.Join(crashes, sid+".crash"), "panic: boom in "+ctxCanary+" on "+hostCanary+"\n\ngoroutine 1 [running]:\nmain.main()\n\t"+homeCanary+"/go/src/x.go:10 +0x1d\nexit status 2\n")

	// The sent ledger of a later build.
	writeFile(t, filepath.Join(tel, sentDirName, "2026-12-18.jsonl"), fmt.Sprintf(`{"at":"x","what":"crash","note":%q}`, "sent from "+hostCanary)+"\nplain line "+nsCanary+"\n")
	return dir, installID
}

func fixtureSettings() *SettingsSource {
	return &SettingsSource{
		Categories: []settings.Category{{ID: "telemetry", Settings: map[string]settings.Setting{
			"level":    {ID: "level", Type: settings.Text, Default: "local", Options: []settings.SettingOption{{Value: "off"}, {Value: "local"}, {Value: "crash"}}},
			"endpoint": {ID: "endpoint", Type: settings.Text, Default: ""},
			"mode":     {ID: "mode", Type: settings.Select, Default: "a", Options: []settings.SettingOption{{Value: "a"}, {Value: "b"}}},
			"secret":   {ID: "secret", Type: settings.Select, Sensitive: true, Default: "a", Options: []settings.SettingOption{{Value: "a"}}},
		}}},
		Values: func(string) (map[string]any, error) {
			return map[string]any{"level": "crash", "endpoint": "http://" + ctxCanary, "mode": nsCanary, "secret": "a"}, nil
		},
	}
}

func baseOptions(dir string, now time.Time) Options {
	return Options{
		StateDir: dir, Category: CategoryBug, Now: func() time.Time { return now }, Identity: fakeIdentity(),
		ExtraLiterals: []string{ctxCanary, nsCanary}, Include: AllItems(), Settings: fixtureSettings(),
		App:     AppInfo{Version: "9.9.9", Commit: "abc"},
		Capture: fixtureCapture(),
		Report:  Report{Title: "broken on " + hostCanary, Description: "see " + homeCanary + " " + ctxCanary, Plugin: "kubernetes"},
	}
}

func zipEntries(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		b, readErr := io.ReadAll(rc)
		require.NoError(t, readErr)
		require.NoError(t, rc.Close())
		out[f.Name] = b
	}
	return out
}

func entryNames(m map[string][]byte) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func requireNoCanary(t *testing.T, entries map[string][]byte, words ...string) {
	t.Helper()
	for name, data := range entries {
		low := strings.ToLower(string(data))
		for _, w := range words {
			require.NotContains(t, low, strings.ToLower(w), "%s holds %q", name, w)
		}
	}
}

func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		require.NoError(t, err)
		out[p] = fmt.Sprintf("%v %d %d", fi.IsDir(), fi.Size(), fi.ModTime().UnixNano())
		return nil
	}))
	return out
}

func TestBuildLeavesNoCanaryInAnyEntry(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, installID := fixture(t, now)
	before := snapshotDir(t, dir)

	b, err := Build(context.Background(), baseOptions(dir, now))
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	entries := zipEntries(t, buf.Bytes())

	require.Equal(t, before, snapshotDir(t, dir), "building a bundle must not change the state directory")
	crashFile := ""
	for n := range entries {
		if strings.HasPrefix(n, "crashes/") {
			crashFile = n
		}
	}
	require.NotEmpty(t, crashFile)
	require.Equal(t, []string{
		"README.txt", crashFile, "events.jsonl", "flight/flight-retro.trace", "logs/host.jsonl", "logs/plugin.kubernetes.jsonl", "logs/ui.jsonl",
		"manifest.json", "metrics.jsonl", "perf.jsonl", "plugins.json", "profiles/host-cpu.pb.gz", "report.json", "sent/2026-12-18.jsonl", "settings.json", "system.json", "traces.jsonl",
	}, entryNames(entries))
	requireNoCanary(t, entries, append(canaries(), installID)...)

	// What the person needs is still there.
	logs := string(entries["logs/host.jsonl"])
	require.Contains(t, logs, "opened /home/<user>/.kube/config on <host> for <redacted>")
	require.Contains(t, logs, "0123456789abcdef0123456789abcdef", "trace ids stay, so records join their traces")
	require.NotContains(t, logs, "old-line-marker")
	require.NotContains(t, logs, "debug-line-marker")
	require.Contains(t, string(entries["logs/plugin.kubernetes.jsonl"]), "failed list ns=<redacted>")
	require.NotContains(t, string(entries["logs/plugin.kubernetes.jsonl"]), "debug-plugin-marker")
	require.NotContains(t, string(entries["logs/plugin.kubernetes.jsonl"]), "old-plugin-marker")
	require.Contains(t, string(entries["traces.jsonl"]), "frontend.resource.call")
	require.NotContains(t, string(entries["traces.jsonl"]), "undeclared.span.q7")
	require.Contains(t, string(entries["events.jsonl"]), "ui.error")
	require.Contains(t, string(entries["metrics.jsonl"]), "omniview.span.duration")
	require.Contains(t, string(entries[crashFile]), "panic: boom")
	var plugins struct {
		Plugins []pluginDoc `json:"plugins"`
	}
	require.NoError(t, json.Unmarshal(entries["plugins.json"], &plugins))
	require.Len(t, plugins.Plugins, 1)
	require.Equal(t, "0.21.2", plugins.Plugins[0].Version)
	require.NotContains(t, string(entries["logs/plugin.kubernetes.jsonl"]), "unselected-plugin-marker")
	require.NotContains(t, strings.Join(entryNames(entries), " "), "plugin.other")
}

func TestManifestListsItemsAndReplacementCounts(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, installID := fixture(t, now)
	b, err := Build(context.Background(), baseOptions(dir, now))
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	entries := zipEntries(t, buf.Bytes())

	var m Manifest
	require.NoError(t, json.Unmarshal(entries["manifest.json"], &m))
	require.Equal(t, Format, m.Format)
	require.Equal(t, b.ReportID, m.ReportID)
	require.Equal(t, b.SessionID, m.SessionID)
	require.NotEmpty(t, m.SessionID)
	require.Equal(t, 1, m.SchemaVersions["manifest"])
	require.NotContains(t, string(entries["manifest.json"]), installID)
	require.NotContains(t, string(entries["manifest.json"]), "install")

	ids := make([]ItemID, 0, len(m.Items))
	byID := make(map[ItemID]ManifestItem)
	for _, it := range m.Items {
		ids = append(ids, it.ID)
		byID[it.ID] = it
	}
	require.Equal(t, AllItems(), ids)

	// Sizes and counts match the entries.
	var total int64
	var scrubbed int
	for _, it := range m.Items {
		require.True(t, it.Included, "%s: %s", it.ID, it.Note)
		var size int64
		for _, f := range it.Files {
			require.EqualValues(t, len(entries[f.Name]), f.Bytes, f.Name)
			require.Equal(t, countMarkers(entries[f.Name]), f.Scrubbed, f.Name)
			size += f.Bytes
		}
		require.Equal(t, size, it.Bytes)
		total += size
		scrubbed += it.Scrubbed
	}
	for _, f := range m.Files {
		total += f.Bytes
		scrubbed += f.Scrubbed
		require.EqualValues(t, len(entries[f.Name]), f.Bytes)
	}
	require.Equal(t, total, m.TotalBytes)
	require.Equal(t, scrubbed, m.Scrubbed)
	require.Equal(t, b.Size(), m.TotalBytes)
	require.Greater(t, byID[ItemLogs].Scrubbed, 3)
	require.Positive(t, byID[ItemCrashes].Scrubbed)
	require.Positive(t, byID[ItemTraces].Scrubbed)
	require.Positive(t, byID[ItemTraces].Dropped["local_attribute"])
	require.Positive(t, byID[ItemTraces].Dropped["undeclared_span"])
	require.NotNil(t, byID[ItemLogs].Since)
	require.False(t, byID[ItemSent].Default)
	require.True(t, byID[ItemLogs].Default)
	require.False(t, byID[ItemPerf].Default)
	require.Equal(t, "ovc_fixture", m.Capture.ID)
	require.Equal(t, CaptureRecord, m.Capture.Mode)
	require.Equal(t, 10, m.Capture.WindowSeconds)
	require.Equal(t, []string{"01020300000000000000000000000000"}, m.TraceIDs, "the one slow trace that came through the policy")
	require.Equal(t, b.TraceIDs, m.TraceIDs)

	// Settings: only declared enum values, never free text or secrets.
	settingsDoc := string(entries["settings.json"])
	require.Contains(t, settingsDoc, `"level"`)
	require.Contains(t, settingsDoc, `"crash"`)
	require.NotContains(t, settingsDoc, "endpoint")
	require.NotContains(t, settingsDoc, "secret")
	require.NotContains(t, settingsDoc, `"mode"`, "a stored value that is not an option is left out")

	// The report form is redacted.
	var report reportDoc
	require.NoError(t, json.Unmarshal(entries["report.json"], &report))
	require.Equal(t, "broken on <host>", report.Title)
	require.Equal(t, "see /home/<user> <redacted>", report.Description)
}

func TestDestBundleDropsLocalAttributesWithoutExtraLiterals(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	opts.ExtraLiterals, opts.Report = nil, Report{}
	opts.Include = []ItemID{ItemEvents, ItemTraces, ItemMetrics}
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	// Local-class attributes and undeclared ones never reach a bundle; the home directory,
	// user name and host name are replaced by the scrubber's local identity.
	requireNoCanary(t, zipEntries(t, buf.Bytes()), canaries()...)
}

func TestRemovedItemLeavesTheZipAndTheManifest(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	b, err := Build(context.Background(), baseOptions(dir, now))
	require.NoError(t, err)
	full := b.Size()
	logSize := b.Item(ItemLogs).Size()
	require.Positive(t, logSize)

	require.True(t, b.Remove(ItemLogs))
	require.False(t, b.Remove(ItemLogs))
	require.Equal(t, full-logSize, b.Size())
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	entries := zipEntries(t, buf.Bytes())
	for n := range entries {
		require.False(t, strings.HasPrefix(n, "logs/"), n)
	}
	var m Manifest
	require.NoError(t, json.Unmarshal(entries["manifest.json"], &m))
	for _, it := range m.Items {
		require.NotEqual(t, ItemLogs, it.ID)
	}
}

func TestCategoryDefaults(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	for cat, wantLogs := range map[Category]bool{CategoryBug: true, CategoryCrash: true, CategoryPlugin: true, CategorySlow: false} {
		opts := baseOptions(dir, now)
		opts.Include, opts.Category = nil, cat
		b, err := Build(context.Background(), opts)
		require.NoError(t, err)
		require.Equal(t, wantLogs, b.Item(ItemLogs) != nil, cat)
		require.NotNil(t, b.Item(ItemSystem), cat)
		require.NotNil(t, b.Item(ItemCrashes), cat)
		require.Nil(t, b.Item(ItemSent), "the ledger is never on by default")
		for _, id := range []ItemID{ItemPerf, ItemProfiles, ItemFlight} {
			require.Equal(t, cat == CategorySlow, b.Item(id) != nil, "%s on a %s report", id, cat)
		}
	}
}

func TestMissingStoreAndCrashDirsLeaveNotes(t *testing.T) {
	dir := t.TempDir()
	opts := Options{StateDir: dir, Identity: fakeIdentity(), Include: []ItemID{ItemEvents, ItemTraces, ItemMetrics, ItemCrashes, ItemLogs, ItemSent, ItemPlugins}}
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	for _, it := range b.Items {
		if it.ID != ItemPlugins {
			require.Empty(t, it.Files, it.ID)
			require.NotEmpty(t, it.Note, it.ID)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	require.Contains(t, zipEntries(t, buf.Bytes()), "manifest.json")
}

func TestSinceNarrowsTheWindows(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	opts.Include = []ItemID{ItemLogs}
	opts.Since = 3*time.Minute + 30*time.Second
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	host := string(b.Item(ItemLogs).Files[0].Data)
	require.Contains(t, host, "dial failed", "2 minutes old")
	require.NotContains(t, host, "opened", "5 minutes old")

	opts.Since = 4 * time.Hour
	b, err = Build(context.Background(), opts)
	require.NoError(t, err)
	require.Contains(t, string(b.Item(ItemLogs).Files[0].Data), "old-line-marker")
}

func TestIdentityPeekDoesNotTouchMissingState(t *testing.T) {
	dir := t.TempDir()
	_, err := identity.Peek(filepath.Join(dir, "telemetry"))
	require.NoError(t, err)
	_, statErr := os.Stat(filepath.Join(dir, "telemetry"))
	require.True(t, os.IsNotExist(statErr))
}

func TestCLIWritesAValidZip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, installID := fixture(t, now)
	out := filepath.Join(t.TempDir(), "bundle.zip")
	var stdout, stderr bytes.Buffer
	env := CLIEnv{StateDir: func() (string, error) { return dir, nil }, App: AppInfo{Version: "9.9.9"}, Now: func() time.Time { return now }}
	code := RunCLI([]string{"--since", "2h", "--include", "logs,traces,crashes", "--out", out, "--hide", ctxCanary, "--hide", nsCanary,
		"--plugin", "kubernetes", "--title", "t " + hostCanary}, &stdout, &stderr, env)
	require.Equal(t, 0, code, stderr.String())
	require.Empty(t, stderr.String())
	require.Contains(t, stdout.String(), out)

	data, err := os.ReadFile(out)
	require.NoError(t, err)
	entries := zipEntries(t, data)
	var m Manifest
	require.NoError(t, json.Unmarshal(entries["manifest.json"], &m))
	var ids []ItemID
	for _, it := range m.Items {
		ids = append(ids, it.ID)
	}
	require.Equal(t, []ItemID{ItemLogs, ItemTraces, ItemCrashes}, ids)
	require.Contains(t, entries, "logs/host.jsonl")
	require.Contains(t, entries, "traces.jsonl")
	require.NotContains(t, entries, "events.jsonl")
	require.NotContains(t, entries, "system.json")
	// The CLI runs on the real machine identity, so the fake host and user names are not
	// replaced by the scrubber, but the extra literals are.
	requireNoCanary(t, entries, ctxCanary, nsCanary, installID)
	require.NotContains(t, stdout.String(), ctxCanary)
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".omniview-bundle-*"))
	require.Empty(t, left)
}

func TestCLIUsageErrors(t *testing.T) {
	dir := t.TempDir()
	env := CLIEnv{StateDir: func() (string, error) { return dir, nil }}
	for name, args := range map[string][]string{
		"bad item":     {"--include", "logs,nothing"},
		"bad since":    {"--since", "soon"},
		"bad category": {"--category", "weird"},
		"extra arg":    {"extra"},
		"bad flag":     {"--nope"},
		"empty list":   {"--include", ","},
		"missing dir":  {"--state-dir", filepath.Join(dir, "absent")},
	} {
		var out, errOut bytes.Buffer
		require.Equal(t, ExitUsage, RunCLI(args, &out, &errOut, env), name)
		require.NotEmpty(t, errOut.String(), name)
		require.Empty(t, out.String(), name)
	}
	var out, errOut bytes.Buffer
	require.Equal(t, 0, RunCLI([]string{"-h"}, &out, &errOut, env))
}

func TestParseSince(t *testing.T) {
	for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "2h": 2 * time.Hour, "3d": 72 * time.Hour} {
		got, err := parseSince(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	for _, bad := range []string{"", "0", "-1h", "xd", "0d"} {
		_, err := parseSince(bad)
		require.Error(t, err, bad)
	}
}

func TestOpenSettingsFileReadsACopyAndLeavesTheOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	db, err := bolt.Open(path, 0o600, nil) // held open, like the running app
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		b, bucketErr := tx.CreateBucketIfNotExists(coreBucket())
		if bucketErr != nil {
			return bucketErr
		}
		return b.Put([]byte("telemetry"), []byte(`{"level":"crash"}`))
	}))
	before := snapshotDir(t, filepath.Dir(path))

	values, closeFn, err := OpenSettingsFile(path)
	require.NoError(t, err)
	got, err := values("telemetry")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"level": "crash"}, got)
	got, err = values("absent")
	require.NoError(t, err)
	require.Empty(t, got)
	closeFn()
	require.Equal(t, before, snapshotDir(t, filepath.Dir(path)))

	_, _, err = OpenSettingsFile(filepath.Join(t.TempDir(), "missing.db"))
	require.Error(t, err)
}

func TestLiteralSourceTextsNeverReachABundle(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	opts := baseOptions(dir, now)
	// The person hides nothing: only the literal source knows the two canaries.
	opts.ExtraLiterals = nil
	calls := 0
	opts.LiteralSource = func(context.Context) []string {
		calls++
		return []string{ctxCanary, nsCanary}
	}
	b, err := Build(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	var buf bytes.Buffer
	require.NoError(t, b.WriteZip(&buf))
	entries := zipEntries(t, buf.Bytes())
	requireNoCanary(t, entries, canaries()...)
	require.NotEmpty(t, entries)
}
