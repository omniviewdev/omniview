package telemetry

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// NewTracerProvider creates a TracerProvider with a batching span exporter.
func NewTracerProvider(res *resource.Resource, exp sdktrace.SpanExporter) *sdktrace.TracerProvider {
	return sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(exp),
	)
}

// NewMeterProvider creates a MeterProvider with a periodic reader wrapping the given exporter.
func NewMeterProvider(res *resource.Resource, exp sdkmetric.Exporter) *sdkmetric.MeterProvider {
	return meterProvider(res, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)))
}

func meterProvider(res *resource.Resource, readers ...sdkmetric.Option) *sdkmetric.MeterProvider {
	return sdkmetric.NewMeterProvider(append(readers,
		sdkmetric.WithResource(res),
		sdkmetric.WithCardinalityLimit(metricCardinalityLimit),
		sdkmetric.WithView(ExponentialViews()...),
	)...)
}

func (s *Service) applicationMeterProvider() *sdkmetric.MeterProvider {
	var readers []sdkmetric.Option
	var remote sdkmetric.Exporter
	if s.hubs.hub != nil {
		// Only this delta reader can upload. Cumulative diagnostics contain older
		// measurements, including measurements from before consent.
		s.hubs.storeReader = sdkmetric.NewPeriodicReader(&s.hubs.metrics, sdkmetric.WithInterval(time.Minute))
		readers = append(readers, sdkmetric.WithReader(s.hubs.storeReader))
	} else {
		remote = withClientIDMetrics(s.switchableMetricExp, clientIDFromResource(s.resource))
	}
	if s.diagnostics != nil {
		s.diagnostics.SetRemote(remote)
		s.updateDiagnosticsIdentity(s.cfg)
		readers = append(readers, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(s.diagnostics,
			sdkmetric.WithInterval(runtimeMetricsInterval), pluginDiagnosticsReaderOption())))
	} else if remote != nil {
		readers = append(readers, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(remote)))
	}
	return s.buildMeters(readers...)
}

// metricRoutes gives each policy the original delta, never another destination's
// filtered version. The lock keeps replacement and retirement of an endpoint
// from racing its last export, including ForceFlush calls outside the reader loop.
type metricRoutes struct {
	mu            sync.Mutex
	local, upload *privacy.PolicyMetricExporter
}

func (r *metricRoutes) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return r.local.Temporality(k)
}

func (r *metricRoutes) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return r.local.Aggregation(k)
}

func (r *metricRoutes) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	localErr := r.local.Export(ctx, rm)
	if r.upload.Level() != privacy.LevelAll {
		return localErr
	}
	return errors.Join(localErr, r.upload.Export(ctx, rm))
}

func (r *metricRoutes) ForceFlush(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.upload.Level() != privacy.LevelAll {
		return nil
	}
	return r.upload.ForceFlush(ctx)
}

func (r *metricRoutes) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(r.local.Shutdown(ctx), r.upload.Shutdown(ctx))
}

// The service owns the reader. The hub owns the queue and drains it after the final export.
type storeMetricExporter struct {
	noopMetricExporter
	hub      *hub.Hub
	resource *resource.Resource
}

func (storeMetricExporter) Temporality(sdkmetric.InstrumentKind) metricdata.Temporality {
	return metricdata.DeltaTemporality
}

func (e storeMetricExporter) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	// The registry filters instrument data and accepts no caller-supplied resource fields.
	pm := bundle.MetricsToProto(&metricdata.ResourceMetrics{Resource: e.resource, ScopeMetrics: rm.ScopeMetrics})
	e.hub.RecordMetrics(&colmetricpb.ExportMetricsServiceRequest{
		ResourceMetrics: []*metricspb.ResourceMetrics{pm},
	}, store.MetricPoints(pm))
	return nil
}

// exponentialMaxSize is the bucket count of an exponential histogram, the most the registry's
// upload filter keeps when it merges points (privacy.maxExpBuckets).
const exponentialMaxSize = 160

// exponentialMaxScale is the finest scale an exponential histogram starts at; the SDK lowers
// it as the range of recorded values grows.
const exponentialMaxScale = 20

