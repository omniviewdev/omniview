package diagnostics

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/janitor"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

//nolint:gochecknoglobals // the test flag that rewrites golden files
var updateGolden = flag.Bool("update", false, "rewrite the telemetry route golden files")

// fakeHub serves a fixed status over a store written by the test.
type fakeHub struct {
	status hub.Status
	reader *store.Reader
}

func (f *fakeHub) Status() hub.Status   { return f.status }
func (f *fakeHub) Store() *store.Reader { return f.reader }

// testEpoch is the start of the test store's spans.
func testEpoch() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }

const (
	traceA = "0102030405060708090a0b0c0d0e0f10"
	traceB = "1112131415161718191a1b1c1d1e1f20"
	traceC = "2122232425262728292a2b2c2d2e2f30"
)

func strValue(s string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
}

func serviceResource(name string) *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name", Value: strValue(name)}}}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type testSpan struct {
	name, trace, id, parent string
	start                   time.Duration // after testEpoch()
	dur                     time.Duration
	err                     bool
}

func (sp testSpan) proto(t *testing.T) *tracepb.Span {
	t.Helper()
	p := &tracepb.Span{
		TraceId:           mustHex(t, sp.trace),
		SpanId:            mustHex(t, sp.id),
		Name:              sp.name,
		Kind:              tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(testEpoch().Add(sp.start).UnixNano()),
		EndTimeUnixNano:   uint64(testEpoch().Add(sp.start + sp.dur).UnixNano()),
		Status:            &tracepb.Status{},
	}
	if sp.parent != "" {
		p.ParentSpanId = mustHex(t, sp.parent)
	}
	if sp.err {
		p.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "boom"}
	}
	return p
}

func spansRequest(t *testing.T, service string, spans ...testSpan) *coltracepb.ExportTraceServiceRequest {
	t.Helper()
	ps := make([]*tracepb.Span, 0, len(spans))
	for _, sp := range spans {
		ps = append(ps, sp.proto(t))
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   serviceResource(service),
		ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{Name: "test"}, Spans: ps}},
	}}}
}

func aggregatesRequest(at time.Time, counts map[string]uint64) *colmetricpb.ExportMetricsServiceRequest {
	points := make([]*metricspb.ExponentialHistogramDataPoint, 0, len(counts))
	for _, name := range []string{"app.startup", "plugin.call"} {
		n, ok := counts[name]
		if !ok {
			continue
		}
		points = append(points, &metricspb.ExponentialHistogramDataPoint{
			Attributes:        []*commonpb.KeyValue{{Key: string(sampling.SpanOperationKey), Value: strValue(name)}, {Key: string(sampling.OutcomeKey), Value: strValue("ok")}},
			StartTimeUnixNano: uint64(at.Add(-time.Minute).UnixNano()),
			TimeUnixNano:      uint64(at.UnixNano()),
			Count:             n,
			Scale:             sampling.HistogramScale,
			Positive:          &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: 24, BucketCounts: []uint64{n}},
		})
	}
	return &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: serviceResource("omniview"),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: &commonpb.InstrumentationScope{Name: "hub"}, Metrics: []*metricspb.Metric{{
			Name: sampling.SpanDurationMetric,
			Unit: "ms",
			Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
				DataPoints:             points,
			}},
		}}}},
	}}}
}

func logRequest(t *testing.T, at time.Duration, sev logspb.SeverityNumber, event, trace string) *collogpb.ExportLogsServiceRequest {
	t.Helper()
	rec := &logspb.LogRecord{
		TimeUnixNano:   uint64(testEpoch().Add(at).UnixNano()),
		SeverityNumber: sev,
		SeverityText:   strings.TrimPrefix(sev.String(), "SEVERITY_NUMBER_"),
		Body:           strValue("record " + event),
		EventName:      event,
	}
	if trace != "" {
		rec.TraceId = mustHex(t, trace)
	}
	return &collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  serviceResource("omniview"),
		ScopeLogs: []*logspb.ScopeLogs{{Scope: &commonpb.InstrumentationScope{Name: "test"}, LogRecords: []*logspb.LogRecord{rec}}},
	}}}
}

