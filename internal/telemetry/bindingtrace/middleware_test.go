package bindingtrace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	pageTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	pageSpanID      = "00f067aa0ba902b7"
	pageTraceparent = "00-" + pageTraceID + "-" + pageSpanID + "-01"
	runtimeBody     = `{"object":0,"method":0,"args":{"call-id":"c1"}}`
)

type harness struct {
	rec      *tracetest.SpanRecorder
	level    atomic.Value
	levelRd  atomic.Int32
	handled  atomic.Int32
	handlers func(w http.ResponseWriter, r *http.Request)
	seen     trace.SpanContext
	seenBody string
	seenHdr  http.Header
	handler  http.Handler
}

func newHarness(t *testing.T, level privacy.Level) *harness {
	t.Helper()
	h := &harness{rec: tracetest.NewSpanRecorder()}
	h.level.Store(level)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(h.rec), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.handled.Add(1)
		h.seen = trace.SpanContextFromContext(r.Context())
		b, _ := io.ReadAll(r.Body)
		h.seenBody, h.seenHdr = string(b), r.Header.Clone()
		if h.handlers != nil {
			h.handlers(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	h.handler = Middleware(Options{
		Level: func() privacy.Level {
			h.levelRd.Add(1)
			l, _ := h.level.Load().(privacy.Level)
			return l
		},
		Tracer: func() trace.Tracer { return tp.Tracer(TracerName) },
	})(next)
	return h
}

func runtimeRequest(headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, RuntimePath, strings.NewReader(runtimeBody))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func (h *harness) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}

func attrs(s sdktrace.ReadOnlySpan) map[attribute.Key]string {
	out := map[attribute.Key]string{}
	for _, kv := range s.Attributes() {
		out[kv.Key] = kv.Value.String()
	}
	return out
}

func onlySpan(t *testing.T, h *harness) sdktrace.ReadOnlySpan {
	t.Helper()
	spans := h.rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("want 1 ended span, got %d", len(spans))
	}
	return spans[0]
}

func TestThemeResponseWriteBounds(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	var before, between, after time.Time
	h.handlers = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		before = time.Now()
		_, _ = w.Write([]byte("one"))
		between = time.Now()
		_, _ = w.Write([]byte("two"))
		after = time.Now()
	}
	headers := map[string]string{OpHeader: "ui._plugin_themeservice.ListThemeFamilies", TraceparentHeader: pageTraceparent}
	w := h.serve(runtimeRequest(headers))
	spans := h.rec.Ended()
	if w.Body.String() != "onetwo" || len(spans) != 2 {
		t.Fatalf("body %q, spans %d", w.Body.String(), len(spans))
	}
	write, handle := spans[0], spans[1]
	if write.Name() != telemetrykeys.SpanBindingResponseWrite || !write.Parent().Equal(handle.SpanContext()) ||
		write.StartTime().Before(before) || write.StartTime().After(between) ||
		write.EndTime().Before(between) || write.EndTime().After(after) || len(write.Attributes()) != 0 {
		t.Fatal("write span must cover both body writes only, under binding.handle")
	}
	h.handlers = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	h.serve(runtimeRequest(headers))
	if len(h.rec.Ended()) != 3 {
		t.Fatal("header-only response has no measured body write")
	}
}

func TestTracedCallIsAChildOfThePageSpan(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	w := h.serve(runtimeRequest(map[string]string{
		TraceparentHeader: pageTraceparent,
		OpHeader:          "resource._resource_servicewrapper.Get",
		"Sec-Fetch-Site":  "same-origin",
	}))
	if w.Code != http.StatusOK || w.Body.String() != `{"ok":true}` {
		t.Fatalf("response changed: %d %q", w.Code, w.Body.String())
	}
	s := onlySpan(t, h)
	if s.Name() != telemetrykeys.SpanBindingHandle || s.SpanKind() != trace.SpanKindServer {
		t.Fatalf("span %q kind %v", s.Name(), s.SpanKind())
	}
	if got := s.Parent(); got.TraceID().String() != pageTraceID || got.SpanID().String() != pageSpanID || !got.IsRemote() {
		t.Fatalf("parent = %v, want the page's span", got)
	}
	if h.seen.SpanID() != s.SpanContext().SpanID() {
		t.Fatal("the handler's context does not carry binding.handle")
	}
	a := attrs(s)
	want := map[attribute.Key]string{
		telemetrykeys.AttrOpDomain: "resource",
		telemetrykeys.AttrOpName:   "_resource_servicewrapper.Get",
		telemetrykeys.AttrOutcome:  "success",
	}
	for k, v := range want {
		if a[k] != v {
			t.Errorf("%s = %q, want %q", k, a[k], v)
		}
	}
	if _, ok := a[telemetrykeys.AttrErrorType]; ok {
		t.Error("a successful call has an error.type")
	}
	for _, kv := range s.Attributes() {
		if _, declared := wantDeclared[kv.Key]; !declared {
			t.Errorf("undeclared attribute %s on binding.handle", kv.Key)
		}
	}
}

