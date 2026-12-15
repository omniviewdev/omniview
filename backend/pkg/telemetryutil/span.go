package telemetryutil

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Outcomes of an operation span. They are the values of the "outcome" attribute.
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
// records the outcome and a bounded error classification, then ends the span.
// Call it as "defer end(&err)" with a named error result. A nil context is
// replaced by context.Background().
func StartOp(ctx context.Context, tracer trace.Tracer, name string, attrs ...attribute.KeyValue) (context.Context, func(*error)) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, span := tracer.Start(ctx, name, trace.WithAttributes(attrs...))
	return ctx, func(errp *error) {
		var err error
		if errp != nil {
			err = *errp
		}
		EndSpan(span, err)
	}
}

// EndSpan records the outcome of err and its bounded classification on span,
// then ends it.
func EndSpan(span trace.Span, err error) {
	defer span.End()
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String("outcome", Outcome(err)))
	RecordError(span, err)
}
