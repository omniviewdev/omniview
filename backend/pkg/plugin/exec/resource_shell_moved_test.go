package exec

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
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

	s.ctrl.CloseSessionsOf(endedFixturePlugin, endedFixtureConnection)

	// The person answers before the window reads.
	words = ""
	require.Len(t, s.p.closes, 1, "its process is closed with the plugin")
	require.Error(t, s.w.WriteResourceShell(s.ctx, s.id, a.Attachment, []byte("ls\n")))
	frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
	require.NoError(t, err)
	require.Equal(t, shellEnded, frame.State)
	require.Contains(t, string(frame.Data), "North now points at another cluster.")
}

type aPluginOvertaken struct {
	*aKeepingPlugin
	during func()
}

func (p aPluginOvertaken) CreateSession(pc *sdktypes.PluginContext, opts sdkexec.SessionOptions) (*sdkexec.Session, error) {
	session, err := p.aKeepingPlugin.CreateSession(pc, opts)
	p.during()
	return session, err
}

// A session that was being made when its connection was found to reach another system is closed, and not handed out.
func TestCreateSessionOvertakenByAMoveKeepsNothing(t *testing.T) {
	f := newEndedSessionFixture(t)
	p := aPluginOvertaken{aKeepingPlugin: newAKeepingPlugin(), during: func() { f.ctrl.CloseSessionsOf("overtaken", endedFixtureConnection) }}
	f.install("overtaken", p)

	_, err := f.ctrl.CreateSession(context.Background(), "overtaken", endedFixtureConnection, sdkexec.SessionOptions{ID: "late"})

	require.ErrorContains(t, err, "points at another cluster")
	require.Equal(t, 1, p.callCount("close"))
	_, found := f.recordOf("late")
	require.False(t, found)
}

type movingLookup struct {
	resource.ConnectionReader
	during func()
}

func (l movingLookup) GetConnection(ctx context.Context, plugin, connection string) (sdktypes.Connection, error) {
	l.during()
	return l.ConnectionReader.GetConnection(ctx, plugin, connection)
}

// The move may be found while the host still looks the connection up: what is made after that is of the old record.
func TestCreateSessionWhoseConnectionMovedDuringItsLookupKeepsNothing(t *testing.T) {
	f := newEndedSessionFixture(t)
	p := newAKeepingPlugin()
	f.install("overtaken", p)
	f.ctrl.resourceClient = movingLookup{ConnectionReader: f.ctrl.resourceClient, during: func() { f.ctrl.CloseSessionsOf("overtaken", endedFixtureConnection) }}

	_, err := f.ctrl.CreateSession(context.Background(), "overtaken", endedFixtureConnection, sdkexec.SessionOptions{ID: "late"})

	require.ErrorContains(t, err, "points at another cluster")
	_, found := f.recordOf("late")
	require.False(t, found)
}
