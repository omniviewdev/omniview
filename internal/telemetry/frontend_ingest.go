package telemetry

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

// Frontend ingest limits (plan 04 §2.6).
const (
	// maxFrontendEnvelope is the largest envelope accepted. The page's batches are at most
	// 128 KiB; the rest is headroom.
	maxFrontendEnvelope = 256 << 10
	// maxFrontendRecords is the most records in one envelope.
	maxFrontendRecords = 4096
	// maxConcurrentFrontendIngest bounds calls in flight; the page keeps one batch in flight
	// per window.
	maxConcurrentFrontendIngest = 2
	// frontendEnvelopeVersion is the envelope format the page sends (batcher.ts ENVELOPE_VERSION).
	frontendEnvelopeVersion = 1
	frontendClockSkew       = 5 * time.Minute
	frontendMaxAge          = 24 * time.Hour
	frontendMaxDuration     = 24 * time.Hour
	// frontendStringMax bounds a string attribute that declares no max_len, and
	// frontendLocalMax a local field (raw messages and stacks, which stay on the machine).
	frontendStringMax = 1024
	frontendLocalMax  = 8192
	// frontendServiceName is service.name on everything the page records (contract §4).
	frontendServiceName = "omniview.frontend"
	// frontendScope is the instrumentation scope of the page's records.
	frontendScope = "omniview.frontend"
	// pluginIDKey is the contract's plugin attribution key.
	pluginIDKey = "omniview.plugin.id"
	// Span status values in a span record.
	spanStatusOK    = "ok"
	spanStatusError = "error"
	spanStatusUnset = "unset"
	microsPerMilli  = 1000
)

// Errors IngestFrontend returns. Content errors never fail the call: they are counted in the
// hub's Status.Rejected.
var (
	errFrontendEnvelope = errors.New("telemetry envelope unusable")
	errFrontendBusy     = errors.New("telemetry ingest busy")
)

// Reasons ingest validation refuses a record or an attribute, as counted in hub.Status.Rejected.
const (
	rejectEnvelope       = "envelope_invalid"
	rejectRecord         = "record_invalid"
	rejectKind           = "unknown_kind"
	rejectUndeclared     = "undeclared"
	rejectEnum           = "enum_value"
	rejectType           = "attribute_type"
	rejectPlugin         = "plugin_mismatch"
	rejectIDs            = "ids_invalid"
	rejectTime           = "time_invalid"
	rejectMetricShape    = "metric_shape"
	rejectAttributeDrop  = "attribute_dropped"
	rejectLocalFieldDrop = "local_field_dropped"
)

// noAttribute is the zero attribute frontendAttribute returns with a refusal.
//
//nolint:gochecknoglobals // a zero value, never written
var noAttribute attribute.KeyValue

// frontendIDPattern bounds the values of the plugin id keys, which the registry declares as
// plain strings: a plugin id, never free text.
var frontendIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

//nolint:gochecknoglobals // fixed set of keys that hold a plugin id
var frontendIDKeys = map[string]bool{pluginIDKey: true, "plugin_id": true}

// frontendEnvelope is one batch from the page (ui-telemetry batcher.ts):
//
//	{"v":1,"seq":n,"sentAtMs":t,"dropped":d,"records":[...]}
type frontendEnvelope struct {
	V        int               `json:"v"`
	Seq      uint64            `json:"seq"`
	SentAtMs float64           `json:"sentAtMs"`
	Dropped  int64             `json:"dropped"`
	Records  []*frontendRecord `json:"records"`
	// n is len(Records); a record that did not decode is a nil entry.
	n int
}

// UnmarshalJSON decodes the envelope and counts its records.
func (e *frontendEnvelope) UnmarshalJSON(b []byte) error {
	type plain frontendEnvelope
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = frontendEnvelope(p)
	e.n = len(e.Records)
	return nil
}

// frontendRawEnvelope is the envelope with its records left undecoded, for an envelope one of
// whose records does not decode.
type frontendRawEnvelope struct {
	V        int               `json:"v"`
	Seq      uint64            `json:"seq"`
	SentAtMs float64           `json:"sentAtMs"`
	Dropped  int64             `json:"dropped"`
	Records  []json.RawMessage `json:"records"`
}

