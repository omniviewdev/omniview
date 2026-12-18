package telemetry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

func TestTheEmbeddedRegistryDeclaresTheHostSpans(t *testing.T) {
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	require.True(t, policy.Declared(registry.SignalSpan, "plugin.load"))
	again, err := hostregistry.Policy()
	require.NoError(t, err)
	require.Same(t, policy, again, "parsed once")
}
