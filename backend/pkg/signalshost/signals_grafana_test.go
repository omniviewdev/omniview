package signalshost

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	signalsdesktop "github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
)

func TestABindingToGrafanaCanBeNamedAndAsked(t *testing.T) {
	// Nothing lists a connection of the built-in, so a lookup among the resources would fail it.
	names := ConnectionNames(nil, nil, func(string) (string, error) { return "Grafana", nil })

	plugin, connection, err := names(context.Background(), "grafana", "default")

	require.NoError(t, err)
	assert.Equal(t, "Grafana", plugin)
	assert.Equal(t, "Grafana", connection)
}

func TestTheSignalProvidersAreNamedWithTheirFixedConnections(t *testing.T) {
	list := signalProviders(func() ([]string, error) { return []string{"alpha", "grafana"}, nil },
		func(id string) (string, error) { return "The " + id, nil })

	providers, err := list()

	require.NoError(t, err)
	assert.Equal(t, []signalsdesktop.ProviderAnswer{
		{PluginID: "alpha", Name: "The alpha", Connections: []signalsdesktop.FixedConnection{}},
		{PluginID: "grafana", Name: "The grafana", Connections: []signalsdesktop.FixedConnection{{ID: "default", Name: "Grafana"}}},
	}, providers)
}
