package telemetry_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

func TestHostMetricBuildCommitStaysLocal(t *testing.T) {
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	const key = "omniview.build.commit"
	_, declared := policy.Attribute(key)
	require.True(t, declared)
	require.False(t, policy.Uploadable(key))
}

func TestTheEmbeddedRegistryDeclaresTheHostSpans(t *testing.T) {
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	require.True(t, policy.Declared(registry.SignalSpan, "plugin.load"))
	again, err := hostregistry.Policy()
	require.NoError(t, err)
	require.Same(t, policy, again, "parsed once")
}

// The upload exporter keeps pyroscope.profile.id on a host span and drops it from a frontend span.
func TestProfileIDSurvivesTheUploadPolicyOnHostSpansOnly(t *testing.T) {
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	const key = "pyroscope.profile.id"
	require.True(t, policy.Uploadable(key))

	mem := tracetest.NewInMemoryExporter()
	exp := privacy.NewPolicyExporter(mem, privacy.ExporterOptions{Policy: policy, Level: privacy.LevelAll, Destination: privacy.DestUpload})
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	tr := tp.Tracer("test")
	for _, name := range []string{"plugin.load", "frontend.startup"} {
		_, span := tr.Start(context.Background(), name)
		span.SetAttributes(attribute.String(key, "0123456789abcdef"))
		span.End()
	}

	got := map[string]bool{}
	for _, s := range mem.GetSpans() {
		for _, kv := range s.Attributes {
			if string(kv.Key) == key {
				require.Equal(t, "0123456789abcdef", kv.Value.AsString())
				got[s.Name] = true
			}
		}
	}
	require.Equal(t, map[string]bool{"plugin.load": true}, got)
}
