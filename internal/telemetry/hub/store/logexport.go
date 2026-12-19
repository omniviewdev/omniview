package store

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// LogExporter returns an exporter that writes log records to the store, for a log
// processor that feeds it. Its Shutdown only flushes; the store's owner closes the store.
func (s *Store) LogExporter() sdklog.Exporter { return logExporter{s: s} }

type logExporter struct{ s *Store }

func (e logExporter) Export(_ context.Context, records []sdklog.Record) error {
	if len(records) > 0 {
		e.s.WriteLogs(LogsToOTLP(records))
	}
	return nil
}

func (e logExporter) Shutdown(ctx context.Context) error   { return e.s.Flush(ctx) }
func (e logExporter) ForceFlush(ctx context.Context) error { return e.s.Flush(ctx) }

// LogsToOTLP converts SDK log records to one export request, grouping records by
// resource and instrumentation scope so each resource is written once. A string body is
// kept; a body of another type is not.
func LogsToOTLP(records []sdklog.Record) *collogpb.ExportLogsServiceRequest {
	req := new(collogpb.ExportLogsServiceRequest)
	byRes := make(map[resourceKey]*logspb.ResourceLogs)
	byScope := make(map[scopeKey]*logspb.ScopeLogs)
	for i := range records {
		r := &records[i]
		res := r.Resource()
		rk := resourceKey{attrs: res.Equivalent(), schema: res.SchemaURL()}
		rl, ok := byRes[rk]
		if !ok {
			rl = new(logspb.ResourceLogs)
			rl.Resource = resourceToOTLP(res)
			rl.SchemaUrl = res.SchemaURL()
			byRes[rk] = rl
			req.ResourceLogs = append(req.ResourceLogs, rl)
		}
		sc := r.InstrumentationScope()
		key := scopeKey{res: rk, name: sc.Name, version: sc.Version, schema: sc.SchemaURL, attrs: sc.Attributes.Equivalent()}
		sl, ok := byScope[key]
		if !ok {
			sl = new(logspb.ScopeLogs)
			sl.Scope = new(commonpb.InstrumentationScope)
			sl.Scope.Name = sc.Name
			sl.Scope.Version = sc.Version
			sl.Scope.Attributes = attrsToOTLP(sc.Attributes.ToSlice())
			sl.SchemaUrl = sc.SchemaURL
			byScope[key] = sl
			rl.ScopeLogs = append(rl.ScopeLogs, sl)
		}
		sl.LogRecords = append(sl.LogRecords, logToOTLP(r))
	}
	return req
}

func logToOTLP(r *sdklog.Record) *logspb.LogRecord {
	lr := &logspb.LogRecord{ //nolint:exhaustruct // built field by field below; unset fields keep their zero value
		TimeUnixNano:           unixNanos(r.Timestamp()),
		ObservedTimeUnixNano:   unixNanos(r.ObservedTimestamp()),
		SeverityNumber:         logspb.SeverityNumber(r.Severity()), //nolint:gosec // OTLP severity numbers are 0 to 24.
		SeverityText:           r.SeverityText(),
		EventName:              r.EventName(),
		DroppedAttributesCount: count32(r.DroppedAttributes()),
	}
	if b := r.Body(); b.Type() == attribute.STRING {
		lr.Body = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: b.AsString()}}
	}
	kvs := make([]attribute.KeyValue, 0, r.AttributesLen())
	r.WalkAttributes(func(kv attribute.KeyValue) bool {
		kvs = append(kvs, kv)
		return true
	})
	lr.Attributes = attrsToOTLP(kvs)
	if tid := r.TraceID(); tid.IsValid() {
		lr.TraceId = tid[:]
	}
	if sid := r.SpanID(); sid.IsValid() {
		lr.SpanId = sid[:]
	}
	lr.Flags = uint32(r.TraceFlags())
	return lr
}
