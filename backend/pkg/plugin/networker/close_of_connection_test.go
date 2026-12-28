package networker

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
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
	require.NoError(t, c.CloseSessionsOf("p", "c"))
	require.ElementsMatch(t, []string{"one", "two"}, provider.closed)
	require.Zero(t, c.CountSessions("p", "c"))
	require.Equal(t, 1, c.CountSessions("p", "d"))
	require.Equal(t, 1, c.CountSessions("p", ""), "those of the plugin on every connection")
	require.Zero(t, c.CountSessions("another", ""))
}

type overtaken struct {
	closingProvider
	during func()
}

func (p *overtaken) StartPortForwardSession(*sdktypes.PluginContext, networker.PortForwardSessionOptions) (*networker.PortForwardSession, error) {
	p.during()
	return &networker.PortForwardSession{ID: "late"}, nil
}

// A forward that was being made when its connection was found to reach another system forwards to the old address: it is closed, and not kept.
func TestAForwardOvertakenByAMoveIsNotKept(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: nil}
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	provider.during = func() { assert.NoError(t, c.CloseSessionsOf("p", "c")) }

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorContains(t, err, "points at another cluster")
	require.Equal(t, []string{"late"}, provider.closed)
	require.Zero(t, c.CountSessions("p", "c"))
}

type movingLookup struct {
	listed
	during func()
}

func (l movingLookup) GetConnection(ctx context.Context, plugin, connection string) (sdktypes.Connection, error) {
	l.during()
	return l.listed.GetConnection(ctx, plugin, connection)
}

// The move may be found while the host still looks the connection up: what is made after that is of the old record.
func TestAForwardWhoseConnectionMovedDuringItsLookupIsNotKept(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() {}}
	lookup := movingLookup{listed: listed{}, during: nil}
	c := &controller{logger: logging.NewNop(), clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	lookup.during = func() { assert.NoError(t, c.CloseSessionsOf("p", "c")) }
	c.resourceClient = lookup

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorContains(t, err, "points at another cluster")
	require.Zero(t, c.CountSessions("p", "c"))
}

type refusingClose struct{ closingProvider }

func (p *refusingClose) ClosePortForwardSession(*sdktypes.PluginContext, string) (*networker.PortForwardSession, error) {
	return nil, errors.New("still open")
}

func TestAForwardThatDidNotCloseIsSaidAndKept(t *testing.T) {
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": &refusingClose{}}, sessionIndex: map[string]sessionIndex{
		"one": {pluginID: "p", connectionID: "c"},
	}}
	require.ErrorContains(t, c.CloseSessionsOf("p", "c"), "The provider could not complete the operation.")
	require.Equal(t, 1, c.CountSessions("p", "c"))
}

// A forward that the plugin made while an end of the plugin was let through, as an automatic update, would end with it: it is closed, and not kept.
func TestAForwardMadeWhileItsPluginEndsIsNotKept(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: nil}
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	ending := errors.New("it is ending")
	var refusal error
	c.SetEnds(func(plugin, connection string) error {
		assert.Equal(t, [2]string{"p", "c"}, [2]string{plugin, connection})
		return refusal
	}, func() {})
	provider.during = func() { refusal = ending }

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorIs(t, err, ending)
	require.Equal(t, []string{"late"}, provider.closed)
	require.Zero(t, c.CountSessions("p", ""))
}

// What waits for the forwards of a plugin to end is told of an end, once the forward is no longer counted.
func TestTheEndOfAForwardIsTold(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() {}}
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	var counted []int
	c.SetEnds(func(string, string) error { return nil }, func() { counted = append(counted, c.CountSessions("p", "")) })
	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})
	require.NoError(t, err)

	_, err = c.ClosePortForwardSession("late", 0)

	require.NoError(t, err)
	require.NotEmpty(t, counted)
	require.Zero(t, counted[len(counted)-1])
}
