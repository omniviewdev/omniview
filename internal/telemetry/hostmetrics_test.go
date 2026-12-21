package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/omniviewdev/omniview/internal/diagnostics"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

type hostMetricSink struct {
	noopMetricExporter
	mu        sync.Mutex
	batches   []*metricspb.ResourceMetrics
	failure   error
	shutdowns int
}

func (r *hostMetricSink) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, bundle.MetricsToProto(rm))
	return r.failure
}

func (r *hostMetricSink) Shutdown(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shutdowns++
	return nil
}

func (r *hostMetricSink) metrics(t *testing.T, name string) []*metricspb.Metric {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var result []*metricspb.Metric
	for _, batch := range r.batches {
		payload := batch.String()
		require.NotContains(t, payload, identity.SessionID())
		require.NotContains(t, payload, "fixture-private")
		require.NotContains(t, payload, "omniview.build.commit")
		for _, scope := range batch.GetScopeMetrics() {
			for _, m := range scope.GetMetrics() {
				if m.GetName() == name {
					result = append(result, m)
				}
			}
		}
	}
	return result
}

func startMetricHost(t *testing.T, dir string) (*Service, metric.Int64Counter) {
	t.Helper()
	t.Cleanup(resetGlobalOTel)
	d, err := diagnostics.New(diagnostics.Options{Directory: t.TempDir(), Identity: diagnostics.Identity{
		SessionID: identity.SessionID(), Version: "1.2.3", Revision: "abc1234", BuildDate: "2026-01-01",
	}})
	require.NoError(t, err)
	s := New(Config{UserLevel: privacy.LevelLocal, ClientID: "fixture-private"}, "1.2.3", "abc1234", "2026-01-01", true, t.TempDir())
	s.SetHubDir(dir)
	s.SetDiagnostics(d)
	require.NoError(t, s.Init(context.Background()))
	t.Cleanup(func() {
		if otel.GetMeterProvider() == s.meterProvider {
			_ = s.Shutdown(context.Background())
		}
	})
	require.NotNil(t, s.Hub())
	counter, err := otel.Meter("host.fixture").Int64Counter(keys.MetricStallCount, metric.WithUnit(keys.MetricStallCountUnit))
	require.NoError(t, err)
	return s, counter
}

func storedHostMetric(t *testing.T, dir, name string) []store.MetricResult {
	t.Helper()
	results, err := store.NewReader(filepath.Join(dir, hub.StoreDirName)).Metrics(context.Background(), store.MetricQuery{Name: name})
	require.NoError(t, err)
	return results
}

func enableMetricSink(t *testing.T, s *Service, endpoint string) *hostMetricSink {
	t.Helper()
	sink := new(hostMetricSink)
	previous := newMetricExporter
	defer func() { newMetricExporter = previous }()
	newMetricExporter = func(context.Context, string, map[string]string) (sdkmetric.Exporter, error) { return sink, nil }
	require.NoError(t, s.ApplyConfig(context.Background(), Config{UserLevel: privacy.LevelAll, Metrics: true, OTLPEndpoint: endpoint}))
	return sink
}

func nonFixtureMetric(m diagnostics.Metric) bool {
	switch m.Name {
	case keys.MetricStallCount, keys.MetricProcessMemoryRss, keys.MetricSessionCount, keys.MetricStartupPhaseDuration:
		return false
	default:
		return true
	}
}

