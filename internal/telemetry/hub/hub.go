// Package hub is the host's Telemetry Hub (collection architecture plan 02 §2.1 to §2.5): the
// one place where the host's spans and metrics are sampled, aggregated, written to the local
// store and handed to the upload path, at the effective consent level.
//
// The hub builds its OpenTelemetry providers once, in [New], and never swaps them. A level
// change reconfigures them in place:
//
//   - at off, the tracer from [Hub.TracerProvider] returns noop spans and nothing reaches the
//     store;
//   - from local up, every span is recorded: the [sampling.Aggregator] counts every ended span
//     into per-minute aggregates, [sampling.Keep] passes sampled spans (and promotes error and
//     slow ones with the rest of their trace) to the store, and the [sampling.Selector] picks
//     traces for upload in the mode the level allows.
//
// A loop drains the aggregates into the store once a minute and runs the [janitor]; when the
// janitor reports critically low disk space, the hub stops writing the store until it recovers.
//
// Spans from the page enter the same pipeline through [Hub.IngestSpans]; its events and metric
// points go to the store through [Hub.RecordLogs] and [Hub.RecordMetrics]. Ingest from plugins,
// the spool and the uploader come with later work; until then the upload side is the pluggable
// [Options.Upload] exporter, which receives spans only.
package hub

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/janitor"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Defaults (plan 02 §2.4 and §2.5).
const (
	// DefaultInterval is how often the hub writes span aggregates and runs the janitor.
	DefaultInterval = time.Minute
	// UploadBatchTimeout is how long the upload batch processor collects spans before it
	// hands them to [Options.Upload].
	UploadBatchTimeout = 30 * time.Second
	// UploadMaxBatch is the most spans in one upload batch.
	UploadMaxBatch = 2048
	// StoreDirName is the store's directory under [Options.Dir], where the janitor expects it.
	StoreDirName = "store"
)

// Reasons the hub drops records before they reach the store, as counted in [Status.Dropped].
// They match the values of omniview.telemetry.dropped{reason}.
const (
	// DropLevelOff counts spans and aggregate series that ended around a change to level off.
	DropLevelOff = "level_off"
	// DropLowDisk counts spans and aggregate series dropped while the janitor reports critically
	// low disk space.
	DropLowDisk = "low_disk"
	// DropUploadLevel counts spans the upload gate held back because the consent level was
	// lowered after they were picked, or uploads nothing now.
	DropUploadLevel = "upload_level"
)

// Options configures [New]. Zero fields take the defaults.
type Options struct {
	// Dir is the telemetry root (<state>/telemetry). The store lives in Dir/store, and the
	// janitor manages the directories under Dir. Required.
	Dir string
	// LogDir is the host log directory the janitor keeps within its budget. Empty leaves the
	// logs out of the janitor's care.
	LogDir string
	// Resource describes the host process on every span and aggregate. Nil means an empty
	// resource.
	Resource *resource.Resource
	// Level is the initial effective level; empty means [privacy.DefaultLevel].
	Level privacy.Level
	// LevelSource is where the initial level came from; the zero value is [SourceSettings].
	LevelSource LevelSource
	// Now is the clock of the sampling processors, the store and the janitor. Defaults to
	// time.Now.
	Now func() time.Time
	// StoreRate is root traces per second per root span name kept for the local store
	// (default [sampling.DefaultStoreRate]).
	StoreRate float64
	// Keep, Selector and Aggregator configure the sampling processors; their zero fields take
	// the sampling package's defaults, and a nil Now takes the hub's clock.
	Keep       sampling.KeepOptions
	Selector   sampling.SelectorOptions
	Aggregator sampling.AggregatorOptions
	// Store configures the local store. The hub sets its Dir and, when unset, its Now and
	// OnError.
	Store store.Options
	// Observer sees every ended span, the host's own and the ones [Hub.IngestSpans] takes, after
	// the aggregator and before any sampling. It must not block. Nil means none.
	Observer sdktrace.SpanProcessor
	// Upload receives the traces the selector picks for upload, in batches. Nil discards them.
	Upload sdktrace.SpanExporter
	// UploadLogs receives the host's events behind the upload policy, which decides by the
	// consent level what leaves. Nil keeps events local.
	UploadLogs LogUpload
	// Interval is how often aggregates are written and the janitor runs (DefaultInterval).
	Interval time.Duration
	// FreeSpace reports the free bytes of the volume holding Dir; it defaults to the
	// janitor's platform lookup.
	FreeSpace janitor.FreeSpaceFunc
	// OnError, if set, receives store, janitor and shutdown errors. The hub keeps running.
	OnError func(error)
}

