package bundle

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Limits of the store items, to keep a bundle small enough to read and to send.
const (
	maxTraces      = 300
	maxStoreEvents = 5000
)

// storeReader returns a reader over the local store, or a note when there is none.
func (c *collector) storeReader() (*store.Reader, string) {
	dir := filepath.Join(c.telemetryDir(), hub.StoreDirName)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil, "there is no local telemetry store yet"
	}
	return store.NewReader(dir), ""
}

// dropCounter collects what the policy exporters remove, by reason.
type dropCounter struct {
	mu sync.Mutex
	n  map[string]int
}

func (d *dropCounter) add(reason string, n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.n == nil {
		d.n = map[string]int{}
	}
	d.n[reason] += n
}

func (d *dropCounter) result() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n
}

// exporterOptions are the DestBundle options of every OTLP item: the registry policy of the
// host build and the scrubber that holds the local identity and the extra literals.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) exporterOptions(drops *dropCounter) privacy.ExporterOptions {
	return privacy.ExporterOptions{
		Policy:        c.policy,
		Destination:   privacy.DestBundle,
		Scrubber:      c.redact.text,
		SlowThreshold: c.opts.SlowThreshold,
		OnDrop:        drops.add,
	}
}

// otlpLines marshals one OTLP request per line, with the names of connections hidden: the exporters that filter events,
// traces and metrics scrub with the SDK's scrubber, which does not know them.
func otlpLines[M proto.Message](r *redactor, msgs ...M) ([]byte, error) {
	var buf bytes.Buffer
	for _, m := range msgs {
		r.hideNames(m.ProtoReflect(), "")
		b, err := store.MarshalOTLPJSON(m)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// protoKey identifies a message by content.
func protoKey(m proto.Message) string {
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return string(b)
}

// --- events and errors ---

// logCapture is the end of the log pipeline: it keeps the records the policy let through,
// grouped by resource and scope, as one OTLP request.
type logCapture struct {
	mu     sync.Mutex
	groups []*logspb.ResourceLogs
	byRes  map[attribute.Distinct]*logspb.ResourceLogs
	scopes map[*logspb.ResourceLogs]map[string]*logspb.ScopeLogs
	n      int
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (s *logCapture) Export(_ context.Context, records []sdklog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byRes == nil {
		s.byRes = map[attribute.Distinct]*logspb.ResourceLogs{}
		s.scopes = map[*logspb.ResourceLogs]map[string]*logspb.ScopeLogs{}
	}
	for i := range records {
		r := &records[i]
		res := r.Resource()
		rl, ok := s.byRes[res.Equivalent()]
		if !ok {
			rl = &logspb.ResourceLogs{Resource: store.ResourceToOTLP(res)}
			s.byRes[res.Equivalent()] = rl
			s.scopes[rl] = map[string]*logspb.ScopeLogs{}
			s.groups = append(s.groups, rl)
		}
		sc := r.InstrumentationScope()
		key := sc.Name + "\x00" + sc.Version
		sl, ok := s.scopes[rl][key]
		if !ok {
			sl = &logspb.ScopeLogs{Scope: scopeProto(sc.Name, sc.Version)}
			s.scopes[rl][key] = sl
			rl.ScopeLogs = append(rl.ScopeLogs, sl)
		}
		sl.LogRecords = append(sl.LogRecords, logRecordToProto(r))
		s.n++
	}
	return nil
}

func (*logCapture) ForceFlush(context.Context) error { return nil }
func (*logCapture) Shutdown(context.Context) error   { return nil }

// events collects the declared events and the error records of the window from the store.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) events(ctx context.Context) (*Item, error) {
	since := c.since(WindowRecent)
	it := &Item{Title: "Events and errors", Since: since}
	rd, note := c.storeReader()
	if rd == nil {
		it.Note = note
		return it, nil
	}
	found, err := rd.Logs(ctx, store.LogQuery{Since: since, Limit: store.MaxLimit})
	var kept []store.LogResult
	for _, r := range found {
		if r.Record.GetEventName() != "" || hasEventAttr(r.Record) || r.Record.GetSeverityNumber() >= logspb.SeverityNumber(severityKeep) {
			kept = append(kept, r)
		}
	}
	if len(kept) > maxStoreEvents {
		kept = kept[:maxStoreEvents] // newest first
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Time.Before(kept[j].Time) })

	drops := new(dropCounter)
	capture := new(logCapture)
	exp := privacy.NewPolicyLogExporter(capture, c.exporterOptions(drops))
	providers := map[string]*sdklog.LoggerProvider{}
	loggers := map[string]otellog.Logger{}
	for _, r := range kept {
		resKey := protoKey(r.Resource)
		p, ok := providers[resKey]
		if !ok {
			// A record's resource cannot be rewritten: the provider takes the filtered one.
			p = sdklog.NewLoggerProvider(
				sdklog.WithResource(exp.FilterResource(toResource(r.Resource))),
				sdklog.WithProcessor(sdklog.NewSimpleProcessor(exp)),
			)
			providers[resKey] = p
		}
		scopeKey := resKey + "\x00" + r.Scope.GetName() + "\x00" + r.Scope.GetVersion()
		lg, ok := loggers[scopeKey]
		if !ok {
			lg = p.Logger(r.Scope.GetName(), otellog.WithInstrumentationVersion(r.Scope.GetVersion()))
			loggers[scopeKey] = lg
		}
		lg.Emit(traceContext(ctx, r.Record), logRecordToAPI(r.Record))
	}
	for _, p := range providers {
		_ = p.Shutdown(ctx)
	}
	if capture.n > 0 {
		data, mErr := otlpLines(c.redact, &collogpb.ExportLogsServiceRequest{ResourceLogs: capture.groups})
		if mErr != nil {
			return it, mErr
		}
		it.Files = []File{{Name: "events.jsonl", Data: data, Records: capture.n}}
	} else {
		it.Note = "no events or errors in the window"
	}
	it.Dropped = drops.result()
	return it, err
}

func hasEventAttr(lr *logspb.LogRecord) bool {
	for _, kv := range lr.GetAttributes() {
		if kv.GetKey() == "event.name" {
			return true
		}
	}
	return false
}

func traceContext(ctx context.Context, lr *logspb.LogRecord) context.Context {
	if len(lr.GetTraceId()) == 0 {
		return ctx
	}
	return trace.ContextWithSpanContext(ctx, spanContext(lr.GetTraceId(), lr.GetSpanId(), lr.GetFlags()))
}

// --- traces ---

// spanCapture keeps the spans the policy let through.
type spanCapture struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
}

