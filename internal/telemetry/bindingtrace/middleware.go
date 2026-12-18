// Package bindingtrace is the host side of the page's binding trace transport (plan 04 §2.2,
// transport (c) "request scope"). The page's binding wrapper parks a traceparent and an op for
// the call it is about to make, and a fetch interceptor puts them on that call's own
// POST /wails/runtime request as the traceparent and x-omniview-op headers
// (ui-next/telemetry/traceTransport.ts). Middleware reads them into a binding.handle span in
// the request's context, which Wails v3 carries through HTTPTransport.processBody and
// MessageProcessor.HandleRuntimeCallWithIDs into a bound method's ctx.
package bindingtrace

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	// RuntimePath is the Wails runtime endpoint every binding call is POSTed to.
	RuntimePath = "/wails/runtime"
	// TraceparentHeader carries the page's binding.call span context (W3C Trace Context).
	TraceparentHeader = "traceparent"
	// OpHeader carries the call's op as "<omniview.op.domain>.<omniview.op.name>", the op name
	// being the page's "<Service>.<Method>" (ui-next/telemetry/bindingOps.ts).
	OpHeader = "x-omniview-op"
	// TracerName is the instrumentation scope of binding.handle spans.
	TracerName = "omniview.binding"

	// The headers in canonical form, which http.Header.Get looks up without allocating.
	canonicalTraceparent = "Traceparent"
	canonicalOp          = "X-Omniview-Op"
	secFetchSite         = "Sec-Fetch-Site"

	// chunkIDHeader marks one piece of a call the Wails runtime split (bodies over 512 KiB). Only
	// the first piece carries the page's headers, and the call runs on the last, so chunked calls
	// are not traced.
	chunkIDHeader = "X-Wails-Chunk-Id"
	// maxTraceparentLen bounds the header the propagator parses. A version-00 traceparent is 55
	// bytes; later versions may append fields.
	maxTraceparentLen = 256
	// maxOpNameLen bounds the op name the span records.
	maxOpNameLen = 128
)

// Options are what the middleware reads at request time.
type Options struct {
	// Level returns the effective consent level. Below local, or when Level is nil, every
	// request passes straight through before any header is read.
	Level func() privacy.Level
	// Tracer starts the binding.handle spans. Nil passes every request through.
	Tracer trace.Tracer
}

// HubLevel reads the level of the hub get returns, which is nil until the telemetry service
// has started one; no hub reads as off.
func HubLevel(get func() *hub.Hub) func() privacy.Level {
	return func() privacy.Level {
		if h := get(); h != nil {
			return h.Level()
		}
		return privacy.LevelOff
	}
}

// Middleware turns the page's traceparent into the parent of a binding.handle server span
// around the binding dispatch. It never fails, delays or rewrites a request because of its
// headers; the only change it makes is the span in the request's context.
//
//   - Only POST /wails/runtime is touched; every other request passes straight through.
//   - Below level local it returns before reading any header.
//   - Only requests the page marked as traced binding calls (an op or traceparent header) get a
//     span: the same endpoint also carries events, window and clipboard calls, which are not
//     binding calls.
//   - A cross-site request (Sec-Fetch-Site other than same-origin) is not traced; a request
//     without the header (native webviews may omit it) is.
//   - The traceparent is parsed by the W3C propagator, and only it: tracestate and baggage are
//     ignored. A malformed or oversized value gives an invalid parent, so the span is a root.
//   - The op is accepted only when its domain is a declared omniview.op.domain value and its
//     name has the page's "<Service>.<Method>" shape; anything else is recorded as other.other.
func Middleware(o Options) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if o.Level == nil || o.Tracer == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != RuntimePath || !o.Level().AtLeast(privacy.LevelLocal) {
				next.ServeHTTP(w, r)
				return
			}
			op, traceparent := r.Header.Get(canonicalOp), r.Header.Get(canonicalTraceparent)
			if (op == "" && traceparent == "") || !sameOrigin(r) || r.Header.Get(chunkIDHeader) != "" {
				next.ServeHTTP(w, r)
				return
			}
			serve(o.Tracer, next, w, r, op, traceparent)
		})
	}
}