// decode decodes each record on its own; one that does not decode is a nil entry.
func (e *frontendRawEnvelope) decode() frontendEnvelope {
	out := frontendEnvelope{V: e.V, Seq: e.Seq, SentAtMs: e.SentAtMs, Dropped: e.Dropped, Records: nil, n: len(e.Records)}
	if e.Records == nil || len(e.Records) > maxFrontendRecords {
		return out
	}
	out.Records = make([]*frontendRecord, len(e.Records))
	for i, raw := range e.Records {
		r := new(frontendRecord)
		if json.Unmarshal(raw, r) == nil {
			out.Records[i] = r
		}
	}
	return out
}

// frontendRecord holds the fields of every record kind (ui-telemetry types.ts TelemetryRecord):
//
//	span:   {kind, name, traceId, spanId, parentSpanId?, startMs, endMs, status: ok|error, attrs, local?}
//	metric: {kind, name, instrument: histogram|counter, attrs, startMs, endMs, count, sum, min?, max?,
//	         bounds? (histogram), buckets? (histogram, len(bounds)+1)}
//	event:  {kind, name, atMs, attrs, traceId?, spanId?, local?}
//	startup: {kind, name: app.startup, timeOriginMs, marks} (frontend_startup.go)
//
// Times are epoch milliseconds, except a startup record's marks, which are milliseconds after
// its timeOriginMs. attrs values are strings, numbers or booleans; local values are
// strings.
type frontendRecord struct {
	Kind         string         `json:"kind"`
	Name         string         `json:"name"`
	TraceID      string         `json:"traceId"`
	SpanID       string         `json:"spanId"`
	ParentSpanID string         `json:"parentSpanId"`
	StartMs      float64        `json:"startMs"`
	EndMs        float64        `json:"endMs"`
	AtMs         float64        `json:"atMs"`
	Status       string         `json:"status"`
	Attrs        map[string]any `json:"attrs"`
	Local        map[string]any `json:"local"`
	Instrument   string         `json:"instrument"`
	Count        float64        `json:"count"`
	Sum          float64        `json:"sum"`
	Min          *float64       `json:"min"`
	Max          *float64       `json:"max"`
	Bounds       []float64      `json:"bounds"`
	Buckets      []float64      `json:"buckets"`
	// Exemplar is decoded apart (see exemplars): a malformed one must not cost the point.
	Exemplar     json.RawMessage    `json:"exemplar"`
	TimeOriginMs float64            `json:"timeOriginMs"`
	Marks        map[string]float64 `json:"marks"`
}

// frontendExemplar is the slowest observation of a histogram point that came with a trace the host keeps (plan 06 section 2.6): one
// per series per flush.
type frontendExemplar struct {
	TraceID string   `json:"traceId"`
	SpanID  string   `json:"spanId"`
	Value   *float64 `json:"value"` // nil when missing or null: such an exemplar is dropped
	AtMs    float64  `json:"atMs"`
}

