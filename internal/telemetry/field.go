package telemetry

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/telemetry/fieldgateway"
	"github.com/omniviewdev/omniview/internal/telemetry/fieldspool"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The hub feeds only its policy-filtered batches here. The ordinary zap, trace
// and diagnostics exporters remain exclusively for a user or policy collector.
type fieldDelivery struct {
	profiles fieldProfiles // guarded by Service.mu
	base     string
	reader   *sdkmetric.PeriodicReader
	active   atomic.Pointer[fieldSession]
}

type fieldSession struct {
	client         *fieldgateway.Client
	level          privacy.Level
	since          time.Time
	resource       *resourcepb.Resource
	queue          *fieldspool.Queue
	metrics        *privacy.PolicyMetricExporter
	healthSnapshot time.Time // protected by pluginDiagnostics
	durations      *fieldDurations
}

// SetFieldGateway selects the hosted fallback for a packaged UI Next installation before Init.
func (s *Service) SetFieldGateway(base string) { s.field.base = base }

func fieldLevel(c Config) privacy.Level {
	if c.OTLPEndpoint != "" || c.policyEndpoint() || c.LevelInputs.PolicyWarning != "" || !c.UserLevel.AtLeast(privacy.LevelError) {
		return privacy.LevelOff
	}
	level := privacy.Level(c.Level().Level)
	if !level.AtLeast(privacy.LevelError) {
		return privacy.LevelOff
	}
	if !c.UserLevel.AtLeast(level) {
		return privacy.LevelOff
	}
	return level
}

func (f *fieldDelivery) stop(purge bool) error {
	if dst := f.active.Swap(nil); dst != nil {
		return dst.queue.Close(purge)
	}
	return nil
}

func (s *Service) stopFieldIfChanged(cfg Config) error {
	// Revoke the profile transport before the SDK flushes on Stop, even if
	// preparing a replacement collector or purging the spool later fails.
	if !cfg.Profiling || fieldLevel(cfg) != privacy.LevelAll || cfg.PyroscopeEndpoint != "" {
		s.stopFieldProfiles()
	}
	if dst := s.field.active.Load(); dst != nil && dst.level != fieldLevel(cfg) {
		return s.field.stop(true)
	}
	return nil
}

// configureField runs under s.mu. Never replay performance batches after a
// downgrade, including a change made while the application was not running.
func (s *Service) configureField(ctx context.Context, cfg Config, since time.Time) error {
	if err := s.configureFieldSession(ctx, cfg, since); err != nil {
		return err
	}
	dst := s.field.active.Load()
	if dst == nil || dst.level != privacy.LevelAll || !cfg.Profiling || cfg.PyroscopeEndpoint != "" || s.field.profiles.profiler != nil {
		return nil
	}
	return s.startFieldProfiles(dst)
}