func serve(tracer trace.Tracer, next http.Handler, w http.ResponseWriter, r *http.Request, op, traceparent string) {
	domain, name := ParseOp(op)
	ctx, span := tracer.Start(parentContext(r.Context(), traceparent), telemetrykeys.SpanBindingHandle,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			telemetrykeys.AttrOpDomain.String(domain),
			//telemetrylint:ignore sensitive-key a contract key (class technical) whose value ParseOp limits to a binding method's "<Service>.<Method>" or other
			telemetrykeys.AttrOpName.String(name),
		),
	)
	rw := &statusWriter{ResponseWriter: w, status: http.StatusOK, wrote: false}
	finished := false
	defer func() {
		if !finished {
			// The handler panicked: Wails recovers its own panics, so this is a middleware below
			// ours. Record it and let the panic go on.
			end(span, telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeInternal)
			return
		}
		outcome, errType := classify(rw.status, rw.wrote, ctx.Err())
		end(span, outcome, errType)
	}()
	next.ServeHTTP(rw, r.WithContext(ctx))
	finished = true
}

func end(span trace.Span, outcome, errType string) {
	span.SetAttributes(telemetrykeys.AttrOutcome.String(outcome))
	if outcome != telemetrykeys.OutcomeSuccess {
		span.SetAttributes(telemetrykeys.AttrErrorType.String(errType))
		span.SetStatus(codes.Error, "")
	}
	span.End()
}

// sameOrigin reports whether a request may attach a parent: a cross-site fetch cannot. A
// request without Sec-Fetch-Site passes, as userThemeRequestCaller lets it.
func sameOrigin(r *http.Request) bool {
	site := r.Header.Get(secFetchSite)
	return site == "" || site == "same-origin"
}

// parentContext returns ctx with the remote span context the traceparent names, or ctx as it is
// when the value is absent, oversized or malformed.
func parentContext(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" || len(traceparent) > maxTraceparentLen {
		return ctx
	}
	return propagation.TraceContext{}.Extract(ctx, traceparentOnly(traceparent))
}

// traceparentOnly is a carrier that exposes the traceparent and nothing else, so a page cannot
// attach a tracestate to the host's spans.
type traceparentOnly string

func (c traceparentOnly) Get(key string) string {
	if key == TraceparentHeader {
		return string(c)
	}
	return ""
}

func (traceparentOnly) Set(string, string) {}

func (traceparentOnly) Keys() []string { return []string{TraceparentHeader} }

// ParseOp splits an x-omniview-op value into its declared omniview.op.domain and its op name,
// in that order.
// Anything that is not a declared domain followed by a "<Service>.<Method>" name of identifier
// characters gives other.other, so the page cannot put free text into the span.
func ParseOp(op string) (string, string) {
	const other = telemetrykeys.OpDomainOther
	d, n, ok := strings.Cut(op, ".")
	if !ok || !declaredDomain(d) || !validOpName(n) {
		return other, other
	}
	return d, n
}

func declaredDomain(d string) bool {
	for _, v := range telemetrykeys.OpDomainValues {
		if d == v {
			return true
		}
	}
	return false
}

// validOpName accepts "<Service>.<Method>": two non-empty runs of ASCII letters, digits and
// underscores, neither starting with a digit, at most maxOpNameLen bytes in all. The bare
// "other" the page sends for an unlisted method is accepted too.
func validOpName(n string) bool {
	if n == telemetrykeys.OpDomainOther {
		return true
	}
	if len(n) > maxOpNameLen {
		return false
	}
	service, method, ok := strings.Cut(n, ".")
	return ok && identifier(service) && identifier(method)
}

func identifier(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// classify maps the runtime response to the contract's outcome and error.type, in that order. The middleware sees only the
// transport: Wails answers every failed call, a bound method's error included, with 422 and
// the error's message, so the class of a bound method's own error is left to the spans the
// method starts from its ctx. A response written as a success is one whatever happened to the
// request's context after; a failed or missing one is canceled or timed out when the context
// was.
func classify(status int, wrote bool, ctxErr error) (string, string) {
	if wrote && status < http.StatusBadRequest {
		return telemetrykeys.OutcomeSuccess, ""
	}
	switch {
	case errors.Is(ctxErr, context.Canceled):
		return telemetrykeys.OutcomeCanceled, telemetrykeys.ErrorTypeCanceled
	case errors.Is(ctxErr, context.DeadlineExceeded):
		return telemetrykeys.OutcomeTimeout, telemetrykeys.ErrorTypeTimeout
	case status < http.StatusBadRequest:
		return telemetrykeys.OutcomeSuccess, ""
	}
	switch status {
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return telemetrykeys.OutcomeTimeout, telemetrykeys.ErrorTypeTimeout
	case http.StatusForbidden:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeForbidden
	case http.StatusNotFound:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeNotFound
	case http.StatusRequestEntityTooLarge, http.StatusBadRequest:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeInvalid
	case http.StatusUnprocessableEntity:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeUnknown
	default:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeInternal
	}
}

// statusWriter records the status the runtime handler writes.
type statusWriter struct {
	http.ResponseWriter

	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer below.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