// writeTestStore writes a small store: three traces from the host and a plugin, two minutes
// of aggregates, and four log records, two of them events.
func writeTestStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(store.Options{Dir: dir, Now: func() time.Time { return testEpoch().Add(time.Hour) }, OnError: func(err error) { t.Logf("store error: %v", err) }})
	if err != nil {
		t.Fatal(err)
	}
	s.WriteTraces(spansRequest(t, "omniview",
		testSpan{name: "app.startup", trace: traceA, id: "a000000000000001", start: 0, dur: 900 * time.Millisecond},
		testSpan{name: "settings.load", trace: traceA, id: "a000000000000002", parent: "a000000000000001", start: 100 * time.Millisecond, dur: 20 * time.Millisecond},
	))
	s.WriteTraces(spansRequest(t, "omniview.plugin.kubernetes",
		testSpan{name: "plugin.call", trace: traceA, id: "a000000000000003", parent: "a000000000000002", start: 105 * time.Millisecond, dur: 10 * time.Millisecond},
		testSpan{name: "plugin.call", trace: traceB, id: "b000000000000001", start: 2 * time.Second, dur: 300 * time.Millisecond, err: true},
	))
	s.WriteTraces(spansRequest(t, "omniview",
		testSpan{name: "resource.list", trace: traceC, id: "c000000000000001", start: 3 * time.Second, dur: 5 * time.Millisecond},
	))
	s.WriteMetrics(aggregatesRequest(testEpoch().Add(time.Minute), map[string]uint64{"app.startup": 1, "plugin.call": 4}))
	s.WriteMetrics(aggregatesRequest(testEpoch().Add(2*time.Minute), map[string]uint64{"plugin.call": 2}))
	s.WriteLogs(logRequest(t, time.Second, logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "app.ready", ""))
	s.WriteLogs(logRequest(t, 2*time.Second, logspb.SeverityNumber_SEVERITY_NUMBER_DEBUG, "", ""))
	s.WriteLogs(logRequest(t, 3*time.Second, logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "plugin.crashed", traceB))
	s.WriteLogs(logRequest(t, 4*time.Second, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "", traceB))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if closeErr := s.Close(ctx); closeErr != nil {
		t.Fatal(closeErr)
	}
	return dir
}

func testStatus(level privacy.Level) hub.Status {
	return hub.Status{
		Level:       level,
		LevelSource: hub.SourcePolicy,
		StoreWrites: level != privacy.LevelOff,
		Store:       store.Stats{Queued: 1, Written: 9, WrittenBytes: 4096, Dropped: map[string]uint64{"queue_full": 2}, Rotations: 3},
		Keep:        sampling.KeepStats{Sampled: 5, Promoted: 1, Held: 2},
		Selector:    sampling.SelectorStats{Traces: 1, Spans: 3, Mode: 7},
		Disk:        janitor.Mode{Level: janitor.LevelLow, FreeBytes: 2 << 30, FreeKnown: true},
		Dropped:     map[string]uint64{hub.DropLowDisk: 4},
	}
}

// telemetryEndpoint is a running diagnostics endpoint with its credentials.
type telemetryEndpoint struct {
	server     *HTTPServer
	endpoint   string
	token      string
	generation string
	http       *http.Client
}