// IngestFrontend is the page's one telemetry entry point: one call per batch from the page's
// batcher. It validates every record against the host registry (telemetry/registry.yaml) and
// hands what passes to the telemetry hub, which writes the local store and decides what is
// uploaded at the effective consent level.
//
//   - Undeclared attribute keys are dropped; a declared key with a value of the wrong type or an
//     undeclared enum value rejects the record. A record carrying omniview.plugin.id must be named
//     plugin.<that id>.*.
//   - A record named plugin.<id>.<name> is checked against the telemetry.ui declarations of the
//     loaded plugin <id>, not the registry (frontend_plugin.go): the plugin must be running and
//     declare <name> as that kind, every attribute must be a declared one with a matching value,
//     omniview.plugin.id must be <id>, and a histogram must use the declared or default bounds.
//     Anything else is refused and counted. Such records stay in the local store; the upload
//     policy drops names the registry does not declare.
//   - local fields must be declared attributes of data class local. They reach the local store
//     only: the hub's upload policy drops every local-class key.
//   - The resource is the host's (service.name omniview.frontend); nothing in the envelope sets it.
//
// Content errors never fail the call: refused records are counted in the hub's Status.Rejected.
// The call fails only when the envelope is unusable (too large, not JSON, not version 1, which
// includes the legacy {"spans":[...]} payload) or when too many batches are in flight. At level
// off it returns before parsing anything.
func (b *TelemetryBinding) IngestFrontend(payload string) error {
	h := b.svc.Hub()
	if h == nil || h.Level() == privacy.LevelOff {
		return nil
	}
	if len(payload) > maxFrontendEnvelope {
		h.CountRejected(rejectEnvelope, 1)
		return errFrontendEnvelope
	}
	select {
	case b.ingestSlots <- struct{}{}:
		defer func() { <-b.ingestSlots }()
	default:
		return errFrontendBusy
	}
	// One pass decodes a well-formed envelope; only when a record does not decode is the
	// envelope read again record by record, so that one bad record costs only itself.
	var env frontendEnvelope
	data := []byte(payload)
	if json.Unmarshal(data, &env) != nil {
		var raw frontendRawEnvelope
		if err := json.Unmarshal(data, &raw); err != nil {
			h.CountRejected(rejectEnvelope, 1)
			return errFrontendEnvelope
		}
		env = raw.decode()
	}
	if env.V != frontendEnvelopeVersion || env.Records == nil || env.n > maxFrontendRecords {
		h.CountRejected(rejectEnvelope, 1)
		return errFrontendEnvelope
	}
	if env.Dropped > 0 {
		h.CountDropped(hub.DropFrontendQueue, int(min(env.Dropped, math.MaxInt32)))
	}
	policy, err := hostregistry.Policy()
	if err != nil {
		return err
	}
	pageName := b.pageName
	if pageName == nil {
		pageName = frontendPageName
	}
	in := frontendBatch{
		policy:   policy,
		pageName: pageName,

		pluginDecls: b.plugins.lookup,
		pluginSeen:  nil,

		res:     b.frontendResource(),
		now:     time.Now(),
		launch:  b.svc.startupJoin().Origin(),
		rejects: map[string]int{},
		spans:   nil,
		logs:    nil,
		metrics: nil,

		field:        b.svc.field.active.Load(),
		fieldMetrics: nil,

		pageStartup: nil,
	}
	for i := range env.Records {
		if env.Records[i] == nil {
			in.rejects[rejectRecord]++
			continue
		}
		in.add(env.Records[i])
	}
	in.flush(h)
	if len(in.fieldMetrics) > 0 && b.svc.field.active.Load() == in.field {
		in.field.exportFrontend(in.fieldMetrics)
	}
	if in.pageStartup != nil {
		b.svc.observePageStartup(*in.pageStartup)
	}
	return nil
}

// frontendResource is the host's resource as the page's: service.name omniview.frontend.
func (b *TelemetryBinding) frontendResource() *resource.Resource {
	b.svc.mu.RLock()
	host := b.svc.resource
	b.svc.mu.RUnlock()
	b.resMu.Lock()
	defer b.resMu.Unlock()
	if b.frontendRes == nil || b.resFor != host {
		base := host
		if base == nil {
			base = resource.Empty()
		}
		attrs := base.Attributes()
		attrs = append(attrs, semconv.ServiceName(frontendServiceName))
		b.frontendRes = resource.NewWithAttributes(base.SchemaURL(), attrs...)
		b.resFor = host
	}
	return b.frontendRes
}

// frontendBatch validates one envelope's records and collects what passes.
type frontendBatch struct {
	policy *registry.Policy
	// pageName says whether the page may record a declared metric or event name.
	pageName func(sig registry.Signal, name string) bool
	// pluginDecls says what a loaded plugin declares; pluginSeen memoizes it for the batch, so a
	// plugin that unloads mid-batch is judged once.
	pluginDecls func(id string) *pluginDecls
	pluginSeen  map[string]*pluginDecls
	res         *resource.Resource
	now         time.Time
	// launch is the startup join's origin, which bounds the page's startup record; zero when no
	// join runs or it has no origin yet.
	launch  time.Time
	rejects map[string]int

	spans   []sdktrace.ReadOnlySpan
	logs    []*logspb.LogRecord
	metrics []*metricspb.Metric

	field        *fieldSession
	fieldMetrics []metricdata.Metrics

	// pageStartup is the envelope's startup record, which goes to the startup join and not to
	// the store.
	pageStartup *pageStartup
}

