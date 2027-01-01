package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// asks is a call of an agent for the connection, which waits for a second. Its right is asked again whenever allowed is.
func (m *mortal) asks(allowed *bool) error {
	call, over := context.WithTimeout(invocation.ForAgent("session").Context(context.Background()), time.Second)
	defer over()
	_, err := m.ctrl.StartConnection(ForAgent(call, func() bool { return *allowed }), comebackPlugin, "on")
	return err
}

func TestAStartOfAnAgentIsHeldToItsRight(t *testing.T) {
	unavailable := func(context.Context, string) error {
		time.Sleep(5 * time.Second)
		return resourcev2.NewError("UNAVAILABLE", "")
	}
	page := func(m *mortal) { _, _ = m.ctrl.StartConnection(testInvocationContext(), comebackPlugin, "on") }
	for name, test := range map[string]struct {
		run    func(m *mortal, allowed *bool)
		starts []string // Made by the plugin once the right was withdrawn.
		ends   types.ConnectionStatusCode
	}{
		"withdrawn while it waits its turn": {func(m *mortal, allowed *bool) {
			m.answers(unavailable)
			go page(m)
			synctest.Wait()
			require.Error(m.t, m.asks(allowed))
			m.took()
			*allowed = false
			m.ctrl.AgentRightsChanged()
			m.answers(nil)
		}, nil, types.ConnectionStatusFailed},
		"withdrawn while it runs": {func(m *mortal, allowed *bool) {
			m.answers(takes(5 * time.Second))
			require.Error(m.t, m.asks(allowed))
			m.took()
			*allowed = false
			m.ctrl.AgentRightsChanged()
			synctest.Wait()
			require.False(m.t, m.ctrl.StartRuns(comebackPlugin, "on"), "at once")
			require.EqualValues(m.t, 1, m.stops.Load(), "the login program of the plugin ends with it")
		}, nil, types.ConnectionStatusDisconnected},
		"withdrawn from one of two": {func(m *mortal, allowed *bool) {
			m.answers(takes(5 * time.Second))
			other := true
			require.Error(m.t, m.asks(allowed))
			require.Error(m.t, m.asks(&other))
			m.took()
			*allowed = false
			m.ctrl.AgentRightsChanged()
		}, nil, types.ConnectionStatusConnected},
		"withdrawn while a page waits for the same start": {func(m *mortal, allowed *bool) {
			m.answers(takes(5 * time.Second))
			require.Error(m.t, m.asks(allowed))
			go page(m)
			synctest.Wait()
			m.took()
			*allowed = false
			m.ctrl.AgentRightsChanged()
			synctest.Wait()
			require.True(m.t, m.ctrl.StartRuns(comebackPlugin, "on"), "it goes on for them")
		}, []string{"on"}, types.ConnectionStatusConnected}, // The page joins the client.
		"another right changed": {func(m *mortal, allowed *bool) {
			m.answers(takes(5 * time.Second))
			require.Error(m.t, m.asks(allowed))
			m.took()
			m.ctrl.AgentRightsChanged()
		}, nil, types.ConnectionStatusConnected},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on")
				m.agents()
				allowed := true
				test.run(m, &allowed)
				time.Sleep(time.Minute)
				synctest.Wait()
				require.Equal(t, test.starts, m.took())
				require.Equal(t, test.ends, m.state("on").Readiness)
				require.False(t, m.state("on").Held)
			})
		})
	}
}

// Nobody waits for the start any more: it has an end all the same, later than a login has.
func TestAStartOfAnAgentThatNeverEndsFailsAfterAWhile(t *testing.T) {
	for name, up := range map[string]bool{"off": false, "up": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on")
				m.agents()
				if up {
					m.connect("on")
				}
				m.answers(func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() })
				allowed := true
				require.Error(t, m.asks(&allowed))
				time.Sleep(agentStartLimit - 2*time.Second)
				synctest.Wait()
				require.True(t, m.ctrl.StartRuns(comebackPlugin, "on"))

				time.Sleep(time.Second)
				synctest.Wait()
				require.False(t, m.ctrl.StartRuns(comebackPlugin, "on"))
				if up {
					require.Equal(t, types.ConnectionStatusConnected, m.state("on").Readiness, "a client that is up is none of it")
					m.toldNoFailure()
					require.Zero(t, m.stops.Load())
					return
				}
				require.EqualValues(t, 1, m.stops.Load(), "the login program of the plugin ends with it")
				require.Equal(t, types.ConnectionStatusFailed, m.state("on").Readiness)
				require.Equal(t, "TIMEOUT", m.state("on").ReadinessError.Code)
				m.answers(nil)
				m.took()
				require.NoError(t, m.asks(&allowed), "it is no login that is not done")
			})
		})
	}
}