func (s *Service) configureFieldSession(ctx context.Context, cfg Config, since time.Time) error {
	f := &s.field
	if f.base == "" || f.active.Load() != nil || s.hubs.dir == "" {
		return nil
	}
	root := filepath.Join(s.hubs.dir, "spool", "field")
	level := fieldLevel(cfg)
	if level == privacy.LevelOff || MachineEmulated() {
		// Settings and environment changes do not pass through the consent
		// sheet. Retire the installation token on a local-only transition too.
		purgeErr := fieldspool.Purge(root)
		ids, err := s.Identity()
		if err != nil {
			return errors.Join(purgeErr, err)
		}
		state := cfg.Level()
		_, err = ids.SetLevel(privacy.Level(state.Level), identitySource(state.Source))
		return errors.Join(purgeErr, err)
	}
	if s.hubs.hub == nil || f.reader == nil {
		return errors.New("field delivery requires telemetry hub")
	}
	other := privacy.LevelAll
	if level == privacy.LevelAll {
		other = privacy.LevelError
	}
	if err := fieldspool.Purge(filepath.Join(root, string(other))); err != nil {
		return err
	}
	ids, err := s.Identity()
	if err != nil {
		return err
	}
	state := cfg.Level()
	if _, err = ids.SetLevel(privacy.Level(state.Level), identitySource(state.Source)); err != nil {
		return err
	}
	policy, err := hostregistry.Policy()
	if err != nil {
		return err
	}
	// Drop the partial interval accumulated before consent. The local cumulative
	// reader is independent and must not be reset with this reader.
	var durations *fieldDurations
	if level == privacy.LevelAll {
		if err = f.reader.ForceFlush(ctx); err != nil {
			return err
		}
		durations, err = newFieldDurations()
		if err != nil {
			return err
		}
	}
	client := fieldgateway.New(f.base, ids, &sentTarget)
	q, err := fieldspool.New(filepath.Join(root, string(level)), client.Send)
	if err != nil {
		return err
	}
	// Rebuild resource metadata from trusted, low-cardinality values only. Do
	// not forward environment attributes, the local session or deployment tag.
	attrs := append(Machine().Attributes(), semconv.ServiceName(fieldServiceName),
		semconv.ServiceVersion(s.version), telemetrykeys.AttrChannel.String("feature-ui-next"))
	res := new(resourcepb.Resource)
	res.Attributes = store.AttributesToOTLP(attrs)
	dst := &fieldSession{client: client, level: level, since: since, queue: q, metrics: nil, resource: res, durations: durations, healthSnapshot: time.Time{}}
	dst.metrics = privacy.NewPolicyMetricExporter(fieldMetrics{noopMetricExporter: noopMetricExporter{}, dst: dst}, privacy.ExporterOptions{
		Policy: policy, Level: level, Destination: privacy.DestUpload,
		Scrubber: nil, SlowThreshold: 0, MaxValueLen: 0, OnDrop: nil,
	})
	// A downgrade takes effect before the new destination becomes visible.
	s.hubs.upload.SetLevel(level)
	s.hubs.uploadLogs.SetLevel(level)
	f.active.Store(dst)
	return nil
}

func (d *fieldSession) enqueue(signal string, msg proto.Message) error {
	body, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	return d.queue.Enqueue(signal, body)
}

func (d *fieldSession) spans(spans []sdktrace.ReadOnlySpan) error {
	// Policy exporters own these filtered slices. A mixed batch can span an
	// opt-in; retain only the new records, not the preceding local interval.
	spans = slices.DeleteFunc(spans, func(span sdktrace.ReadOnlySpan) bool { return span.StartTime().Before(d.since) })
	if len(spans) == 0 {
		return nil
	}
	req := store.SpansToOTLP(spans)
	var stalls []*logspb.LogRecord
	for _, batch := range req.GetResourceSpans() {
		batch.Resource = d.resource
		for _, scope := range batch.GetScopeSpans() {
			for _, span := range scope.GetSpans() {
				// These are the hosted relay's always-retained names. Keep
				// the registry names locally and for custom collectors.
				switch span.GetName() {
				case telemetrykeys.SpanAppStartupPhase:
					span.Name = "startup.phase"
				case telemetrykeys.SpanAppStartup:
					span.Name = "startup"
				case telemetrykeys.SpanAppStall:
					switch scope.GetScope().GetName() {
					case "github.com/omniviewdev/omniview/internal/telemetry/stall", "github.com/omniviewdev/omniview/internal/telemetry/heartbeat":
					default:
						continue
					}
					span.Name = "stall"
					if d.level == privacy.LevelAll {
						// Project only a selected, policy-filtered stall. A
						// separate log at detection time could outlive a
						// rejected trace. Never copy attributes or snapshot paths.
						stalls = append(stalls, &logspb.LogRecord{ //nolint:exhaustruct // Only event metadata and correlation IDs may leave the host.
							EventName: telemetrykeys.EventStallDetected, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO,
							TimeUnixNano: span.GetEndTimeUnixNano(), ObservedTimeUnixNano: span.GetEndTimeUnixNano(),
							TraceId: span.GetTraceId(), SpanId: span.GetSpanId(),
						})
					}
				}
			}
		}
	}
	if err := d.enqueue(sent.SignalTraces, req); err != nil || len(stalls) == 0 {
		return err
	}
	return d.enqueue(sent.SignalLogs, &collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: d.resource, ScopeLogs: []*logspb.ScopeLogs{{LogRecords: stalls}},
	}}})
}

func (d *fieldSession) logs(records []sdklog.Record) error {
	records = slices.DeleteFunc(records, func(r sdklog.Record) bool { return r.ObservedTimestamp().Before(d.since) })
	if len(records) == 0 {
		return nil
	}
	req := store.LogsToOTLP(records)
	for _, batch := range req.GetResourceLogs() {
		batch.Resource = d.resource
	}
	return d.enqueue(sent.SignalLogs, req)
}

