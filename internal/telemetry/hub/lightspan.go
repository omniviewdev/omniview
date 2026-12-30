package hub

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"runtime/pprof"
	rt "runtime/trace"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// The light tracer records the hub's spans. The SDK's recording span is built for any caller:
// it copies and normalizes every attribute, keeps event and link queues, and builds a snapshot
// when it ends. Almost every host span only starts with a few string attributes, sets a
// status and ends, so the light span keeps just that and hands itself, frozen, to the
// processors. It is a [sdktrace.ReadWriteSpan] to them, as the SDK's span is.
//
// Anything else a span can do (events, links, errors, attributes that need normalizing, more
// attributes than the limit allows, a panic while it ends) moves the span's attributes, events
// and links to a shadow span of a plain SDK provider that has no processors. The shadow does
// that work with the SDK's own code, so such a span reads the same as an SDK span; the
// light span keeps the identity, the name, the status, the times and the child count.

// lightSpanLimits are the SDK's limits for a provider built without options (which read the
// OTEL_*_LIMIT environment variables): the light span asks the SDK for them rather than assume.
func lightSpanLimits() sdktrace.SpanLimits { return sdktrace.NewSpanLimits() }

// lightProvider is what the light tracers of one hub share.
type lightProvider struct {
	provider trace.TracerProvider // the provider spans report as their own
	sampler  sdktrace.Sampler
	procs    []sdktrace.SpanProcessor
	res      *resource.Resource
	limits   sdktrace.SpanLimits
	// scratch is an SDK provider without processors, for scopes and shadow spans.
	scratch *sdktrace.TracerProvider
	// live is true while the processors take spans; the hub clears it before it shuts them down,
	// as the SDK provider stops calling its processors once it is shut down.
	live      atomic.Bool
	profiling atomic.Bool

	mu      sync.Mutex
	tracers map[tracerKey]*lightTracer
}

type tracerKey struct {
	name, version, schema string
	attrs                 attribute.Set
}

func newLightProvider(tp trace.TracerProvider, sampler sdktrace.Sampler, res *resource.Resource, procs ...sdktrace.SpanProcessor) *lightProvider {
	scratch := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithRawSpanLimits(lightSpanLimits()))
	p := &lightProvider{ //nolint:exhaustruct // live and mu start at their zero values.
		provider: tp,
		sampler:  sampler,
		procs:    procs,
		limits:   lightSpanLimits(),
		scratch:  scratch,
		tracers:  map[tracerKey]*lightTracer{},
	}
	// The SDK merges the resource it is given with the one the environment describes
	// (OTEL_RESOURCE_ATTRIBUTES, OTEL_SERVICE_NAME); a span reports the merged resource, so ask for it.
	_, probe := scratch.Tracer("").Start(context.Background(), "resource")
	defer probe.End() // The scratch provider has no processors: ending it reports nothing.
	if ro, ok := probe.(sdktrace.ReadOnlySpan); ok {
		p.res = ro.Resource()
	} else {
		p.res = res
	}
	p.live.Store(true)
	return p
}

// tracer returns the light tracer for a name and options, one per instrumentation scope.
func (p *lightProvider) tracer(name string, opts ...trace.TracerOption) *lightTracer {
	c := trace.NewTracerConfig(opts...)
	key := tracerKey{name: name, version: c.InstrumentationVersion(), schema: c.SchemaURL(), attrs: c.InstrumentationAttributes()}
	p.mu.Lock()
	defer p.mu.Unlock()
	if t, ok := p.tracers[key]; ok {
		return t
	}
	shadow := p.scratch.Tracer(name, opts...)
	// The scratch tracer knows the scope the SDK would report (default name, normalized attributes).
	_, probe := shadow.Start(context.Background(), "scope")
	scope := scopeOf(probe)
	probe.End() // The scratch provider has no processors: ending it reports nothing.
	t := &lightTracer{Tracer: nil, p: p, shadow: shadow, scope: scope}
	p.tracers[key] = t
	return t
}