// Set OVPERF_HOST_STORE to a fresh directory to export the closed metric segments for ovperf.
func TestHostMetricStore(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	sink := enableMetricSink(t, s, "fixture.invalid:4318")
	// Use the real startup instruments with synthetic timing and no unrelated traces.
	origin := time.Now().Add(-time.Second)
	join, err := startup.New(startup.Options{
		Origin: origin, Meter: otel.GetMeterProvider(), Kind: keys.StartupKindNormal, Expect: []startup.Phase{startup.WindowShown},
	})
	require.NoError(t, err)
	join.Observe(startup.WindowShown, origin.Add(500*time.Millisecond))
	join.Close()
	meter := otel.Meter("host.fixture")
	rss, err := meter.Int64Histogram(keys.MetricProcessMemoryRss, metric.WithUnit(keys.MetricProcessMemoryRssUnit))
	require.NoError(t, err)
	unknown, err := meter.Int64Counter("fixture.undeclared")
	require.NoError(t, err)
	unknown.Add(ctx, 9)
	before := time.Now()
	for i, increment := range []int64{3, 2} {
		counter.Add(ctx, increment, metric.WithAttributes(attribute.String("undeclared", "fixture-private")))
		for _, kind := range keys.ProcessTypeValues {
			rss.Record(ctx, 1<<(20+i), metric.WithAttributes(keys.AttrProcessType.String(kind)))
		}
		require.NoError(t, s.meterProvider.ForceFlush(ctx))
		snapshot := s.diagnostics.GetSnapshot()
		points := map[string][]diagnostics.Point{}
		for _, m := range snapshot.Metrics {
			points[m.Name] = m.Points
		}
		require.Len(t, points[keys.MetricStallCount], 1)
		require.InDelta(t, []float64{3, 5}[i], points[keys.MetricStallCount][0].Value, 0)
		require.Len(t, points[keys.MetricProcessMemoryRss], len(keys.ProcessTypeValues))
		for _, p := range points[keys.MetricProcessMemoryRss] {
			require.Equal(t, uint64(i+1), p.Count)
			require.Contains(t, p.Bounds, math.Exp2(float64(20+i)))
		}
	}
	remote := sink.metrics(t, keys.MetricStallCount)
	require.Len(t, remote, 2)
	for i, m := range remote {
		require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, m.GetSum().GetAggregationTemporality())
		require.Equal(t, []int64{3, 2}[i], m.GetSum().GetDataPoints()[0].GetAsInt())
	}
	remoteRSS := sink.metrics(t, keys.MetricProcessMemoryRss)
	require.Len(t, remoteRSS, 2)
	require.Equal(t, uint64(1), remoteRSS[1].GetExponentialHistogram().GetDataPoints()[0].GetCount())
	require.Empty(t, sink.metrics(t, "fixture.undeclared"))
	dest := os.Getenv("OVPERF_HOST_STORE")
	var history diagnostics.History
	if dest != "" {
		history = s.diagnostics.GetHistory()
		require.Len(t, history.Samples, 2)
		for i := range history.Samples {
			sample := &history.Samples[i]
			// Keep only synthetic host instruments, not observations of the test runner.
			sample.Metrics = slices.DeleteFunc(sample.Metrics, nonFixtureMetric)
		}
	}
	require.NoError(t, s.Shutdown(ctx))
	require.Len(t, sink.metrics(t, keys.MetricStallCount), 2, "shutdown must not resend an already collected delta")
	require.Equal(t, 1, sink.shutdowns)
	require.Empty(t, storedHostMetric(t, dir, "fixture.undeclared"))
	sessions := storedHostMetric(t, dir, keys.MetricSessionCount)
	require.Len(t, sessions, 1)
	require.Equal(t, int64(1), sessions[0].Metric.GetSum().GetDataPoints()[0].GetAsInt())
	counts := storedHostMetric(t, dir, keys.MetricStallCount)
	histograms := storedHostMetric(t, dir, keys.MetricProcessMemoryRss)
	require.Len(t, counts, 2)
	require.Len(t, histograms, 2)
	for i, result := range counts {
		attrs := map[string]string{}
		for _, kv := range result.Resource.GetAttributes() {
			attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
		}
		require.Equal(t, identity.SessionID(), attrs["service.instance.id"])
		require.Equal(t, "1.2.3", attrs["service.version"])
		require.Equal(t, "abc1234", attrs["omniview.git_commit"])
		require.Equal(t, "abc1234", attrs["omniview.build.commit"])
		require.Equal(t, Machine().PerfTier(), attrs["omniview.machine.perf_tier"])
		require.NotContains(t, attrs, "omniview.client.id")
		sum := result.Metric.GetSum()
		require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, sum.GetAggregationTemporality())
		require.Len(t, sum.GetDataPoints(), 1)
		p := sum.GetDataPoints()[0]
		require.Empty(t, p.GetAttributes())
		require.Equal(t, []int64{2, 3}[i], p.GetAsInt())
		require.Positive(t, p.GetStartTimeUnixNano())
		require.Less(t, p.GetStartTimeUnixNano(), p.GetTimeUnixNano())
		require.True(t, result.Time.After(before) && !result.Time.After(time.Now()))
		h := histograms[i].Metric.GetExponentialHistogram()
		require.Equal(t, sum.GetAggregationTemporality(), h.GetAggregationTemporality())
		var kinds []string
		for _, point := range h.GetDataPoints() {
			require.Len(t, point.GetAttributes(), 1)
			kinds = append(kinds, point.GetAttributes()[0].GetValue().GetStringValue())
			require.Equal(t, uint64(1), point.GetCount())
			require.Equal(t, []uint64{1}, point.GetPositive().GetBucketCounts())
			upper := math.Exp2(float64(point.GetPositive().GetOffset()+1) * math.Exp2(-float64(point.GetScale())))
			require.InDelta(t, math.Exp2(float64(21-i)), upper, 0)
			require.InDelta(t, upper, point.GetSum(), 0)
		}
		require.ElementsMatch(t, keys.ProcessTypeValues, kinds)
	}
	require.Equal(t, counts[1].Metric.GetSum().GetDataPoints()[0].GetTimeUnixNano(), counts[0].Metric.GetSum().GetDataPoints()[0].GetStartTimeUnixNano())
	if dest != "" {
		const signal = string(store.SignalMetrics)
		require.NoError(t, os.CopyFS(filepath.Join(dest, signal), os.DirFS(filepath.Join(dir, hub.StoreDirName, signal))))
		data, marshalErr := json.Marshal(history)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(data), "fixture-private")
		f, openErr := os.OpenFile(filepath.Join(dest, "history.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		require.NoError(t, openErr)
		_, err = f.Write(data)
		require.NoError(t, f.Close())
		require.NoError(t, err)
	}
}

