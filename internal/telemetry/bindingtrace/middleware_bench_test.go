package bindingtrace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The middleware's own cost per runtime request: the handler below does nothing, so each
// result is the overhead a binding call pays (plus the request's construction, the same in
// every case; see BenchmarkBaseline).
//
// The SDK provider here samples every span and hands it to an in-memory exporter through a
// simple processor, which is dearer than the hub's batch processors: the level-on numbers
// are an upper bound. The traced cases install it as otel's global provider and use
// GlobalTracer, as backend/host does, so they include the per-request tracer lookup.

func benchRequest() *http.Request {
	r := httptest.NewRequest(http.MethodPost, RuntimePath, strings.NewReader(runtimeBody))
	r.Header.Set(TraceparentHeader, pageTraceparent)
	r.Header.Set(OpHeader, "resource._resource_servicewrapper.Get")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

type discardWriter struct{ h http.Header }

func (d *discardWriter) Header() http.Header       { return d.h }
func (*discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (*discardWriter) WriteHeader(int)             {}

// globalProvider installs tp as otel's global tracer provider for the benchmark.
func globalProvider(b *testing.B, tp *sdktrace.TracerProvider) {
	b.Helper()
	otel.SetTracerProvider(tp)
	b.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		_ = tp.Shutdown(context.Background())
	})
}

func benchMiddleware(b *testing.B, level privacy.Level) {
	b.Helper()
	benchHandler(b, level, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
}

func benchHandler(b *testing.B, level privacy.Level, next http.Handler) {
	b.Helper()
	globalProvider(b, sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
	))
	h := Middleware(Options{Level: func() privacy.Level { return level }, Tracer: GlobalTracer})(next)
	r := benchRequest()
	w := &discardWriter{h: http.Header{}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		h.ServeHTTP(w, r)
	}
}

// BenchmarkBaseline is the handler alone.
func BenchmarkBaseline(b *testing.B) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r := benchRequest()
	w := &discardWriter{h: http.Header{}}
	b.ReportAllocs()
	for b.Loop() {
		next.ServeHTTP(w, r)
	}
}

func BenchmarkLevelOff(b *testing.B)   { benchMiddleware(b, privacy.LevelOff) }
func BenchmarkLevelLocal(b *testing.B) { benchMiddleware(b, privacy.LevelLocal) }

// BenchmarkLevelLocalCanceled is a traced call the person cancelled: the runtime answers 422
// with the cancelled problem, which the middleware reads the start of to classify.
func BenchmarkLevelLocalCanceled(b *testing.B) {
	body := callErrorBody(apperror.Cancelled())
	benchHandler(b, privacy.LevelLocal, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write(body)
	}))
}

// BenchmarkLevelLocalRecordOnly is the common case in the hub: the page head-samples 10% of
// calls, so most traceparents arrive unsampled and the hub's sampler records without sampling.
// It uses the hub's own sampler, which records the children of unsampled remote parents.
func BenchmarkLevelLocalRecordOnly(b *testing.B) {
	globalProvider(b, sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sampling.NewSampler(sdktrace.AlwaysSample())),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
	))
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := Middleware(Options{Level: func() privacy.Level { return privacy.LevelLocal }, Tracer: GlobalTracer})(next)
	r := benchRequest()
	r.Header.Set(TraceparentHeader, "00-"+pageTraceID+"-"+pageSpanID+"-00")
	w := &discardWriter{h: http.Header{}}
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(w, r)
	}
}

// BenchmarkUntracedRuntimeRequest is an event or window call on the same endpoint at level on.
func BenchmarkUntracedRuntimeRequest(b *testing.B) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	globalProvider(b, sdktrace.NewTracerProvider())
	h := Middleware(Options{Level: func() privacy.Level { return privacy.LevelAll }, Tracer: GlobalTracer})(next)
	r := httptest.NewRequest(http.MethodPost, RuntimePath, strings.NewReader(runtimeBody))
	w := &discardWriter{h: http.Header{}}
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(w, r)
	}
}