// Hub is the host's telemetry hub. Its methods are safe for concurrent use.
type Hub struct {
	res      *resource.Resource
	onError  func(error)
	interval time.Duration

	store *store.Store
	jan   *janitor.Janitor
	agg   *sampling.Aggregator
	// observer is Options.Observer.
	observer sdktrace.SpanProcessor
	keep     *sampling.Keep
	links    localLinks
	sel      *sampling.Selector
	rate     *sampling.RateLimit
	// sdk owns the span processors' lifecycle (flush and shutdown); light records the spans
	// and calls the same processors.
	sdk    *sdktrace.TracerProvider
	light  *lightProvider
	mp     *sdkmetric.MeterProvider
	tracer *tracerProvider

	// logs is the provider of the host's events; logLocal feeds the store and logUpload (nil
	// without [Options.UploadLogs]) the upload exporter.
	logs      otellog.LoggerProvider
	logLocal  *sdklog.LoggerProvider
	logUpload *sdklog.LoggerProvider

	// tracing is true when the tracer delegates to the SDK (level above off, not shut down).
	tracing atomic.Bool
	// storeBlock says whether, and why, store writes are stopped (block* constants).
	storeBlock atomic.Int32
	// uploadMode is the selector's upload mode, read by the upload gate at export time.
	uploadMode atomic.Int32
	// uploadEpoch counts the times the upload mode was lowered. Spans are stamped with it on
	// their way into the upload batch processor, and the upload gate drops spans stamped in an
	// earlier epoch, so a batch queued under a wider consent level is not delivered under a
	// narrower one.
	uploadEpoch atomic.Uint64

	mu     sync.Mutex
	level  levelState
	disk   janitor.Mode
	closed bool

	dropMu     sync.Mutex
	pointDrops map[string]uint64
	drops      map[string]uint64
	rejected   map[string]uint64

	stopLoop     context.CancelFunc
	loopDone     chan struct{}
	shutdownOnce sync.Once
}

// New opens the store, builds the providers and starts the hub's loop. ctx bounds the first
// janitor sweep, which runs before New returns so that a full disk is known before anything is
// written; the loop runs until [Hub.Shutdown].
func New(ctx context.Context, o Options) (*Hub, error) {
	if o.Dir == "" {
		return nil, errors.New("hub: Options.Dir is required")
	}
	level, err := initialLevel(o.Level)
	if err != nil {
		return nil, err
	}
	o = withDefaults(o)

	jan, err := janitor.New(janitorConfig(o))
	if err != nil {
		return nil, err
	}
	o.Store.Dir = filepath.Join(o.Dir, StoreDirName)
	st, err := store.Open(o.Store)
	if err != nil {
		return nil, err
	}

	h := &Hub{ //nolint:exhaustruct // The other fields start at their zero values.
		res:        o.Resource,
		onError:    o.OnError,
		interval:   o.Interval,
		store:      st,
		pointDrops: make(map[string]uint64),
		jan:        jan,
		drops:      map[string]uint64{},
		rejected:   map[string]uint64{},
		loopDone:   make(chan struct{}),
	}
	h.buildProviders(o)
	h.mu.Lock()
	h.level = newLevelState(level, o.LevelSource)
	h.applyLocked()
	h.mu.Unlock()

	// Legacy app.log* and oversized ui.log backups go once, before the first sweep
	// counts them. The cleanup is idempotent.
	if o.LogDir != "" {
		_, legacyErr := janitor.CleanupLegacyLogs(o.LogDir, janitor.DefaultLegacyOptions())
		h.fail(legacyErr)
	}

	// A sweep that hit errors on single files still found the disk mode.
	rep, sweepErr := jan.Sweep(ctx)
	h.fail(sweepErr)
	h.setDiskMode(rep.Mode)

	loopCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	h.stopLoop = stop
	go h.run(loopCtx)
	return h, nil
}