// add validates one record and keeps it, or counts why it was refused.
func (in *frontendBatch) add(r *frontendRecord) {
	var reason string
	switch r.Kind {
	case "span":
		reason = in.span(r)
	case "event":
		reason = in.event(r)
	case "metric":
		reason = in.metric(r)
	case frontendStartupKind:
		reason = in.startup(r)
	default:
		reason = rejectKind
	}
	if reason != "" {
		in.rejects[reason]++
	}
}

// flush hands the batch to the hub and counts the refusals.
func (in *frontendBatch) flush(h *hub.Hub) {
	for reason, n := range in.rejects {
		h.CountRejected(reason, n)
	}
	h.IngestSpans(in.spans)
	if len(in.logs) > 0 {
		h.RecordLogs(&collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
			Resource:  in.resProto(),
			ScopeLogs: []*logspb.ScopeLogs{{Scope: frontendScopeProto(), LogRecords: in.logs, SchemaUrl: ""}},
			SchemaUrl: in.res.SchemaURL(),
		}}}, len(in.logs))
	}
	if len(in.metrics) > 0 {
		h.RecordMetrics(&colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
			Resource:     in.resProto(),
			ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: frontendScopeProto(), Metrics: in.metrics, SchemaUrl: ""}},
			SchemaUrl:    in.res.SchemaURL(),
		}}}, len(in.metrics))
	}
}

func (in *frontendBatch) resProto() *resourcepb.Resource { return store.ResourceToOTLP(in.res) }

func frontendScopeProto() *commonpb.InstrumentationScope {
	return &commonpb.InstrumentationScope{Name: frontendScope} //nolint:exhaustruct // name only
}

// span validates a span record and keeps it as a read-only span for the hub.
func (in *frontendBatch) span(r *frontendRecord) string {
	var target *pluginTarget
	if strings.HasPrefix(r.Name, pluginNamePrefix) {
		t, ok := in.pluginRecordTarget(registry.SignalSpan, r.Name)
		if !ok {
			return rejectUndeclared
		}
		target = &t
	} else if decl, ok := in.policy.Span(r.Name); !ok || !fromFrontend(decl.Sources) {
		return rejectUndeclared
	}
	tid, err := trace.TraceIDFromHex(r.TraceID)
	if err != nil || !tid.IsValid() {
		return rejectIDs
	}
	sid, err := trace.SpanIDFromHex(r.SpanID)
	if err != nil || !sid.IsValid() {
		return rejectIDs
	}
	var parent trace.SpanContext
	if r.ParentSpanID != "" {
		pid, perr := trace.SpanIDFromHex(r.ParentSpanID)
		if perr != nil || !pid.IsValid() {
			return rejectIDs
		}
		parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: pid}) //nolint:exhaustruct // ids only
	}
	start, end, ok := in.window(r.StartMs, r.EndMs)
	if !ok {
		return rejectTime
	}
	var status sdktrace.Status
	switch r.Status {
	case "", spanStatusUnset:
	case spanStatusOK:
		status.Code = codes.Ok
	case spanStatusError:
		status.Code = codes.Error
	default:
		return rejectRecord
	}
	attrs, reason := in.attributes(registry.SignalSpan, r, target)
	if reason != "" {
		return reason
	}
	in.spans = append(in.spans, tracetest.SpanStub{ //nolint:exhaustruct // a finished span has no events, links or children
		Name:                 r.Name,
		SpanContext:          trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}), //nolint:exhaustruct // ids only
		Parent:               parent,
		SpanKind:             trace.SpanKindInternal,
		StartTime:            start,
		EndTime:              end,
		Attributes:           attrs,
		Status:               status,
		Resource:             in.res,
		InstrumentationScope: instrumentation.Scope{Name: frontendScope}, //nolint:exhaustruct // name only
	}.Snapshot())
	return ""
}

