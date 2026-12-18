package bindingtrace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The middleware's own cost per runtime request: the handler below does nothing, so each
// result is the overhead a binding call pays (plus the request's construction, the same in
// every case; see BenchmarkBaseline).
//
// The SDK provider here samples every span and hands it to an in-memory exporter through a
// simple processor, which is dearer than the hub's batch processors: the level-on numbers
// are an upper bound.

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

func benchMiddleware(b *testing.B, level privacy.Level) {
	b.Helper()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
	)
	b.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := Middleware(Options{Level: func() privacy.Level { return level }, Tracer: tp.Tracer(TracerName)})(next)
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

// BenchmarkLevelLocalRecordOnly is the common case in the hub: the page head-samples 10% of
// calls, so most traceparents arrive unsampled and the hub's sampler records without sampling.
func BenchmarkLevelLocalRecordOnly(b *testing.B) {
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample(),
			sdktrace.WithRemoteParentNotSampled(sdktrace.NeverSample()))),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
	)
	b.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := Middleware(Options{Level: func() privacy.Level { return privacy.LevelLocal }, Tracer: tp.Tracer(TracerName)})(next)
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
	h := Middleware(Options{Level: func() privacy.Level { return privacy.LevelAll }, Tracer: sdktrace.NewTracerProvider().Tracer(TracerName)})(next)
	r := httptest.NewRequest(http.MethodPost, RuntimePath, strings.NewReader(runtimeBody))
	w := &discardWriter{h: http.Header{}}
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(w, r)
	}
}
