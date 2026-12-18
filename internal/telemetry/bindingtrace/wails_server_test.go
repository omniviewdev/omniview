//go:build server

package bindingtrace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/bindingtrace"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Probe is a bound service whose method reports the span its ctx carries.
type Probe struct{}

// Trace returns "<trace id>/<span id>" of the span in ctx.
func (*Probe) Trace(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	return sc.TraceID().String() + "/" + sc.SpanID().String()
}

// The real Wails v3 chain, end to end: AssetOptions.Middleware wraps the HTTP transport's
// /wails/runtime handler, and the request context reaches a bound method's ctx through
// processBody, HandleRuntimeCallWithIDs and BoundMethod.Call (which keeps its values under
// context.WithoutCancel). The bound method sees binding.handle, whose parent is the page's span.
func TestWailsCarriesBindingHandleIntoTheBoundMethod(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	port := loopbackPort(t)
	app := application.New(application.Options{ //nolint:exhaustruct // a minimal server-mode application
		Name:   "omniview-bindingtrace",
		Server: application.ServerOptions{Host: "127.0.0.1", Port: port}, //nolint:exhaustruct // defaults
		Assets: application.AssetOptions{ //nolint:exhaustruct // defaults
			Handler: http.NotFoundHandler(),
			Middleware: bindingtrace.Middleware(bindingtrace.Options{
				Level:  func() privacy.Level { return privacy.LevelLocal },
				Tracer: tp.Tracer(bindingtrace.TracerName),
			}),
		},
		Services: []application.Service{application.NewService(&Probe{})},
	})
	go func() { _ = app.Run() }()
	waitServing(t, port)

	probe := reflect.TypeFor[Probe]()
	body, err := json.Marshal(map[string]any{
		"object": 0, "method": 0,
		"args": map[string]any{"call-id": "c1", "methodName": probe.PkgPath() + "." + probe.Name() + ".Trace", "args": []any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d%s", port, bindingtrace.RuntimePath), strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(bindingtrace.TraceparentHeader, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	req.Header.Set(bindingtrace.OpHeader, "resource._resource_servicewrapper.Get")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call failed: %d %s", resp.StatusCode, raw)
	}
	// Wails answers a string result as text/plain.
	got := strings.Trim(string(raw), `"`)

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("want one binding.handle span, got %d", len(spans))
	}
	s := spans[0]
	if want := s.SpanContext().TraceID().String() + "/" + s.SpanContext().SpanID().String(); got != want {
		t.Fatalf("bound method saw %s, binding.handle is %s", got, want)
	}
	if s.Parent().SpanID().String() != "00f067aa0ba902b7" || s.Parent().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("binding.handle parent %v is not the page's span", s.Parent())
	}
}

func loopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address, isTCP := listener.Addr().(*net.TCPAddr)
	if !isTCP {
		t.Fatalf("the probe listener address is %T", listener.Addr())
	}
	if closeErr := listener.Close(); closeErr != nil {
		t.Fatalf("close the probe listener: %v", closeErr)
	}
	return address.Port
}

func waitServing(t *testing.T, port int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port)) //nolint:noctx // a probe
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the application did not start serving")
}
