package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Metrics holds all registered application metrics.
type Metrics struct {
	PluginLoadDuration        metric.Float64Histogram
	PluginActive              metric.Int64UpDownCounter
	PluginCrashes             metric.Int64Counter
	PluginQuarantines         metric.Int64Counter
	PluginHealthProbes        metric.Int64Counter
	PluginHealthProbeDuration metric.Float64Histogram
	PluginInstalls            metric.Int64Counter
	PluginInstallDuration     metric.Float64Histogram
	PluginStreamEvents        metric.Int64Counter
	// PluginSessionsUnreferenced counts port forwards asked for without the reference of their resource.
	PluginSessionsUnreferenced metric.Int64Counter
	// PluginManifestTelemetryRejected counts plugin loads that dropped an invalid manifest telemetry block.
	PluginManifestTelemetryRejected metric.Int64Counter

	ResourceOpDuration metric.Float64Histogram
	ResourceOpErrors   metric.Int64Counter

	OperationCalls           metric.Int64Counter
	OperationActive          metric.Int64UpDownCounter
	ResourceRecords          metric.Int64Counter
	PipelineEvents           metric.Int64Counter
	PipelineQueueDuration    metric.Float64Histogram
	PipelineProviderDuration metric.Float64Histogram
	PipelineWork             metric.Int64Counter
	PipelineResponseBytes    metric.Int64Histogram

	// sourceViews holds the sources of the state that the source view measurements sample when they are collected.
	sourceViews *sourceViewRegistry
}

// NewMetrics registers all application metrics with the given MeterProvider.
func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	meter := mp.Meter("omniview")
	var m Metrics
	var err error

	if m.PluginLoadDuration, err = meter.Float64Histogram("omniview.plugin.load_duration",
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(telemetrykeys.MetricPluginLoadDurationBuckets...),
		metric.WithDescription("Plugin load latency"),
	); err != nil {
		return nil, err
	}
	if m.PluginActive, err = meter.Int64UpDownCounter("omniview.plugin.active",
		metric.WithDescription("Currently loaded plugins"),
	); err != nil {
		return nil, err
	}
	if m.PluginCrashes, err = meter.Int64Counter("omniview.plugin.crashes",
		metric.WithDescription("Plugin crash count"),
	); err != nil {
		return nil, err
	}
	if m.PluginQuarantines, err = meter.Int64Counter("omniview.plugin.quarantines",
		metric.WithDescription("Plugin quarantine events"),
	); err != nil {
		return nil, err
	}
	if m.ResourceOpDuration, err = meter.Float64Histogram("omniview.resource.op_duration",
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(telemetrykeys.MetricResourceOpDurationBuckets...),
		metric.WithDescription("Resource operation latency"),
	); err != nil {
		return nil, err
	}
	if m.ResourceOpErrors, err = meter.Int64Counter("omniview.resource.op_errors",
		metric.WithDescription("Failed resource operations"),
	); err != nil {
		return nil, err
	}
	if err = registerMeasurements(meter, &m); err != nil {
		return nil, err
	}
	m.sourceViews = newSourceViewRegistry()
	if err = registerSourceViewMeasurements(meter, m.sourceViews); err != nil {
		return nil, err
	}
	// Fresh sessions must distinguish zero cancellations from missing coverage.
	for _, event := range [...]string{"cancel_interest", "cancel_provider"} {
		m.PipelineEvents.Add(context.Background(), 0, metric.WithAttributes(attribute.String("event", event)))
	}
	activeMetrics.Store(&m)

	return &m, nil
}