func TestHostMetricLevelAndRestart(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	require.NoError(t, s.ApplyConfig(ctx, Config{UserLevel: privacy.LevelOff}))
	counter.Add(ctx, 19)
	require.NoError(t, s.ApplyConfig(ctx, Config{UserLevel: privacy.LevelLocal}))
	counter.Add(ctx, 3)
	sink := enableMetricSink(t, s, "fixture.invalid:4318")
	counter.Add(ctx, 2)
	require.NoError(t, s.meterProvider.ForceFlush(ctx))
	require.NoError(t, s.ApplyConfig(ctx, Config{UserLevel: privacy.LevelLocal}))
	counter.Add(ctx, 1)
	require.NoError(t, s.Shutdown(ctx))
	remote := sink.metrics(t, keys.MetricStallCount)
	require.Len(t, remote, 1)
	require.Equal(t, int64(2), remote[0].GetSum().GetDataPoints()[0].GetAsInt(), "never upload the off or local intervals")
	require.Equal(t, 1, sink.shutdowns)
	s, counter = startMetricHost(t, dir)
	counter.Add(ctx, 4)
	require.NoError(t, s.Shutdown(ctx))
	var values []int64
	for _, r := range storedHostMetric(t, dir, keys.MetricStallCount) {
		values = append(values, r.Metric.GetSum().GetDataPoints()[0].GetAsInt())
	}
	require.Equal(t, []int64{4, 1, 2, 3}, values)
}

func TestHostMetricEndpointRotationAndShutdown(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	first := enableMetricSink(t, s, "first.invalid:4318")
	counter.Add(ctx, 5)
	require.NoError(t, s.meterProvider.ForceFlush(ctx))
	counter.Add(ctx, 7)
	second := enableMetricSink(t, s, "second.invalid:4318")
	counter.Add(ctx, 11)
	require.NoError(t, s.Shutdown(ctx))
	require.Equal(t, 1, first.shutdowns)
	require.Equal(t, 1, second.shutdowns)
	batches := second.metrics(t, keys.MetricStallCount)
	require.Len(t, batches, 1)
	require.Equal(t, int64(11), batches[0].GetSum().GetDataPoints()[0].GetAsInt())
	require.Len(t, storedHostMetric(t, dir, keys.MetricStallCount), 3)
}

