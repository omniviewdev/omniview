package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