// event validates an event record and keeps it as a log record for the store.
func (in *frontendBatch) event(r *frontendRecord) string {
	var target *pluginTarget
	level := ""
	if strings.HasPrefix(r.Name, pluginNamePrefix) {
		t, found := in.pluginRecordTarget(registry.SignalEvent, r.Name)
		if !found {
			return rejectUndeclared
		}
		target = &t
	} else {
		decl, found := in.policy.Registry().Events[r.Name]
		if !found || !in.pageName(registry.SignalEvent, r.Name) {
			return rejectUndeclared
		}
		level = decl.Level
	}
	at, _, ok := in.window(r.AtMs, r.AtMs)
	if !ok {
		return rejectTime
	}
	lr := new(logspb.LogRecord)
	if r.TraceID != "" || r.SpanID != "" {
		tid, terr := trace.TraceIDFromHex(r.TraceID)
		sid, serr := trace.SpanIDFromHex(r.SpanID)
		if terr != nil || serr != nil || !tid.IsValid() || !sid.IsValid() {
			return rejectIDs
		}
		lr.TraceId, lr.SpanId = tid[:], sid[:]
	}
	attrs, reason := in.attributes(registry.SignalEvent, r, target)
	if reason != "" {
		return reason
	}
	lr.TimeUnixNano = uint64(at.UnixNano())
	lr.ObservedTimeUnixNano = uint64(in.now.UnixNano())
	lr.EventName = r.Name
	lr.SeverityNumber, lr.SeverityText = severity(level)
	lr.Attributes = store.AttributesToOTLP(attrs)
	in.logs = append(in.logs, lr)
	return ""
}

// metric validates a pre-aggregated metric point and keeps it as an OTLP delta metric.
func (in *frontendBatch) metric(r *frontendRecord) string {
	var target *pluginTarget
	var instrument, unit string
	var buckets []float64
	if strings.HasPrefix(r.Name, pluginNamePrefix) {
		t, found := in.pluginRecordTarget(registry.SignalMetric, r.Name)
		if !found {
			return rejectUndeclared
		}
		target = &t
		instrument, unit, buckets = t.metric.instrument, t.metric.unit, t.metric.bounds
	} else {
		decl, found := in.policy.Registry().Metrics[r.Name]
		if !found || !in.pageName(registry.SignalMetric, r.Name) {
			return rejectUndeclared
		}
		instrument, unit, buckets = decl.Instrument, decl.Unit, decl.Buckets
	}
	if r.Instrument != instrument || len(r.Local) > 0 {
		return rejectMetricShape
	}
	start, end, ok := in.window(r.StartMs, r.EndMs)
	if !ok {
		return rejectTime
	}
	count, ok := wholeCount(r.Count)
	if !ok || math.IsNaN(r.Sum) || math.IsInf(r.Sum, 0) {
		return rejectMetricShape
	}
	attrs, reason := in.attributes(registry.SignalMetric, r, target)
	if reason != "" {
		return reason
	}
	m := new(metricspb.Metric)
	m.Name, m.Unit = r.Name, unit
	startNs, endNs := uint64(start.UnixNano()), uint64(end.UnixNano())
	pointAttrs := store.AttributesToOTLP(attrs)
	switch instrument {
	case registry.InstrumentCounter:
		if r.Sum < 0 {
			return rejectMetricShape
		}
		dp := &metricspb.NumberDataPoint{ //nolint:exhaustruct // no exemplars or flags
			Attributes:        pointAttrs,
			StartTimeUnixNano: startNs,
			TimeUnixNano:      endNs,
			Value:             &metricspb.NumberDataPoint_AsDouble{AsDouble: r.Sum},
		}
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			DataPoints:             []*metricspb.NumberDataPoint{dp},
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			IsMonotonic:            true,
		}}
	case registry.InstrumentHistogram:
		dp, valid := histogramPoint(r, buckets, count)
		if !valid {
			return rejectMetricShape
		}
		dp.Attributes, dp.StartTimeUnixNano, dp.TimeUnixNano = pointAttrs, startNs, endNs
		dp.Exemplars = exemplars(r.Exemplar, start, end)
		m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
			DataPoints:             []*metricspb.HistogramDataPoint{dp},
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
		}}
	default:
		// The page aggregates counters and histograms only.
		return rejectMetricShape
	}
	in.metrics = append(in.metrics, m)
	// Keep the complete point locally, including exemplars. Only convert eligible
	// core deltas for upload; a window crossing opt-in cannot be split safely.
	if in.field == nil || in.field.level != privacy.LevelAll || target != nil || start.Before(in.field.since) {
		return ""
	}
	if _, tagged := r.Attrs[string(telemetrykeys.AttrPluginIDSnake)]; tagged {
		return ""
	}
	if metric, supported := bundle.MetricToSDK(m); supported {
		in.fieldMetrics = append(in.fieldMetrics, metric)
	}
	return ""
}

