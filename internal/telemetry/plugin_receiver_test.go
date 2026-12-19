package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	sdktelemetry "github.com/omniviewdev/plugin-sdk/pkg/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// upstreamCounter is a collector and a Pyroscope server in one: the receiver must never reach it.
func upstreamCounter(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func pluginReceiverService(t *testing.T, upstream string) (*Service, *PluginReceiver) {
	t.Helper()
	svc, _ := startHubService(t, Config{
		UserLevel: privacy.LevelAll, Traces: true, OTLPEndpoint: upstream,
		Profiling: true, PyroscopeEndpoint: upstream,
		AuthHeader: "Authorization", AuthValue: "Bearer host-secret",
	})
	svc.mu.Lock()
	svc.resource = resource.NewSchemaless(attribute.String("omniview.client.id", "installation-a"))
	svc.mu.Unlock()
	receiver, err := svc.StartPluginReceiver("kubernetes")
	require.NoError(t, err)
	t.Cleanup(receiver.Close)
	return svc, receiver
}

func otlpString(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
}

func pluginTraceRequest(pluginID string) *collectortrace.ExportTraceServiceRequest {
	now := time.Now()
	return &collectortrace.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
			otlpString("service.name", "omniview.plugin."+pluginID),
			otlpString("omniview.plugin.id", pluginID),
			otlpString("omniview.client.id", "spoofed"),
		}},
		ScopeSpans: []*tracepb.ScopeSpans{{
			Scope: &commonpb.InstrumentationScope{Name: "test"},
			Spans: []*tracepb.Span{{
				TraceId: []byte("0123456789abcdef"), SpanId: []byte("01234567"), Name: "operation",
				StartTimeUnixNano: uint64(now.Add(-time.Second).UnixNano()), EndTimeUnixNano: uint64(now.UnixNano()),
				Attributes: []*commonpb.KeyValue{otlpString("plugin_id", pluginID)},
			}},
		}},
	}}}
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(data)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func postTraces(t *testing.T, r *PluginReceiver, token string, encoding string, body []byte) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.TracesEndpoint, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Authorization", token)
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func testPprof(t *testing.T) []byte {
	t.Helper()
	fn := &profile.Function{ID: 1, Name: "main.work", Filename: "work.go"}
	loc := &profile.Location{ID: 1, Line: []profile.Line{{Function: fn, Line: 1}}}
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "cpu", Unit: "nanoseconds"}},
		PeriodType: &profile.ValueType{Type: "cpu", Unit: "nanoseconds"},
		Period:     1,
		TimeNanos:  time.Now().UnixNano(),
		Function:   []*profile.Function{fn},
		Location:   []*profile.Location{loc},
		Comments:   []string{"/home/someone/secret"},
		Sample: []*profile.Sample{{
			Location: []*profile.Location{loc}, Value: []int64{10},
			Label: map[string][]string{
				"span_name":  {"plugin.load"},
				"connection": {"prod-cluster-a"},
				"user":       {"someone"},
			},
			NumLabel: map[string][]int64{"bytes": {1}},
		}},
	}
	var buf bytes.Buffer
	require.NoError(t, p.Write(&buf))
	return buf.Bytes()
}