func initialLevel(l privacy.Level) (privacy.Level, error) {
	if l == "" {
		return privacy.DefaultLevel, nil
	}
	return privacy.ParseLevel(string(l))
}

func withDefaults(o Options) Options {
	if o.Resource == nil {
		o.Resource = resource.Empty()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.StoreRate <= 0 {
		o.StoreRate = sampling.DefaultStoreRate
	}
	if o.Keep.Now == nil {
		o.Keep.Now = o.Now
	}
	if o.Selector.Now == nil {
		o.Selector.Now = o.Now
	}
	if o.Aggregator.Now == nil {
		o.Aggregator.Now = o.Now
	}
	if o.Store.Now == nil {
		o.Store.Now = o.Now
	}
	if o.Store.OnError == nil {
		o.Store.OnError = o.OnError
	}
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	return o
}

func janitorConfig(o Options) janitor.Config {
	cfg := janitor.DefaultConfig(o.Dir, o.LogDir)
	if o.LogDir == "" {
		dirs := cfg.Dirs[:0]
		for _, d := range cfg.Dirs {
			if d.Path != "" {
				dirs = append(dirs, d)
			}
		}
		cfg.Dirs = dirs
	}
	cfg.FreeSpace = o.FreeSpace
	cfg.Now = o.Now
	return cfg
}

// buildProviders wires the trace pipeline in plan order: every ended span goes to the
// aggregator; Keep passes sampled and promoted spans to the store's batch processor and to the
// selector, which feeds the upload batch processor.
func (h *Hub) buildProviders(o Options) {
	h.agg = sampling.NewAggregator(o.Aggregator)
	h.observer = o.Observer

	var upload sdktrace.SpanProcessor = discard{}
	if o.Upload != nil {
		upload = uploadStamp{h: h, next: sdktrace.NewBatchSpanProcessor(uploadGate{h: h, next: o.Upload},
			sdktrace.WithBatchTimeout(UploadBatchTimeout),
			sdktrace.WithMaxExportBatchSize(UploadMaxBatch))}
	}
	h.sel = sampling.NewSelector(upload, o.Selector)
	storeBSP := sdktrace.NewBatchSpanProcessor(storeGate{h: h, next: h.store.SpanExporter()})
	h.keep = sampling.NewKeep(sampling.Fanout(storeBSP, h.sel), o.Keep)
	h.rate = sampling.NewRateLimit(o.StoreRate, o.Now)

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(o.Resource),
		sdktrace.WithSpanProcessor(h.agg),
	}
	procs := []sdktrace.SpanProcessor{h.agg}
	if o.Observer != nil {
		opts = append(opts, sdktrace.WithSpanProcessor(o.Observer))
		procs = append(procs, o.Observer)
	}
	h.links.SpanProcessor, h.links.now, h.links.store = h.keep, o.Now, storeBSP
	h.sdk = sdktrace.NewTracerProvider(append(opts, sdktrace.WithSpanProcessor(&h.links))...)
	h.tracer = &tracerProvider{TracerProvider: nil, hub: h}
	h.light = newLightProvider(h.tracer, sampling.NewSampler(h.rate), o.Resource, append(procs, &h.links)...)
	h.mp = sdkmetric.NewMeterProvider(sdkmetric.WithResource(o.Resource))
	h.buildLogProviders(o)
}

// TracerProvider returns the hub's tracer provider. It is the same value for the hub's
// lifetime: at level off (and after Shutdown) its tracers return noop spans without touching
// the SDK; otherwise they start spans on the hub's light tracer.
func (h *Hub) TracerProvider() trace.TracerProvider { return h.tracer }

// MeterProvider returns the hub's meter provider, built once. It has no reader yet: the 60 s
// delta reader that writes metrics to the store and the upload spool comes with the policy
// and spool work, so instruments created on it record nothing until then.
func (h *Hub) MeterProvider() metric.MeterProvider { return h.mp }

// Store returns a reader over the local store's files.
func (h *Hub) Store() *store.Reader { return h.store.Reader() }

