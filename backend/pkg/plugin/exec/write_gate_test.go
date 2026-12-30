package exec

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// callers are those who can ask for a session: a window, an agent, an automation and a plugin.
func callers() map[string]context.Context {
	return map[string]context.Context{
		"a window":      invocation.NewScope(invocation.KindWindow).Context(context.Background()),
		"an agent":      invocation.ForAgent("session").Context(context.Background()),
		"an automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "installed-plugin", "selected-connection")).Context(context.Background()),
		"a plugin":      invocation.NewScope(invocation.KindPlugin).Context(context.Background()),
	}
}

func TestAProtectedConnectionOpensNoShellOutsideTheApp(t *testing.T) {
	for caller, ctx := range callers() {
		t.Run(caller, func(t *testing.T) {
			ctrl, provider, launcher := nativeSessionController(t)
			port := &writegatetest.Port{Owner: "installed-plugin", Connection: "selected-connection"}
			ctrl.gate.Use(port)
			writegatetest.RequireTold(t, ctrl.OpenNativeSession(ctx, "installed-plugin", "selected-connection", nativeSessionOptions()))
			require.Zero(t, provider.calls)
			require.Zero(t, launcher.calls)
			require.Equal(t, []writegate.Ask{{Owner: "installed-plugin", Connection: "selected-connection", Effect: writegate.Session}}, port.Asked())
		})
	}
}

func TestAProtectedConnectionOpensNoResourceShell(t *testing.T) {
	s := newShellTest(t)
	port := &writegatetest.Port{Owner: fixturePlugin, Connection: fixtureConnection}
	s.ctrl.gate.Use(port)
	_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
	writegatetest.RequireTold(t, err)
	require.Empty(t, s.p.session.ID, "a process was started")
	require.Empty(t, s.p.closes, "a process that was never asked for was closed")
	require.Empty(t, s.ctrl.resourceShells)
	require.Len(t, port.Asked(), 1)
}

func TestAControllerWithoutAGateOpensNothing(t *testing.T) {
	ctrl, provider, launcher := nativeSessionController(t)
	ctrl.SetWriteGate(nil)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(ctrl.OpenNativeSession(t.Context(), "installed-plugin", "selected-connection", nativeSessionOptions())))
	require.Zero(t, provider.calls)
	require.Zero(t, launcher.calls)

	s := newShellTest(t)
	s.ctrl.SetWriteGate(nil)
	_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	require.Empty(t, s.p.session.ID, "a process was started")
}

// The caller gives up while the gate is asked: no shell is opened that nobody waits for.
func TestAShellGivenUpWhileTheGateIsAskedIsNotOpened(t *testing.T) {
	t.Run("outside the app", func(t *testing.T) {
		ctrl, provider, launcher := nativeSessionController(t)
		ctx, cancel := context.WithCancel(t.Context())
		ctrl.gate.Use(&writegatetest.Port{During: cancel})
		require.Error(t, ctrl.OpenNativeSession(ctx, "installed-plugin", "selected-connection", nativeSessionOptions()))
		require.Zero(t, provider.calls)
		require.Zero(t, launcher.calls)
	})
	t.Run("of a resource", func(t *testing.T) {
		s := newShellTest(t)
		ctx, cancel := context.WithCancel(s.ctx)
		s.ctrl.gate.Use(&writegatetest.Port{During: cancel})
		_, err := s.w.CreateResourceShell(ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
		require.Error(t, err)
		require.Empty(t, s.p.session.ID)
		require.Empty(t, s.p.closes)
	})
}

// The connection reaches another system by the time the gate has answered: no shell is started on what is there now.
func TestAShellWhoseConnectionMovedWhileTheGateWasAskedIsNotOpened(t *testing.T) {
	t.Run("outside the app", func(t *testing.T) {
		ctrl, provider, launcher := nativeSessionController(t)
		ctrl.gate.Use(&writegatetest.Port{During: func() { ctrl.CloseSessionsOf("installed-plugin", "selected-connection") }})
		err := ctrl.OpenNativeSession(t.Context(), "installed-plugin", "selected-connection", nativeSessionOptions())
		require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
		require.ErrorContains(t, err, "This connection now points at another cluster.")
		require.Zero(t, provider.calls)
		require.Zero(t, launcher.calls)
	})
	t.Run("of a resource", func(t *testing.T) {
		s := newShellTest(t)
		s.ctrl.gate.Use(&writegatetest.Port{During: func() { s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection) }})
		_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
		require.Error(t, err)
		require.Empty(t, s.p.session.ID, "a process was started")
		require.Empty(t, s.p.closes)
	})
}