func (s *Service) buildMeters(opts ...sdkmetric.Option) *sdkmetric.MeterProvider {
	if s.field.base != "" {
		reader := new(fieldReader)
		reader.service = s
		s.field.reader = sdkmetric.NewPeriodicReader(reader, sdkmetric.WithInterval(time.Minute), sdkmetric.WithProducer(reader))
		opts = append(opts, sdkmetric.WithReader(s.field.reader))
	}
	return meterProvider(s.resource, opts...)
}

type fieldReader struct {
	noopMetricExporter
	service *Service
	last    fieldspool.Stats
}

// Produce samples only host-defined readiness observations. The local diagnostics
// producer also carries plugin-defined names, labels and lifetime aggregates,
// which cannot be treated as deltas from the field reader's consent interval.
func (r *fieldReader) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	dst := r.service.field.active.Load()
	if dst == nil || dst.level != privacy.LevelAll {
		return nil, nil
	}
	return dst.fieldPluginHealth(), nil
}

func (fieldReader) Temporality(sdkmetric.InstrumentKind) metricdata.Temporality {
	return metricdata.DeltaTemporality
}
func (r *fieldReader) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	dst := r.service.field.active.Load()
	if dst == nil {
		return nil
	}
	stats := dst.queue.Stats()
	if stats != r.last {
		r.last = stats
		if log := r.service.hubs.log.Load(); log != nil {
			log.Info("field telemetry delivery", zap.Int("pending", stats.Pending), zap.Int64("bytes", stats.Bytes),
				zap.Uint64("sent", stats.Sent), zap.Uint64("retried", stats.Retried), zap.Uint64("failed", stats.Failed), zap.Uint64("dropped", stats.Dropped))
		}
	}
	if dst.level != privacy.LevelAll {
		return nil
	}
	var durations metricdata.ResourceMetrics
	if err := dst.durations.reader.Collect(ctx, &durations); err != nil {
		return err
	}
	rm.ScopeMetrics = append(rm.ScopeMetrics, durations.ScopeMetrics...)
	return dst.metrics.Export(ctx, rm)
}

// exportFrontend sends one batch through the same policy and spool as the
// periodic reader. The field exporter supplies the trusted host resource.
// Queue failures count as drops, not page retries of already stored points.
func (d *fieldSession) exportFrontend(metrics []metricdata.Metrics) {
	_ = d.metrics.Export(context.Background(), &metricdata.ResourceMetrics{
		Resource: resource.Empty(),
		ScopeMetrics: []metricdata.ScopeMetrics{{
			Scope:   instrumentation.Scope{Name: frontendScope}, //nolint:exhaustruct // name only
			Metrics: metrics,
		}},
	})
}

type fieldMetrics struct {
	noopMetricExporter
	dst *fieldSession
}

func (e fieldMetrics) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	data := bundle.MetricsToProto(rm)
	data.Resource = e.dst.resource
	for _, scope := range data.GetScopeMetrics() {
		for _, m := range scope.GetMetrics() {
			for _, point := range m.GetHistogram().GetDataPoints() {
				linkExemplars(point.GetExemplars())
			}
			for _, point := range m.GetExponentialHistogram().GetDataPoints() {
				linkExemplars(point.GetExemplars())
			}
			for _, point := range m.GetSum().GetDataPoints() {
				linkExemplars(point.GetExemplars())
			}
			for _, point := range m.GetGauge().GetDataPoints() {
				linkExemplars(point.GetExemplars())
			}
		}
	}
	return e.dst.enqueue(sent.SignalMetrics, &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{data}})
}

// Cloud's managed Prometheus datasource links traceID, whereas OTLP
// translates TraceId to trace_id. Add the alias only to exemplars, never
// to series labels. The converter already validated both IDs and discarded
// untrusted filtered attributes.
func linkExemplars(exemplars []*metricspb.Exemplar) {
	for _, ex := range exemplars {
		ex.FilteredAttributes = []*commonpb.KeyValue{{
			Key: "traceID", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: hex.EncodeToString(ex.GetTraceId())}},
		}}
	}
}
