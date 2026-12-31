package resource

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func (m *mortal) lists(ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listed = ids
}

// refresh has the host read the list of the plugin again.
func (m *mortal) refresh() {
	m.t.Helper()
	_, err := m.ctrl.LoadConnections(testInvocationContext(), comebackPlugin)
	require.NoError(m.t, err)
}

// refused is a person's Connect whose login is refused.
func (m *mortal) refused(id string) {
	m.t.Helper()
	m.answers(refusesLogin)
	_, err := m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, id)
	require.Error(m.t, err)
	m.took()
}

// inThePause has the connection on, and its plugin back after a second death: the host waits before it starts it.
func (m *mortal) inThePause() {
	m.t.Helper()
	m.connect("on")
	for range 2 {
		m.dies()
		synctest.Wait()
	}
	m.took()
}

// A connection that is owed a start gets none of the host's once a person ended it, or its login is refused: whatever happened between the
// time it was noted and the start.
func TestTheHostStartsNothingThatItMayNotStartAnyMore(t *testing.T) {
	disconnects := func(m *mortal) {
		_, err := m.wrap.DisconnectConnection(testInvocationContext(), comebackPlugin, "on", false)
		require.NoError(m.t, err)
	}
	check := func(m *mortal, status types.ConnectionStatusCode) {
		m.ctrl.healthObserveCheck(comebackPlugin, "on", m.ctrl.healthEntryOf(comebackPlugin, "on"), types.ConnectionStatus{Status: status}, nil)
	}
	for name, test := range map[string]struct {
		run  func(*mortal)
		asks types.ConnectionStatusCode // What a page is told then. Empty: the connection is not listed.
	}{
		"refused in the pause": {func(m *mortal) {
			m.inThePause()
			m.answers(refusesLogin)
			_, err := m.ctrl.StartConnection(testInvocationContext(), comebackPlugin, "on")
			require.Error(m.t, err)
			m.took()
		}, types.ConnectionStatusUnauthorized},
		"refused in the pause, then a death": {func(m *mortal) {
			m.inThePause()
			m.answers(refusesLogin)
			_, err := m.ctrl.StartConnection(testInvocationContext(), comebackPlugin, "on")
			require.Error(m.t, err)
			m.took()
			m.dies()
			require.Equal(m.t, types.ConnectionStatusUnauthorized, m.pageAsks("on"), "at once")
		}, types.ConnectionStatusUnauthorized},
		"one check is refused, then a death": {func(m *mortal) {
			m.connect("on")
			check(m, types.ConnectionStatusUnauthorized)
			m.dies()
		}, types.ConnectionStatusUnauthorized},
		"one check is refused, then a reload": {func(m *mortal) {
			m.connect("on")
			check(m, types.ConnectionStatusUnauthorized)
			m.reloads()
		}, types.ConnectionStatusUnauthorized},
		"refused as the plugin dies": {func(m *mortal) {
			m.connect("on")
			var first bool
			m.answers(func(context.Context, string) error {
				if !first {
					first = true
					go m.ctrl.PluginGone(comebackPlugin, true)
					return resourcev2.NewError(unauthorizedCode, "")
				}
				return errors.New("started again")
			})
			m.dies()
			synctest.Wait()
			m.took()
			require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
			m.load()
		}, types.ConnectionStatusUnauthorized},
		"disconnected in the pause": {func(m *mortal) {
			m.inThePause()
			disconnects(m)
		}, types.ConnectionStatusDisconnected},
		"disconnected in the pause, connected and ended, then a death": {func(m *mortal) {
			m.inThePause()
			disconnects(m)
			m.ctrl.ReleaseConnection(comebackPlugin, "on")
			m.dies()
		}, types.ConnectionStatusDisconnected},
		"turned off in the pause, and on a day later": {func(m *mortal) {
			m.inThePause()
			m.ctrl.PluginTurnedOff(comebackPlugin)
			require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
			time.Sleep(24 * time.Hour)
			synctest.Wait()
			require.Empty(m.t, m.took())
			m.load()
		}, types.ConnectionStatusDisconnected},
		"turned off in the pause, and on at once": {func(m *mortal) {
			m.inThePause()
			m.ctrl.PluginTurnedOff(comebackPlugin)
			require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
			m.load()
			require.Equal(m.t, types.ConnectionStatusDisconnected, m.pageAsks("on"), "nothing is on its way")
		}, types.ConnectionStatusDisconnected},
		"gone from the list in the pause": {func(m *mortal) {
			m.inThePause()
			m.lists("other")
			m.refresh()
		}, ""},
		"the app quits in the pause": {func(m *mortal) {
			m.inThePause()
			m.ctrl.backgroundWork.close()
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on", "other")
				test.run(m)
				time.Sleep(time.Hour)
				synctest.Wait()
				require.Empty(t, m.took())
				if test.asks != "" {
					require.Equal(t, test.asks, m.pageAsks("on"))
				}
			})
		})
	}
}