func startTelemetryEndpoint(t *testing.T, source TelemetrySource) *telemetryEndpoint {
	t.Helper()
	root := t.TempDir()
	core, err := New(Options{Directory: filepath.Join(root, "captures"), Identity: Identity{InstanceID: uuid.NewString(), Version: "test", ConfigID: "same"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	server, err := StartHTTP(context.Background(), core, HTTPOptions{RuntimeDirectory: filepath.Join(root, "runtime"), StateRoot: filepath.Join(root, "state"), WorkspaceID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	if source != nil {
		server.SetTelemetry(source)
	}
	d, err := readEndpoint(server.directory)
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(d.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	return &telemetryEndpoint{server: server, endpoint: d.Endpoint, token: string(token), generation: d.Generation, http: &http.Client{Timeout: 10 * time.Second}}
}

type telemetryResponse struct {
	status int
	header http.Header
	body   []byte
}

func (e *telemetryEndpoint) get(t *testing.T, path string, authorized bool) telemetryResponse {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.endpoint+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if authorized {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	req.Header.Set("X-Diagnostics-Generation", e.generation)
	res, err := e.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return telemetryResponse{status: res.StatusCode, header: res.Header, body: body}
}

func (r telemetryResponse) errorCode(t *testing.T) string {
	t.Helper()
	var failure struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(r.body, &failure); err != nil || failure.Error.Message == "" {
		t.Fatalf("unstructured error %q: %v", r.body, err)
	}
	return failure.Error.Code
}

func (r telemetryResponse) lines() [][]byte {
	trimmed := bytes.TrimSuffix(r.body, []byte{'\n'})
	if len(trimmed) == 0 {
		return nil
	}
	return bytes.Split(trimmed, []byte{'\n'})
}

// canonicalLines re-encodes each JSON line with sorted keys and no spaces: protojson varies its
// whitespace between builds on purpose, so the bytes it writes are not comparable.
func canonicalLines(t *testing.T, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	for _, line := range bytes.Split(bytes.TrimSuffix(body, []byte{'\n'}), []byte{'\n'}) {
		var v any
		if err := json.Unmarshal(line, &v); err != nil {
			t.Fatalf("line is not JSON: %q", line)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(b)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	got = canonicalLines(t, got)
	path := filepath.Join("testdata", "telemetry", name)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from its golden file:\n got: %s\nwant: %s", name, got, want)
	}
}

func TestTelemetryRoutesGolden(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelLocal), reader: store.NewReader(writeTestStore(t))}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	since := "&since=" + testEpoch().Add(-time.Minute).Format(time.RFC3339)
	for _, test := range []struct {
		golden, path string
		records      int
	}{
		{"status.json", "/diagnostics/v1/telemetry/status", -1},
		{"spans.ndjson", "/diagnostics/v1/spans?limit=100" + since, 5},
		{"spans-filtered.ndjson", "/diagnostics/v1/spans?name=plugin.call&plugin=kubernetes&min_ms=50&status=error", 1},
		{"spans-full.ndjson", "/diagnostics/v1/spans?full=1&name=resource.list", 1},
		{"trace.ndjson", "/diagnostics/v1/traces/" + strings.ToUpper(traceA), 3},
		{"aggregates.ndjson", "/diagnostics/v1/aggregates?name=app.startup", 1},
		{"logs.ndjson", "/diagnostics/v1/logs?level=warn&trace_id=" + traceB, 2},
		{"events.ndjson", "/diagnostics/v1/events", 2},
		{"events-named.ndjson", "/diagnostics/v1/events?name=app.ready", 1},
	} {
		t.Run(test.golden, func(t *testing.T) {
			res := e.get(t, test.path, true)
			if res.status != http.StatusOK {
				t.Fatalf("status %d: %s", res.status, res.body)
			}
			if test.records >= 0 {
				if ct := res.header.Get("Content-Type"); ct != "application/x-ndjson" {
					t.Fatalf("content type %q", ct)
				}
				if n := len(res.lines()); n != test.records || res.header.Get("X-Diagnostics-Records") != strconv.Itoa(n) {
					t.Fatalf("%d records (header %q), want %d", n, res.header.Get("X-Diagnostics-Records"), test.records)
				}
				if res.header.Get("X-Diagnostics-Truncated") != "" {
					t.Fatalf("unexpected truncation %q", res.header.Get("X-Diagnostics-Truncated"))
				}
			}
			checkGolden(t, test.golden, res.body)
		})
	}
}

func TestTelemetrySpansNewestFirstAndFull(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelLocal), reader: store.NewReader(writeTestStore(t))}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	res := e.get(t, "/diagnostics/v1/spans", true)
	var prev time.Time
	for i, line := range res.lines() {
		var s store.SpanSummary
		if err := json.Unmarshal(line, &s); err != nil {
			t.Fatal(err)
		}
		if i > 0 && s.Start.After(prev) {
			t.Fatalf("span %d is newer than the one before it", i)
		}
		prev = s.Start
	}
	full := e.get(t, "/diagnostics/v1/traces/"+traceA, true)
	for _, line := range full.lines() {
		req := new(coltracepb.ExportTraceServiceRequest)
		if err := store.UnmarshalOTLPJSON(line, req); err != nil {
			t.Fatal(err)
		}
		if got := len(req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()); got != 1 {
			t.Fatalf("%d spans on one line, want 1", got)
		}
	}
}

func TestTelemetryLimitAndCap(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelLocal), reader: store.NewReader(writeTestStore(t))}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	limited := e.get(t, "/diagnostics/v1/spans?limit=2", true)
	if len(limited.lines()) != 2 || limited.header.Get("X-Diagnostics-Truncated") != "limit" {
		t.Fatalf("limit: %d records, truncated %q", len(limited.lines()), limited.header.Get("X-Diagnostics-Truncated"))
	}
	all := e.get(t, "/diagnostics/v1/spans?full=1", true).lines()
	responseCap := len(all[0]) + len(all[1]) + 2
	e.server.telemetryCap.Store(int64(responseCap))
	capped := e.get(t, "/diagnostics/v1/spans?full=1", true)
	if len(capped.body) > responseCap || capped.header.Get("X-Diagnostics-Truncated") != "size" || capped.header.Get("X-Diagnostics-Records") != "2" {
		t.Fatalf("cap: %d bytes, truncated %q, records %q", len(capped.body), capped.header.Get("X-Diagnostics-Truncated"), capped.header.Get("X-Diagnostics-Records"))
	}
}

func TestTelemetryRejectsBadQueries(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelLocal), reader: store.NewReader(t.TempDir())}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	for _, path := range []string{
		"/diagnostics/v1/spans?limit=10001",
		"/diagnostics/v1/spans?limit=-1",
		"/diagnostics/v1/spans?since=yesterday",
		"/diagnostics/v1/spans?since=2026-12-01T10:00:00Z&until=2026-12-01T09:00:00Z",
		"/diagnostics/v1/spans?status=ok",
		"/diagnostics/v1/spans?full=yes",
		"/diagnostics/v1/spans?min_ms=fast",
		"/diagnostics/v1/traces/xyz",
		"/diagnostics/v1/logs?level=loud",
		"/diagnostics/v1/logs?trace_id=12",
	} {
		res := e.get(t, path, true)
		if res.status != http.StatusBadRequest || res.errorCode(t) != "invalid_request" {
			t.Fatalf("%s: status %d, body %s", path, res.status, res.body)
		}
	}
}

