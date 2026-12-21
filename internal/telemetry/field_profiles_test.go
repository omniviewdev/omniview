package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/grafana/pyroscope-go/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	collogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltraces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestFieldProfileConsent(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	server := fieldReceiver(new(atomic.Int32), make(chan []byte, 8))
	t.Cleanup(server.Close)
	all := DefaultConfig(false).WithSettings(map[string]any{"level": "all", "profiling": true})
	s := New(all, "1.2.3", "", "", false, t.TempDir())
	s.SetHubDir(t.TempDir())
	s.SetFieldGateway(server.URL)
	require.NoError(t, s.Init(t.Context()))
	t.Cleanup(func() { require.NoError(t, s.Shutdown(context.Background())) })
	require.NotNil(t, s.field.profiles.profiler)
	for _, cfg := range []Config{
		all.WithInputs(LevelInputs{Policy: &Policy{Profiling: false}}),
		all.WithSettings(map[string]any{"level": "error"}),
		all.WithSettings(map[string]any{"level": "local"}),
		all.WithSettings(map[string]any{"endpoint": server.URL}),
	} {
		require.NoError(t, s.ApplyConfig(t.Context(), cfg))
		require.Nil(t, s.field.profiles.profiler)
	}
	require.NoError(t, s.ApplyConfig(t.Context(), all))
	require.NotNil(t, s.field.profiles.profiler)
	require.NoError(t, s.ApplyConfig(t.Context(), all.WithSettings(map[string]any{"level": "off"})))
	require.Nil(t, s.field.profiles.profiler)
}

// Exercise the packaged host path, including the upload policy, spool, SDK
// multipart encoder and install authentication. No Cloud credentials are used.
func TestFieldProfileCorrelation(t *testing.T) {
	var registrations atomic.Int32
	wire := make(chan *http.Request, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			registrations.Add(1)
			var id map[string]string
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&id)) {
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"install_id": id["install_id"], "token": "test", "expires_at": time.Now().Add(time.Hour)})
			return
		}
		assert.Equal(t, "Bearer test", r.Header.Get("Authorization"))
		data, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) {
			return
		}
		cloned := r.Clone(context.Background())
		cloned.Body = io.NopCloser(bytes.NewReader(data))
		wire <- cloned
	}))
	t.Cleanup(server.Close)
	t.Cleanup(resetGlobalOTel)
	cfg := DefaultConfig(false)
	cfg.UserLevel, cfg.ClientID = privacy.LevelAll, "private-deployment"
	s := New(cfg, "1.2.3", "abc", "", false, t.TempDir())
	s.SetHubDir(t.TempDir())
	s.SetFieldGateway(server.URL)
	ctx := t.Context()
	require.NoError(t, s.Init(ctx))
	t.Cleanup(func() { require.NoError(t, s.Shutdown(context.Background())) })
	tracer := otel.Tracer("field-correlation")
	require.Nil(t, s.field.profiles.profiler)
	cfg.Profiling = true
	require.NoError(t, s.ApplyConfig(ctx, cfg))
	p := s.field.profiles
	require.NotNil(t, p.profiler)
	require.NoError(t, s.ApplyConfig(ctx, cfg))
	require.Same(t, p.profiler, s.field.profiles.profiler)
	work, span := tracer.Start(pprof.WithLabels(ctx, pprof.Labels("private", "secret")), keys.SpanBindingHandle)
	tid, sid := span.SpanContext().TraceID(), span.SpanContext().SpanID()
	logger := logging.New(logging.Config{Name: "test", Backend: NewZapBackend(s.ZapLogger()), Level: logging.NewLevelController(logging.LevelDebug)})
	logger.Errorw(work, "crash collected", crashEventFields()...)
	// A goroutine snapshot sees the current span deterministically, regardless
	// of how many CPU ticks this test receives. Also flush the real CPU session.
	var snapshot bytes.Buffer
	snapshotErr := pprof.Lookup("goroutine").WriteTo(&snapshot, 0)
	span.SetStatus(codes.Error, "test")
	span.End()
	require.NoError(t, snapshotErr)
	u := profileUpload{p.uploader, profileLog{s.zapLogger, ctx}}
	u.Upload(&upstream.UploadJob{Name: "omniview", Profile: snapshot.Bytes(), StartTime: time.Now().Add(-time.Second), EndTime: time.Now()})
	p.profiler.Stop()
	p.uploader.Flush()
	require.NoError(t, s.Hub().Flush(ctx))
	require.NoError(t, s.field.reader.ForceFlush(ctx))
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.field.active.Load().queue.Drain(deadline)
	require.NoError(t, deadline.Err())
	require.EqualValues(t, 1, registrations.Load())
	var linked, cpu, logged, traced, exemplar bool
	for len(wire) > 0 {
		r := <-wire
		if r.URL.Path == "/v1/profiles/ingest" {
			hasCPU, hasLink := checkProfileUpload(t, r, cfg.ClientID, tid, sid)
			cpu, linked = cpu || hasCPU, linked || hasLink
			continue
		}
		z, err := gzip.NewReader(r.Body)
		require.NoError(t, err)
		data, err := io.ReadAll(z)
		require.NoError(t, err)
		require.NoError(t, z.Close())
		switch r.URL.Path {
		case "/v1/otlp/traces":
			traced = hasProfileSpan(t, data, tid, sid) || traced
		case "/v1/otlp/logs":
			logged = hasProfileLog(t, data, tid, sid) || logged
		case "/v1/otlp/metrics":
			exemplar = hasProfileExemplar(t, data, tid, sid) || exemplar
		default:
			t.Fatalf("unexpected hosted route %s", r.URL.Path)
		}
	}
	require.True(t, linked && cpu && logged && traced && exemplar, "profile IDs=%v CPU=%v log=%v trace=%v exemplar=%v", linked, cpu, logged, traced, exemplar)
	cfg.Profiling = false
	require.NoError(t, s.ApplyConfig(ctx, cfg))
	require.Nil(t, s.field.profiles.profiler)
	after, off := tracer.Start(ctx, keys.SpanPluginLoad)
	defer off.End()
	_, ok := pprof.Label(after, "span_id")
	require.False(t, ok)
}