//nolint:gochecknoglobals // test table
var wantDeclared = func() map[attribute.Key]struct{} {
	m := map[attribute.Key]struct{}{}
	for _, k := range telemetrykeys.SpanAttributes[telemetrykeys.SpanBindingHandle] {
		m[k] = struct{}{}
	}
	return m
}()

// Plan 04 §6: the middleware never fails a call on a malformed header. Every one of these
// reaches the handler once, unchanged, and gets the handler's own response; a span is still
// started, as a root.
func TestMalformedHeadersNeverFailTheCall(t *testing.T) {
	cases := map[string]map[string]string{
		"garbage traceparent":        {TraceparentHeader: "not a traceparent", OpHeader: "resource.A.B"},
		"empty parts":                {TraceparentHeader: "00---", OpHeader: "resource.A.B"},
		"zero trace id":              {TraceparentHeader: "00-00000000000000000000000000000000-" + pageSpanID + "-01", OpHeader: "resource.A.B"},
		"zero span id":               {TraceparentHeader: "00-" + pageTraceID + "-0000000000000000-01", OpHeader: "resource.A.B"},
		"version ff":                 {TraceparentHeader: "ff-" + pageTraceID + "-" + pageSpanID + "-01", OpHeader: "resource.A.B"},
		"upper-case hex":             {TraceparentHeader: "00-" + strings.ToUpper(pageTraceID) + "-" + pageSpanID + "-01", OpHeader: "resource.A.B"},
		"oversized":                  {TraceparentHeader: pageTraceparent + strings.Repeat("-ab", 2000), OpHeader: "resource.A.B"},
		"not utf-8":                  {TraceparentHeader: "00-\xff\xfe-\x00", OpHeader: "resource.A.B"},
		"traceparent only":           {TraceparentHeader: "%%%"},
		"op only, malformed":         {OpHeader: "\x00\n<script>"},
		"op only, huge":              {OpHeader: "resource." + strings.Repeat("A", 1<<16) + ".B"},
		"short version 00 with tail": {TraceparentHeader: pageTraceparent + "-extra", OpHeader: "resource.A.B"},
	}
	for name, hdr := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, privacy.LevelAll)
			req := runtimeRequest(hdr)
			before := req.Header.Clone()
			w := h.serve(req)
			assertUnchanged(t, h, w, before)
			if s := onlySpan(t, h); s.Parent().IsValid() {
				t.Fatalf("malformed traceparent gave a parent %v", s.Parent())
			}
		})
	}
}

// assertUnchanged checks that the handler ran once, on the request as it was sent, and that its
// own response reached the client.
func assertUnchanged(t *testing.T, h *harness, w *httptest.ResponseRecorder, before http.Header) {
	t.Helper()
	if h.handled.Load() != 1 {
		t.Fatalf("handler ran %d times", h.handled.Load())
	}
	if w.Code != http.StatusOK || w.Body.String() != `{"ok":true}` {
		t.Fatalf("response changed: %d %q", w.Code, w.Body.String())
	}
	if h.seenBody != runtimeBody {
		t.Fatalf("body changed: %q", h.seenBody)
	}
	for k, v := range before {
		if got := h.seenHdr.Values(k); strings.Join(got, ",") != strings.Join(v, ",") {
			t.Fatalf("header %s changed: %q -> %q", k, v, got)
		}
	}
}

