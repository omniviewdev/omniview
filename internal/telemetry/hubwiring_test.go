package telemetry

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func startHubService(t testing.TB, cfg Config) (*Service, *tracetest.InMemoryExporter) {
	t.Helper()
	t.Cleanup(resetGlobalOTel)
	svc := New(cfg, "test", "abc", "2026-01-01", true, t.TempDir())
	svc.SetHubDir(t.TempDir())
	require.NoError(t, svc.Init(context.Background()))
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	require.NotNil(t, svc.Hub(), "the hub starts when a directory is set")
	recorder := tracetest.NewInMemoryExporter()
	svc.switchableTraceExp.Swap(recorder)
	return svc, recorder
}

// failSpan ends a failed plugin.load span with one declared and one undeclared attribute.
func failSpan(t *testing.T) {
	t.Helper()
	_, span := otel.Tracer("test").Start(context.Background(), "plugin.load")
	span.SetAttributes(attribute.String("plugin_id", "kubernetes"), attribute.String("undeclared.key", "secret"))
	span.RecordError(errors.New("boom"))
	span.SetStatus(codes.Error, "boom")
	span.End()
}

func TestHubIsTheGlobalTracerProvider(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	assert.Same(t, svc.Hub().TracerProvider(), otel.GetTracerProvider())
	assert.Equal(t, privacy.LevelLocal, svc.Hub().Level())
}

func TestHubUploadsDeclaredSpansThroughThePolicy(t *testing.T) {
	svc, recorder := startHubService(t, Config{
		UserLevel:    privacy.LevelAll,
		Traces:       true,
		OTLPEndpoint: "localhost:4318",
	})

	failSpan(t)
	require.NoError(t, svc.Hub().Flush(context.Background()))
	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))

	spans := recorder.GetSpans()
	require.Len(t, spans, 1)
	assert.Equal(t, "plugin.load", spans[0].Name)
	keys := map[attribute.Key]bool{}
	for _, kv := range spans[0].Attributes {
		keys[kv.Key] = true
	}
	assert.True(t, keys["plugin_id"], "a declared attribute is uploaded")
	assert.False(t, keys["undeclared.key"], "an undeclared attribute never leaves the machine")
}

func TestHubFollowsTheLevelFromSettings(t *testing.T) {
	svc, recorder := startHubService(t, Config{
		UserLevel:    privacy.LevelAll,
		Traces:       true,
		OTLPEndpoint: "localhost:4318",
	})
	require.NoError(t, svc.ApplyConfig(context.Background(), Config{UserLevel: privacy.LevelOff}))
	assert.Equal(t, privacy.LevelOff, svc.Hub().Level())
	assert.False(t, svc.TraceExportFilter()(otel.GetTracerProvider()))

	svc.switchableTraceExp.Swap(recorder)
	failSpan(t)
	require.NoError(t, svc.Hub().Flush(context.Background()))
	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))
	assert.Empty(t, recorder.GetSpans(), "nothing is sent at level off")

	require.NoError(t, svc.ApplyConfig(context.Background(), Config{
		UserLevel:    privacy.LevelAll,
		Traces:       true,
		OTLPEndpoint: "localhost:4318",
	}))
	assert.Equal(t, privacy.LevelAll, svc.Hub().Level())
	assert.True(t, svc.TraceExportFilter()(otel.GetTracerProvider()))
}