// histogramPoint checks a histogram's bounds against the declared buckets (the registry's, or a
// plugin's declared or default bounds) and its counts against each other.
func histogramPoint(r *frontendRecord, declared []float64, count uint64) (*metricspb.HistogramDataPoint, bool) {
	if len(declared) == 0 || len(r.Bounds) != len(declared) || len(r.Buckets) != len(r.Bounds)+1 {
		return nil, false
	}
	for i, b := range r.Bounds {
		if b != declared[i] {
			return nil, false
		}
	}
	counts := make([]uint64, len(r.Buckets))
	var total uint64
	for i, c := range r.Buckets {
		n, ok := wholeCount(c)
		if !ok {
			return nil, false
		}
		counts[i] = n
		total += n
	}
	if total != count {
		return nil, false
	}
	// An empty histogram has no sum, and a minimum above the maximum is no distribution.
	if (count == 0 && r.Sum != 0) || (r.Min != nil && r.Max != nil && *r.Min > *r.Max) {
		return nil, false
	}
	sum := r.Sum
	dp := &metricspb.HistogramDataPoint{ //nolint:exhaustruct // the caller sets attributes and times
		Count:          count,
		Sum:            &sum,
		BucketCounts:   counts,
		ExplicitBounds: append([]float64(nil), declared...),
	}
	if r.Min != nil && finite(*r.Min) {
		v := *r.Min
		dp.Min = &v
	}
	if r.Max != nil && finite(*r.Max) {
		v := *r.Max
		dp.Max = &v
	}
	return dp, true
}

// exemplars turns the page's exemplar into an OTel exemplar of the point. An exemplar that is not well formed (ids that are not
// hex, a value that is not a number, a time outside the point's window) is dropped and the point is kept: it is a link, not data.
func exemplars(raw json.RawMessage, start, end time.Time) []*metricspb.Exemplar {
	var e frontendExemplar
	if len(raw) == 0 || json.Unmarshal(raw, &e) != nil || e.Value == nil || !finite(*e.Value) || !finite(e.AtMs) {
		return nil
	}
	tid, terr := trace.TraceIDFromHex(e.TraceID)
	sid, serr := trace.SpanIDFromHex(e.SpanID)
	if terr != nil || serr != nil || !tid.IsValid() || !sid.IsValid() {
		return nil
	}
	at := time.UnixMicro(int64(e.AtMs * microsPerMilli))
	if at.Before(start) || at.After(end) {
		return nil
	}
	return []*metricspb.Exemplar{{
		TimeUnixNano: uint64(at.UnixNano()),
		Value:        &metricspb.Exemplar_AsDouble{AsDouble: *e.Value},
		SpanId:       sid[:],
		TraceId:      tid[:],

		FilteredAttributes: nil,
	}}
}