func TestTracestateIsNotTakenFromThePage(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	h.serve(runtimeRequest(map[string]string{
		TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B",
		"tracestate": "vendor=secret", "baggage": "user=me",
	}))
	s := onlySpan(t, h)
	if ts := s.Parent().TraceState().String(); ts != "" {
		t.Fatalf("tracestate %q reached the span", ts)
	}
	if ts := s.SpanContext().TraceState().String(); ts != "" {
		t.Fatalf("tracestate %q reached the span", ts)
	}
}

func TestOffReadsNoHeaderAndStartsNoSpan(t *testing.T) {
	for _, level := range []privacy.Level{privacy.LevelOff, "", "bogus"} {
		h := newHarness(t, level)
		w := h.serve(runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}))
		if w.Code != http.StatusOK || h.handled.Load() != 1 {
			t.Fatalf("level %q: call not passed through", level)
		}
		if n := len(h.rec.Started()); n != 0 {
			t.Fatalf("level %q: %d spans started", level, n)
		}
		if h.seen.IsValid() {
			t.Fatalf("level %q: the handler's context has a span", level)
		}
	}
}

func TestLevelIsReadPerRequest(t *testing.T) {
	h := newHarness(t, privacy.LevelOff)
	hdr := map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}
	h.serve(runtimeRequest(hdr))
	h.level.Store(privacy.LevelLocal)
	h.serve(runtimeRequest(hdr))
	h.level.Store(privacy.LevelOff)
	h.serve(runtimeRequest(hdr))
	if n := len(h.rec.Ended()); n != 1 {
		t.Fatalf("want 1 span (only while local), got %d", n)
	}
}

func TestOtherRequestsPassStraightThrough(t *testing.T) {
	hdr := map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}
	cases := map[string]*http.Request{
		"GET runtime":    httptest.NewRequest(http.MethodGet, RuntimePath, nil),
		"POST elsewhere": httptest.NewRequest(http.MethodPost, "/wails/runtime.js", nil),
		"asset":          httptest.NewRequest(http.MethodGet, "/index.html", nil),
		"runtime prefix": httptest.NewRequest(http.MethodPost, RuntimePath+"/x", nil),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, privacy.LevelAll)
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			h.serve(req)
			if h.handled.Load() != 1 || len(h.rec.Started()) != 0 {
				t.Fatalf("handled %d, spans %d", h.handled.Load(), len(h.rec.Started()))
			}
			if h.levelRd.Load() != 0 {
				t.Fatal("the level was read for a request the middleware does not touch")
			}
		})
	}
}

func TestUntracedRuntimeRequestsGetNoSpan(t *testing.T) {
	cases := map[string]map[string]string{
		// Events, window and clipboard calls share the endpoint and carry neither header.
		"no trace headers": {},
		"cross-site":       {TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B", "Sec-Fetch-Site": "cross-site"},
		"same-site":        {TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B", "Sec-Fetch-Site": "same-site"},
		"none":             {TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B", "Sec-Fetch-Site": "none"},
		// Only the first chunk carries the page's headers, and the call runs on the last.
		"chunk": {TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B", "x-wails-chunk-id": "abc"},
	}
	for name, hdr := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, privacy.LevelAll)
			w := h.serve(runtimeRequest(hdr))
			if w.Code != http.StatusOK || h.handled.Load() != 1 {
				t.Fatalf("call not passed through: %d", w.Code)
			}
			if n := len(h.rec.Started()); n != 0 {
				t.Fatalf("%d spans started", n)
			}
		})
	}
}