// A plugin can take its time to plan a shell, which nothing can call back once it is open.
func TestAShellOutsideTheAppIsNotOpenedOnAConnectionThatMovedWhileItWasPlanned(t *testing.T) {
	ctrl, provider, launcher := nativeSessionController(t)
	provider.during = func() { ctrl.CloseSessionsOf("installed-plugin", "selected-connection") }
	require.Error(t, ctrl.OpenNativeSession(t.Context(), "installed-plugin", "selected-connection", nativeSessionOptions()))
	require.Equal(t, 1, provider.calls)
	require.Zero(t, launcher.calls)
}

// The page of a shell can be left while the gate is asked: its row is gone, or it may no longer open a shell there.
func TestAShellWhoseRowIsGoneOnceTheGateAnswersIsNotOpened(t *testing.T) {
	s := newShellTest(t)
	s.ctrl.gate.Use(&writegatetest.Port{During: func() { s.r.rootCurrent = false }})
	_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
	require.Error(t, err)
	require.Empty(t, s.p.session.ID, "a process was started")
	require.Empty(t, s.p.closes)
}

// A connection that waits for a person because it reaches another system opens no shell, inside the app or outside.
func TestAMovedConnectionOpensNoShellOutsideTheApp(t *testing.T) {
	ctrl, provider, launcher := nativeSessionController(t)
	ctrl.SetMovedConnections(func(string, string) string { return "North now points at another cluster." })
	err := ctrl.OpenNativeSession(t.Context(), "installed-plugin", "selected-connection", nativeSessionOptions())
	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.ErrorContains(t, err, "North now points at another cluster.")
	require.Zero(t, provider.calls)
	require.Zero(t, launcher.calls)
}

// The host notes a move first, and closes the sessions of the connection afterwards, from a goroutine of its own.
func TestAShellOutsideTheAppIsNotOpenedOnAConnectionKnownToHaveMovedBeforeItsShellsAreClosed(t *testing.T) {
	ctrl, _, launcher := nativeSessionController(t)
	words := ""
	ctrl.SetMovedConnections(func(string, string) string { return words })
	ctrl.gate.Use(&writegatetest.Port{During: func() { words = "North now points at another cluster." }})
	err := ctrl.OpenNativeSession(t.Context(), "installed-plugin", "selected-connection", nativeSessionOptions())
	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.ErrorContains(t, err, "North now points at another cluster.")
	require.Zero(t, launcher.calls)
}

func TestAShellRefusedForAMoveSaysSo(t *testing.T) {
	const words = "North now points at another cluster."
	open := func(t *testing.T, s *shellTest) {
		t.Helper()
		_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
		require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err), "%v", err)
		require.ErrorContains(t, err, words)
		require.Empty(t, s.p.session.ID, "a process was started")
	}
	t.Run("while the gate is asked", func(t *testing.T) {
		s := newShellTest(t)
		moved := ""
		s.ctrl.SetMovedConnections(func(string, string) string { return moved })
		s.ctrl.gate.Use(&writegatetest.Port{During: func() {
			moved = words
			s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection)
			moved = "" // A person has answered it already.
		}})
		open(t, s)
	})
	t.Run("before the shell is reserved", func(t *testing.T) {
		s := newShellTest(t)
		asked := 0
		s.ctrl.SetMovedConnections(func(string, string) string {
			if asked++; asked == 1 {
				s.ctrl.mu.Lock()
				s.ctrl.closes = map[[2]string]uint64{{fixturePlugin, fixtureConnection}: 1}
				s.ctrl.mu.Unlock()
				return ""
			}
			return words
		})
		open(t, s)
	})
}