// window checks a [start, end] pair of epoch milliseconds: not before 2000, end not before
// start, at most frontendMaxDuration long, not older than frontendMaxAge and not further than
// frontendClockSkew ahead of the host's clock.
func (in *frontendBatch) window(startMs, endMs float64) (time.Time, time.Time, bool) {
	const earliestMs = 946684800000 // 2000-01-01 UTC.
	if !finite(startMs) || !finite(endMs) || startMs < earliestMs || endMs < startMs {
		return time.Time{}, time.Time{}, false
	}
	start := time.UnixMicro(int64(startMs * microsPerMilli))
	end := time.UnixMicro(int64(endMs * microsPerMilli))
	if end.Sub(start) > frontendMaxDuration || end.After(in.now.Add(frontendClockSkew)) ||
		end.Before(in.now.Add(-frontendMaxAge)) {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

// attributes validates a record's attrs and local fields against the registry declaration of
// name. Undeclared keys are dropped; a wrong type, an undeclared enum value or a plugin id that
// does not match the name rejects the record. A plugin's record (target set) is checked against
// the plugin's own declaration instead.
func (in *frontendBatch) attributes(sig registry.Signal, r *frontendRecord, target *pluginTarget) ([]attribute.KeyValue, string) {
	if target != nil {
		return in.pluginAttributes(*target, r)
	}
	if reason := pluginCheck(r); reason != "" {
		return nil, reason
	}
	source := r.Name == telemetrykeys.SpanFrontendSourceViewSync
	declaredKind := source && in.declaredSourceKind(r)
	out := make([]attribute.KeyValue, 0, len(r.Attrs)+len(r.Local))
	for key, v := range r.Attrs {
		decl, ok := in.policy.Attribute(key)
		if !ok || key == string(telemetrykeys.AttrPyroscopeProfileID) || !in.policy.Allowed(sig, r.Name, key) {
			in.rejects[rejectAttributeDrop]++
			continue
		}
		kv, reason := frontendAttribute(decl, key, v)
		if reason != "" {
			return nil, reason
		}
		if source && !safeSourceAttribute(kv, declaredKind) {
			in.rejects[rejectAttributeDrop]++
			continue
		}
		out = append(out, kv)
	}
	for key, v := range r.Local {
		decl, ok := in.policy.Attribute(key)
		s, isString := v.(string)
		// A key the record also sends in attrs keeps its attrs value: one key, one value.
		_, inAttrs := r.Attrs[key]
		if !ok || decl.Class != registry.ClassLocal || !isString || inAttrs || !in.policy.Allowed(sig, r.Name, key) {
			in.rejects[rejectLocalFieldDrop]++
			continue
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		out = append(out, attribute.String(key, truncate(s, frontendLocalMax)))
	}
	return out, ""
}

// The runtime normally supplies these values. Repeat the closed vocabulary
// at the page boundary: a plugin can call the ingest binding directly.
func safeSourceAttribute(kv attribute.KeyValue, declaredKind bool) bool {
	const resetMode, otherReason = "reset", "other"
	switch kv.Key {
	case telemetrykeys.AttrErrorCode:
		switch kv.Value.AsString() {
		case "UNAUTHORIZED", "FORBIDDEN", "NOT_FOUND", "CONFLICT", "INVALID_REQUEST",
			"UNSUPPORTED", "UNAVAILABLE", "TIMEOUT", "CANCELED", "INTERNAL",
			"PROVIDER_ERROR", "SOURCE_SYNC_FAILED", "RESOURCE_LIMIT", "UNKNOWN":
			return true
		}
	case telemetrykeys.AttrOpName:
		switch kv.Value.AsString() {
		case "open", "sync", "refresh", "snapshot", "resync", resetMode:
			return true
		}
	case telemetrykeys.AttrMode:
		switch kv.Value.AsString() {
		case "snapshot", "resync", resetMode:
			return true
		}
	case telemetrykeys.AttrReason:
		switch kv.Value.AsString() {
		case "initial", "sequence_gap", "reset_required", "binding_changed", "reconnect", "exhausted", otherReason:
			return true
		}
	case telemetrykeys.AttrPluginIDSnake:
		return declaredKind
	case telemetrykeys.AttrResourceKindSafe:
		return declaredKind || kv.Value.AsString() == otherReason
	case telemetrykeys.AttrAttempt:
		return kv.Value.AsInt64() >= 0 && kv.Value.AsInt64() <= 1000
	case telemetrykeys.AttrRecords:
		return kv.Value.AsInt64() >= 0 && kv.Value.AsInt64() <= 10_000_000
	case telemetrykeys.AttrHTTPResponseStatusCode:
		return kv.Value.AsInt64() >= 100 && kv.Value.AsInt64() <= 599
	case telemetrykeys.AttrOutcome, telemetrykeys.AttrErrorType:
		return true // Enum membership already checked by frontendAttribute.
	}
	return false
}

// pluginCheck refuses a host-declared record that carries omniview.plugin.id unless it is named
// plugin.<id>.*; a plugin's own records are checked by pluginAttributes.
func pluginCheck(r *frontendRecord) string {
	v, ok := r.Attrs[pluginIDKey]
	if !ok {
		return ""
	}
	if id, _ := v.(string); id == "" || !strings.HasPrefix(r.Name, "plugin."+id+".") {
		return rejectPlugin
	}
	return ""
}

// frontendAttribute converts one attrs value to the type its declaration names.
func frontendAttribute(decl *registry.Attribute, key string, v any) (attribute.KeyValue, string) {
	switch decl.Type {
	case registry.TypeEnum:
		s, ok := v.(string)
		if !ok {
			return noAttribute, rejectType
		}
		if !decl.AllowsValue(s) {
			return noAttribute, rejectEnum
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		return attribute.String(key, s), ""
	case registry.TypeString:
		s, ok := v.(string)
		if !ok || (frontendIDKeys[key] && !frontendIDPattern.MatchString(s)) {
			return noAttribute, rejectType
		}
		limit := decl.MaxLen
		if limit <= 0 {
			limit = frontendStringMax
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		return attribute.String(key, truncate(s, limit)), ""
	case registry.TypeInt:
		f, ok := v.(float64)
		if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return noAttribute, rejectType
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		return attribute.Int64(key, int64(f)), ""
	case registry.TypeBool:
		b, ok := v.(bool)
		if !ok {
			return noAttribute, rejectType
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		return attribute.Bool(key, b), ""
	case registry.TypeDouble:
		f, ok := v.(float64)
		if !ok || !finite(f) {
			return noAttribute, rejectType
		}
		//telemetrylint:ignore variable-key the key is declared in the host registry and allowed on this record (attributes checks it)
		return attribute.Float64(key, f), ""
	default:
		return noAttribute, rejectType
	}
}

// fromFrontend reports whether a span declared with sources may come from the page (an empty
// list means any source, as the registry's codegen reads it).
func fromFrontend(sources []string) bool {
	if len(sources) == 0 {
		return true
	}
	for _, s := range sources {
		if s == "frontend" {
			return true
		}
	}
	return false
}

// The registry declares no sources for metrics and events, so the host names the ones the page
// may record: its own namespaces (the page's UI, its binding calls and its own telemetry
// pipeline). A plugin's plugin.<id>.* names are not declared by the registry; its manifest
// declares them (frontend_plugin.go). Every other declared name belongs to the host, and a page
// record under it is refused, so a page cannot write a host operation's metric or event.
//
//nolint:gochecknoglobals // fixed name prefixes
var (
	frontendMetricPrefixes = []string{"omniview.ui.", "omniview.binding.", "omniview.telemetry.page."}
	frontendEventPrefixes  = []string{"ui."}
	// frontendMetricNames are the page's own pipeline metrics outside those prefixes.
	frontendMetricNames = map[string]bool{
		"omniview.telemetry.dropped":          true,
		"omniview.telemetry.self.duration":    true,
		"omniview.telemetry.propagation.miss": true,
		"omniview.telemetry.plugin.rejected":  true,
	}
)

// frontendPageName reports whether the page may record the declared metric or event name.
func frontendPageName(sig registry.Signal, name string) bool {
	switch sig {
	case registry.SignalMetric:
		return frontendMetricNames[name] || hasAnyPrefix(name, frontendMetricPrefixes)
	case registry.SignalEvent:
		return hasAnyPrefix(name, frontendEventPrefixes)
	case registry.SignalSpan, registry.SignalResource:
		// Spans carry their own sources in the registry; resources are the host's.
		return false
	default:
		return false
	}
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func severity(level string) (logspb.SeverityNumber, string) {
	switch level {
	case "debug":
		return logspb.SeverityNumber_SEVERITY_NUMBER_DEBUG, "DEBUG"
	case "warn":
		return logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "WARN"
	case levelError:
		return logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
	case "fatal":
		return logspb.SeverityNumber_SEVERITY_NUMBER_FATAL, "FATAL"
	default:
		return logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
	}
}

// wholeCount reads a JSON count: a non-negative whole number.
func wholeCount(f float64) (uint64, bool) {
	if !finite(f) || f < 0 || f != math.Trunc(f) || f > 1<<53 {
		return 0, false
	}
	return uint64(f), true
}

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
