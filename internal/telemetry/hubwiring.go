package telemetry

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// SentDirName is the ledger's directory under the hub directory, where the janitor expects it.
const SentDirName = "sent"

// hubState is the host's telemetry hub (plan 02) once the service has started it: the host's
// global tracer provider, its local store, and the upload side behind the registry's policy.
type hubState struct {
	dir string
	// Integration captures can retain complete cross-process traces. Normal
	// launches leave both controls at the hub's bounded defaults.
	storeRate float64
	keep      sampling.KeepOptions
	// earlier is whether dir held anything when Init started, before the hub created its store.
	earlier bool
	hub     *hub.Hub
	upload  *privacy.PolicyExporter
	// uploadLogs is the upload policy of the hub's events, at the same level as upload.
	uploadLogs  *privacy.PolicyLogExporter
	metrics     metricRoutes
	storeReader *sdkmetric.PeriodicReader
	// log receives the hub's store and janitor errors once the service's logger exists.
	log atomic.Pointer[zap.Logger]
}

// SetHubDir makes Init start the telemetry hub with its store and janitor under dir
// (<state>/telemetry). Call it before Init. Without it the service keeps its own tracer
// provider and nothing is stored locally.
func (s *Service) SetHubDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hubs.dir = dir
	s.cohort.identMu.Lock()
	s.cohort.dir = dir
	s.cohort.identMu.Unlock()
}

// HubDir is the directory SetHubDir gave (<state>/telemetry), or "" when the service has none.
func (s *Service) HubDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hubs.dir
}

// Hub returns the running hub, or nil when the service started without one.
func (s *Service) Hub() *hub.Hub {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hubs.hub
}

// startHub builds the hub at the effective level. Its upload side filters every span through
// the registry's upload policy and hands the survivors to the trace exporter the settings
// chose, which sends nothing unless the user set the level to all and gave an endpoint.
// Callers hold s.mu.
func (s *Service) startHub(ctx context.Context) error {
	policy, err := hostregistry.Policy()
	if err != nil {
		return fmt.Errorf("telemetry registry: %w", err)
	}
	state := s.cfg.Level()
	level := privacy.Level(state.Level)
	upload := privacy.NewPolicyExporter(keepOpen{SpanExporter: s.switchableTraceExp, field: &s.field}, privacy.ExporterOptions{
		Policy:        policy,
		Level:         level,
		Destination:   privacy.DestUpload,
		Scrubber:      nil,
		SlowThreshold: 0,
		MaxValueLen:   0,
		OnDrop:        nil,
	})
	uploadLogs := privacy.NewPolicyLogExporter(keepOpenLogs{Exporter: s.switchableLogExp, field: &s.field}, privacy.ExporterOptions{
		Policy:        policy,
		Level:         level,
		Destination:   privacy.DestUpload,
		Scrubber:      nil,
		SlowThreshold: 0,
		MaxValueLen:   0,
		OnDrop:        nil,
	})
	h, err := hub.New(ctx, hub.Options{ //nolint:exhaustruct // the other options take the hub's defaults
		Dir:         s.hubs.dir,
		Resource:    s.resource,
		Level:       level,
		LevelSource: hubLevelSource(state.Source),
		Upload:      upload,
		UploadLogs:  uploadLogs,
		OnError:     s.hubError,
		Observer:    s.field.observe(s.windows),
		StoreRate:   s.hubs.storeRate,
		Keep:        s.hubs.keep,
	})
	if err != nil {
		return err
	}
	s.hubs.hub, s.hubs.upload, s.hubs.uploadLogs = h, upload, uploadLogs
	local := storeMetricExporter{noopMetricExporter: noopMetricExporter{}, hub: h, resource: hostResource(s.version, s.commit, s.date, s.isDev,
		attribute.String("omniview.build.commit", s.commit))}
	s.hubs.metrics.local = privacy.NewPolicyMetricExporter(local, privacy.ExporterOptions{
		Policy: policy, Level: level, Destination: privacy.DestLocal,
		Scrubber: nil, SlowThreshold: 0, MaxValueLen: 0, OnDrop: nil,
	})
	s.hubs.metrics.upload = privacy.NewPolicyMetricExporter(s.switchableMetricExp, privacy.ExporterOptions{
		Policy: policy, Level: metricUploadLevel(s.cfg), Destination: privacy.DestUpload,
		Scrubber: nil, SlowThreshold: 0, MaxValueLen: 0, OnDrop: nil,
	})
	// From here on, every payload the endpoint accepts is copied to <state>/telemetry/sent (plan 01 §2.9).
	sentTarget.Set(sent.New(filepath.Join(s.hubs.dir, SentDirName)), s.hubError)
	return nil
}