func (s *spanCapture) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, spans...)
	return nil
}

func (*spanCapture) Shutdown(context.Context) error { return nil }

// traces collects the traces of the window that hold an error or a slow span, and then the most
// recent others, up to a fixed number of traces.
//
//nolint:exhaustruct,gocognit // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) traces(ctx context.Context) (*Item, error) {
	since := c.since(WindowRecent)
	it := &Item{Title: "Traces: error, slow and recent interactions", Since: since}
	rd, note := c.storeReader()
	if rd == nil {
		it.Note = note
		return it, nil
	}
	found, err := rd.Spans(ctx, store.SpanQuery{Since: since, Limit: store.MaxLimit, Full: true})
	type traceSpans struct {
		spans       []store.SpanResult
		interesting bool
		longest     time.Duration
	}
	var order []string
	byTrace := map[string]*traceSpans{}
	for _, s := range found { // newest first
		if s.Span == nil {
			continue
		}
		t, ok := byTrace[s.TraceID]
		if !ok {
			t = new(traceSpans)
			byTrace[s.TraceID] = t
			order = append(order, s.TraceID)
		}
		t.spans = append(t.spans, s)
		t.longest = max(t.longest, s.Duration)
		if s.Status == store.StatusError || s.Duration >= c.opts.SlowThreshold {
			t.interesting = true
		}
	}
	var chosen []string
	for _, pass := range []bool{true, false} {
		for _, id := range order {
			if byTrace[id].interesting == pass && len(chosen) < maxTraces {
				chosen = append(chosen, id)
			}
		}
	}
	var spans []sdktrace.ReadOnlySpan
	for _, id := range chosen {
		for _, s := range byTrace[id].spans {
			spans = append(spans, spanToSDK(s))
		}
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].StartTime().Before(spans[j].StartTime()) })

	drops := new(dropCounter)
	capture := new(spanCapture)
	exp := privacy.NewPolicyExporter(capture, c.exporterOptions(drops))
	if len(spans) > 0 {
		if expErr := exp.ExportSpans(ctx, spans); expErr != nil {
			return it, expErr
		}
	}
	it.Dropped = drops.result()
	if len(capture.spans) == 0 {
		it.Note = "no declared spans in the window"
		return it, err
	}
	// The traces that hold a slow or failed span and came through the policy, slowest first: the
	// bundle lists them, so that its report opens the same traces in the store.
	kept := map[string]bool{}
	for _, sp := range capture.spans {
		kept[sp.SpanContext().TraceID().String()] = true
	}
	var slow []string
	for _, id := range chosen {
		if byTrace[id].interesting && kept[id] {
			slow = append(slow, id)
		}
	}
	sort.SliceStable(slow, func(i, j int) bool { return byTrace[slow[i]].longest > byTrace[slow[j]].longest })
	c.slowTraces = slow[:min(len(slow), MaxTraceIDs)]
	data, mErr := otlpLines(c.redact, store.SpansToOTLP(capture.spans))
	if mErr != nil {
		return it, mErr
	}
	it.Files = []File{{Name: "traces.jsonl", Data: data, Records: len(capture.spans)}}
	return it, err
}

// --- metrics ---

