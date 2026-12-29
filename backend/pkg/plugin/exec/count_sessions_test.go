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

// An update asks about every terminal that runs, the shells of this machine among them, and so does a quit on Linux and Windows; a
// disconnect asks about the shells of its connection alone. A terminal that ended is none.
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
		return slices.Equal([]terminal.Named{{ID: local.ID, Name: local.Shell.Name + " (running sleep)"}, {ID: s.id, Name: "shell in object (a) on North"}}, s.ctrl.RunningTerminals())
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

// A quit on macOS asks about what really runs: not a shell at its prompt, and every shell inside a resource, which the host does not see into.
func TestOnlyATerminalWithMoreThanItsPromptIsCountedAsBusy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newShellTest(t)
	t.Cleanup(s.ctrl.terminalManager.Shutdown)

	prompt, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{Command: shell(t)}, terminal.Launch{})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return s.ctrl.CountBusySessions() == 0 }, 10*time.Second, 10*time.Millisecond, "a shell at its prompt runs nothing")
	require.Equal(t, 1, s.ctrl.CountSessions("", ""))

	program, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{Command: append(shell(t), "-c", "exec sleep 60")}, terminal.Launch{})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return s.ctrl.CountBusySessions() == 1 }, 5*time.Second, 10*time.Millisecond)

	attachment := s.launch()
	require.Equal(t, 2, s.ctrl.CountBusySessions())

	require.NoError(t, s.w.CloseResourceShell(s.ctx, s.id, attachment.Attachment))
	require.NoError(t, s.w.CloseChannelTerminal(program.Cap))
	require.Zero(t, s.ctrl.CountBusySessions())
	require.NoError(t, s.w.CloseChannelTerminal(prompt.Cap))
}

// Of the values a shell is launched with, a person reads the one that the plugin names its targets by. An id or a count beside it says nothing to
// them, and a plugin that names none has nothing to show.
func TestAShellIsNamedByTheTargetsLabelAndNoOtherValue(t *testing.T) {
	params := map[string]string{"container": "web", "containerID": "containerd://acc1a3b2aa23", "containerRestart": "0"}
	for label, name := range map[string]string{"container": "shell in object (web) on North", "": "shell in object on North"} {
		s := newShellTest(t)
		handler := s.ctrl.handlerMap[fixturePlugin]["thing"]
		handler.TargetBuilder.LabelSelector = label
		handler.TargetBuilder.Selectors = map[string]string{"container": "$.name", "containerID": "$.containerID", "containerRestart": "$.restartCount"}
		s.ctrl.handlerMap[fixturePlugin]["thing"] = handler

		_, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(params))

		require.NoError(t, err)
		require.Equal(t, []terminal.Named{{ID: s.id, Name: name}}, s.ctrl.RunningTerminals())
	}
}