// The yes of a person to an action of an agent is no press on Connect.
func TestAStartOfTheHostForAnAgentPassesNoRefusedLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.refused("on")
		m.answers(nil)
		_, err := m.ctrl.StartConnection(ForAgent(invocation.HostContext(t.Context()), func() bool { return true }), comebackPlugin, "on")
		require.Equal(t, unauthorizedCode, apperror.ForResource(err, "").Code)
		require.Empty(t, m.took())
	})
}

// An agent that asks again after its plugin died opens no second login beside the one that a person has not finished. Without a login it may.
func TestAnAgentOpensNoLoginAfterItsPluginDiedDuringOne(t *testing.T) {
	for name, loggingIn := range map[string]bool{"during a login": true, "during another start": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on")
				m.agents()
				m.loggingIn.Store(loggingIn)
				m.answers(takes(9 * time.Minute))
				allowed := true
				require.Error(t, m.asks(&allowed))
				time.Sleep(time.Minute)
				require.Equal(t, []string{"on"}, m.took())
				m.dies()
				synctest.Wait()
				m.loggingIn.Store(false)
				m.answers(nil)

				err := m.asks(&allowed)
				if !loggingIn {
					require.NoError(t, err)
					require.Equal(t, []string{"on"}, m.took())
					return
				}
				require.Error(t, err, "it opened another login")
				require.Equal(t, unauthorizedCode, apperror.ForResource(err, "").Code, "what the agent is to tell the person")
				m.dies()
				synctest.Wait()
				require.Error(t, m.asks(&allowed), "nor after another death")
				require.Empty(t, m.took())
				m.connect("on")
				require.Equal(t, types.ConnectionStatusConnected, m.pageAsks("on"), "a press goes past it")
			})
		})
	}
}

// A login that is over when the plugin dies is none that a second start would repeat.
func TestAnAgentMayStartAgainAfterALoginThatWasDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.agents()
		m.loggingIn.Store(true)
		m.answers(takes(9 * time.Minute))
		allowed := true
		require.Error(t, m.asks(&allowed))
		time.Sleep(time.Minute)
		m.loggingIn.Store(false)
		time.Sleep(time.Minute)
		m.dies()
		synctest.Wait()
		m.took()
		m.answers(nil)
		require.NoError(t, m.asks(&allowed))
	})
}

// Whoever began the login that was open when the plugin died, a press begins the next one: no agent does, and no page.
func TestAPluginThatDiesDuringALoginLeavesTheConnectionToAPress(t *testing.T) {
	press := func(m *mortal) error {
		_, err := m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, "on")
		return err
	}
	page := func(m *mortal) error {
		if code, err := m.wrap.CheckConnection(testInvocationContext(), comebackPlugin, "on"); err != nil || code.Status != types.ConnectionStatusDisconnected {
			return err
		}
		_, err := m.wrap.StartConnection(testInvocationContext(), comebackPlugin, "on")
		return err
	}
	agent := func(m *mortal) error {
		allowed := true
		return m.asks(&allowed)
	}
	unmarked := func(m *mortal) error {
		_, err := m.wrap.StartConnection(testInvocationContext(), comebackPlugin, "on")
		return err
	}
	for first, begin := range map[string]func(*mortal) error{"a press": press, "a page": page, "an agent": agent, "a renewal": nil} {
		for then, again := range map[string]func(*mortal) error{"a page": page, "a page that did not ask": unmarked, "an agent": agent} {
			t.Run(first+", then "+then, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					m := newMortal(t, "on")
					m.agents()
					if begin == nil {
						m.connect("on")
						m.loggingIn.Store(true)
						require.Equal(t, types.ConnectionStatusPending, m.pageAsks("on"))
					} else {
						m.loggingIn.Store(true)
						m.answers(takes(9 * time.Minute))
						go func() { _ = begin(m) }()
						time.Sleep(time.Minute)
						require.Equal(t, []string{"on"}, m.took())
					}
					m.dies()
					m.loggingIn.Store(false)
					m.answers(nil)
					synctest.Wait()
					time.Sleep(time.Minute)

					require.Error(t, again(m))
					require.Empty(t, m.took(), "another login was opened")
					require.NoError(t, press(m))
					require.Equal(t, []string{"on"}, m.took())
					require.NoError(t, agent(m), "it is done")
				})
			})
		}
	}
}

