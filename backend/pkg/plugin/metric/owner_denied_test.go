package metric

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Owner authority is held to by every kind but the host and its windows, not by an agent alone: a plugin's UI, a plugin and
// an automation are refused a catalog that is not the owner's own, as an agent is.
func TestOnlyTheHostAndItsWindowsAreExemptFromOwnerAuthority(t *testing.T) {
	request := ResourceMetricsCatalogRequest{OwnerPluginID: "plugin-a", OwnerConnectionID: "connection-a", ResourceKey: "pods"}
	own := invocation.Target{Provider: "plugin-a", Connection: "connection-a", ResourceType: "pods"}
	other := invocation.Target{Provider: "plugin-b", Connection: "connection-a", ResourceType: "pods"}
	for _, tc := range []struct {
		kind   invocation.Kind
		exempt bool
	}{
		{invocation.KindHost, true},
		{invocation.KindWindow, true},
		{invocation.KindAgent, false},
		{invocation.KindPluginUI, false},
		{invocation.KindPlugin, false},
		{invocation.KindAutomation, false},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			require.Equal(t, !tc.exempt, ownerDenied(tc.kind, "metric.Query", other, request), "a metric of another plugin")
			require.Equal(t, !tc.exempt, ownerDenied(tc.kind, "resource.Get", own, request), "an operation that is not a metric query")
			require.False(t, ownerDenied(tc.kind, "metric.Query", own, request), "the owner's own metric")
		})
	}
}
