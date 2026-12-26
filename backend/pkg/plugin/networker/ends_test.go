package networker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// tunnels is a plugin whose forwards end when a test says so.
type tunnels struct {
	Provider
	mu       sync.Mutex
	started  []networker.PortForwardSessionOptions
	states   map[string]networker.SessionState
	lists    int
	listErr  error
	startErr error
}

func (p *tunnels) StartPortForwardSession(_ *sdktypes.PluginContext, opts networker.PortForwardSessionOptions) (*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startErr != nil {
		return nil, p.startErr
	}
	p.started = append(p.started, opts)
	id := string(rune('a' + len(p.started) - 1))
	p.states[id] = networker.SessionStateActive
	port := opts.LocalPort
	if port == 0 {
		port = 40000
	}
	return &networker.PortForwardSession{ID: id, State: networker.SessionStateActive, LocalPort: port}, nil
}

func (p *tunnels) ListPortForwardSessions(*sdktypes.PluginContext) ([]*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists++
	if p.listErr != nil {
		return nil, p.listErr
	}
	var all []*networker.PortForwardSession
	for id, state := range p.states {
		all = append(all, &networker.PortForwardSession{ID: id, State: state})
	}
	return all, nil
}

func (p *tunnels) GetPortForwardSession(_ *sdktypes.PluginContext, id string) (*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return &networker.PortForwardSession{ID: id, State: p.states[id]}, nil
}

func (p *tunnels) ClosePortForwardSession(_ *sdktypes.PluginContext, id string) (*networker.PortForwardSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.states, id)
	return &networker.PortForwardSession{ID: id, State: networker.SessionStateStopped}, nil
}

func (p *tunnels) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

func (p *tunnels) asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lists
}

type told struct{ event, id, state string }

func watched(t *testing.T) (*controller, *tunnels, func() []told) {
	t.Helper()
	provider := &tunnels{states: map[string]networker.SessionState{}}
	c := &controller{logger: logging.NewNop(), resourceClient: listed{}, clients: map[string]Provider{"p": provider}, sessionIndex: map[string]sessionIndex{}}
	var mu sync.Mutex
	var heard []told
	c.told = func(event string, session *networker.PortForwardSession) {
		mu.Lock()
		defer mu.Unlock()
		if event == PortForwardSessionEnded {
			heard = append(heard, told{event, session.ID, string(session.State)})
		}
	}
	return c, provider, func() []told {
		mu.Lock()
		defer mu.Unlock()
		return heard
	}
}

func start(t *testing.T, c *controller) string {
	t.Helper()
	session, err := c.StartResourcePortForwardingSession(context.Background(), "p", "c", networker.PortForwardSessionOptions{Params: map[string]string{"k": "v"}})
	require.NoError(t, err)
	return session.ID
}

// pass lets one check happen.
func pass() {
	time.Sleep(endCheck)
	synctest.Wait()
}

func TestAForwardThatEndsByItselfIsToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		broken, stopped, runs := start(t, c), start(t, c), start(t, c)
		pass()
		require.Empty(t, heard())
		plugin.set(func() {
			plugin.states[broken] = networker.SessionStateFailed
			plugin.states[stopped] = networker.SessionStateStopped
			plugin.states[runs] = networker.SessionStatePaused
		})
		pass()
		pass()
		require.ElementsMatch(t, []told{{PortForwardSessionEnded, broken, "FAILED"}, {PortForwardSessionEnded, stopped, "STOPPED"}}, heard())
		require.Equal(t, 3, plugin.asked(), "one question for all of a plugin")
		require.Equal(t, 3, c.CountSessions("p", "c"), "an ended forward stays listed until it is closed")
		_, err := c.ClosePortForwardSession(runs)
		require.NoError(t, err)
		pass()
		before := plugin.asked()
		pass()
		require.Equal(t, before, plugin.asked(), "nothing runs, so nothing is asked")
	})
}

func TestAnAnswerThatDoesNotCountIsNoEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		id := start(t, c)
		plugin.set(func() { plugin.listErr = errors.New("busy") })
		pass()
		plugin.set(func() { plugin.listErr = nil; delete(plugin.states, id) })
		pass()
		require.Empty(t, heard(), "its close may be on its way")
		plugin.set(func() { plugin.states[id] = networker.SessionStateActive })
		pass()
		plugin.set(func() { delete(plugin.states, id) })
		pass()
		require.Empty(t, heard())
		pass()
		require.Equal(t, []told{{PortForwardSessionEnded, id, "STOPPED"}}, heard())
		pass()
	})
}

func TestAPluginThatStopsIsNotAskedAndOneThatRunsAgainIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, heard := watched(t)
		start(t, c)
		c.mu.Lock()
		delete(c.clients, "p")
		c.mu.Unlock()
		pass()
		require.Zero(t, plugin.asked())
		c.mu.Lock()
		c.clients["p"] = plugin
		c.mu.Unlock()
		id := start(t, c)
		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed })
		pass()
		require.Contains(t, heard(), told{PortForwardSessionEnded, id, "FAILED"})
		for sessionID := range c.held {
			_, err := c.ClosePortForwardSession(sessionID)
			require.NoError(t, err)
		}
		pass()
	})
}

func TestAnEndedForwardStartsAgainAsItWasStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, plugin, _ := watched(t)
		id := start(t, c)
		_, err := c.RestartPortForwardSession(context.Background(), id)
		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, apperror.TypeResourceConflict, refused.Type, "it still runs")

		plugin.set(func() { plugin.states[id] = networker.SessionStateFailed; plugin.startErr = errors.New("no target") })
		_, err = c.RestartPortForwardSession(context.Background(), id)
		require.ErrorContains(t, err, "no target")
		require.Equal(t, 1, c.CountSessions("p", "c"), "one that did not start again stays")

		plugin.set(func() { plugin.startErr = nil })
		again, err := c.RestartPortForwardSession(context.Background(), id)
		require.NoError(t, err)
		require.NotEqual(t, id, again.ID)
		require.Equal(t, int32(40000), plugin.started[1].LocalPort, "on the port it had")
		require.Equal(t, map[string]string{"k": "v"}, plugin.started[1].Params)
		require.Equal(t, 1, c.CountSessions("p", "c"))
		_, err = c.RestartPortForwardSession(context.Background(), id)
		require.Error(t, err)
		_, err = c.ClosePortForwardSession(again.ID)
		require.NoError(t, err)
		pass()
	})
}
