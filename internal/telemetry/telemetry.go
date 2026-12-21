package telemetry

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/pyroscope-go"
	"go.opentelemetry.io/contrib/bridges/otelzap"
	otelruntime "go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	noopmeter "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	nooptrace "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/diagnostics"
	"github.com/omniviewdev/omniview/internal/telemetry/profwindow"
	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Rotation limits for the omniview.log file.
const (
	logMaxSizeMB           = 50
	logMaxBackups          = 3
	logMaxAgeDays          = 14
	metricCardinalityLimit = 128

	// runtimeMetricsInterval is the minimum interval between runtime MemStats reads.
	// It matches local diagnostics sampling so cumulative allocation counters
	// advance between samples instead of repeating a cached read.
	runtimeMetricsInterval = 2 * time.Second
)

// Service is the top-level telemetry orchestrator. It initialises tracing,
// metrics, log shipping, profiling and a triple-core Zap logger.
type Service struct {
	cfg     Config
	version string
	commit  string
	date    string
	isDev   bool
	logDir  string

	resource       *resource.Resource
	tracerProvider *sdktrace.TracerProvider
	meterProvider  *sdkmetric.MeterProvider
	loggerProvider *sdklog.LoggerProvider
	profiler       *pyroscope.Profiler
	zapLogger      *zap.Logger
	otelLevel      *zap.AtomicLevel // hot-togglable OTel core level

	switchableTraceExp  *SwitchableSpanExporter
	switchableMetricExp *SwitchableMetricExporter
	switchableLogExp    *SwitchableLogExporter

	diagnostics *diagnostics.Service
	mu          sync.RWMutex
	level       levelPublisher
	hubs        hubState // the telemetry hub, when SetHubDir gave it a directory (hubwiring.go)
	field       fieldDelivery
	heartbeat   atomic.Pointer[Heartbeat] // the IPC heartbeat, once StartHeartbeat ran (heartbeat.go)
	startup     *startup.Join             // this launch's startup phases, once StartStartup ran (startupwiring.go)
	cohort      cohortState               // the host's profiling cohort (cohort.go)
	windows     *profwindow.Watcher       // the triggers of the profiling windows (profwindow.go)
}

// New creates a telemetry Service. Call Init to start it.
// logDir is the directory where log files are stored.
func New(cfg Config, version, commit, date string, isDev bool, logDir string) *Service {
	return &Service{
		cfg:     cfg,
		version: version,
		commit:  commit,
		date:    date,
		isDev:   isDev,
		logDir:  logDir,

		resource:            nil,
		tracerProvider:      nil,
		meterProvider:       nil,
		loggerProvider:      nil,
		profiler:            nil,
		zapLogger:           nil,
		otelLevel:           nil,
		switchableTraceExp:  nil,
		switchableMetricExp: nil,
		switchableLogExp:    nil,
		mu:                  sync.RWMutex{},
		level:               levelPublisher{}, //nolint:exhaustruct // The other fields start at their zero values.
		hubs:                hubState{},       //nolint:exhaustruct // Set by SetHubDir and Init.
		field:               fieldDelivery{base: "", reader: nil, active: atomic.Pointer[fieldSession]{}},
		heartbeat:           atomic.Pointer[Heartbeat]{},
		startup:             nil,
		cohort:              cohortState{}, //nolint:exhaustruct // The fields start at their zero values.
		windows:             newWindowWatcher(),
	}
}

