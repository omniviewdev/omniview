package exec

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// A shell that is over because its connection now reaches another system says so on its screen, after its own output.
func TestAShellOfAMovedConnectionSaysWhyItIsOver(t *testing.T) {
	words := ""
	c := &controller{moved: func(string, string) string { return words }}
	s := &resourceShell{plugin: "plugin"}
	require.Equal(t, shellRead([]byte("$ "), shellDetached), c.toldMoved(s, shellRead([]byte("$ "), shellDetached)))

	words = "North now points at another cluster."
	require.Equal(t, shellRead([]byte("$ \r\nNorth now points at another cluster.\r\n"), shellEnded), c.toldMoved(s, shellRead([]byte("$ "), shellDetached)))
}

// The shells of a moved connection are ended with it, and say why also when a person has answered the move by the time their window reads.
func TestCloseSessionsOfAMovedConnectionEndsItsResourceShells(t *testing.T) {
	s := newShellTest(t)
	a := s.launch()
	words := "North now points at another cluster."
	s.ctrl.SetMovedConnections(func(string, string) string { return words })

	s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection)

	// The person answers before the window reads.
	words = ""
	require.Len(t, s.p.closes, 1, "its process is closed with the plugin")
	require.Error(t, s.w.WriteResourceShell(s.ctx, s.id, a.Attachment, []byte("ls\n")))
	frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
	require.NoError(t, err)
	require.Equal(t, shellEnded, frame.State)
	require.Contains(t, string(frame.Data), "North now points at another cluster.")
}

// A shell that is being made when its connection is found to reach another system is ended with its process, and not handed out.
func TestAShellOvertakenByAMoveIsNotHandedOut(t *testing.T) {
	s := newShellTest(t)
	s.p.attachHook = func(*sdkexec.Session) { s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection) }

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	require.Error(t, err)
	require.Nil(t, attachment)
	require.Len(t, s.p.closes, 1, "the process that was made is closed with the plugin")
	require.Zero(t, s.ctrl.CountSessions(fixturePlugin, fixtureConnection))
}

// The same when the move is found before the host has a record of the shell, so that the end of the connection's shells finds none to end.
func TestAShellAdmittedBeforeAMoveIsNotStartedAfterIt(t *testing.T) {
	s := newShellTest(t)
	admit := s.ctrl.referenceAdmitter
	s.ctrl.SetReferenceAdmitter(func(ctx context.Context, operation, plugin string, route resourcev2.AccessRoute, ref resourcev2.ResourceReference) (context.Context, error) {
		s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection)
		return admit(ctx, operation, plugin, route, ref)
	})

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	requireSessionNotFound(t, err)
	require.Nil(t, attachment)
	require.Empty(t, s.p.session.ID, "no process was asked for")
	require.Zero(t, s.ctrl.CountSessions(fixturePlugin, fixtureConnection))

	s.ctrl.SetReferenceAdmitter(admit)
	s.launch() // the next one, which is admitted after the move was dealt with, starts
}

// A connection whose move waits for a person gets no new shell, also in the time between the end of its shells and its stop.
func TestAConnectionWhoseMoveWaitsGetsNoShell(t *testing.T) {
	s := newShellTest(t)
	words := "North now points at another cluster."
	s.ctrl.SetMovedConnections(func(string, string) string { return words })
	s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection)

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.ErrorContains(t, err, words)
	require.Nil(t, attachment)
	require.Empty(t, s.p.session.ID, "no process was asked for")

	s.permitted = false
	_, err = s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
	require.ErrorContains(t, err, `"code":"FORBIDDEN"`)
	require.NotContains(t, err.Error(), "North", "a caller that may not open a shell is told nothing of the connection")
	s.permitted = true

	words = "" // the person answered
	s.launch()
}

// A shell that is ready when an end of its plugin was let through, as an automatic update, would end with it: it is refused, and closed.
func TestAShellThatIsReadyWhileItsPluginEndsIsNotHandedOut(t *testing.T) {
	s := newShellTest(t)
	ending := resourcev2.NewError("ENDING", "It is ending.")
	var refusal error
	s.ctrl.SetEnds(func(plugin, connection string) error {
		require.Equal(t, [2]string{fixturePlugin, fixtureConnection}, [2]string{plugin, connection})
		return refusal
	}, func() {})
	s.p.attachHook = func(*sdkexec.Session) { refusal = ending }

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	require.ErrorIs(t, err, ending)
	require.Nil(t, attachment)
	require.Len(t, s.p.closes, 1, "the process that was made is closed with the plugin")
	require.Zero(t, s.ctrl.CountSessions(fixturePlugin, ""))
}

// What waits for the shells of a plugin to end is told when one opens and when it ended, each once it is counted so.
func TestTheStartAndTheEndOfAShellAreTold(t *testing.T) {
	s := newShellTest(t)
	counted := make(chan int, 4)
	s.ctrl.SetEnds(func(string, string) error { return nil }, func() { counted <- s.ctrl.CountSessions(fixturePlugin, "") })
	attachment := s.launch()
	require.Equal(t, 1, <-counted, "what waits says for how many")

	require.NoError(t, s.w.CloseResourceShell(s.ctx, s.id, attachment.Attachment))

	select {
	case left := <-counted:
		require.Zero(t, left)
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}
}