func scopeOf(sp trace.Span) instrumentation.Scope {
	if ro, ok := sp.(sdktrace.ReadOnlySpan); ok {
		return ro.InstrumentationScope()
	}
	return instrumentation.Scope{} //nolint:exhaustruct // An SDK span is always read-only too; this is the empty scope.
}

// lightTracer implements trace.Tracer.
type lightTracer struct {
	embedded.Tracer

	p      *lightProvider
	shadow trace.Tracer
	scope  instrumentation.Scope
}

// Start implements trace.Tracer. It follows the SDK tracer's Start step by step.
func (t *lightTracer) Start(ctx context.Context, name string, options ...trace.SpanStartOption) (context.Context, trace.Span) {
	cfg := trace.NewSpanStartConfig(options...)
	if ctx == nil {
		ctx = context.Background()
	}
	if parent, ok := trace.SpanFromContext(ctx).(*lightSpan); ok {
		parent.addChild()
	}

	s := t.newSpan(ctx, name, &cfg)
	newCtx := trace.ContextWithSpan(ctx, s)
	ls, recording := s.(*lightSpan)
	if !recording {
		return newCtx, s
	}
	// Check at Start, not Tracer creation: cached tracers must follow consent.
	// Never use a user-supplied span name as a hosted profile label.
	if t.p.profiling.Load() && ls.sc.IsSampled() {
		id := ls.sc.SpanID().String()
		ls.SetAttributes(telemetrykeys.AttrPyroscopeProfileID.String(id))
		ls.profileParent = ctx
		newCtx = pprof.WithLabels(newCtx, pprof.Labels("span_id", id, "trace_id", ls.sc.TraceID().String()))
		pprof.SetGoroutineLabels(newCtx)
	}
	for _, p := range t.p.procs {
		p.OnStart(ctx, ls)
	}
	if rt.IsEnabled() {
		newCtx = ls.runtimeTrace(newCtx)
	}
	return newCtx, s
}

func (t *lightTracer) newSpan(ctx context.Context, name string, cfg *trace.SpanConfig) trace.Span {
	var psc trace.SpanContext
	if cfg.NewRoot() {
		ctx = trace.ContextWithSpanContext(ctx, psc)
	} else {
		psc = trace.SpanContextFromContext(ctx)
	}

	var tid trace.TraceID
	var sid trace.SpanID
	if psc.TraceID().IsValid() {
		tid = psc.TraceID()
		sid = newSpanID()
	} else {
		tid, sid = newIDs()
	}

	sr := t.p.sampler.ShouldSample(sdktrace.SamplingParameters{
		ParentContext: ctx,
		TraceID:       tid,
		Name:          name,
		Kind:          cfg.SpanKind(),
		Attributes:    cfg.Attributes(),
		Links:         cfg.Links(),
	})

	scc := trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceState: sr.Tracestate, TraceFlags: 0, Remote: false}
	if sr.Decision == sdktrace.RecordAndSample {
		scc.TraceFlags = psc.TraceFlags() | trace.FlagsSampled
	} else {
		scc.TraceFlags = psc.TraceFlags() &^ trace.FlagsSampled
	}
	sc := trace.NewSpanContext(scc)

	if sr.Decision != sdktrace.RecordOnly && sr.Decision != sdktrace.RecordAndSample {
		return lightNonRecording{Span: noop.Span{}, sc: sc, tp: t.p.provider} //nolint:exhaustruct // noop.Span holds only an interface marker.
	}
	return t.newRecording(psc, sc, name, sr.Attributes, cfg)
}

func (t *lightTracer) newRecording(psc, sc trace.SpanContext, name string, samplerAttrs []attribute.KeyValue, cfg *trace.SpanConfig) *lightSpan {
	start := cfg.Timestamp()
	if start.IsZero() {
		start = time.Now()
	}
	s := &lightSpan{ //nolint:exhaustruct // The other fields start at their zero values.
		t:      t,
		sc:     sc,
		parent: psc,
		kind:   trace.ValidateSpanKind(cfg.SpanKind()),
		start:  start,
		name:   name,
	}

	attrs := cfg.Attributes()
	if len(samplerAttrs) > 0 {
		attrs = slices.Concat(samplerAttrs, attrs)
	}
	links := cfg.Links()
	if len(links) == 0 && t.p.plainAttrs(0, attrs) {
		s.attrs = attrs
		return s
	}

	// The SDK adds links, then the sampler's attributes, then the span's own, in separate calls.
	s.promoteLocked(links)
	if len(samplerAttrs) > 0 {
		s.shadow.SetAttributes(samplerAttrs...)
	}
	s.shadow.SetAttributes(cfg.Attributes()...)
	return s
}

