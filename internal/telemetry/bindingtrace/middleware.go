// Package bindingtrace is the host side of the page's binding trace transport (plan 04 §2.2,
// transport (c) "request scope"). The page's binding wrapper parks a traceparent and an op for
// the call it is about to make, and a fetch interceptor puts them on that call's own
// POST /wails/runtime request as the traceparent and x-omniview-op headers
// (ui-next/telemetry/traceTransport.ts). Middleware reads them into a binding.handle span in
// the request's context, which Wails v3 carries through HTTPTransport.processBody and
// MessageProcessor.HandleRuntimeCallWithIDs into a bound method's ctx.
package bindingtrace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/wailslog"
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
	// maxErrorBodyPrefix bounds how much of a 422 response the middleware keeps to classify it.
	// Wails' CallError body opens with the error's text, and the host's problem JSON opens with
	// its type, so the type sits in the first hundred bytes or so.
	maxErrorBodyPrefix = 512
	// callErrorPrefix is how Wails' HTTP transport opens the JSON body of a failed call: a
	// CallError, whose first field is the error's text.
	callErrorPrefix = `{"message":"`
)

// Options are what the middleware reads at request time.
type Options struct {
	// Level returns the effective consent level. Below local, or when Level is nil, every
	// request passes straight through before any header is read.
	Level func() privacy.Level
	// Tracer returns the tracer that starts a request's binding.handle span. It is called for
	// each traced request, after the level and header checks, so a provider installed or swapped
	// after the middleware was built (the telemetry service's start, a profiling toggle, the
	// no-op at shutdown) is the one that records. Nil, or a nil result, passes the request
	// through.
	Tracer func() trace.Tracer
}

// GlobalTracer returns the binding.handle tracer of otel's current global provider. It looks the
// provider up on every call: a tracer taken from otel before the telemetry service sets its
// provider stays bound to the first provider set, and misses every later swap.
func GlobalTracer() trace.Tracer { return otel.Tracer(TracerName) }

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
//     It is the page's label for the call, like the traceparent: the middleware does not read the
//     body, so it does not check the op against the method Wails dispatches.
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
			tracer := o.Tracer()
			if tracer == nil {
				next.ServeHTTP(w, r)
				return
			}
			serve(tracer, next, w, r, op, traceparent)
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
	rw := &statusWriter{ResponseWriter: w, status: http.StatusOK, wrote: false, errBody: nil, timing: nil}
	if name == "_plugin_themeservice.ListThemeFamilies" && span.IsRecording() && span.SpanContext().IsSampled() {
		rw.timing = new(writeTiming)
	}
	finished := false
	defer func() {
		if !finished {
			// The handler panicked: Wails recovers its own panics, so this is a middleware below
			// ours. Record it and let the panic go on.
			end(span, telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeInternal)
			return
		}
		outcome, errType := classify(rw.status, rw.wrote, ctx.Err(), rw.errBody)
		if timing := rw.timing; timing != nil && !timing.last.IsZero() {
			_, write := tracer.Start(ctx, telemetrykeys.SpanBindingResponseWrite, trace.WithTimestamp(timing.first))
			write.End(trace.WithTimestamp(timing.last))
		}
		end(span, outcome, errType)
	}()
	next.ServeHTTP(rw, r.WithContext(ctx))
	finished = true
}