// Pages start what they find disconnected: a refusal is forgotten by nothing but a person, or another login.
func TestARefusalStaysUnderItsConnectionUntilAPersonConnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on", "other")
		m.refused("on")
		for name, away := range map[string]func(){
			"the list is empty once": func() { m.lists(); m.refresh(); m.lists("on", "other"); m.refresh() },
			"it is not in the list":  func() { m.lists("other"); m.refresh(); m.lists("on", "other"); m.refresh() },
			"away through a death":   func() { m.lists("other"); m.dies(); synctest.Wait(); m.lists("on", "other"); m.refresh() },
			"dead with an empty list": func() {
				m.lists()
				m.refresh()
				m.dies()
				synctest.Wait()
				m.lists("on", "other")
				m.refresh()
			},
		} {
			away()
			require.Equal(t, types.ConnectionStatusUnauthorized, m.pageAsks("on"), name)
			require.Equal(t, unauthorizedCode, m.state("on").ReadinessError.Code, name)
		}
		require.Empty(t, m.took())

		m.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, err := m.ctrl.StartConnection(invocation.ForAgent("session").Context(context.Background()), comebackPlugin, "on")
		require.Error(t, err)
		require.Empty(t, m.took(), "nor by an agent")

		m.answers(nil)
		m.connect("on")
		m.lists("other")
		m.refresh()
		m.lists("on", "other")
		m.refresh()
		require.Nil(t, m.ctrl.LoginRefused(comebackPlugin, "on"), "a good login ends it")
	})
}

// The pause after a failed start is one for all that nobody pressed for, and a press goes past it.
func TestAStartThatFailedIsMadeAgainByItselfOnlyAfterAGrowingPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		silent := func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "") }
		m.answers(silent)
		byItself := func() []string {
			_, err := m.ctrl.startByItself(t.Context(), comebackPlugin, "on")
			require.Error(t, err)
			return m.took()
		}
		require.Equal(t, []string{"on"}, byItself())
		grows := func() {
			for _, pause := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
				time.Sleep(pause - time.Nanosecond)
				require.Empty(t, byItself(), "before %s", pause)
				time.Sleep(time.Nanosecond)
				require.Equal(t, []string{"on"}, byItself(), "after %s", pause)
			}
		}
		grows()

		m.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, err := m.ctrl.StartConnection(invocation.ForAgent("session").Context(t.Context()), comebackPlugin, "on")
		require.Error(t, err)
		require.Equal(t, []string{"on"}, m.took(), "an agent waits for no pause")
		time.Sleep(startPauseFirst)
		require.Empty(t, byItself(), "and does not set it back")

		_, err = m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, "on")
		require.Error(t, err)
		require.Equal(t, []string{"on"}, m.took(), "a press waits for no pause")
		grows()

		m.answers(nil)
		m.connect("on")
		_, err = m.ctrl.StopConnection(testInvocationContext(), comebackPlugin, "on")
		require.NoError(t, err)
		_, err = m.ctrl.startByItself(t.Context(), comebackPlugin, "on")
		require.NoError(t, err, "nothing failed since")
	})
}

// A login that waits for a person in a browser gets no second one beside it.
func TestNoStartIsMadeByItselfWhileALoginIsNotDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.answers(func(context.Context, string) error { return resourcev2.NewError(applyConflictCode, "") })
		_, err := m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, "on")
		require.Error(t, err)
		require.Equal(t, []string{"on"}, m.took())

		time.Sleep(time.Hour)
		_, err = m.ctrl.startByItself(t.Context(), comebackPlugin, "on")
		require.Equal(t, applyConflictCode, apperror.ForResource(err, "").Code)
		require.Empty(t, m.took())
	})
}

// An agent can ask in a loop: after a start that ended in a login or during one it starts nothing until a person has pressed, also once the
// plugin died. Any other failure it may try again, without a pause.
func TestAnAgentOpensNoLoginAfterOneThatCameToNothing(t *testing.T) {
	for name, test := range map[string]struct {
		start  func(context.Context, string) error
		starts int
	}{
		"refused":         {refusesLogin, 1},
		"not done":        {func(context.Context, string) error { return resourcev2.NewError(applyConflictCode, "") }, 1},
		"a silent server": {func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "") }, 6},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on")
				m.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
				m.answers(test.start)
				for turn := range 6 {
					ctx, cancel := context.WithTimeout(invocation.ForAgent("session").Context(t.Context()), time.Minute)
					_, err := m.ctrl.StartConnection(ctx, comebackPlugin, "on")
					cancel()
					require.Error(t, err)
					if test.starts == 1 {
						require.Equal(t, unauthorizedCode, apperror.ForResource(err, "").Code, "what the agent is to tell the person")
					}
					if turn == 2 {
						m.dies()
						synctest.Wait()
					}
				}
				require.Len(t, m.took(), test.starts)

				m.answers(nil)
				m.connect("on")
				require.Equal(t, types.ConnectionStatusConnected, m.pageAsks("on"), "a press goes past it")
			})
		})
	}
}