// plainAttrs reports whether adding kvs to a span that holds have attributes needs no work
// beyond appending: they fit under the count limit, are valid, and need no truncation or
// normalization.
func (p *lightProvider) plainAttrs(have int, kvs []attribute.KeyValue) bool {
	if p.limits.AttributeValueLengthLimit >= 0 || p.limits.AttributeValueDepthLimit == 0 {
		return false
	}
	if limit := p.limits.AttributeCountLimit; limit >= 0 && have+len(kvs) > limit {
		return false
	}
	for i := range kvs {
		if !kvs[i].Valid() {
			return false
		}
		switch kvs[i].Value.Type() {
		case attribute.SLICE, attribute.MAP:
			return false
		case attribute.EMPTY, attribute.BOOL, attribute.INT64, attribute.FLOAT64, attribute.STRING,
			attribute.BOOLSLICE, attribute.INT64SLICE, attribute.FLOAT64SLICE, attribute.STRINGSLICE, attribute.BYTESLICE:
		}
	}
	return true
}

// randomID returns 64 random bits. Ids need to be unique, not secret; the SDK's own generator
// draws from the same source.
func randomID() uint64 { return rand.Uint64() } //nolint:gosec // see above.

func newSpanID() trace.SpanID {
	var sid trace.SpanID
	for !sid.IsValid() {
		binary.NativeEndian.PutUint64(sid[:], randomID())
	}
	return sid
}

func newIDs() (trace.TraceID, trace.SpanID) {
	var tid trace.TraceID
	for !tid.IsValid() {
		binary.NativeEndian.PutUint64(tid[:8], randomID())
		binary.NativeEndian.PutUint64(tid[8:], randomID())
	}
	return tid, newSpanID()
}

// lightNonRecording is a span the sampler dropped.
type lightNonRecording struct {
	noop.Span

	sc trace.SpanContext
	tp trace.TracerProvider
}

func (s lightNonRecording) SpanContext() trace.SpanContext       { return s.sc }
func (s lightNonRecording) TracerProvider() trace.TracerProvider { return s.tp }

// lightSpan is a recording span. Before it ends, its fields are guarded by mu. Ending
// freezes it: End sets done under mu, and from then on the fields are never written, so
// readers that see done set read them without the lock.
type lightSpan struct {
	// ReadWriteSpan is nil. It stands for the SDK interfaces' unexported methods; every
	// exported method of them is defined here.
	sdktrace.ReadWriteSpan

	t      *lightTracer
	sc     trace.SpanContext
	parent trace.SpanContext
	kind   trace.SpanKind
	start  time.Time

	done atomic.Bool

	mu            sync.Mutex
	name          string
	end           time.Time
	status        sdktrace.Status
	childCount    int
	taskEnd       func()
	profileParent context.Context
	// attrs are the attributes as they were set, duplicates and all, until the span ends. They
	// are nil once the span has a shadow.
	attrs []attribute.KeyValue
	// shadow holds the attributes, events and links of a span that needed the SDK's work.
	shadow   trace.Span
	shadowRO sdktrace.ReadOnlySpan
}

var (
	_ sdktrace.ReadWriteSpan = (*lightSpan)(nil)
	_ trace.Span             = (*lightSpan)(nil)
)

