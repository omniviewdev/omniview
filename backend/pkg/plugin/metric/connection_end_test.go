package metric

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// The data sources a person gave a connection were given for the system it reached: they end with it, and no other connection's do.
func TestEndConnectionForgetsItsDataSourcesAndNoOthers(t *testing.T) {
	c, _, _ := finiteTestController(t)
	c.SetMetricStateRoot(appstate.NewTestService(t).RootDir())
	for _, connection := range []string{"moved", "stays"} {
		_, err := c.SaveMetricBinding(context.Background(), sdk.MetricBinding{Signal: "metrics", ResourcePluginID: "kubernetes", ResourceConnectionID: connection})
		require.NoError(t, err)
	}

	require.True(t, c.HasDataSources("kubernetes", "moved"))
	require.False(t, c.HasDataSources("kubernetes", "never"))
	require.NoError(t, c.EndConnection("kubernetes", "moved"))
	require.False(t, c.HasDataSources("kubernetes", "moved"))

	gone, err := c.GetMetricBindings("kubernetes", "moved")
	require.NoError(t, err)
	require.Empty(t, gone)
	kept, err := c.GetMetricBindings("kubernetes", "stays")
	require.NoError(t, err)
	require.Len(t, kept, 1)
}