// Init bootstraps all configured telemetry subsystems and sets OTel globals.
func (s *Service) Init(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !IsValidClientID(s.cfg.ClientID) {
		return errors.New("invalid telemetry client ID")
	}

	otel.SetTextMapPropagator(propagation.TraceContext{})

	res, err := NewResource(s.version, s.commit, s.date, s.isDev)
	if err != nil {
		return err
	}
	s.resource = resourceWithClientID(res, s.cfg.ClientID)

	// Always initialize switchable exporters and providers so ApplyConfig can
	// hot-swap exporters even when telemetry starts disabled.
	s.switchableTraceExp = &SwitchableSpanExporter{inner: atomic.Value{}}
	s.switchableMetricExp = &SwitchableMetricExporter{inner: atomic.Value{}}
	s.switchableLogExp = &SwitchableLogExporter{inner: atomic.Value{}}

	// Initialize enabled signals, including validation of the selected log format.
	if s.cfg.Exporting() {
		if err = s.swapInInitialExporters(ctx); err != nil {
			return err
		}
	}

	// Always create providers — they delegate to switchable exporters which
	// start as noop and get swapped to real exporters via ApplyConfig.
	s.tracerProvider = NewTracerProvider(s.resource, s.switchableTraceExp)
	if s.hubs.dir != "" {
		// Whether an earlier launch left anything here, read before the hub creates its store: the startup timing tells a
		// first run from the first launch of a release that records launches (startupwiring.go).
		s.hubs.earlier = startup.HasEarlierContent(s.hubs.dir)
		// Without the hub the host still traces through its own provider, as before.
		if hubErr := s.startHub(ctx); hubErr != nil {
			fmt.Fprintf(os.Stderr, "telemetry hub did not start, continuing without the local store: %v\n", hubErr)
		}
	}
	if s.profilingOn(s.cfg) {
		otel.SetTracerProvider(profilingTracerProvider(s.globalTracerProvider(), s.isDev))
		s.cohort.wrapped = true
	} else {
		otel.SetTracerProvider(s.globalTracerProvider())
	}

	if s.diagnostics != nil {
		s.diagnostics.SetRemote(withClientIDMetrics(s.switchableMetricExp, clientIDFromResource(s.resource)))
		s.updateDiagnosticsIdentity(s.cfg)
		reader := sdkmetric.NewPeriodicReader(s.diagnostics, sdkmetric.WithInterval(runtimeMetricsInterval), pluginDiagnosticsReaderOption())
		s.meterProvider = s.buildMeters(reader)
	} else {
		s.meterProvider = s.buildMeters(sdkmetric.NewPeriodicReader(withClientIDMetrics(s.switchableMetricExp, clientIDFromResource(s.resource))))
	}
	otel.SetMeterProvider(s.meterProvider)
	if err = otelruntime.Start(otelruntime.WithMinimumReadMemStatsInterval(runtimeMetricsInterval)); err != nil {
		otel.SetMeterProvider(noopmeter.NewMeterProvider())
		_ = s.meterProvider.Shutdown(context.Background())
		s.meterProvider = nil
		return err
	}
	if _, err = NewMetrics(s.meterProvider); err != nil {
		return err
	}

	s.loggerProvider = NewLoggerProvider(s.resource, s.switchableLogExp)

	var otelLevel *zap.AtomicLevel
	s.zapLogger, otelLevel, err = buildZapLogger(s.isDev, s.loggerProvider, s.cfg.LogsShipLevel, s.logDir, s.hubEventCore())
	s.otelLevel = otelLevel
	if err != nil {
		return err
	}
	s.hubs.log.Store(s.zapLogger)
	if p := s.cfg.LevelInputs.Policy; p != nil && len(p.UnknownKeys) > 0 {
		// Once per launch: Init runs once, and the keys are the file's, not a user's text.
		s.zapLogger.Debug("telemetry machine policy has keys this build ignores", zap.Strings("keys", p.UnknownKeys))
	}

	// Start profiling if enabled at boot, and draw the cohort again each week.
	if s.profilingOn(s.cfg) {
		profiler, profErr := startProfiling(
			s.version, s.cfg.PyroscopeEndpoint, clientIDFromResource(s.resource), !s.isDev,
		)
		if profErr != nil {
			return profErr
		}
		s.profiler = profiler
	}
	s.startCohortDraw()
	if fieldErr := s.configureField(ctx, s.cfg, time.Time{}); fieldErr != nil {
		s.hubError(fieldErr)
	}

	return nil
}

