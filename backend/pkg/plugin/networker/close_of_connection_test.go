package networker

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

type closingProvider struct {
	Provider
	closed []string
}

func (p *closingProvider) ClosePortForwardSession(_ *sdktypes.PluginContext, id string) (*networker.PortForwardSession, error) {
	p.closed = append(p.closed, id)
	return &networker.PortForwardSession{ID: id}, nil
}

type listed struct{}

func (listed) GetConnection(context.Context, string, string) (sdktypes.Connection, error) {
	return sdktypes.Connection{ID: "c"}, nil
}

func TestTheForwardsOfOneConnectionAreClosed(t *testing.T) {
	provider := &closingProvider{Provider: nil, closed: nil}
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{
		"one":              {pluginID: "p", connectionID: "c"},
		"two":              {pluginID: "p", connectionID: "c"},
		"other connection": {pluginID: "p", connectionID: "d"},
		"other plugin":     {pluginID: "q", connectionID: "c"},
	}}
	c.CloseSessionsOf("p", "c")
	require.ElementsMatch(t, []string{"one", "two"}, provider.closed)
	require.Zero(t, c.CountSessions("p", "c"))
	require.Equal(t, 1, c.CountSessions("p", "d"))
}