func TestSecFetchSiteAbsentOrSameOriginIsTraced(t *testing.T) {
	for _, site := range []string{"", "same-origin"} {
		h := newHarness(t, privacy.LevelLocal)
		h.serve(runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B", "Sec-Fetch-Site": site}))
		if len(h.rec.Ended()) != 1 {
			t.Fatalf("Sec-Fetch-Site %q: not traced", site)
		}
	}
}

func TestParseOp(t *testing.T) {
	cases := []struct{ in, domain, name string }{
		{"resource._resource_servicewrapper.Get", "resource", "_resource_servicewrapper.Get"},
		{"plugin.PluginManager.GetPluginMeta", "plugin", "PluginManager.GetPluginMeta"},
		{"other._omniview_updateservice.Download", "other", "_omniview_updateservice.Download"},
		{"other.other", "other", "other"},
		{"settings.SettingsService.Get2", "settings", "SettingsService.Get2"},
		{"", "other", "other"},
		{"resource", "other", "other"},
		{"resource.", "other", "other"},
		{"bogus.Svc.Method", "other", "other"},
		{"Resource.Svc.Method", "other", "other"},
		{"resource.Svc", "other", "other"},
		{"resource.Svc.Method.Extra", "other", "other"},
		{"resource.Svc.", "other", "other"},
		{"resource..Method", "other", "other"},
		{"resource.1Svc.Method", "other", "other"},
		{"resource.Svc.Me thod", "other", "other"},
		{"resource.Svc./etc/passwd", "other", "other"},
		{"resource.Sv\u00e9.Method", "other", "other"},
		{"resource." + strings.Repeat("a", maxOpNameLen) + ".b", "other", "other"},
	}
	for _, c := range cases {
		d, n := ParseOp(c.in)
		if d != c.domain || n != c.name {
			t.Errorf("ParseOp(%q) = %q, %q; want %q, %q", c.in, d, n, c.domain, c.name)
		}
	}
	for _, d := range telemetrykeys.OpDomainValues {
		if got, _ := ParseOp(d + ".S.M"); got != d {
			t.Errorf("declared domain %q refused", d)
		}
	}
}

func TestUndeclaredOpIsRecordedAsOther(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	h.serve(runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "evil.anything at all"}))
	a := attrs(onlySpan(t, h))
	if a[telemetrykeys.AttrOpDomain] != "other" || a[telemetrykeys.AttrOpName] != "other" {
		t.Fatalf("op = %q.%q", a[telemetrykeys.AttrOpDomain], a[telemetrykeys.AttrOpName])
	}
}

func TestOutcome(t *testing.T) {
	cases := []struct {
		name            string
		status          int
		write           bool
		cancel          bool
		outcome, errTyp string
	}{
		{"ok", http.StatusOK, true, false, "success", ""},
		{"ok then canceled", http.StatusOK, true, true, "success", ""},
		{"bound method error", http.StatusUnprocessableEntity, true, false, "error", "unknown"},
		{"refused", http.StatusForbidden, true, false, "error", "forbidden"},
		{"too large", http.StatusRequestEntityTooLarge, true, false, "error", "invalid"},
		{"server error", http.StatusInternalServerError, true, false, "error", "internal"},
		{"timeout", http.StatusGatewayTimeout, true, false, "timeout", "timeout"},
		{"canceled, nothing written", 0, false, true, "canceled", "canceled"},
		{"canceled with error", http.StatusUnprocessableEntity, true, true, "canceled", "canceled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, privacy.LevelLocal)
			h.handlers = func(w http.ResponseWriter, _ *http.Request) {
				if c.write {
					w.WriteHeader(c.status)
					_, _ = w.Write([]byte("x"))
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := runtimeRequest(map[string]string{OpHeader: "resource.A.B"}).WithContext(ctx)
			if c.cancel {
				inner := h.handlers
				h.handlers = func(w http.ResponseWriter, r *http.Request) {
					inner(w, r)
					cancel()
				}
			}
			w := h.serve(req)
			if c.write && w.Code != c.status {
				t.Fatalf("status changed: %d", w.Code)
			}
			s := onlySpan(t, h)
			a := attrs(s)
			if a[telemetrykeys.AttrOutcome] != c.outcome || a[telemetrykeys.AttrErrorType] != c.errTyp {
				t.Fatalf("outcome %q error.type %q; want %q %q", a[telemetrykeys.AttrOutcome], a[telemetrykeys.AttrErrorType], c.outcome, c.errTyp)
			}
			if isError := c.outcome == "error" || c.outcome == "timeout"; isError != (s.Status().Code == codes.Error) {
				t.Fatalf("status %v for outcome %q", s.Status(), c.outcome)
			}
		})
	}
}

func TestPanicEndsTheSpanAndPropagates(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	h.handlers = func(http.ResponseWriter, *http.Request) { panic("boom") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the panic was swallowed")
			}
		}()
		h.serve(runtimeRequest(map[string]string{OpHeader: "resource.A.B"}))
	}()
	a := attrs(onlySpan(t, h))
	if a[telemetrykeys.AttrOutcome] != "error" || a[telemetrykeys.AttrErrorType] != "internal" {
		t.Fatalf("outcome %q error.type %q", a[telemetrykeys.AttrOutcome], a[telemetrykeys.AttrErrorType])
	}
}

