package telemetry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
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