// swapInInitialExporters creates the real exporters enabled in s.cfg and swaps
// them into the switchable exporters. Callers must hold s.mu.
func (s *Service) swapInInitialExporters(ctx context.Context) error {
	if s.cfg.Traces && s.cfg.OTLPEndpoint != "" {
		exp, err := NewTraceExporter(ctx, s.cfg.OTLPEndpoint, s.cfg.endpointHeaders())
		if err != nil {
			return err
		}
		s.switchableTraceExp.Swap(exp)
	}
	if s.cfg.metricsOn() && s.cfg.OTLPEndpoint != "" {
		exp, err := NewMetricExporter(ctx, s.cfg.OTLPEndpoint, s.cfg.endpointHeaders())
		if err != nil {
			return err
		}
		s.switchableMetricExp.Swap(exp)
	}
	if s.cfg.logsOn() {
		exp, err := logExporterFor(ctx, s.cfg, true)
		if err != nil {
			return err
		}
		s.switchableLogExp.Swap(exp)
	}
	return nil
}

// Shutdown gracefully stops all telemetry subsystems, flushing any buffered data.
// It first swaps global OTel providers to noop implementations so that callers
// using otel.Tracer() / otel.Meter() after shutdown get safe no-ops instead of
// closed providers.
func (s *Service) Shutdown(ctx context.Context) error {
	StopPluginProcessSampling()
	StopPluginDiagnostics()
	s.stopCohortDraw()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Off with no policy: nothing can raise it again.
	s.cfg.UserLevel, s.cfg.LevelInputs = privacy.LevelOff, LevelInputs{Getenv: nil, Remote: "", Policy: nil, PolicyWarning: ""}

	// Swap globals to noop before shutting down the concrete providers.
	if s.tracerProvider != nil {
		otel.SetTracerProvider(nooptrace.NewTracerProvider())
	}
	if s.meterProvider != nil {
		otel.SetMeterProvider(noopmeter.NewMeterProvider())
	}

	var errs []error
	// The hub hands its last upload batch to the trace exporter, so it stops first.
	if err := s.shutdownHub(ctx); err != nil {
		errs = append(errs, err)
	}
	if s.tracerProvider != nil {
		if err := s.tracerProvider.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.meterProvider != nil {
		if err := s.meterProvider.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.loggerProvider != nil {
		if err := s.loggerProvider.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.profiler != nil {
		if err := s.profiler.Stop(); err != nil {
			errs = append(errs, err)
		}
	}
	if s.zapLogger != nil {
		_ = s.zapLogger.Sync()
	}
	if dst := s.field.active.Load(); dst != nil {
		// Give the final delta a bounded chance to leave. Offline batches
		// remain on disk; a slow endpoint must not hold the window open.
		const drainLimit = 250 * time.Millisecond
		drain, cancel := context.WithTimeout(ctx, drainLimit)
		dst.queue.Drain(drain)
		cancel()
	}
	if err := s.field.stop(false); err != nil {
		errs = append(errs, err)
	}
	// The exporters have flushed: nothing more is sent, so nothing more is recorded.
	sentTarget.Set(nil, nil)
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// TracerProvider returns the SDK TracerProvider, or nil when telemetry is disabled.
func (s *Service) TracerProvider() *sdktrace.TracerProvider { return s.tracerProvider }

// TraceExportFilter lets callers skip optional spans the runtime would discard.
// Capture it after Init; exporter swaps are visible without the settings lock.
// Independent providers keep their own recording policy.
func (s *Service) TraceExportFilter() func(trace.TracerProvider) bool {
	s.mu.RLock()
	provider, exporter, h := s.tracerProvider, s.switchableTraceExp, s.hubs.hub
	s.mu.RUnlock()
	if provider == nil {
		return nil
	}
	return func(candidate trace.TracerProvider) bool {
		if h != nil && candidate == h.TracerProvider() {
			// The hub records every span for the local store from level local up.
			return h.Level() != privacy.LevelOff
		}
		if candidate != provider {
			return true
		}
		switch exporter.load().(type) {
		case nil, noopSpanExporter:
			return false
		default:
			return true
		}
	}
}

// LoggerProvider returns the SDK LoggerProvider, or nil when log shipping is disabled.
func (s *Service) LoggerProvider() *sdklog.LoggerProvider { return s.loggerProvider }

// Resource returns the OTel resource describing this Omniview instance.
func (s *Service) Resource() *resource.Resource { return s.resource }

// ClientID returns the installation identity fixed at telemetry initialization.
func (s *Service) ClientID() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clientIDFromResource(s.resource)
}

// SetDiagnostics installs the single local collection path before Init.
func (s *Service) SetDiagnostics(service *diagnostics.Service) { s.diagnostics = service }

func (s *Service) updateDiagnosticsIdentity(cfg Config) {
	if s.diagnostics != nil {
		s.diagnostics.SetRemoteEnabled(cfg.Exporting() && cfg.metricsOn() && cfg.OTLPEndpoint != "")
		s.diagnostics.SetConfigID(DiagnosticsConfigID(cfg))
	}
}

// DiagnosticsConfigID names the telemetry settings a diagnostics capture was
// taken under, so captures under different settings are never compared.
func DiagnosticsConfigID(cfg Config) string {
	return fmt.Sprintf("application-v2:level=%s:exporting=%t:metrics=%t:traces=%t:profiling=%t",
		cfg.Level().Level, cfg.Exporting(), cfg.Metrics, cfg.Traces, cfg.Profiling)
}

// ZapLogger returns the triple-core Zap logger.
func (s *Service) ZapLogger() *zap.Logger { return s.zapLogger }

// SetLogShipLevel hot-toggles the minimum log level shipped via OTLP.
// This is safe to call from any goroutine.
func (s *Service) SetLogShipLevel(level string) {
	if s.otelLevel == nil {
		return
	}
	var zapLvl zapcore.Level
	switch level {
	case levelDebug:
		zapLvl = zapcore.DebugLevel
	case levelInfo:
		zapLvl = zapcore.InfoLevel
	case levelWarn:
		zapLvl = zapcore.WarnLevel
	case levelError:
		zapLvl = zapcore.ErrorLevel
	default:
		return
	}
	s.otelLevel.SetLevel(zapLvl)
}

// ApplyConfig applies new telemetry settings at runtime by swapping exporters.
// This is the primary hot-toggle mechanism — called when the user changes
// telemetry settings via the UI. The context is used for exporter creation.
// A change of the effective level is then published (see PublishLevel).
func (s *Service) ApplyConfig(ctx context.Context, cfg Config) error {
	return s.applyConfig(ctx, func() Config { return cfg })
}

// reapplyConfig applies the config the service holds, for a change that is not in the settings (a new
// week's cohort draw). It reads the config under the lock, so a settings change made meanwhile is kept.
func (s *Service) reapplyConfig(ctx context.Context) error {
	return s.applyConfig(ctx, func() Config { return s.cfg })
}

// applyConfig is ApplyConfig for the config that pick returns once the lock is held.
func (s *Service) applyConfig(ctx context.Context, pick func() Config) error { //nolint:gocognit,gocyclo,cyclop,funlen // the body is ApplyConfig's, moved as it was
	// Deferred first, so they run after the unlock.
	defer s.publishCohort()
	defer s.publishLevelChange()
	defer s.syncHubLevel()
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := pick()
	if !IsValidClientID(cfg.ClientID) {
		return errors.New("invalid telemetry client ID")
	}

	// Stop hosted delivery before changing destination, even if a replacement
	// collector fails validation. Never fall back to the gateway on failure.
	if err := s.stopFieldIfChanged(cfg); err != nil {
		return err
	}
	// Below the level the exporters need — swap all to noop.
	if !cfg.Exporting() {
		s.disableAll()
		s.cfg = cfg
		s.updateDiagnosticsIdentity(cfg)
		s.logExporterConfig("trace", modeOTLP, false, "")
		s.logExporterConfig("metric", modeOTLP, false, "")
		s.logExporterConfig("log", modeOTLP, false, "")
		return s.configureField(ctx, cfg, time.Now())
	}

	wasEnabled := s.cfg.Exporting()
	hasEndpoint := cfg.OTLPEndpoint != ""
	configChanged := cfg.OTLPEndpoint != s.cfg.OTLPEndpoint ||
		cfg.AuthHeader != s.cfg.AuthHeader ||
		cfg.AuthValue != s.cfg.AuthValue ||
		!maps.Equal(cfg.EndpointHeaders, s.cfg.EndpointHeaders) ||
		!wasEnabled

	// Stage 1: Allocate all new exporters/profiler into locals. If any
	// constructor fails we return without mutating live state.
	var newTraceExp sdktrace.SpanExporter
	var newMetricExp sdkmetric.Exporter
	var newLogExp sdklog.Exporter
	var newProfiler *pyroscope.Profiler

	var err error

	// If a later allocation fails, release the ones that already succeeded:
	// they hold HTTP clients (and the profiler a running goroutine).
	applied := false
	defer func() {
		if !applied {
			s.releaseUnapplied(ctx, newTraceExp, newMetricExp, newLogExp, newProfiler)
		}
	}()

	needTraceSwap := cfg.Traces != s.cfg.Traces || configChanged
	if needTraceSwap {
		newTraceExp, err = traceExporterFor(ctx, cfg, cfg.Traces && hasEndpoint)
		if err != nil {
			return err
		}
	}

	needMetricSwap := cfg.metricsOn() != s.cfg.metricsOn() || configChanged
	if needMetricSwap {
		newMetricExp, err = metricExporterFor(ctx, cfg, cfg.metricsOn() && hasEndpoint)
		if err != nil {
			return err
		}
	}

	needLogSwap := cfg.logsOn() != s.cfg.logsOn() || configChanged ||
		cfg.LogFormat != s.cfg.LogFormat || cfg.OTLPLogEndpoint != s.cfg.OTLPLogEndpoint ||
		cfg.OTLPLogAuthHeader != s.cfg.OTLPLogAuthHeader || cfg.OTLPLogAuthValue != s.cfg.OTLPLogAuthValue ||
		cfg.OTLPLogTenantID != s.cfg.OTLPLogTenantID ||
		cfg.LokiEndpoint != s.cfg.LokiEndpoint || cfg.LokiTenantID != s.cfg.LokiTenantID ||
		cfg.LokiAuthHeader != s.cfg.LokiAuthHeader || cfg.LokiAuthValue != s.cfg.LokiAuthValue
	if needLogSwap {
		newLogExp, err = logExporterFor(ctx, cfg, cfg.logsOn())
		if err != nil {
			return err
		}
	}

	profilingOn := s.profilingOn(cfg)
	needProfilerStart := profilingOn && s.profiler == nil
	needProfilerEndpointChange := profilingOn && s.profiler != nil && cfg.PyroscopeEndpoint != s.cfg.PyroscopeEndpoint
	if needProfilerStart || needProfilerEndpointChange {
		newProfiler, err = startProfiling(
			s.version, cfg.PyroscopeEndpoint, clientIDFromResource(s.resource), !s.isDev,
		)
		if err != nil {
			return err
		}
	}

	// Stage 2: All allocations succeeded — apply atomically.
	if needTraceSwap {
		s.swapTraceExporter(newTraceExp)
	}
	if needMetricSwap {
		s.swapMetricExporter(newMetricExp)
	}
	if needLogSwap {
		s.swapLogExporter(newLogExp)
	}

	if cfg.LogsShipLevel != s.cfg.LogsShipLevel {
		s.SetLogShipLevel(cfg.LogsShipLevel)
	}

	s.applyProfiling(cfg, newProfiler)

	s.cfg = cfg
	s.updateDiagnosticsIdentity(cfg)
	applied = true
	s.logConfigChange(cfg, needTraceSwap, needMetricSwap, needLogSwap)
	return s.configureField(ctx, cfg, time.Now())
}

// releaseUnapplied shuts down exporters and stops a profiler that ApplyConfig
// allocated but did not install. Nil arguments are skipped.
func (s *Service) releaseUnapplied(
	ctx context.Context,
	traceExp sdktrace.SpanExporter,
	metricExp sdkmetric.Exporter,
	logExp sdklog.Exporter,
	profiler *pyroscope.Profiler,
) {
	if traceExp != nil {
		if err := traceExp.Shutdown(ctx); err != nil {
			s.warnReleaseUnapplied("trace", err)
		}
	}
	if metricExp != nil {
		if err := metricExp.Shutdown(ctx); err != nil {
			s.warnReleaseUnapplied("metric", err)
		}
	}
	if logExp != nil {
		if err := logExp.Shutdown(ctx); err != nil {
			s.warnReleaseUnapplied("log", err)
		}
	}
	if profiler != nil {
		if err := profiler.Stop(); err != nil {
			s.warnReleaseUnapplied("profiler", err)
		}
	}
}

// logger returns the service logger, or a no-op logger before Init.
func (s *Service) logger() *zap.Logger {
	if s.zapLogger == nil {
		return zap.NewNop()
	}
	return s.zapLogger
}

// warnExporterShutdown logs a failed shutdown of a replaced exporter. The
// error text is withheld because exporter errors can echo endpoint details.
func (s *Service) warnExporterShutdown(signal string, err error) {
	s.logger().Warn("telemetry exporter shutdown failed",
		zap.String("signal", signal),
		zap.String("errorClass", telemetryutil.ErrorClass(err)),
		zap.String("errorType", fmt.Sprintf("%T", err)))
}

// warnReleaseUnapplied logs a failed release of a resource allocated by a
// rejected ApplyConfig.
func (s *Service) warnReleaseUnapplied(resource string, err error) {
	s.logger().Warn("telemetry config rollback release failed",
		zap.String("resource", resource),
		zap.String("errorClass", telemetryutil.ErrorClass(err)),
		zap.String("errorType", fmt.Sprintf("%T", err)))
}

// endpointHost returns only the host[:port] of an exporter endpoint so logs
// never carry credentials, paths or query strings.
func endpointHost(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
		return u.Host
	}
	if u, err := url.Parse("//" + endpoint); err == nil {
		return u.Host
	}
	return ""
}

// logExporterConfig records one exporter signal's resulting state. Callers must
// not pass credentials; only the endpoint host is recorded.
func (s *Service) logExporterConfig(signal, mode string, enabled bool, endpoint string) {
	s.logger().Info("telemetry exporter configured",
		zap.String("signal", signal),
		zap.String("mode", mode),
		zap.Bool("enabled", enabled),
		zap.String("endpointHost", endpointHost(endpoint)))
}

const (
	modeOTLP = "otlp"
	modeLoki = "loki"
)

// logConfigChange emits one Info line per exporter signal that was swapped.
func (s *Service) logConfigChange(cfg Config, traces, metrics, logs bool) {
	if traces {
		s.logExporterConfig("trace", modeOTLP, cfg.Traces && cfg.OTLPEndpoint != "", cfg.OTLPEndpoint)
	}
	if metrics {
		s.logExporterConfig("metric", modeOTLP, cfg.metricsOn() && cfg.OTLPEndpoint != "", cfg.OTLPEndpoint)
	}
	if logs {
		mode, endpoint := modeOTLP, cfg.OTLPLogEndpoint
		if endpoint == "" {
			endpoint = cfg.OTLPEndpoint
		}
		if cfg.LogFormat == modeLoki {
			mode, endpoint = modeLoki, cfg.LokiEndpoint
		}
		s.logExporterConfig("log", mode, cfg.logsOn() && endpoint != "", endpoint)
	}
}

// disableAll swaps every exporter to noop and stops the profiler.
// Callers must hold s.mu.
func (s *Service) disableAll() {
	s.swapTraceExporter(noopSpanExporter{})
	s.swapMetricExporter(noopMetricExporter{})
	s.swapLogExporter(noopLogExporter{})
	if s.profiler != nil {
		if err := s.profiler.Stop(); err != nil {
			s.warnReleaseUnapplied("profiler", err)
		}
		s.profiler = nil
	}
}

// applyProfiling updates the tracer provider wrapper and the running profiler
// for cfg, using newProfiler if one was started. It must run before s.cfg is
// replaced by cfg. Callers must hold s.mu.
func (s *Service) applyProfiling(cfg Config, newProfiler *pyroscope.Profiler) {
	// Update tracer provider wrapper when profiling changes.
	on := s.profilingOn(cfg)
	if (on != s.cohort.wrapped || cfg.PyroscopeEndpoint != s.cfg.PyroscopeEndpoint) && s.tracerProvider != nil {
		if on {
			otel.SetTracerProvider(profilingTracerProvider(s.globalTracerProvider(), s.isDev))
		} else {
			otel.SetTracerProvider(s.globalTracerProvider())
		}
		s.cohort.wrapped = on
	}

	// Profiling toggle.
	if newProfiler != nil {
		if s.profiler != nil {
			if err := s.profiler.Stop(); err != nil {
				s.warnReleaseUnapplied("profiler", err)
			}
		}
		s.profiler = newProfiler
	} else if !on && s.profiler != nil {
		if err := s.profiler.Stop(); err != nil {
			s.warnReleaseUnapplied("profiler", err)
		}
		s.profiler = nil
	}
}

// Exporter constructors used by ApplyConfig; tests replace them.
var (
	newTraceExporter  = NewTraceExporter
	newMetricExporter = NewMetricExporter
	newLogExporter    = NewLogExporter
)

// traceExporterFor returns a real OTLP trace exporter when enabled, otherwise a noop one.
func traceExporterFor(ctx context.Context, cfg Config, enabled bool) (sdktrace.SpanExporter, error) {
	if !enabled {
		return noopSpanExporter{}, nil
	}
	exp, err := newTraceExporter(ctx, cfg.OTLPEndpoint, cfg.endpointHeaders())
	if err != nil {
		return nil, err
	}
	return exp, nil
}

// metricExporterFor returns a real OTLP metric exporter when enabled, otherwise a noop one.
func metricExporterFor(ctx context.Context, cfg Config, enabled bool) (sdkmetric.Exporter, error) {
	if !enabled {
		return noopMetricExporter{}, nil
	}
	exp, err := newMetricExporter(ctx, cfg.OTLPEndpoint, cfg.endpointHeaders())
	if err != nil {
		return nil, err
	}
	return exp, nil
}

// logExporterFor selects the configured log format independently of trace export.
func logExporterFor(ctx context.Context, cfg Config, enabled bool) (sdklog.Exporter, error) {
	if !enabled {
		return noopLogExporter{}, nil
	}
	switch cfg.LogFormat {
	case modeLoki:
		if cfg.LokiEndpoint == "" {
			return nil, fmt.Errorf("Loki log endpoint is required when Loki log shipping is enabled")
		}
		return NewLokiLogExporter(cfg.LokiEndpoint, cfg.LokiTenantID, cfg.LokiAuthHeader, cfg.LokiAuthValue)
	case "", modeOTLP:
		endpoint, headers := cfg.OTLPLogEndpoint, authHeaders(cfg.OTLPLogAuthHeader, cfg.OTLPLogAuthValue)
		if endpoint == "" {
			endpoint, headers = cfg.OTLPEndpoint, cfg.endpointHeaders()
		}
		if endpoint == "" {
			return noopLogExporter{}, nil
		}
		return newLogExporter(ctx, endpoint, headers, cfg.OTLPLogTenantID)
	default:
		return nil, fmt.Errorf("unsupported log format %q", cfg.LogFormat)
	}
}

// Policy returns the machine policy, or the policy that restricts nothing when there is none.
func (s *Service) Policy() Policy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.LevelInputs.Policy.Get()
}

// Config returns the current telemetry configuration.
func (s *Service) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Helper methods for swapping exporters (shuts down old exporter).
func (s *Service) swapTraceExporter(exp sdktrace.SpanExporter) {
	if s.switchableTraceExp != nil {
		if old := s.switchableTraceExp.Swap(exp); old != nil {
			if err := old.Shutdown(context.Background()); err != nil {
				s.warnExporterShutdown("trace", err)
			}
		}
	}
}

func (s *Service) swapMetricExporter(exp sdkmetric.Exporter) {
	if s.switchableMetricExp != nil {
		if old := s.switchableMetricExp.Swap(exp); old != nil {
			if err := old.Shutdown(context.Background()); err != nil {
				s.warnExporterShutdown("metric", err)
			}
		}
	}
}

func (s *Service) swapLogExporter(exp sdklog.Exporter) {
	if s.switchableLogExp != nil {
		if old := s.switchableLogExp.Swap(exp); old != nil {
			if err := old.Shutdown(context.Background()); err != nil {
				s.warnExporterShutdown("log", err)
			}
		}
	}
}

// parseShipLevel converts a config level string to a zapcore.Level.
func parseShipLevel(level string) zapcore.Level {
	switch level {
	case "debug":
		return zapcore.DebugLevel
	case "info":
		return zapcore.InfoLevel
	case "error":
		return zapcore.ErrorLevel
	default:
		return zapcore.WarnLevel
	}
}

// levelFilterCore wraps a zapcore.Core and gates entries by an AtomicLevel.
// This allows hot-toggling the minimum severity without rebuilding the logger.
type levelFilterCore struct {
	zapcore.Core
	level *zap.AtomicLevel
}

func (c *levelFilterCore) Enabled(lvl zapcore.Level) bool {
	return c.level.Enabled(lvl)
}

func (c *levelFilterCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !c.level.Enabled(ent.Level) {
		return ce
	}
	return c.Core.Check(ent, ce)
}

func (c *levelFilterCore) With(fields []zapcore.Field) zapcore.Core {
	return &levelFilterCore{Core: c.Core.With(fields), level: c.level}
}

// fileLogLevel is the level of the omniview.log core. Debug detail is not kept
// on disk; a time-boxed Debug ring for diagnostic mode is not built because no
// diagnostic-mode setting exists yet.
const fileLogLevel = zapcore.InfoLevel

// newFileWriter returns the rotating writer of omniview.log: 50 MiB x 3
// backups, kept 14 days, rotated files gzip'd.
func newFileWriter(logDir string) *lumberjack.Logger {
	return &lumberjack.Logger{
		Filename:   filepath.Join(logDir, "omniview.log"),
		MaxSize:    logMaxSizeMB,
		MaxBackups: logMaxBackups,
		MaxAge:     logMaxAgeDays,
		LocalTime:  false,
		Compress:   true,
	}
}

// buildZapLogger constructs a Zap logger with up to three cores:
//   - fileCore: JSON logs rotated by lumberjack
//   - consoleCore: human-readable stderr output (dev mode only)
//   - otelCore: OTel log bridge (when loggerProvider is non-nil)
//   - eventCore: the hub's event core (when events is non-nil): the records that name a
//     declared event become OTel log records in the hub
//
// Every core is wrapped by NewRedactingCore, so none of them is given text with
// the shape of a credential. A core added here has to be wrapped the same way.
// The OTel core, the only one whose records leave the machine, is also behind
// newLocalOnlyCore, so fields with a local key (telemetryutil.LocalOnlyLogKey)
// reach the file and the console but are never shipped.
//
// The returned *zap.AtomicLevel (nil when loggerProvider is nil) controls the
// OTel core and can be used for hot-toggling the ship level at runtime.
func buildZapLogger(
	isDev bool,
	loggerProvider *sdklog.LoggerProvider,
	shipLevel string,
	logDir string,
	events zapcore.Core,
) (*zap.Logger, *zap.AtomicLevel, error) {
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, nil, err
	}

	fileWriter := newFileWriter(logDir)
	fileEncoder := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	fileCore := NewRedactingCore(zapcore.NewCore(fileEncoder, zapcore.AddSync(fileWriter), fileLogLevel))

	cores := []zapcore.Core{fileCore}

	if isDev {
		consoleEncoder := zapcore.NewConsoleEncoder(zap.NewDevelopmentEncoderConfig())
		consoleCore := NewRedactingCore(zapcore.NewCore(consoleEncoder, zapcore.AddSync(os.Stderr), zapcore.DebugLevel))
		cores = append(cores, consoleCore)
	}

	if events != nil {
		cores = append(cores, NewRedactingCore(events))
	}

	var atomicLevel *zap.AtomicLevel
	if loggerProvider != nil {
		lvl := zap.NewAtomicLevelAt(parseShipLevel(shipLevel))
		atomicLevel = &lvl
		otelCore := NewRedactingCore(newLocalOnlyCore(otelzap.NewCore("omniview", otelzap.WithLoggerProvider(loggerProvider))))
		cores = append(cores, &levelFilterCore{
			Core:  otelCore,
			level: atomicLevel,
		})
	}

	return zap.New(zapcore.NewTee(cores...)), atomicLevel, nil
}