// SentLedger is the sent ledger (plan 01 §2.9) the hub started, or nil before it runs. Uploads that do not go through the exporters
// (crash summaries) write to it too.
func (s *Service) SentLedger() *sent.Ledger { return sentTarget.Ledger() }

func (s *Service) hubError(err error) {
	if log := s.hubs.log.Load(); log != nil {
		log.Warn("telemetry hub error", zap.String(telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err)))
		log.Debug("telemetry hub error detail", zap.String(telemetryutil.LogKeyErrorText, err.Error()))
	}
}

// globalTracerProvider is the tracer provider the host's code gets from otel: the hub's when
// it runs, the service's own otherwise. Callers hold s.mu.
func (s *Service) globalTracerProvider() trace.TracerProvider {
	if s.hubs.hub != nil {
		return s.hubs.hub.TracerProvider()
	}
	return s.tracerProvider
}

// syncHubLevel moves the hub and its upload policy to the effective level.
func (s *Service) syncHubLevel() {
	s.mu.RLock()
	h, upload, uploadLogs, state := s.hubs.hub, s.hubs.upload, s.hubs.uploadLogs, s.cfg.Level()
	s.mu.RUnlock()
	if h == nil {
		return
	}
	level := privacy.Level(state.Level)
	upload.SetLevel(level)
	uploadLogs.SetLevel(level)
	h.SetLevel(level, hubLevelSource(state.Source))
}

func metricUploadLevel(cfg Config) privacy.Level {
	if cfg.Exporting() && cfg.metricsOn() && cfg.OTLPEndpoint != "" {
		return privacy.LevelAll
	}
	return privacy.LevelOff
}

// configureMetrics runs under s.mu after all fallible constructors have succeeded.
// ForceFlush serializes with periodic collection. During the drain, the old local
// policy still applies and neither endpoint can receive the preceding interval.
func (s *Service) configureMetrics(ctx context.Context, cfg Config, next sdkmetric.Exporter) error {
	if s.hubs.hub == nil {
		if next != nil {
			s.swapMetricExporter(next)
		}
		return nil
	}
	r := &s.hubs.metrics
	local := privacy.Level(cfg.Level().Level)
	upload := metricUploadLevel(cfg)
	if (r.local.Level() == privacy.LevelOff && local != privacy.LevelOff) ||
		(upload == privacy.LevelAll && (next != nil || r.upload.Level() != privacy.LevelAll)) {
		old := r.upload.Level()
		r.upload.SetLevel(privacy.LevelOff)
		if err := s.hubs.storeReader.ForceFlush(ctx); err != nil {
			r.upload.SetLevel(old)
			return fmt.Errorf("drain metric interval: %w", err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if next != nil {
		s.swapMetricExporter(next)
	}
	r.local.SetLevel(local)
	r.upload.SetLevel(upload)
	return nil
}

// shutdownHub flushes the hub's store and hands its last upload batch to the trace exporter,
// which the service shuts down after it. Callers hold s.mu.
func (s *Service) shutdownHub(ctx context.Context) error {
	if s.hubs.hub == nil {
		return nil
	}
	return s.hubs.hub.Shutdown(ctx)
}

func hubLevelSource(source string) hub.LevelSource {
	switch source {
	case LevelSourcePolicy:
		return hub.SourcePolicy
	case LevelSourceEnv:
		return hub.SourceEnv
	case LevelSourceRemote:
		return hub.SourceRemote
	default:
		return hub.SourceSettings
	}
}

// keepOpen hands spans to the service's trace exporter without shutting it down: the
// service's tracer provider owns it.
type keepOpen struct {
	sdktrace.SpanExporter
	field *fieldDelivery
}

func (e keepOpen) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if dst := e.field.active.Load(); dst != nil {
		return dst.spans(spans)
	}
	return e.SpanExporter.ExportSpans(ctx, spans)
}

func (keepOpen) Shutdown(context.Context) error { return nil }

// keepOpenLogs hands events to the service's log exporter without shutting it down: the
// service's logger provider owns it.
type keepOpenLogs struct {
	sdklog.Exporter
	field *fieldDelivery
}

func (e keepOpenLogs) Export(ctx context.Context, records []sdklog.Record) error {
	if dst := e.field.active.Load(); dst != nil {
		return dst.logs(records)
	}
	return e.Exporter.Export(ctx, records)
}

func (keepOpenLogs) Shutdown(context.Context) error { return nil }

// hubEventCore is the zap core that turns the log records naming a declared event into OTel
// log records in the hub (eventcore.go), or nil when the service has no hub. Its drops are
// counted in the hub's status. Callers hold s.mu.
func (s *Service) hubEventCore() zapcore.Core {
	h := s.hubs.hub
	if h == nil {
		return nil
	}
	policy, err := hostregistry.Policy()
	if err != nil {
		return nil
	}
	return newEventCore(h.LoggerProvider(), policy.Registry().Events, h.CountDropped)
}