func TestMissingOptionsPassThrough(t *testing.T) {
	var handled int
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { handled++ })
	all := func() privacy.Level { return privacy.LevelAll }
	for _, o := range []Options{
		{Level: nil, Tracer: nil},
		{Level: all, Tracer: nil},
		{Level: all, Tracer: func() trace.Tracer { return nil }},
	} {
		Middleware(o)(next).ServeHTTP(httptest.NewRecorder(), runtimeRequest(map[string]string{OpHeader: "resource.A.B"}))
	}
	if handled != 3 {
		t.Fatalf("handled %d", handled)
	}
}

func TestHubLevelWithoutHubIsOff(t *testing.T) {
	if got := HubLevel(func() *hub.Hub { return nil })(); got != privacy.LevelOff {
		t.Fatalf("got %q", got)
	}
}

// The hub's tracer provider is what backend/host hands the middleware (through otel's global). At
// off it returns noop spans; the middleware must not depend on a recording span.
func TestNoopTracerStillPassesTheCall(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	mw := Middleware(Options{Level: func() privacy.Level { return privacy.LevelAll }, Tracer: func() trace.Tracer { return noopTracer{} }})(next)
	w := httptest.NewRecorder()
	mw.ServeHTTP(w, runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}))
	if w.Code != http.StatusTeapot {
		t.Fatalf("status %d", w.Code)
	}
}

type noopTracer struct{ embedded.Tracer }

func (noopTracer) Start(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
	return ctx, trace.SpanFromContext(ctx)
}

func TestStatusWriterUnwraps(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK, wrote: false, errBody: nil, timing: nil}
	if err := http.NewResponseController(sw).Flush(); err != nil {
		t.Fatalf("flush through the wrapper: %v", err)
	}
}

// A handler that flushes before it writes has answered 200: a cancellation after that does not
// make the call canceled.
func TestFlushBeforeWriteIsSuccess(t *testing.T) {
	h := newHarness(t, privacy.LevelLocal)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.handlers = func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		cancel()
	}
	h.serve(runtimeRequest(map[string]string{OpHeader: "resource.A.B"}).WithContext(ctx))
	if a := attrs(onlySpan(t, h)); a[telemetrykeys.AttrOutcome] != telemetrykeys.OutcomeSuccess {
		t.Fatalf("outcome %q after a flush; want success", a[telemetrykeys.AttrOutcome])
	}
}

func TestCanonicalHeaderNames(t *testing.T) {
	for exported, canonical := range map[string]string{
		TraceparentHeader:  canonicalTraceparent,
		OpHeader:           canonicalOp,
		"x-wails-chunk-id": chunkIDHeader,
		"sec-fetch-site":   secFetchSite,
	} {
		if got := http.CanonicalHeaderKey(exported); got != canonical {
			t.Errorf("%s canonicalises to %s, not %s", exported, got, canonical)
		}
	}
}

// callErrorBody is the 422 body Wails' HTTP transport writes for a bound method that returned
// err: a CallError of kind RuntimeError whose message is err's text and whose cause is err
// marshalled (Wails v3.1.0 BoundMethod.Call and HTTPTransport.httpError).
func callErrorBody(err error) []byte {
	cause, marshalErr := json.Marshal(&err)
	if marshalErr != nil {
		panic(marshalErr)
	}
	body, marshalErr := json.Marshal(struct {
		Message string          `json:"message"`
		Cause   json.RawMessage `json:"cause,omitempty"`
		Kind    string          `json:"kind"`
	}{err.Error(), cause, "RuntimeError"})
	if marshalErr != nil {
		panic(marshalErr)
	}
	return body
}

// writeChunks writes body to w in pieces of at most chunk bytes.
func writeChunks(w io.Writer, body []byte, chunk int) error {
	for rest := body; len(rest) > 0; {
		n := min(chunk, len(rest))
		if written, err := w.Write(rest[:n]); err != nil || written != n {
			return fmt.Errorf("wrote %d of %d: %w", written, n, err)
		}
		rest = rest[n:]
	}
	return nil
}