func TestHostMetricUploadFailureKeepsLocalDelta(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	sink := enableMetricSink(t, s, "first.invalid:4318")
	sink.failure = errors.New("upload failed")
	counter.Add(ctx, 7)
	require.ErrorIs(t, s.meterProvider.ForceFlush(ctx), sink.failure)
	second := enableMetricSink(t, s, "second.invalid:4318")
	counter.Add(ctx, 2)
	require.NoError(t, s.Shutdown(ctx))
	results := storedHostMetric(t, dir, keys.MetricStallCount)
	require.Len(t, results, 2)
	require.Equal(t, int64(7), results[1].Metric.GetSum().GetDataPoints()[0].GetAsInt())
	batches := second.metrics(t, keys.MetricStallCount)
	require.Len(t, batches, 1)
	require.Equal(t, int64(2), batches[0].GetSum().GetDataPoints()[0].GetAsInt())
}

func TestHostMetricDiskPressure(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	res := hostResource("1.2.3", "abc1234", "2026-01-01", true)
	h, err := hub.New(ctx, hub.Options{
		Dir: dir, Resource: res, Level: privacy.LevelLocal,
		FreeSpace: func(string) (uint64, error) { return 1, nil },
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(ctx) })
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	sink := new(hostMetricSink)
	mp := NewMeterProvider(res, &metricRoutes{
		local: privacy.NewPolicyMetricExporter(storeMetricExporter{hub: h, resource: res}, privacy.ExporterOptions{
			Policy: policy, Level: privacy.LevelAll, Destination: privacy.DestLocal,
		}),
		upload: privacy.NewPolicyMetricExporter(sink, privacy.ExporterOptions{
			Policy: policy, Level: privacy.LevelAll, Destination: privacy.DestUpload,
		}),
	})
	counter, err := mp.Meter("host.fixture").Int64Counter(keys.MetricStallCount)
	require.NoError(t, err)
	counter.Add(ctx, 3)
	require.NoError(t, mp.Shutdown(ctx))
	require.NoError(t, h.Flush(ctx))
	require.Equal(t, uint64(1), h.Status().Dropped[hub.DropLowDisk])
	require.Equal(t, uint64(1), h.Status().DroppedPoints[hub.DropLowDisk])
	require.Empty(t, storedHostMetric(t, dir, keys.MetricStallCount))
	batches := sink.metrics(t, keys.MetricStallCount)
	require.Len(t, batches, 1)
	require.Equal(t, int64(3), batches[0].GetSum().GetDataPoints()[0].GetAsInt())
}

func TestHostMetricConcurrentOptIn(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	counter.Add(ctx, 19)
	done := make(chan error, 1)
	go func() { done <- s.meterProvider.ForceFlush(ctx) }()
	sink := enableMetricSink(t, s, "fixture.invalid:4318")
	counter.Add(ctx, 2)
	require.NoError(t, <-done)
	require.NoError(t, s.Shutdown(ctx))
	batches := sink.metrics(t, keys.MetricStallCount)
	require.Len(t, batches, 1)
	require.Equal(t, int64(2), batches[0].GetSum().GetDataPoints()[0].GetAsInt())
}

func TestHostMetricConcurrentCollection(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, counter := startMetricHost(t, dir)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range cap(errs) {
		wg.Go(func() {
			counter.Add(ctx, 1)
			errs <- s.meterProvider.ForceFlush(ctx)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, s.Shutdown(ctx))
	var total int64
	for _, r := range storedHostMetric(t, dir, keys.MetricStallCount) {
		total += r.Metric.GetSum().GetDataPoints()[0].GetAsInt()
	}
	require.Equal(t, int64(cap(errs)), total)
}
