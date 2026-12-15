package telemetryutil_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

func TestStartOpRecordsOutcome(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		outcome     string
		errorStatus bool
	}{
		{name: "success", err: nil, outcome: telemetryutil.OutcomeSuccess, errorStatus: false},
		{name: "canceled", err: fmt.Errorf("stopped: %w", context.Canceled), outcome: telemetryutil.OutcomeCanceled, errorStatus: true},
		{name: "failure", err: errors.New("token=abc123"), outcome: telemetryutil.OutcomeFailure, errorStatus: true},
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
			if attrs["outcome"] != tc.outcome || attrs["k"] != "v" {
				t.Fatalf("attributes = %v, want outcome %q and k=v", attrs, tc.outcome)
			}
			if got := span.Status().Code == otelcodes.Error; got != tc.errorStatus {
				t.Fatalf("error status = %v, want %v", got, tc.errorStatus)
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