// promoteLocked moves the span's attributes to a new shadow span. Callers hold s.mu, or own s
// alone.
func (s *lightSpan) promoteLocked(links []trace.Link) {
	opts := []trace.SpanStartOption{trace.WithTimestamp(s.start), trace.WithSpanKind(s.kind)}
	if len(links) > 0 {
		opts = append(opts, trace.WithLinks(links...))
	}
	_, sp := s.t.shadow.Start(context.Background(), s.name, opts...)
	if len(s.attrs) > 0 {
		sp.SetAttributes(s.attrs...)
	}
	s.attrs = nil
	s.shadow = sp
	s.shadowRO, _ = sp.(sdktrace.ReadOnlySpan)
}

func (s *lightSpan) shadowLocked() trace.Span {
	if s.shadow == nil {
		s.promoteLocked(nil)
	}
	return s.shadow
}

func (s *lightSpan) SpanContext() trace.SpanContext { return s.sc }

func (s *lightSpan) IsRecording() bool { return !s.done.Load() }

func (s *lightSpan) TracerProvider() trace.TracerProvider { return s.t.p.provider }

func (s *lightSpan) SetStatus(code codes.Code, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done.Load() || s.status.Code > code {
		return
	}
	st := sdktrace.Status{Code: code, Description: ""}
	if code == codes.Error {
		st.Description = description
	}
	s.status = st
}

func (s *lightSpan) SetName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done.Load() {
		s.name = name
	}
}

func (s *lightSpan) SetAttributes(kvs ...attribute.KeyValue) {
	if len(kvs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done.Load() {
		return
	}
	if s.shadow == nil && s.t.p.plainAttrs(len(s.attrs), kvs) {
		s.attrs = append(s.attrs, kvs...)
		return
	}
	s.shadowLocked().SetAttributes(kvs...)
}

func (s *lightSpan) AddEvent(name string, opts ...trace.EventOption) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done.Load() {
		s.shadowLocked().AddEvent(name, opts...)
	}
}

func (s *lightSpan) RecordError(err error, opts ...trace.EventOption) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done.Load() {
		s.shadowLocked().RecordError(err, opts...)
	}
}

func (s *lightSpan) AddLink(link trace.Link) {
	if !link.SpanContext.IsValid() && len(link.Attributes) == 0 && link.SpanContext.TraceState().Len() == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done.Load() {
		s.shadowLocked().AddLink(link)
	}
}

func (s *lightSpan) addChild() {
	s.mu.Lock()
	if !s.done.Load() {
		s.childCount++
	}
	s.mu.Unlock()
}

func (s *lightSpan) runtimeTrace(ctx context.Context) context.Context {
	nctx, task := rt.NewTask(ctx, s.name)
	s.mu.Lock()
	s.taskEnd = task.End
	s.mu.Unlock()
	return nctx
}

// End implements trace.Span. Like the SDK's End it records a panic that is under way as an
// exception event, and panics again once the span has ended.
func (s *lightSpan) End(options ...trace.SpanEndOption) {
	et := s.start.Add(time.Since(s.start))

	s.mu.Lock()
	if s.done.Load() {
		s.mu.Unlock()
		return
	}
	if s.profileParent != nil {
		pprof.SetGoroutineLabels(s.profileParent)
		s.profileParent = nil
	}
	cfg := trace.NewSpanEndConfig(options...)
	if recovered := recover(); recovered != nil {
		defer panic(recovered)
		opts := []trace.EventOption{trace.WithAttributes(
			semconv.ExceptionType(typeStr(recovered)),
			semconv.ExceptionMessage(fmt.Sprint(recovered)),
		)}
		if cfg.StackTrace() {
			opts = append(opts, trace.WithAttributes(semconv.ExceptionStacktrace(recordStackTrace())))
		}
		s.shadowLocked().AddEvent(semconv.ExceptionEventName, opts...)
	}
	if s.taskEnd != nil {
		s.mu.Unlock()
		s.taskEnd()
		s.mu.Lock()
	}
	s.end = cfg.Timestamp()
	if s.end.IsZero() {
		s.end = et
	}
	if s.shadow != nil {
		s.shadow.End(trace.WithTimestamp(s.end))
	} else {
		s.attrs = dedupeAttrs(s.attrs)
	}
	s.done.Store(true)
	s.mu.Unlock()

	if !s.t.p.live.Load() {
		return
	}
	for _, p := range s.t.p.procs {
		p.OnEnd(s)
	}
}