// serveUnprocessable runs one traced call whose handler answers 422 with body, written in pieces
// of at most chunk bytes, and returns the response and the span.
func serveUnprocessable(t *testing.T, body []byte, chunk int) (*httptest.ResponseRecorder, sdktrace.ReadOnlySpan) {
	t.Helper()
	h := newHarness(t, privacy.LevelLocal)
	h.handlers = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		if err := writeChunks(w, body, chunk); err != nil {
			t.Error(err)
		}
	}
	w := h.serve(runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}))
	if w.Code != http.StatusUnprocessableEntity || !bytes.Equal(w.Body.Bytes(), body) {
		t.Fatalf("response changed: %d, %d bytes of %d", w.Code, w.Body.Len(), len(body))
	}
	return w, onlySpan(t, h)
}

func assertOutcome(t *testing.T, s sdktrace.ReadOnlySpan, outcome, errType string, isError bool) {
	t.Helper()
	a := attrs(s)
	if a[telemetrykeys.AttrOutcome] != outcome || a[telemetrykeys.AttrErrorType] != errType {
		t.Fatalf("outcome %q error.type %q; want %q %q", a[telemetrykeys.AttrOutcome], a[telemetrykeys.AttrErrorType], outcome, errType)
	}
	if got := s.Status().Code == codes.Error; got != isError {
		t.Fatalf("status %v; want Error %v", s.Status(), isError)
	}
}

// A call the page cancels (CancelCall, a separate request) or a confirmation the person declines
// ends as an ordinary 422 on the call's own request: Wails runs the method on a context the
// request's own cancellation does not reach. Both are the person's answers, as wailslog and the
// page's binding.call count them: canceled, not an Error span.
func TestCancelledAndDeclinedCallsAreNotErrors(t *testing.T) {
	declined := apperror.New(apperror.TypeActionDeclined, 499, "Declined", `The request was "not approved".`)
	cases := map[string]error{
		"cancelled":                    apperror.Cancelled(),
		"cancelled resource call":      apperror.ForResource(context.Canceled, "req-1"),
		"declined":                     declined,
		"declined resource call":       apperror.ForResource(declined, "req-2"),
		"wrapped cancellation":         fmt.Errorf("listing pods: %w", apperror.Cancelled()),
		"cancelled, long detail":       apperror.New(apperror.TypeCancelled, 499, "Cancelled", strings.Repeat(`"\<>&é `, 400)),
		"declined, type after a field": errors.New(`{"title":"Declined","type":"omniview:action/declined"}`),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			for _, chunk := range []int{1 << 20, 7} {
				_, s := serveUnprocessable(t, callErrorBody(err), chunk)
				assertOutcome(t, s, telemetrykeys.OutcomeCanceled, telemetrykeys.ErrorTypeCanceled, false)
			}
		})
	}
}

// Every other 422 stays an error, whatever its text says about cancellation.
func TestOtherUnprocessableCallsStayErrors(t *testing.T) {
	cases := map[string][]byte{
		"internal":            callErrorBody(apperror.Internal(errors.New("boom"), "Failed")),
		"provider error":      callErrorBody(apperror.ForResource(errors.New("connection refused"), "req-3")),
		"plain error":         callErrorBody(errors.New("context canceled")),
		"mentions the type":   callErrorBody(apperror.Internal(errors.New(`"type":"omniview:cancelled"`), `{"type":"omniview:cancelled"}`)),
		"type past the bound": callErrorBody(errors.New(`{"detail":"` + strings.Repeat("x", maxErrorBodyPrefix) + `","type":"omniview:cancelled"}`)),
		"text body":           []byte(`Binding call failed: {"type":"omniview:cancelled"}`),
		"type not a string":   callErrorBody(errors.New(`{"type":["omniview:cancelled"]}`)),
		"bad escape":          []byte(`{"message":"{\"type\":\"omniview:cancel\led\"}"}`),
		"empty":               nil,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, s := serveUnprocessable(t, body, 1<<20)
			assertOutcome(t, s, telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeUnknown, true)
		})
	}
}

