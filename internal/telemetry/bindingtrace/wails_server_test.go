//go:build server

package bindingtrace_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/telemetry/bindingtrace"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	pageTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	pageSpanID  = "00f067aa0ba902b7"
	// refuseHeader makes the test's stand-in for the development server policy refuse a request.
	refuseHeader = "X-Test-Refuse"
	// cancelCallObject is Wails' runtime object for CancelCall (messageprocessor.go).
	cancelCallObject = 10
	// pageClientID names the test's page: CancelCall needs a window, which in server mode is the
	// events socket a page opens with its runtime client id.
	pageClientID = "page"
)

// Probe is a bound service whose methods stand in for the host's: one reports the span its ctx
// carries, one returns the host's declined problem, one waits for the page to cancel it and
// returns the host's cancelled problem, and one fails.
type Probe struct {
	// waiting is closed once Wait has started, so the test cancels a running call.
	waiting chan struct{}
}

// Trace returns "<trace id>/<span id>" of the span in ctx.
func (*Probe) Trace(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	return sc.TraceID().String() + "/" + sc.SpanID().String()
}

// Decline returns what a confirmation the person did not approve returns.
func (*Probe) Decline() error {
	return apperror.New(apperror.TypeActionDeclined, 499, "Declined", "The request was not approved.")
}

// Wait blocks until the call is cancelled, and returns what the resource service returns then.
func (p *Probe) Wait(ctx context.Context) error {
	close(p.waiting)
	select {
	case <-ctx.Done():
		return apperror.ForResource(ctx.Err(), "req-1")
	case <-time.After(10 * time.Second):
		return errors.New("not cancelled")
	}
}

// Fail returns an ordinary error.
func (*Probe) Fail() error { return errors.New("connection refused") }

// The real Wails v3 chain, end to end: AssetOptions.Middleware wraps the HTTP transport's
// /wails/runtime handler, and the request context reaches a bound method's ctx through
// processBody, HandleRuntimeCallWithIDs and BoundMethod.Call (which keeps its values under
// context.WithoutCancel). The middleware sits inside a policy, as backend/host chains it. The bound
// method sees binding.handle, whose parent is the page's span; a refused request gets no span;
// a call the page cancels and a declined one are canceled, not errors; a failed one is an error.
func TestWailsCarriesBindingHandleIntoTheBoundMethod(t *testing.T) {
	if application.Get() != nil {
		// application.New returns the first application of the process, which serves the first
		// run's port, middleware and recorder; a second run (-count) cannot start its own.
		t.Skip("Wails v3 keeps one application per process; this test already ran in this one")
	}
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	port := loopbackPort(t)
	probe := &Probe{waiting: make(chan struct{})}
	app := application.New(application.Options{
		Name:   "omniview-bindingtrace",
		Server: application.ServerOptions{Host: "127.0.0.1", Port: port},
		Assets: application.AssetOptions{
			Handler: http.NotFoundHandler(),
			Middleware: application.ChainMiddleware(refusingPolicy, bindingtrace.Middleware(bindingtrace.Options{
				Level:  func() privacy.Level { return privacy.LevelLocal },
				Tracer: func() trace.Tracer { return tp.Tracer(bindingtrace.TracerName) },
			})),
		},
		Services: []application.Service{application.NewService(probe)},
	})
	go func() { _ = app.Run() }()
	waitServing(t, port)
	c := client{t: t, port: port}
	openPage(t, port)

	t.Run("context reaches the bound method", func(t *testing.T) {
		status, raw := c.call("c1", "Trace", nil)
		if status != http.StatusOK {
			t.Fatalf("call failed: %d %s", status, raw)
		}
		// Wails answers a string result as text/plain.
		got := strings.Trim(raw, `"`)
		s := lastSpan(t, rec, 1)
		if want := s.SpanContext().TraceID().String() + "/" + s.SpanContext().SpanID().String(); got != want {
			t.Fatalf("bound method saw %s, binding.handle is %s", got, want)
		}
		if s.Parent().SpanID().String() != pageSpanID || s.Parent().TraceID().String() != pageTraceID {
			t.Fatalf("binding.handle parent %v is not the page's span", s.Parent())
		}
		assertOutcome(t, s, telemetrykeys.OutcomeSuccess, "", false)
	})

	t.Run("a request the policy refuses gets no span", func(t *testing.T) {
		if status, raw := c.call("c2", "Trace", map[string]string{refuseHeader: "1"}); status != http.StatusForbidden {
			t.Fatalf("not refused: %d %s", status, raw)
		}
		if n := len(rec.Ended()); n != 1 {
			t.Fatalf("%d spans after a refused request; want still 1", n)
		}
	})

	t.Run("declined", func(t *testing.T) {
		if status, raw := c.call("c3", "Decline", nil); status != http.StatusUnprocessableEntity {
			t.Fatalf("status %d %s", status, raw)
		}
		assertOutcome(t, lastSpan(t, rec, 2), telemetrykeys.OutcomeCanceled, telemetrykeys.ErrorTypeCanceled, false)
	})

	t.Run("cancelled by the page", func(t *testing.T) {
		if status := c.callAndCancel(t, "c4", "Wait", probe.waiting); status != http.StatusUnprocessableEntity {
			t.Fatalf("cancelled call answered %d", status)
		}
		assertOutcome(t, lastSpan(t, rec, 3), telemetrykeys.OutcomeCanceled, telemetrykeys.ErrorTypeCanceled, false)
	})

	t.Run("failed", func(t *testing.T) {
		if status, raw := c.call("c5", "Fail", nil); status != http.StatusUnprocessableEntity {
			t.Fatalf("status %d %s", status, raw)
		}
		assertOutcome(t, lastSpan(t, rec, 4), telemetrykeys.OutcomeError, telemetrykeys.ErrorTypeUnknown, true)
	})
}

