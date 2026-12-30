package networker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{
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
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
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
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	lookup.during = func() { assert.NoError(t, c.CloseSessionsOf("p", "c")) }
	c.resourceClient = lookup

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorContains(t, err, "points at another cluster")
	require.Empty(t, provider.closed, "it was not started")
	require.Zero(t, c.CountSessions("p", "c"))
}

type refusingClose struct{ closingProvider }

func (p *refusingClose) ClosePortForwardSession(*sdktypes.PluginContext, string) (*networker.PortForwardSession, error) {
	return nil, errors.New("still open")
}

func TestAForwardThatDidNotCloseIsSaidAndKept(t *testing.T) {
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": &refusingClose{}}, sessionIndex: map[string]sessionIndex{
		"one": {pluginID: "p", connectionID: "c"},
	}}
	require.ErrorContains(t, c.CloseSessionsOf("p", "c"), "The provider could not complete the operation.")
	require.Equal(t, 1, c.CountSessions("p", "c"))
}

// A forward that is asked for while its plugin ends, as in an automatic update, would end with it: it is refused before the plugin hears of it.
func TestAForwardIsNotStartedWhileItsPluginEnds(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() { t.Error("the plugin was asked") }}
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	ending := errors.New("it is ending")
	c.SetEnds(func(plugin, connection string) error {
		assert.Equal(t, [2]string{"p", "c"}, [2]string{plugin, connection})
		return ending
	}, func() {})

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorIs(t, err, ending)
	require.Zero(t, c.CountSessions("p", ""))
}

type failingStart struct{ overtaken }

func (p *failingStart) StartPortForwardSession(*sdktypes.PluginContext, networker.PortForwardSessionOptions) (*networker.PortForwardSession, error) {
	p.during()
	return nil, errors.New("no such pod")
}

// An end of the plugin would cut off a forward that is being made: it counts from the start, once, and its failure is told.
func TestAForwardThatIsBeingMadeIsCounted(t *testing.T) {
	for name, starts := range map[string]bool{"it starts": true, "it does not": false} {
		t.Run(name, func(t *testing.T) {
			c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, sessionIndex: map[string]sessionIndex{}}
			making, told := 0, -1
			c.SetEnds(func(string, string) error { return nil }, func() { told = c.CountSessions("p", "") })
			made := overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() { making = c.CountSessions("p", "c") }}
			c.clients = map[string]Provider{"p": &made}
			after := 1
			if !starts {
				c.clients["p"], after = &failingStart{made}, 0
			}

			_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

			require.Equal(t, starts, err == nil)
			require.Equal(t, 1, making)
			require.Equal(t, after, told)
			require.Equal(t, after, c.CountSessions("", ""))
		})
	}
}

// The host asks the cluster for the pod before the plugin makes the forward. On a slow cluster that is what takes long, and it counts as well.
func TestAForwardCountsWhileItsPodIsLookedUp(t *testing.T) {
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": &emptyStart{}}, sessionIndex: map[string]sessionIndex{}}
	looking, told := 0, -1
	c.SetEnds(func(string, string) error { return nil }, func() { told = c.CountSessions("p", "") })
	gone := errors.New("no such pod")
	c.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
		looking = c.CountSessions("p", "c")
		return ctx, gone
	}, nil)

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{
		Connection: networker.PortForwardResourceConnection{Reference: &resourcev2.ResourceReference{}, Route: &resourcev2.AccessRoute{Connection: "c"}},
	})

	require.ErrorIs(t, err, gone)
	require.Equal(t, 1, looking)
	require.Zero(t, told)
}

type emptyStart struct{ closingProvider }

func (*emptyStart) StartPortForwardSession(*sdktypes.PluginContext, networker.PortForwardSessionOptions) (*networker.PortForwardSession, error) {
	return nil, nil // What a faulty plugin answers.
}

func TestAForwardThatThePluginAnsweredWithNothingIsAFailure(t *testing.T) {
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": &emptyStart{}}, sessionIndex: map[string]sessionIndex{}}

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorContains(t, err, "The plugin did not say which port forward it started.")
	require.Zero(t, c.CountSessions("p", ""))
}

// Nothing ends a start that hangs in the plugin, and no list shows it. It stops counting, so that it holds no update for ever and no question
// speaks of it. It counts again once it runs.
func TestAForwardWhoseStartHangsCountsForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := make(chan struct{})
		provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() { <-answer }}
		c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
		var told atomic.Int32
		c.SetEnds(func(string, string) error { return nil }, func() { told.Add(1) })
		started := make(chan error)
		go func() {
			_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})
			started <- err
		}()

		time.Sleep(makingCounts - time.Second)
		synctest.Wait()
		require.Equal(t, 1, c.CountSessions("p", ""))
		require.Zero(t, told.Load())
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Zero(t, c.CountSessions("p", ""))
		require.EqualValues(t, 1, told.Load(), "what waits for it goes on")

		close(answer)
		require.NoError(t, <-started)
		require.Equal(t, 1, c.CountSessions("p", ""))
		_, err := c.ClosePortForwardSession("late", 0)
		require.NoError(t, err)
		time.Sleep(2 * endCheck) // Nothing watches for its end any more.
	})
}

// What waits for the forwards of a plugin to end is told of an end, once the forward is no longer counted.
func TestTheEndOfAForwardIsTold(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: func() {}}
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	var counted []int
	c.SetEnds(func(string, string) error { return nil }, func() { counted = append(counted, c.CountSessions("p", "")) })
	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})
	require.NoError(t, err)

	_, err = c.ClosePortForwardSession("late", 0)

	require.NoError(t, err)
	require.NotEmpty(t, counted)
	require.Zero(t, counted[len(counted)-1])
}

type listedAccount struct{}

func (listedAccount) GetConnection(context.Context, string, string) (sdktypes.Connection, error) {
	return sdktypes.Connection{ID: "c", Labels: map[string]any{"connection.kind": "cloud-account"}}, nil
}

// A forward that a move overtook says what its connection reaches in the host's word for it.
func TestAForwardOfAnAccountOvertakenByAMoveSaysSo(t *testing.T) {
	provider := &overtaken{closingProvider: closingProvider{Provider: nil, closed: nil}, during: nil}
	c := &controller{logger: logging.NewNop(), gate: writegate.New(), resourceClient: listedAccount{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	provider.during = func() { assert.NoError(t, c.CloseSessionsOf("p", "c")) }

	_, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{})

	require.ErrorContains(t, err, "This connection now points at another account.")
}