// The middleware keeps at most maxErrorBodyPrefix bytes of a 422, and none of any other
// response; the client gets every byte as written.
func TestErrorBodyCaptureIsBounded(t *testing.T) {
	big := bytes.Repeat([]byte("y"), 3*maxErrorBodyPrefix)
	for _, status := range []int{http.StatusOK, http.StatusUnprocessableEntity, http.StatusInternalServerError} {
		for _, chunk := range []int{1, 100, len(big)} {
			rec := httptest.NewRecorder()
			sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK, wrote: false, errBody: nil, timing: nil}
			sw.WriteHeader(status)
			if err := writeChunks(sw, big, chunk); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(rec.Body.Bytes(), big) || rec.Code != status {
				t.Fatalf("status %d chunk %d: response changed", status, chunk)
			}
			want := 0
			if status == http.StatusUnprocessableEntity {
				want = maxErrorBodyPrefix
			}
			if len(sw.errBody) != want || cap(sw.errBody) > maxErrorBodyPrefix || !bytes.Equal(sw.errBody, big[:want]) {
				t.Fatalf("status %d chunk %d: kept %d bytes (cap %d), want %d", status, chunk, len(sw.errBody), cap(sw.errBody), want)
			}
		}
	}
}

func TestCallErrorMessage(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{`{"message":"plain","kind":"RuntimeError"}`, "plain", true},
		{`{"message":"a\"b\\c\/d\n\u00e9\u003c","kind":"x"}`, "a\"b\\c/d\né<", true},
		{`{"message":"cut here`, "cut here", true},
		{`{"message":"cut \`, "cut ", true},
		{`{"message":"cut \u00`, "cut ", true},
		{`{"message":"bad \q"}`, "", false},
		{`{"message":"bad \uzzzz"}`, "", false},
		{`{"kind":"RuntimeError","message":"x"}`, "", false},
		{`not json`, "", false},
	}
	for _, c := range cases {
		got, ok := callErrorMessage([]byte(c.in))
		if got != c.want || ok != c.ok {
			t.Errorf("callErrorMessage(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestProblemType(t *testing.T) {
	cases := map[string]string{
		`{"type":"omniview:cancelled","title":"Cancelled"}`:       "omniview:cancelled",
		`{"type":"omniview:cancelled","title":"Canc`:              "omniview:cancelled",
		`prefix: {"title":{"a":[1,2]},"type":"t"}`:                "t",
		`{"title":"cut before the type`:                           "",
		`{"type":"omniview:canc`:                                  "",
		`{"type":1}`:                                              "",
		`no object`:                                               "",
		`[{"type":"omniview:cancelled"}]`:                         "omniview:cancelled", // from the first '{', as wailslog reads
		`{"nested":{"type":"omniview:cancelled"},"type":"inner"}`: "inner",
	}
	for in, want := range cases {
		if got := problemType(in); got != want {
			t.Errorf("problemType(%q) = %q, want %q", in, got, want)
		}
	}
}

// The tracer is looked up per request: a provider set or swapped after the middleware was built
// (the telemetry service's start, the profiling toggle, the no-op at shutdown) is the one that
// records. A tracer taken from otel once, before the first provider is set, would stay bound to
// that first provider.
func TestProviderSwapAfterConstructionIsHonored(t *testing.T) {
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mw := Middleware(Options{Level: func() privacy.Level { return privacy.LevelLocal }, Tracer: GlobalTracer})(next)
	call := func() {
		mw.ServeHTTP(httptest.NewRecorder(), runtimeRequest(map[string]string{TraceparentHeader: pageTraceparent, OpHeader: "resource.A.B"}))
	}
	newProvider := func() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec), sdktrace.WithSampler(sdktrace.AlwaysSample()))
		t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
		return tp, rec
	}
	first, firstRec := newProvider()
	second, secondRec := newProvider()

	otel.SetTracerProvider(first)
	call()
	otel.SetTracerProvider(second)
	call()
	call()
	otel.SetTracerProvider(noop.NewTracerProvider())
	call()
	if a, b := len(firstRec.Ended()), len(secondRec.Ended()); a != 1 || b != 2 {
		t.Fatalf("first provider recorded %d spans, second %d; want 1 and 2", a, b)
	}
}