func TestTelemetryRoutesNeedTheToken(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelLocal), reader: store.NewReader(t.TempDir())}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	for _, path := range []string{"/diagnostics/v1/telemetry/status", "/diagnostics/v1/spans", "/diagnostics/v1/traces/" + traceA, "/diagnostics/v1/aggregates", "/diagnostics/v1/logs", "/diagnostics/v1/events"} {
		if res := e.get(t, path, false); res.status != http.StatusUnauthorized {
			t.Fatalf("%s without a token: %d", path, res.status)
		}
	}
}

func TestTelemetryAtOffAndWithoutAHub(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelOff), reader: store.NewReader(writeTestStore(t))}
	off := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	status := off.get(t, "/diagnostics/v1/telemetry/status", true)
	var st TelemetryStatus
	if err := json.Unmarshal(status.body, &st); err != nil || status.status != http.StatusOK || st.Level != "off" || st.StoreWrites {
		t.Fatalf("status at off: %d %s", status.status, status.body)
	}
	for _, path := range []string{"/diagnostics/v1/spans", "/diagnostics/v1/traces/" + traceA, "/diagnostics/v1/aggregates", "/diagnostics/v1/logs", "/diagnostics/v1/events"} {
		if res := off.get(t, path, true); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_off" {
			t.Fatalf("%s at off: %d %s", path, res.status, res.body)
		}
	}
	if res := off.get(t, "/diagnostics/v1/identity", true); res.status != http.StatusOK || !strings.Contains(string(res.body), `"telemetry"`) {
		t.Fatalf("identity at off: %d %s", res.status, res.body)
	}

	none := startTelemetryEndpoint(t, nil)
	for _, path := range []string{"/diagnostics/v1/telemetry/status", "/diagnostics/v1/spans"} {
		if res := none.get(t, path, true); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_unavailable" {
			t.Fatalf("%s without a hub: %d %s", path, res.status, res.body)
		}
	}
	nilHub := startTelemetryEndpoint(t, HubSource(func() *hub.Hub { return nil }))
	if res := nilHub.get(t, "/diagnostics/v1/telemetry/status", true); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_unavailable" {
		t.Fatalf("status with a nil hub: %d %s", res.status, res.body)
	}
	if res := none.get(t, "/diagnostics/v1/telemetry/other", true); res.status != http.StatusNotFound || res.errorCode(t) != "unknown_path" {
		t.Fatalf("unknown telemetry path: %d %s", res.status, res.body)
	}
}

func TestMachineRoute(t *testing.T) {
	got, err := json.Marshal(machineStatus(machineclass.Info{LogicalCPUs: 4, TotalMemBytes: 8 << 30, OS: "darwin", Arch: "arm64", OSVersion: "14.5", OnBattery: false, LowPower: true}))
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "machine.json", got)

	// The route answers with no hub and at any level: it reads the machine, not the store.
	e := startTelemetryEndpoint(t, nil)
	res := e.get(t, "/diagnostics/v1/machine", true)
	var m MachineStatus
	if decodeErr := json.Unmarshal(res.body, &m); decodeErr != nil || res.status != http.StatusOK {
		t.Fatalf("machine: %d %s", res.status, res.body)
	}
	if m.OS != runtime.GOOS || m.LogicalCPUs != runtime.NumCPU() || m.PerfTier == "" || m.CPUClass == "" {
		t.Fatalf("machine answer %+v", m)
	}
	if anon := e.get(t, "/diagnostics/v1/machine", false); anon.status != http.StatusUnauthorized {
		t.Fatalf("machine without a token: %d", anon.status)
	}
}