// A failure that stood before the start says nothing of the login that was open when the plugin died. The caller went as it died, so the
// start itself keeps nothing.
func TestALoginThatWasOpenIsKeptOverAnOlderFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		start := func(ctx context.Context) error {
			_, err := m.wrap.StartConnection(ctx, comebackPlugin, "on")
			return err
		}
		m.answers(func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "") })
		require.Error(t, start(testInvocationContext()))
		time.Sleep(time.Hour)
		m.took()
		m.loggingIn.Store(true)
		m.answers(takes(9 * time.Minute))
		caller, leaves := context.WithCancel(testInvocationContext())
		go func() { _ = start(caller) }()
		time.Sleep(time.Minute)
		require.Equal(t, []string{"on"}, m.took())
		m.ctrl.PluginGone(comebackPlugin, true)
		leaves()
		synctest.Wait()
		m.dies()
		m.loggingIn.Store(false)
		m.answers(nil)
		time.Sleep(time.Hour)

		require.Error(t, start(testInvocationContext()))
		require.Empty(t, m.took(), "another login was opened")
	})
}

// A login can open and its plugin die within the first second of a start.
func TestALoginIsKnownSoonAfterItOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		start := func() error {
			_, err := m.wrap.StartConnection(testInvocationContext(), comebackPlugin, "on")
			return err
		}
		m.loggingIn.Store(true)
		m.answers(takes(9 * time.Minute))
		go func() { _ = start() }()
		time.Sleep(500 * time.Millisecond)
		m.took()
		m.dies()
		m.loggingIn.Store(false)
		m.answers(nil)
		synctest.Wait()
		time.Sleep(time.Minute)

		require.Error(t, start())
		require.Empty(t, m.took(), "another login was opened")
	})
}

// The start still has work to do after the plugin answered it, and the login is done then.
func TestALoginIsOverOnceItsStartIsAnswered(t *testing.T) {
	run := runningStart{waits: &atomic.Bool{}, login: &atomic.Bool{}, answered: &atomic.Bool{}}
	run.waits.Store(true)
	run.login.Store(true)
	ctrl := newJoinedController()
	key := connectionCallKey{plugin: "p1", connection: "a"}
	ctrl.runningStarts.Store(key, run)
	require.True(t, ctrl.loginOpen("p1", "a"))
	run.answered.Store(true)
	require.False(t, ctrl.loginOpen("p1", "a"), "also where a late answer of the plugin says that it waits")
	require.False(t, ctrl.startWaitsForLogin("p1", "a"))
}

// unreaped is a process that is dead and not reaped: a login program that it started holds its output open.
type unreaped struct {
	plugintypes.PluginBackend
	m *mortal
}

func (unreaped) Exited() bool    { return false }
func (u unreaped) Healthy() bool { return u.m.alive.Err() == nil }

func TestALoginIsKeptAlsoWhereItHoldsTheDeadPluginsOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.ctrl.pluginsMu.Lock()
		state := m.ctrl.plugins[comebackPlugin]
		state.backend = unreaped{state.backend, m}
		m.ctrl.pluginsMu.Unlock()
		m.loggingIn.Store(true)
		m.answers(takes(9 * time.Minute))
		start := func() error {
			_, err := m.wrap.StartConnection(testInvocationContext(), comebackPlugin, "on")
			return err
		}
		go func() { _ = start() }()
		time.Sleep(time.Minute)
		require.Equal(t, []string{"on"}, m.took())

		m.ends()
		time.Sleep(10 * time.Second) // The host finds a dead process by its probes, after the start has failed.
		m.dies()
		m.loggingIn.Store(false)
		m.answers(nil)
		synctest.Wait()

		require.Error(t, start())
		require.Empty(t, m.took(), "another login was opened")
	})
}