// takes is a start that is done after a while.
func takes(while time.Duration) func(context.Context, string) error {
	return func(ctx context.Context, _ string) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(while):
			return nil
		}
	}
}

func (m *mortal) toldNoFailure() {
	m.t.Helper()
	for _, event := range m.told.EventsWithKey(EventConnectionStatus) {
		said, ok := event.Data[0].(ConnectionStatusPayload)
		require.True(m.t, ok)
		require.NotEqual(m.t, string(types.ConnectionStatusFailed), said.Status)
	}
}

// agents lets the agents of a test call.
func (m *mortal) agents() {
	m.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
}

// The end of an agent's call says nothing of the connection: the start goes on by itself, and the next call joins it.
func TestTheEndOfAnAgentsCallEndsNoStartAndFailsNoConnection(t *testing.T) {
	for name, test := range map[string]struct {
		up    bool
		takes time.Duration
	}{
		"a connection that is up":            {up: true, takes: 3 * time.Second},
		"one that is off":                    {up: false, takes: 3 * time.Second},
		"a login that waits for a long time": {up: false, takes: 9 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on")
				m.agents()
				if test.up {
					m.connect("on")
				}
				m.answers(takes(test.takes))
				for range 2 {
					call, over := context.WithTimeout(invocation.ForAgent("session").Context(context.Background()), time.Second)
					_, err := m.ctrl.StartConnection(call, comebackPlugin, "on")
					over()
					require.Equal(t, "TIMEOUT", apperror.ForResource(err, "").Code)
				}
				require.Equal(t, []string{"on"}, m.took(), "the second call joined the first")
				if test.up {
					require.Equal(t, types.ConnectionStatusConnected, m.state("on").Readiness)
					require.NotNil(t, m.ctrl.healthEntryOf(comebackPlugin, "on"), "it is watched still")
				} else {
					require.Equal(t, types.ConnectionStatusPending, m.state("on").Readiness, "every window sees that it is started")
				}
				time.Sleep(test.takes)
				synctest.Wait()

				m.toldNoFailure()
				require.Equal(t, types.ConnectionStatusConnected, m.state("on").Readiness)
				require.NoError(t, m.ctrl.onlyByPerson(comebackPlugin, "on"))
				require.Empty(t, m.took())
			})
		})
	}
}

// A person takes back what an agent started. A press of theirs that waits as the plugin ends is told as under way still.
func TestAPersonEndsAnAgentsStartAndKeepsTheirOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.agents()
		m.answers(func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() })
		go func() {
			_, _ = m.ctrl.StartConnection(invocation.ForAgent("session").Context(context.Background()), comebackPlugin, "on")
		}()
		synctest.Wait()
		require.NoError(t, m.wrap.CancelConnection(testInvocationContext(), comebackPlugin, "on"))
		synctest.Wait()
		require.True(t, m.state("on").Held)
		require.False(t, m.ctrl.StartRuns(comebackPlugin, "on"))

		m.ctrl.ReleaseConnection(comebackPlugin, "on")
		done := m.ctrl.ExpectStart(comebackPlugin, "on")
		m.ctrl.PluginGone(comebackPlugin, true)
		require.True(t, m.ctrl.FirstStartRuns(comebackPlugin, "on"))
		done()
		require.False(t, m.ctrl.FirstStartRuns(comebackPlugin, "on"))
	})
}

// A refused login is kept through a stop of its plugin, and not for the plugin that is installed after it under its id.
func TestAnUninstallForgetsARefusedLogin(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := lockScopeProvider("route")
	provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError(unauthorizedCode, "")
	}
	registerMockPlugin(ctrl, "p1", provider)
	_, err := ctrl.LoadConnections(testInvocationContext(), "p1")
	require.NoError(t, err)
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "route")
	require.Error(t, err)

	require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
	require.NotNil(t, ctrl.LoginRefused("p1", "route"), "a stop keeps it")
	require.NoError(t, ctrl.OnPluginUninstalled("p1"))
	require.Nil(t, ctrl.LoginRefused("p1", "route"))
}

// A login that was open when its plugin was uninstalled is not kept for the plugin that is installed after it under its id.
func TestAStartThatEndsAfterAnUninstallKeepsNoRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.loggingIn.Store(true)
		release := make(chan struct{})
		m.answers(func(context.Context, string) error {
			<-release
			return resourcev2.NewError("UNAVAILABLE", "")
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = m.wrap.StartConnection(testInvocationContext(), comebackPlugin, "on")
		}()
		time.Sleep(time.Minute)
		require.Equal(t, []string{"on"}, m.took())

		require.NoError(t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
		require.NoError(t, m.ctrl.OnPluginUninstalled(comebackPlugin))
		close(release)
		<-done

		require.Empty(t, m.ctrl.refusedLogins[comebackPlugin])
	})
}