// openPage connects the page's events socket, which gives it a window in server mode.
func openPage(t *testing.T, port int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://127.0.0.1:%d/wails/events?clientId=%s", port, pageClientID), nil)
	if err != nil {
		t.Fatalf("open the page's events socket: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
}

// refusingPolicy stands in for hostruntime.DevelopmentServerMiddleware: it refuses a request
// before anything inside it runs.
func refusingPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(refuseHeader) != "" {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type client struct {
	t    *testing.T
	port int
}

// call makes a traced binding call to a Probe method, as the page's fetch interceptor sends it.
func (c client) call(callID, method string, headers map[string]string) (int, string) {
	probe := reflect.TypeFor[Probe]()
	hdr := map[string]string{
		bindingtrace.TraceparentHeader: "00-" + pageTraceID + "-" + pageSpanID + "-01",
		bindingtrace.OpHeader:          "resource._resource_servicewrapper.Get",
	}
	for k, v := range headers {
		hdr[k] = v
	}
	return c.post(map[string]any{
		"object": 0, "method": 0,
		"args": map[string]any{"call-id": callID, "methodName": probe.PkgPath() + "." + probe.Name() + "." + method, "args": []any{}},
	}, hdr)
}

// callAndCancel makes a traced call, waits for the method to start, cancels it as the page does
// and returns the call's status.
func (c client) callAndCancel(t *testing.T, callID, method string, started <-chan struct{}) int {
	t.Helper()
	done := make(chan int, 1)
	go func() {
		status, _ := c.call(callID, method, nil)
		done <- status
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the method did not start")
	}
	// The page's CancelCall: its own request, which carries no trace headers. The page's window
	// registers as its events socket connects, so the first try may find none.
	cancel := map[string]any{"object": cancelCallObject, "method": 0, "args": map[string]any{"call-id": callID}}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		status, raw := c.post(cancel, map[string]string{"x-wails-client-id": pageClientID})
		if status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cancel failed: %d %s", status, raw)
		}
	}
	return <-done
}

func (c client) post(payload map[string]any, headers map[string]string) (int, string) {
	body, err := json.Marshal(payload)
	if err != nil {
		c.t.Error(err)
		return 0, ""
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d%s", c.port, bindingtrace.RuntimePath), strings.NewReader(string(body)))
	if err != nil {
		c.t.Error(err)
		return 0, ""
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Error(err)
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// lastSpan returns the newest ended span once there are want of them.
func lastSpan(t *testing.T, rec *tracetest.SpanRecorder, want int) sdktrace.ReadOnlySpan {
	t.Helper()
	spans := rec.Ended()
	if len(spans) != want {
		t.Fatalf("want %d binding.handle spans, got %d", want, len(spans))
	}
	return spans[want-1]
}

func assertOutcome(t *testing.T, s sdktrace.ReadOnlySpan, outcome, errType string, isError bool) {
	t.Helper()
	got := map[string]string{}
	for _, kv := range s.Attributes() {
		got[string(kv.Key)] = kv.Value.String()
	}
	if got[string(telemetrykeys.AttrOutcome)] != outcome || got[string(telemetrykeys.AttrErrorType)] != errType {
		t.Fatalf("outcome %q error.type %q; want %q %q", got[string(telemetrykeys.AttrOutcome)], got[string(telemetrykeys.AttrErrorType)], outcome, errType)
	}
	if (s.Status().Code == codes.Error) != isError {
		t.Fatalf("status %v; want Error %v", s.Status(), isError)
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
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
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
