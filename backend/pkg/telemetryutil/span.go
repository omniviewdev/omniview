package telemetryutil

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	sdktelemetry "github.com/omniviewdev/plugin-sdk/pkg/telemetry"
)

// Outcomes of an operation as the legacy "outcome" log field states them.
// Spans carry omniview.outcome from the SDK's errclass instead.
const (
	OutcomeSuccess  = "success"
	OutcomeCanceled = "canceled"
	OutcomeFailure  = "failure"
)

// Outcome classifies err as OutcomeSuccess, OutcomeCanceled or OutcomeFailure.
func Outcome(err error) string {
	switch {
	case err == nil:
		return OutcomeSuccess
	case errors.Is(err, context.Canceled):
		return OutcomeCanceled
	default:
		return OutcomeFailure
	}
}

// StartOp starts an operation span on tracer and returns a finisher that
// records the outcome and error class, then ends the span. Call it as
// "defer end(&err)" with a named error result. A nil context is replaced by
// context.Background(). It is the SDK's telemetry.StartOp, with the host's
// apperror codes registered with errclass, so host and plugins share one
// vocabulary: omniview.outcome, error.type and omniview.error.go_type.
func StartOp(ctx context.Context, tracer trace.Tracer, name string, attrs ...attribute.KeyValue) (context.Context, func(*error)) {
	registerErrorClasses()
	return sdktelemetry.StartOp(ctx, tracer, name, attrs...)
}

// EndSpan records the outcome of err and its class on span, then ends it.
func EndSpan(span trace.Span, err error) {
	registerErrorClasses()
	sdktelemetry.End(span, err)
}