// end records the outcome and ends the span. A canceled call carries error.type canceled, as the
// page's binding.call does, but not the Error status: a cancellation or a declined confirmation
// is the person's answer, and the hub keeps every Error span.
func end(span trace.Span, outcome, errType string) {
	span.SetAttributes(telemetrykeys.AttrOutcome.String(outcome))
	if outcome != telemetrykeys.OutcomeSuccess {
		span.SetAttributes(telemetrykeys.AttrErrorType.String(errType))
	}
	if outcome == telemetrykeys.OutcomeError || outcome == telemetrykeys.OutcomeTimeout {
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

// classify maps the runtime response to the contract's outcome and error.type, in that order. The
// middleware sees only the transport: Wails answers every failed call, a bound method's error
// included, with 422 and the error's message, so the class of a bound method's own error is left
// to the spans the method starts from its ctx. The one class read from a 422 is the person's
// answer: a bound method that returned the host's cancelled or declined problem (wailslog) is
// canceled, as the page records it. The page cancels a call with a separate request, and Wails
// runs the method on a context that the original request's cancellation does not reach, so the
// original request ends as an ordinary 422. errBody is the start of a 422's body.
//
// A response written as a success is one whatever happened to the request's context after; a
// failed or missing one is canceled or timed out when the context was.
func classify(status int, wrote bool, ctxErr error, errBody []byte) (string, string) {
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
		if userOutcome(errBody) {
			return telemetrykeys.OutcomeCanceled, telemetrykeys.ErrorTypeCanceled
		}
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeUnknown
	default:
		return telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeInternal
	}
}

// userOutcome reports whether body, the start of a 422 from Wails' runtime handler, is a
// bound method's error that wailslog counts as the person's answer: the host's problem JSON of a
// cancellation or a declined confirmation.
func userOutcome(body []byte) bool {
	message, ok := callErrorMessage(body)
	if !ok {
		return false
	}
	return wailslog.IsUserOutcomeType(problemType(message))
}

// callErrorMessage returns as much of a CallError body's message as body holds, unescaped. Wails
// writes it with json.Marshal, so only JSON's own escapes occur; a body cut inside an escape
// ends the message there.
func callErrorMessage(body []byte) (string, bool) {
	rest, ok := bytes.CutPrefix(body, []byte(callErrorPrefix))
	if !ok {
		return "", false
	}
	var out strings.Builder
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case c == '"':
			return out.String(), true
		case c != '\\':
			out.WriteByte(c)
		case i+1 >= len(rest):
			return out.String(), true
		default:
			i++
			switch e := rest[i]; e {
			case '"', '\\', '/':
				out.WriteByte(e)
			case 'b':
				out.WriteByte('\b')
			case 'f':
				out.WriteByte('\f')
			case 'n':
				out.WriteByte('\n')
			case 'r':
				out.WriteByte('\r')
			case 't':
				out.WriteByte('\t')
			case 'u':
				if i+4 >= len(rest) {
					return out.String(), true
				}
				r, err := strconv.ParseUint(string(rest[i+1:i+5]), 16, 16)
				if err != nil {
					return "", false
				}
				out.WriteRune(rune(r)) // a lone surrogate is written as U+FFFD
				i += 4
			default:
				return "", false
			}
		}
	}
	return out.String(), true
}

// problemType returns the type of the problem JSON in an error's text, which, as wailslog reads
// it, starts at the text's first '{'. The object may be cut short: its members are read in turn
// until "type" is found, and a cut before then gives "".
func problemType(message string) string {
	start := strings.IndexByte(message, '{')
	if start < 0 {
		return ""
	}
	dec := json.NewDecoder(strings.NewReader(message[start:]))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return ""
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return ""
		}
		if key == "type" {
			value, valueErr := dec.Token()
			if typ, isString := value.(string); valueErr == nil && isString {
				return typ
			}
			return ""
		}
		var skip json.RawMessage
		if skipErr := dec.Decode(&skip); skipErr != nil {
			return ""
		}
	}
	return ""
}

// Body writes may be split. This interval includes gaps between writes, not
// header setup, response encoding before the first write, or client delivery.
type writeTiming struct {
	first, last time.Time
}

// statusWriter records the status the runtime handler writes, and the start of a 422's body.
// What reaches the client is unchanged: every write goes through as it is.
type statusWriter struct {
	http.ResponseWriter

	status int
	wrote  bool
	// errBody is the first maxErrorBodyPrefix bytes of a 422 body, nil for any other status.
	errBody []byte
	timing  *writeTiming
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.timing != nil && s.timing.first.IsZero() {
		s.timing.first = time.Now()
	}
	s.wrote = true
	if s.status == http.StatusUnprocessableEntity && len(s.errBody) < maxErrorBodyPrefix {
		if s.errBody == nil {
			s.errBody = make([]byte, 0, maxErrorBodyPrefix)
		}
		s.errBody = append(s.errBody, b[:min(len(b), maxErrorBodyPrefix-len(s.errBody))]...)
	}
	n, err := s.ResponseWriter.Write(b)
	if s.timing != nil {
		s.timing.last = time.Now()
	}
	return n, err
}

// FlushError flushes the writer below, as http.ResponseController's Flush does. A flush commits
// the status, so a handler that flushes before its first write has answered.
func (s *statusWriter) FlushError() error {
	err := http.NewResponseController(s.ResponseWriter).Flush()
	if err == nil {
		s.wrote = true
	}
	return err
}

// Unwrap lets http.ResponseController reach the writer below.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
