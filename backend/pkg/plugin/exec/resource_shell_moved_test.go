package exec

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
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

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.ErrorContains(t, err, "This connection now points at another cluster.")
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

// A shell that is asked for while its plugin ends, as in an automatic update, would end with it: it is refused before the plugin hears of it.
func TestAShellIsNotStartedWhileItsPluginEnds(t *testing.T) {
	s := newShellTest(t)
	ending := resourcev2.NewError("ENDING", "It is ending.")
	s.ctrl.SetEnds(func(plugin, connection string) error {
		require.Equal(t, [2]string{fixturePlugin, fixtureConnection}, [2]string{plugin, connection})
		return ending
	}, func() {})

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	require.ErrorIs(t, err, ending)
	require.Nil(t, attachment)
	require.Zero(t, s.p.creates)
	require.Zero(t, s.ctrl.CountSessions(fixturePlugin, ""))
}

// On a slow cluster a shell takes long to start. An end of the plugin would cut it off, so it counts from the start, and its failure is told.
func TestAShellThatStillStartsIsCounted(t *testing.T) {
	s := newShellTest(t)
	counted := make(chan int, 4)
	s.ctrl.SetEnds(func(string, string) error { return nil }, func() { counted <- s.ctrl.CountSessions(fixturePlugin, "") })
	starting := 0
	s.p.attachHook = func(session *sdkexec.Session) {
		starting = s.ctrl.CountSessions(fixturePlugin, "")
		session.Attached = false // It does not start after all.
	}

	_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

	require.Error(t, err)
	require.Equal(t, 1, starting)
	require.Equal(t, 1, <-counted)
	select {
	case left := <-counted:
		require.Zero(t, left)
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told that it did not start")
	}
}

// The host asks the cluster for the pod before it makes the shell. On a slow cluster that is what takes long, and it counts as well.
func TestAShellCountsWhileItsPodIsLookedUp(t *testing.T) {
	for name, found := range map[string]bool{"found": true, "not found": false} {
		t.Run(name, func(t *testing.T) {
			s := newShellTest(t)
			told := make(chan int, 4)
			s.ctrl.SetEnds(func(string, string) error { return nil }, func() { told <- s.ctrl.CountSessions(fixturePlugin, "") })
			looking := 0
			s.r.admitting = func() {
				looking = s.ctrl.CountSessions(fixturePlugin, fixtureConnection)
				s.r.rootCurrent = found
			}

			_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))

			require.Equal(t, found, err == nil)
			require.Equal(t, 1, looking)
			require.Equal(t, 1, <-told)
			if found {
				require.Equal(t, 1, s.ctrl.CountSessions(fixturePlugin, ""), "it counts once")
				return
			}
			select {
			case left := <-told:
				require.Zero(t, left)
			case <-time.After(5 * time.Second):
				t.Fatal("nobody was told that it did not start")
			}
		})
	}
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

// anAccountTheHostHolds is the host's record of a connection to an account.
type anAccountTheHostHolds struct{ *shellTestResources }

func (a anAccountTheHostHolds) GetConnection(ctx context.Context, plugin, connectionID string) (sdktypes.Connection, error) {
	connection, err := a.shellTestResources.GetConnection(ctx, plugin, connectionID)
	connection.Labels = map[string]any{"connection.kind": "cloud-account"}
	return connection, err
}

// A shell whose move was answered before the host closed it says what its connection reaches in the host's word for it.
func TestAShellOfAnAccountSaysThatItMovedToAnother(t *testing.T) {
	s := newShellTest(t)
	s.ctrl.resourceClient = anAccountTheHostHolds{s.r}
	a := s.launch()

	s.ctrl.CloseSessionsOf(fixturePlugin, fixtureConnection)

	frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
	require.NoError(t, err)
	require.Contains(t, string(frame.Data), "This connection now points at another account.")
}