func postProfile(t *testing.T, r *PluginReceiver, token, name string, pprofData []byte) int {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("profile", "profile.pprof")
	require.NoError(t, err)
	_, _ = fw.Write(pprofData)
	require.NoError(t, mw.Close())
	q := url.Values{"name": {name}, "format": {"pprof"}}
	req, err := http.NewRequest(http.MethodPost, r.ProfilesEndpoint+"/ingest?"+q.Encode(), &body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func storedPluginProfiles(t *testing.T, svc *Service) []*profile.Profile {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(svc.HubDir(), ProfilesDirName, "*.pb.gz"))
	require.NoError(t, err)
	var out []*profile.Profile
	for _, f := range files {
		data, readErr := os.ReadFile(f)
		require.NoError(t, readErr)
		p, parseErr := profile.ParseData(data)
		require.NoError(t, parseErr)
		out = append(out, p)
	}
	return out
}

// Plan 02 E6 acceptance, host side: a plugin's gzip traces and profile push reach the hub and
// the local profiles directory, and nothing goes upstream from the receiver.
func TestPluginReceiverTakesGzipTracesAndProfilesWithoutUpstreamPosts(t *testing.T) {
	upstream, upstreamHits := upstreamCounter(t)
	svc, receiver := pluginReceiverService(t, upstream.URL)

	data, err := proto.Marshal(pluginTraceRequest("kubernetes"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, postTraces(t, receiver, receiver.Token, "gzip", gzipBytes(t, data)))
	require.Equal(t, http.StatusOK, postTraces(t, receiver, "Bearer "+receiver.Token, "", data))

	require.NoError(t, svc.Hub().Flush(context.Background()))
	spans, err := svc.Hub().Store().Spans(context.Background(), store.SpanQuery{Full: true})
	require.NoError(t, err)
	require.NotEmpty(t, spans, "the plugin's span reaches the hub's local store")
	require.Equal(t, "operation", spans[0].Span.GetName())
	var clientIDs []string
	for _, a := range spans[0].Resource.GetAttributes() {
		if a.GetKey() == "omniview.client.id" {
			clientIDs = append(clientIDs, a.GetValue().GetStringValue())
		}
	}
	require.Equal(t, []string{"installation-a"}, clientIDs, "the host's client id replaces the plugin's")

	require.Equal(t, http.StatusOK, postProfile(t, receiver, "Bearer "+receiver.Token,
		"omniview.plugin.kubernetes.cpu{omniview_client_id=x}", testPprof(t)))
	profiles := storedPluginProfiles(t, svc)
	require.Len(t, profiles, 1)
	require.Empty(t, profiles[0].Comments)
	require.Len(t, profiles[0].Sample, 1)
	sample := profiles[0].Sample[0]
	assert.Equal(t, map[string][]string{"span_name": {"plugin.load"}}, sample.Label, "labels outside the allow-list are gone")
	assert.Empty(t, sample.NumLabel)

	assert.Zero(t, upstreamHits.Load(), "the receiver posts nothing upstream")
}

func TestPluginReceiverRefusesWhatIsNotThePluginsOwn(t *testing.T) {
	upstream, upstreamHits := upstreamCounter(t)
	svc, receiver := pluginReceiverService(t, upstream.URL)
	good, err := proto.Marshal(pluginTraceRequest("kubernetes"))
	require.NoError(t, err)
	foreign, err := proto.Marshal(pluginTraceRequest("other"))
	require.NoError(t, err)

	require.Equal(t, http.StatusForbidden, postTraces(t, receiver, "wrong", "", good))
	require.Equal(t, http.StatusBadRequest, postTraces(t, receiver, receiver.Token, "", foreign))
	require.Equal(t, http.StatusUnsupportedMediaType, postTraces(t, receiver, receiver.Token, "br", good))
	require.Equal(t, http.StatusBadRequest, postTraces(t, receiver, receiver.Token, "gzip", good), "not gzip")
	require.Equal(t, http.StatusBadRequest, postTraces(t, receiver, receiver.Token, "gzip",
		gzipBytes(t, make([]byte, pluginTraceLimit+1))), "a gzip bomb is cut at the limit after decoding")
	require.Equal(t, http.StatusBadRequest, postTraces(t, receiver, receiver.Token, "", make([]byte, pluginTraceLimit+1)))
	require.NoError(t, svc.Hub().Flush(context.Background()))
	spans, err := svc.Hub().Store().Spans(context.Background(), store.SpanQuery{Full: true})
	require.NoError(t, err)
	require.Empty(t, spans)

	pp := testPprof(t)
	require.Equal(t, http.StatusForbidden, postProfile(t, receiver, "wrong", "omniview.plugin.kubernetes.cpu", pp))
	require.Equal(t, http.StatusBadRequest, postProfile(t, receiver, receiver.Token, "omniview.plugin.other.cpu", pp))
	require.Equal(t, http.StatusBadRequest, postProfile(t, receiver, receiver.Token, "omniview.plugin.kubernetes.evil", pp))
	require.Equal(t, http.StatusBadRequest, postProfile(t, receiver, receiver.Token, "omniview.plugin.kubernetes.cpu", []byte("junk")))
	require.Equal(t, http.StatusBadRequest, postProfile(t, receiver, receiver.Token, "omniview.plugin.kubernetes.cpu",
		gzipBytes(t, make([]byte, pluginProfileExpanded+1))), "a gzip bomb is cut after decoding")
	require.Empty(t, storedPluginProfiles(t, svc))
	assert.Zero(t, upstreamHits.Load())
}

func TestPluginReceiverProfilesRateAndLevel(t *testing.T) {
	upstream, _ := upstreamCounter(t)
	svc, receiver := pluginReceiverService(t, upstream.URL)
	pp := testPprof(t)
	name := "omniview.plugin.kubernetes.cpu"
	require.Equal(t, http.StatusOK, postProfile(t, receiver, receiver.Token, name, pp))
	require.Equal(t, http.StatusTooManyRequests, postProfile(t, receiver, receiver.Token, name, pp))
	require.Equal(t, http.StatusOK, postProfile(t, receiver, receiver.Token, "omniview.plugin.kubernetes.goroutines", pp),
		"the gap is per profile type")
	require.Len(t, storedPluginProfiles(t, svc), 2)

	svc.Hub().SetLevel(privacy.LevelOff, svc.Hub().Status().LevelSource)
	require.Equal(t, http.StatusOK, postProfile(t, receiver, receiver.Token, "omniview.plugin.kubernetes.alloc_space", pp))
	require.Len(t, storedPluginProfiles(t, svc), 2, "nothing is stored at level off")
}

// The SDK's own exporter, with the env the host gives a plugin, reaches the hub.
func TestPluginReceiverSDKExporter(t *testing.T) {
	upstream, upstreamHits := upstreamCounter(t)
	svc, receiver := pluginReceiverService(t, upstream.URL)
	t.Setenv("OMNIVIEW_TELEMETRY_ENABLED", "true")
	t.Setenv("OMNIVIEW_TELEMETRY_OTLP_ENDPOINT", receiver.TracesEndpoint)
	t.Setenv("OMNIVIEW_TELEMETRY_AUTH_HEADER", "Authorization")
	t.Setenv("OMNIVIEW_TELEMETRY_AUTH_VALUE", receiver.Token)
	t.Setenv("OMNIVIEW_TELEMETRY_PROFILING", "false")
	t.Setenv("OMNIVIEW_PLUGIN_ID", "kubernetes")
	previousProvider, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	defer otel.SetTracerProvider(previousProvider)
	defer otel.SetTextMapPropagator(previousPropagator)
	provider, err := sdktelemetry.InitFromEnv()
	require.NoError(t, err)
	require.NotNil(t, provider)
	_, span := otel.Tracer("test").Start(context.Background(), "sdk.operation")
	identity := span.SpanContext()
	span.End()
	require.NoError(t, provider.Shutdown(context.Background()))
	require.NoError(t, svc.Hub().Flush(context.Background()))
	spans, err := svc.Hub().Store().Spans(context.Background(), store.SpanQuery{Full: true})
	require.NoError(t, err)
	require.Len(t, spans, 1)
	traceID, spanID := identity.TraceID(), identity.SpanID()
	require.Equal(t, traceID[:], spans[0].Span.GetTraceId())
	require.Equal(t, spanID[:], spans[0].Span.GetSpanId())
	require.Zero(t, upstreamHits.Load())
}

func TestPluginReceiverStopsAnsweringAfterClose(t *testing.T) {
	svc := New(Config{UserLevel: privacy.LevelLocal}, "", "", "", false, t.TempDir())
	receiver, err := svc.StartPluginReceiver("kubernetes")
	require.NoError(t, err)
	receiver.Close()
	_, err = http.Post(receiver.TracesEndpoint, "application/x-protobuf", bytes.NewReader(nil))
	require.Error(t, err)
}
