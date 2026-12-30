package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Keep field histograms independent from the local minute buckets. Those may
// straddle opt-in, contain unregistered operations or include local error keys.
// Each all-level consent epoch owns one reader, with no timer or exporter.
type fieldDurations struct {
	reader     *sdkmetric.ManualReader
	histogram  metric.Float64Histogram
	operations map[string]metric.MeasurementOption
}

func newFieldDurations() (*fieldDurations, error) {
	r := sdkmetric.NewManualReader(sdkmetric.WithTemporalitySelector(func(sdkmetric.InstrumentKind) metricdata.Temporality {
		return metricdata.DeltaTemporality
	}))
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(r), sdkmetric.WithView(ExponentialViews()...), sdkmetric.WithExemplarFilter(exemplar.TraceBasedFilter))
	d := &fieldDurations{reader: r, histogram: nil, operations: nil}
	var err error
	d.histogram, err = provider.Meter("omniview.field").Float64Histogram(keys.MetricSpanDuration, metric.WithUnit("ms"))
	if err != nil {
		return nil, err
	}
	// The relay accepts only these bounded operation families. Never use a
	// method name, request parameter, plugin label or status text from a span.
	names := [...]string{
		keys.SpanBindingCall, keys.SpanBindingHandle, keys.SpanBindingResponseWrite,
		keys.SpanBindingThemeRecordsWait, keys.SpanBindingThemeCatalogLocked, keys.SpanBindingThemeClone, keys.SpanBindingThemeReceiptRead,
		keys.SpanFrontendResourceCall, keys.SpanResourceV2ResourceProviderCall, keys.SpanResourceV2ResourceAncillaryCall,
		keys.SpanPluginLoad, keys.SpanPluginInit, keys.SpanPluginHandshake, keys.SpanPluginStart, keys.SpanPluginHealthCheck,
		keys.SpanPluginRPCReceive, keys.SpanPluginRPCComplete,
		keys.SpanKubernetesConnectionCheck, keys.SpanKubernetesConnectionIdentity, keys.SpanKubernetesConnectionLimiter,
		keys.SpanKubernetesConnectionRequest, keys.SpanKubernetesConnectionBackoff, keys.SpanKubernetesConnectionRetry,
		keys.SpanKubernetesConnectionResponse, keys.SpanKubernetesConnectionDecode,
	}
	ops := make(map[string]metric.MeasurementOption, len(names))
	for _, name := range names {
		ops[name] = metric.WithAttributeSet(attribute.NewSet(keys.AttrSpanOperation.String(name)))
	}
	ops["omniview.resource.v2.ResourceProvider/Call"] = metric.WithAttributes(keys.AttrSpanOperation.String(keys.SpanResourceV2ResourceProviderServerCall))
	ops["omniview.resource.v2.ResourceAncillary/Call"] = metric.WithAttributes(keys.AttrSpanOperation.String(keys.SpanResourceV2ResourceAncillaryServerCall))
	d.operations = ops
	return d, nil
}

type fieldObserver struct {
	sdktrace.SpanProcessor
	field *fieldDelivery
}

func (f *fieldDelivery) observe(next sdktrace.SpanProcessor) sdktrace.SpanProcessor {
	if f.base == "" {
		return next
	}
	return fieldObserver{SpanProcessor: next, field: f}
}

func (o fieldObserver) OnEnd(s sdktrace.ReadOnlySpan) {
	o.SpanProcessor.OnEnd(s)
	dst := o.field.active.Load()
	if dst == nil || dst.durations == nil || s.StartTime().Before(dst.since) {
		return
	}
	if op := dst.durations.operations[s.Name()]; op != nil {
		if d := s.EndTime().Sub(s.StartTime()); d >= 0 {
			// The filter keeps exemplars only for sampled spans; the span context carries the ids.
			ctx := trace.ContextWithSpanContext(context.Background(), s.SpanContext())
			dst.durations.histogram.Record(ctx, float64(d)/float64(time.Millisecond), op)
		}
	}
}
