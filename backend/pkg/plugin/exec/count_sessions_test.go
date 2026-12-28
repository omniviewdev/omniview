//go:build !windows

package exec

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// An update asks about every terminal that runs, the shells of this machine among them, and so does a quit where the system's quit asks
// (not on macOS); a disconnect asks about the shells of its connection alone. A terminal that ended is none.
func TestTheTerminalsThatRunAreCountedAndNamed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newShellTest(t)
	t.Cleanup(s.ctrl.terminalManager.Shutdown)
	require.Zero(t, s.ctrl.CountSessions("", ""))
	require.Empty(t, s.ctrl.RunningTerminals())

	local, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{Command: append(shell(t), "-c", "exec sleep 60")}, terminal.Launch{})
	require.NoError(t, err)
	attachment := s.launch()

	require.Equal(t, 2, s.ctrl.CountSessions("", ""))
	require.Eventually(t, func() bool {
		return slices.Equal([]string{local.Shell.Name + " (running sleep)", "shell in object (a) on North"}, s.ctrl.RunningTerminals())
	}, 5*time.Second, 10*time.Millisecond, "each is told from the others: it says %v", s.ctrl.RunningTerminals())
	require.Equal(t, 1, s.ctrl.CountSessions(fixturePlugin, fixtureConnection), "a disconnect ends the shell inside the resource, and not this machine's")
	require.Zero(t, s.ctrl.CountSessions(fixturePlugin, "another"))
	require.Equal(t, 1, s.ctrl.CountSessions(fixturePlugin, ""), "the end of a plugin ends its shells on every connection")
	require.Zero(t, s.ctrl.CountSessions("another-plugin", ""))

	require.NoError(t, s.w.CloseChannelTerminal(local.Cap))
	require.NoError(t, s.w.CloseResourceShell(s.ctx, s.id, attachment.Attachment))
	require.Zero(t, s.ctrl.CountSessions("", ""))
	require.Empty(t, s.ctrl.RunningTerminals())
}
