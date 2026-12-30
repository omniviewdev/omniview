package hub

import (
	"context"

	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Reasons the event core counts under [Status.Dropped] for a log record or attribute it kept
// out of the hub (the hub itself drops with the Drop* constants).
const (
	// DropUndeclaredEvent counts log records that named an event the registry does not declare.
	DropUndeclaredEvent = "undeclared_event"
	// DropUndeclaredEventAttribute counts attributes of an event the registry does not declare
	// for it, or whose value has no attribute form.
	DropUndeclaredEventAttribute = "undeclared_event_attribute"
)

// LogUpload is the upload side of the log pipeline: the exporter, and the filter that leaves
// a resource with the keys the exporter lets leave (privacy.PolicyLogExporter).
type LogUpload interface {
	sdklog.Exporter
	FilterResource(*resource.Resource) *resource.Resource
}

// buildLogProviders builds the pipeline of OTel log records (the host's events): one provider
// writes to the local store, and, when [Options.UploadLogs] is set, one with a resource cut to
// what may leave the machine feeds the upload exporter. h.logs fans a record out to both.
func (h *Hub) buildLogProviders(o Options) {
	h.logLocal = sdklog.NewLoggerProvider(
		sdklog.WithResource(o.Resource),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(logStoreGate{h: h, next: h.store.LogExporter()})),
	)
	providers := []otellog.LoggerProvider{h.logLocal}
	if o.UploadLogs != nil {
		h.logUpload = sdklog.NewLoggerProvider(
			sdklog.WithResource(o.UploadLogs.FilterResource(o.Resource)),
			sdklog.WithProcessor(sdklog.NewBatchProcessor(o.UploadLogs,
				sdklog.WithExportInterval(UploadBatchTimeout),
				sdklog.WithExportMaxBatchSize(UploadMaxBatch))),
		)
		providers = append(providers, h.logUpload)
	}
	h.logs = fanoutProvider{providers: providers} //nolint:exhaustruct // the embedded interface only marks the type as the SDK's
}

// LoggerProvider returns the provider of the host's events: a record goes to the local store
// and, behind the upload policy, to the upload exporter. It is the same value for the hub's
// lifetime. The records are the caller's to shape (the event core in internal/telemetry);
// the hub applies the level and the store's gates, not the registry.
func (h *Hub) LoggerProvider() otellog.LoggerProvider { return h.logs }

// logStoreGate drops log batches while store writes are stopped (level off or critically low
// disk) and otherwise passes them to the store's exporter.
type logStoreGate struct {
	h    *Hub
	next sdklog.Exporter
}

func (g logStoreGate) Export(ctx context.Context, records []sdklog.Record) error {
	if reason := g.h.recordBlocked(); reason != "" {
		g.h.countDrop(reason, len(records))
		return nil
	}
	return g.next.Export(ctx, records)
}

func (g logStoreGate) Shutdown(ctx context.Context) error   { return g.next.Shutdown(ctx) }
func (g logStoreGate) ForceFlush(ctx context.Context) error { return g.next.ForceFlush(ctx) }

// fanoutProvider hands every record to each of its providers.
type fanoutProvider struct {
	embedded.LoggerProvider

	providers []otellog.LoggerProvider
}

func (p fanoutProvider) Logger(name string, opts ...otellog.LoggerOption) otellog.Logger {
	l := fanoutLogger{loggers: make([]otellog.Logger, len(p.providers))} //nolint:exhaustruct // the embedded interface only marks the type as the SDK's
	for i, lp := range p.providers {
		l.loggers[i] = lp.Logger(name, opts...)
	}
	return l
}

type fanoutLogger struct {
	embedded.Logger

	loggers []otellog.Logger
}

func (l fanoutLogger) Emit(ctx context.Context, r otellog.Record) {
	for _, lg := range l.loggers {
		lg.Emit(ctx, r.Clone())
	}
}

func (l fanoutLogger) Enabled(ctx context.Context, p otellog.EnabledParameters) bool {
	for _, lg := range l.loggers {
		if lg.Enabled(ctx, p) {
			return true
		}
	}
	return false
}
