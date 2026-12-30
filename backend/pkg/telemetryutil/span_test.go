package telemetryutil_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

func TestStartOpRecordsOutcome(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		outcome     string
		errorType   string
		errorStatus bool
	}{
		{name: "success", err: nil, outcome: "success", errorType: "", errorStatus: false},
		{name: "canceled", err: fmt.Errorf("stopped: %w", context.Canceled), outcome: "canceled", errorType: "canceled", errorStatus: false},
		{name: "timeout", err: fmt.Errorf("slow: %w", context.DeadlineExceeded), outcome: "timeout", errorType: "timeout", errorStatus: true},
		{name: "failure", err: errors.New("token=abc123"), outcome: "error", errorType: "unknown", errorStatus: true},
		{name: "app error", err: fmt.Errorf("get: %w", &apperror.AppError{Code: "NOT_FOUND", Detail: "pod web-1"}), outcome: "error", errorType: "not_found", errorStatus: true},
		{name: "provider error", err: &apperror.AppError{Code: "PROVIDER_ERROR"}, outcome: "error", errorType: "internal", errorStatus: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

			_, end := telemetryutil.StartOp(context.Background(), provider.Tracer("test"), "op", attribute.String("k", "v"))
			err := tc.err
			end(&err)

			ended := recorder.Ended()
			if len(ended) != 1 {
				t.Fatalf("ended spans = %d, want 1", len(ended))
			}
			span := ended[0]
			if got := span.Name(); got != "op" {
				t.Fatalf("span name = %q, want %q", got, "op")
			}
			attrs := map[attribute.Key]string{}
			for _, kv := range span.Attributes() {
				attrs[kv.Key] = kv.Value.AsString()
			}
			if attrs["omniview.outcome"] != tc.outcome || attrs["error.type"] != tc.errorType || attrs["k"] != "v" {
				t.Fatalf("attributes = %v, want omniview.outcome %q, error.type %q and k=v", attrs, tc.outcome, tc.errorType)
			}
			if got := span.Status().Code == otelcodes.Error; got != tc.errorStatus {
				t.Fatalf("error status = %v, want %v", got, tc.errorStatus)
			}
			if len(span.Events()) != 0 {
				t.Fatalf("events = %v, want none", span.Events())
			}
			if strings.Contains(fmt.Sprint(span.Attributes(), span.Status()), "abc123") || strings.Contains(fmt.Sprint(span.Attributes()), "web-1") {
				t.Fatal("span carries error text")
			}
		})
	}
}

func TestStartOpAcceptsNilContextAndNilErrorPointer(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	//nolint:staticcheck // The guard under test is for callers that pass no context.
	ctx, end := telemetryutil.StartOp(nil, provider.Tracer("test"), "op")
	if ctx == nil {
		t.Fatal("context is nil")
	}
	end(nil)
	if got := len(recorder.Ended()); got != 1 {
		t.Fatalf("ended spans = %d, want 1", got)
	}
}