// metricCapture keeps the metrics the policy let through.
type metricCapture struct {
	mu  sync.Mutex
	out []*metricspb.ResourceMetrics
	n   int
}

func (s *metricCapture) Temporality(sdkmetric.InstrumentKind) metricdata.Temporality {
	return metricdata.CumulativeTemporality
}

func (s *metricCapture) Aggregation(sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.AggregationDefault{}
}

func (s *metricCapture) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pm := MetricsToProto(rm)
	for _, sm := range pm.GetScopeMetrics() {
		s.n += len(sm.GetMetrics())
	}
	if len(pm.GetScopeMetrics()) > 0 {
		s.out = append(s.out, pm)
	}
	return nil
}

func (*metricCapture) ForceFlush(context.Context) error { return nil }
func (*metricCapture) Shutdown(context.Context) error   { return nil }

// metrics collects the metrics and the span aggregates of the window from the store.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) metrics(ctx context.Context) (*Item, error) {
	return c.metricsItem(ctx, "Metrics and span aggregates", "metrics.jsonl", c.since(WindowMetrics), nil)
}

// metricsItem collects the declared metrics of the window from the store, those whose name keep
// accepts (all when keep is nil), into the file named file.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) metricsItem(ctx context.Context, title, file string, since time.Time, keep func(name string) bool) (*Item, error) {
	it := &Item{Title: title, Since: since}
	rd, note := c.storeReader()
	if rd == nil {
		it.Note = note
		return it, nil
	}
	found, err := rd.Metrics(ctx, store.MetricQuery{Since: since, Limit: store.MaxLimit})
	sort.SliceStable(found, func(i, j int) bool { return found[i].Time.Before(found[j].Time) })

	// One export per resource, with the scopes of that resource in it.
	var resources []*metricdata.ResourceMetrics
	resAt := map[string]int{}
	scopeIdx := map[[2]string]int{}
	for _, r := range found {
		if keep != nil && !keep(r.Metric.GetName()) {
			continue
		}
		m, ok := MetricToSDK(r.Metric)
		if !ok {
			continue
		}
		rk := protoKey(r.Resource)
		ri, seen := resAt[rk]
		if !seen {
			ri = len(resources)
			resAt[rk] = ri
			resources = append(resources, &metricdata.ResourceMetrics{Resource: toResource(r.Resource)})
		}
		sk := [2]string{rk, r.Scope.GetName() + "\x00" + r.Scope.GetVersion()}
		si, seen := scopeIdx[sk]
		if !seen {
			si = len(resources[ri].ScopeMetrics)
			scopeIdx[sk] = si
			resources[ri].ScopeMetrics = append(resources[ri].ScopeMetrics, metricdata.ScopeMetrics{Scope: toScope(r.Scope)})
		}
		resources[ri].ScopeMetrics[si].Metrics = append(resources[ri].ScopeMetrics[si].Metrics, m)
	}
	drops := new(dropCounter)
	capture := new(metricCapture)
	exp := privacy.NewPolicyMetricExporter(capture, c.exporterOptions(drops))
	for _, rm := range resources {
		if expErr := exp.Export(ctx, rm); expErr != nil {
			return it, expErr
		}
	}
	it.Dropped = drops.result()
	if capture.n == 0 {
		it.Note = "no declared metrics in the window"
		return it, err
	}
	data, mErr := otlpLines(c.redact, &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: capture.out})
	if mErr != nil {
		return it, mErr
	}
	it.Files = []File{{Name: file, Data: data, Records: capture.n}}
	return it, err
}

// hideNames replaces the names of connections in what a message says: the strings of its values, under the key that each
// stands under, the names of spans and their events, and the message of a status. Keys and ids are left.
func (r *redactor) hideNames(m protoreflect.Message, key string) {
	if r.names == nil {
		return
	}
	if pair, ok := m.Interface().(*commonpb.KeyValue); ok {
		key = pair.GetKey()
	}
	m.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.Kind() == protoreflect.MessageKind && field.IsList():
			for i := range value.List().Len() {
				r.hideNames(value.List().Get(i).Message(), key)
			}
		case field.Kind() == protoreflect.MessageKind:
			r.hideNames(value.Message(), key)
		case field.Kind() == protoreflect.StringKind && !field.IsList() && saysText(m.Interface(), field.Name()):
			said := value.String()
			if r.names.Value(key, said) {
				m.Set(field, protoreflect.ValueOfString(privacy.PlaceholderRedacted))
			} else if clean := r.names.Hide(said, privacy.PlaceholderRedacted); clean != said {
				m.Set(field, protoreflect.ValueOfString(clean))
			}
		}
		return true
	})
}

// saysText says whether the string field of the message is text that something said, and no key or id.
func saysText(message protoreflect.ProtoMessage, field protoreflect.Name) bool {
	switch message.(type) {
	case *tracepb.Span, *tracepb.Span_Event:
		return field == "name"
	}
	return field == "string_value" || field == "message"
}