// ExponentialViews gives every histogram the registry declares exponential a base-2
// exponential aggregation. Other histograms keep their explicit buckets.
func ExponentialViews() []sdkmetric.View {
	views := make([]sdkmetric.View, 0, len(telemetrykeys.ExponentialMetrics))
	for _, name := range telemetrykeys.ExponentialMetrics {
		views = append(views, sdkmetric.NewView(
			sdkmetric.Instrument{Name: name}, //nolint:exhaustruct // match by name alone
			sdkmetric.Stream{ //nolint:exhaustruct // keep the instrument's name, unit and attributes
				Aggregation: sdkmetric.AggregationBase2ExponentialHistogram{
					MaxSize: exponentialMaxSize, MaxScale: exponentialMaxScale, NoMinMax: false,
				},
			},
		))
	}
	return views
}

// NewLoggerProvider creates a LoggerProvider with a batching log processor.
func NewLoggerProvider(res *resource.Resource, exp sdklog.Exporter) *sdklog.LoggerProvider {
	return sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exp)),
	)
}

// clientIDMetricExporter adds the installation label only on the remote path.
// The diagnostics collector can retain the original, unmodified measurements.
type clientIDMetricExporter struct {
	sdkmetric.Exporter
	id string
}

func withClientIDMetrics(exp sdkmetric.Exporter, id string) sdkmetric.Exporter {
	if id == "" {
		return exp
	}
	return &clientIDMetricExporter{Exporter: exp, id: id}
}

func clientIDAttributes(set attribute.Set, id string) attribute.Set {
	attrs := set.ToSlice()
	attrs = append(attrs, attribute.String("omniview_client_id", id))
	return attribute.NewSet(attrs...)
}

func labelPoints[N int64 | float64](points []metricdata.DataPoint[N], id string) []metricdata.DataPoint[N] {
	points = slices.Clone(points)
	for i := range points {
		points[i].Attributes = clientIDAttributes(points[i].Attributes, id)
	}
	return points
}

func labelHistograms[N int64 | float64](
	points []metricdata.HistogramDataPoint[N], id string,
) []metricdata.HistogramDataPoint[N] {
	points = slices.Clone(points)
	for i := range points {
		points[i].Attributes = clientIDAttributes(points[i].Attributes, id)
	}
	return points
}

func labelExponentialHistograms[N int64 | float64](
	points []metricdata.ExponentialHistogramDataPoint[N], id string,
) []metricdata.ExponentialHistogramDataPoint[N] {
	points = slices.Clone(points)
	for i := range points {
		points[i].Attributes = clientIDAttributes(points[i].Attributes, id)
	}
	return points
}

func (e *clientIDMetricExporter) Export(ctx context.Context, original *metricdata.ResourceMetrics) error {
	rm := *original
	rm.ScopeMetrics = slices.Clone(original.ScopeMetrics)
	for i := range rm.ScopeMetrics {
		scope := &rm.ScopeMetrics[i]
		scope.Metrics = slices.Clone(scope.Metrics)
		for j := range scope.Metrics {
			metric := &scope.Metrics[j]
			switch data := metric.Data.(type) {
			case metricdata.Gauge[int64]:
				data.DataPoints = labelPoints(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Gauge[float64]:
				data.DataPoints = labelPoints(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Sum[int64]:
				data.DataPoints = labelPoints(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Sum[float64]:
				data.DataPoints = labelPoints(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Histogram[int64]:
				data.DataPoints = labelHistograms(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Histogram[float64]:
				data.DataPoints = labelHistograms(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.ExponentialHistogram[int64]:
				data.DataPoints = labelExponentialHistograms(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.ExponentialHistogram[float64]:
				data.DataPoints = labelExponentialHistograms(data.DataPoints, e.id)
				metric.Data = data
			case metricdata.Summary:
				data.DataPoints = slices.Clone(data.DataPoints)
				for k := range data.DataPoints {
					data.DataPoints[k].Attributes = clientIDAttributes(data.DataPoints[k].Attributes, e.id)
				}
				metric.Data = data
			}
		}
	}
	return e.Exporter.Export(ctx, &rm)
}