func typeStr(i any) string {
	t := reflect.TypeOf(i)
	if t.PkgPath() == "" && t.Name() == "" {
		return t.String()
	}
	return fmt.Sprintf("%s.%s", t.PkgPath(), t.Name())
}

func recordStackTrace() string {
	const stackBytes = 2048
	buf := make([]byte, stackBytes)
	n := runtime.Stack(buf, false)
	return string(buf[:n])
}

// dedupeAttrs applies the SDK's rule for attributes set twice: the later value replaces the
// earlier one, in the earlier one's place. It works in place.
func dedupeAttrs(attrs []attribute.KeyValue) []attribute.KeyValue {
	const scanLimit = 16 // up to here, comparing keys pairwise beats a map
	if len(attrs) <= 1 {
		return attrs
	}
	if len(attrs) <= scanLimit {
		dup := false
	scan:
		for i := 1; i < len(attrs); i++ {
			for j := range i {
				if attrs[j].Key == attrs[i].Key {
					dup = true
					break scan
				}
			}
		}
		if !dup {
			return attrs
		}
	}
	index := make(map[attribute.Key]int, len(attrs))
	unique := attrs[:0]
	for _, a := range attrs {
		if i, ok := index[a.Key]; ok {
			unique[i] = a
			continue
		}
		unique = append(unique, a)
		index[a.Key] = len(unique) - 1
	}
	clear(attrs[len(unique):])
	return unique
}

// lock takes the lock of a span that has not ended and returns the function that releases
// it; a span that has ended is frozen and needs none.
func (s *lightSpan) lock() func() {
	if s.done.Load() {
		return noRelease
	}
	s.mu.Lock()
	return s.mu.Unlock
}

func noRelease() {}

func (s *lightSpan) Name() string {
	defer s.lock()()
	return s.name
}

func (s *lightSpan) Parent() trace.SpanContext { return s.parent }

func (s *lightSpan) SpanKind() trace.SpanKind { return s.kind }

func (s *lightSpan) StartTime() time.Time { return s.start }

func (s *lightSpan) EndTime() time.Time {
	defer s.lock()()
	return s.end
}

func (s *lightSpan) Attributes() []attribute.KeyValue {
	if s.done.Load() {
		if s.shadowRO != nil {
			return s.shadowRO.Attributes()
		}
		return s.attrs
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shadowRO != nil {
		return s.shadowRO.Attributes()
	}
	return dedupeAttrs(slices.Clone(s.attrs))
}

func (s *lightSpan) Links() []sdktrace.Link {
	defer s.lock()()
	if s.shadowRO == nil {
		return nil
	}
	return s.shadowRO.Links()
}

func (s *lightSpan) Events() []sdktrace.Event {
	defer s.lock()()
	if s.shadowRO == nil {
		return nil
	}
	return s.shadowRO.Events()
}

func (s *lightSpan) Status() sdktrace.Status {
	defer s.lock()()
	return s.status
}

func (s *lightSpan) InstrumentationScope() instrumentation.Scope { return s.t.scope }

func (s *lightSpan) InstrumentationLibrary() instrumentation.Library { return s.t.scope } //nolint:staticcheck // Part of the interface, kept for backwards compatibility.

func (s *lightSpan) Resource() *resource.Resource { return s.t.p.res }

func (s *lightSpan) DroppedAttributes() int {
	defer s.lock()()
	if s.shadowRO == nil {
		return 0
	}
	return s.shadowRO.DroppedAttributes()
}

func (s *lightSpan) DroppedLinks() int {
	defer s.lock()()
	if s.shadowRO == nil {
		return 0
	}
	return s.shadowRO.DroppedLinks()
}

func (s *lightSpan) DroppedEvents() int {
	defer s.lock()()
	if s.shadowRO == nil {
		return 0
	}
	return s.shadowRO.DroppedEvents()
}

func (s *lightSpan) ChildSpanCount() int {
	defer s.lock()()
	return s.childCount
}
