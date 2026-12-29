package telemetry

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// TestEndToEndLogCorrelation verifies that a ZapBackend log record is written
// with the correct message and traceId field captured from an active span.
func TestEndToEndLogCorrelation(t *testing.T) {
	t.Cleanup(resetGlobalOTel)

	// Set up trace provider with in-memory exporter.
	exporter := tracetest.NewInMemoryExporter()

	res, err := NewResource("test", "abc", "today", true)
	require.NoError(t, err)

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSyncer(exporter),
	)
	defer func() { _ = tp.Shutdown(context.Background()) }()

	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})

	// Set up Zap observer to capture log entries.
	core, logs := observer.New(zapcore.InfoLevel)
	zapLogger := zap.New(core)
	backend := NewZapBackend(zapLogger)

	tracer := tp.Tracer("integration-test")

	// Create a span and capture its trace ID.
	ctx, span := tracer.Start(context.Background(), "operation")
	traceID := span.SpanContext().TraceID()
	require.True(t, traceID.IsValid(), "span must have a valid trace ID")
	span.End()

	// Write a log record that includes the trace ID as a field.
	record := logging.Record{
		Timestamp: time.Now(),
		Level:     logging.LevelInfo,
		Message:   "operation completed",
		Fields: []logging.Field{
			logging.String("traceId", traceID.String()),
		},
	}
	err = backend.Write(ctx, record)
	require.NoError(t, err)

	// Verify the log entry was captured with the correct data.
	require.Equal(t, 1, logs.Len(), "expected exactly one log entry")
	entry := logs.All()[0]
	assert.Equal(t, "operation completed", entry.Message)

	fieldMap := entry.ContextMap()
	assert.Equal(t, traceID.String(), fieldMap["traceId"],
		"traceId field must match the span's trace ID")
}