// Status is a snapshot of the hub's state and counters.
type Status struct {
	Level       privacy.Level
	LevelSource LevelSource
	// StoreWrites is false while the level is off or the disk is critically low.
	StoreWrites bool
	Store       store.Stats
	Keep        sampling.KeepStats
	Selector    sampling.SelectorStats
	// AggregatorDropped counts spans not aggregated because too many minutes were pending.
	AggregatorDropped int64
	Disk              janitor.Mode
	// Dropped counts spans and aggregate series the hub kept from the store, by reason
	// (Drop* constants).
	Dropped map[string]uint64
	// Rejected counts records and attributes that ingest from the page refused, by reason.
	Rejected map[string]uint64
	// DroppedPoints counts lost metric points at the gate and in the store.
	DroppedPoints map[string]uint64
}

// Status returns the hub's current state and counters.
func (h *Hub) Status() Status {
	h.mu.Lock()
	lvl, src, disk := h.level.level, h.level.source, h.disk
	h.mu.Unlock()
	st := h.store.Stats()
	points := make(map[string]uint64, len(st.DroppedPoints))
	for k, v := range st.DroppedPoints {
		points[k] = v
	}
	h.dropMu.Lock()
	for k, v := range h.pointDrops {
		points[k] += v
	}
	drops := make(map[string]uint64, len(h.drops))
	for k, v := range h.drops {
		drops[k] = v
	}
	rejected := make(map[string]uint64, len(h.rejected))
	for k, v := range h.rejected {
		rejected[k] = v
	}
	h.dropMu.Unlock()
	return Status{
		Level:             lvl,
		LevelSource:       src,
		StoreWrites:       h.storeBlocked() == "",
		Store:             st,
		DroppedPoints:     points,
		Keep:              h.keep.Stats(),
		Selector:          h.sel.Stats(),
		AggregatorDropped: h.agg.Dropped(),
		Disk:              disk,
		Dropped:           drops,
		Rejected:          rejected,
	}
}

// Flush exports the spans and events the processors hold, writes the aggregates of every finished minute
// and waits until the store has written what was queued. It does nothing after Shutdown.
func (h *Hub) Flush(ctx context.Context) error {
	if h.isClosed() {
		return nil
	}
	err := errors.Join(h.sdk.ForceFlush(ctx), h.logLocal.ForceFlush(ctx))
	if h.logUpload != nil {
		err = errors.Join(err, h.logUpload.ForceFlush(ctx))
	}
	h.writeAggregates(h.agg.Drain())
	return errors.Join(err, h.store.Flush(ctx))
}

// Shutdown stops the loop, turns the tracer to noop, flushes the spans and every aggregate
// (the current minute's too) into the store and closes it. Nothing is uploaded beyond handing
// the last batch to [Options.Upload]. Calls after the first return nil.
func (h *Hub) Shutdown(ctx context.Context) error {
	var err error
	h.shutdownOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.applyLocked()
		h.mu.Unlock()

		// The ordered cleanup runs under a context the caller cannot cancel, so an expired
		// caller context never leaves the SDK marked shut down with its processors running or
		// the store open. The caller stops waiting when its context ends; the cleanup still
		// finishes, bounded by shutdownCleanupTimeout.
		done := make(chan error, 1)
		go func() { done <- h.cleanup(context.WithoutCancel(ctx)) }()
		select {
		case err = <-done:
		case <-ctx.Done():
			err = ctx.Err()
		}
	})
	return err
}

// shutdownCleanupTimeout bounds the cleanup that Shutdown starts, whatever the caller's context.
const shutdownCleanupTimeout = 30 * time.Second

// cleanup stops the loop, flushes the processors and the aggregates into the store, then closes
// the meter provider and the store, in that order.
func (h *Hub) cleanup(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, shutdownCleanupTimeout)
	defer cancel()
	h.stopLoop()
	select {
	case <-h.loopDone:
	case <-ctx.Done():
	}
	h.light.live.Store(false)
	err := errors.Join(h.sdk.Shutdown(ctx), h.logLocal.Shutdown(ctx))
	if h.logUpload != nil {
		err = errors.Join(err, h.logUpload.Shutdown(ctx))
	}
	h.writeAggregates(h.agg.DrainAll())
	err = errors.Join(err, h.mp.Shutdown(ctx), h.store.Close(ctx))
	if err != nil {
		h.fail(err)
	}
	return err
}

func (h *Hub) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

func (h *Hub) fail(err error) {
	if h.onError != nil && err != nil {
		h.onError(err)
	}
}