func checkProfileUpload(t *testing.T, r *http.Request, clientID string, tid trace.TraceID, sid trace.SpanID) (bool, bool) {
	t.Helper()
	var cpu, linked bool
	name := r.URL.Query().Get("name")
	require.NotContains(t, name, clientID)
	data, _, err := readPluginProfile(nil, r)
	require.NoError(t, err)
	prof, err := profile.ParseData(data)
	require.NoError(t, err)
	for _, typ := range prof.SampleType {
		if typ.Type == "cpu" {
			cpu = true
			require.Contains(t, name, "omniview_channel=feature-ui-next")
			require.Contains(t, name, "service_version=1.2.3")
		}
	}
	for _, sample := range prof.Sample {
		require.NotContains(t, sample.Label, "private")
		if ids := sample.Label["span_id"]; len(ids) == 1 && ids[0] == sid.String() {
			require.Equal(t, []string{tid.String()}, sample.Label["trace_id"])
			linked = true
		}
	}
	return cpu, linked
}

func hasProfileSpan(t *testing.T, data []byte, tid trace.TraceID, sid trace.SpanID) bool {
	t.Helper()
	var req coltraces.ExportTraceServiceRequest
	require.NoError(t, proto.Unmarshal(data, &req))
	for _, scope := range req.GetResourceSpans()[0].GetScopeSpans() {
		for _, sp := range scope.GetSpans() {
			if !bytes.Equal(sp.GetSpanId(), sid[:]) {
				continue
			}
			require.Equal(t, tid[:], sp.GetTraceId())
			for _, a := range sp.GetAttributes() {
				if a.GetKey() == string(keys.AttrPyroscopeProfileID) && a.GetValue().GetStringValue() == sid.String() {
					return true
				}
			}
		}
	}
	return false
}

func hasProfileLog(t *testing.T, data []byte, tid trace.TraceID, sid trace.SpanID) bool {
	t.Helper()
	var req collogs.ExportLogsServiceRequest
	require.NoError(t, proto.Unmarshal(data, &req))
	for _, scope := range req.GetResourceLogs()[0].GetScopeLogs() {
		for _, rec := range scope.GetLogRecords() {
			if bytes.Equal(rec.GetTraceId(), tid[:]) && bytes.Equal(rec.GetSpanId(), sid[:]) {
				return true
			}
		}
	}
	return false
}

func hasProfileExemplar(t *testing.T, data []byte, tid trace.TraceID, sid trace.SpanID) bool {
	t.Helper()
	var req colmetrics.ExportMetricsServiceRequest
	require.NoError(t, proto.Unmarshal(data, &req))
	for _, scope := range req.GetResourceMetrics()[0].GetScopeMetrics() {
		for _, m := range scope.GetMetrics() {
			if m.GetName() != keys.MetricSpanDuration {
				continue
			}
			for _, pt := range m.GetExponentialHistogram().GetDataPoints() {
				for _, ex := range pt.GetExemplars() {
					if bytes.Equal(ex.GetTraceId(), tid[:]) && bytes.Equal(ex.GetSpanId(), sid[:]) {
						return true
					}
				}
			}
		}
	}
	return false
}
