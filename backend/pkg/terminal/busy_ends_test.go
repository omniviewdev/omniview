//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sessionChild is a command whose child calls setsid: the command stays, and its child is in a session of its own, as the worker of zsh-async is.
func sessionChild(ready string) string {
	return `perl -MPOSIX -e 'if (fork) { wait; exit } POSIX::setsid(); open F, ">", $ARGV[0]; close F; exec "sleep", "600"' ` + ready
}

// A close ends what was handed to init and what called setsid as well as the shell's own jobs, so it asks about them.
func TestACloseAsksAboutWhatItWouldEndThoughItHasLeftTheShellsTreeOrSession(t *testing.T) {
	quietHome(t)
	m := newChunkManager(t, newChunkSink())
	info, err := m.Start(Options{Command: []string{sh(t)}}, nil)
	require.NoError(t, err)
	ready := filepath.Join(t.TempDir(), "ready")

	send(t, m, info.ID, "(sleep 600 &); echo y > "+ready)
	waitFile(t, ready)
	var got Foreground
	require.Eventually(t, func() bool {
		got, err = m.Busy(info.ID)
		return err == nil && got.State == StateBusy && got.Cause == CauseChildren && got.Jobs == 1 && got.Name == "sleep"
	}, 20*time.Second, 10*time.Millisecond, "a process that was handed to init is in the shell's session, and a close ends it: %+v", got)

	send(t, m, info.ID, sessionChild(ready+"-session")+" &")
	waitFile(t, ready+"-session")
	require.Eventually(t, func() bool {
		got, err = m.Busy(info.ID)
		return err == nil && got.Jobs == 3
	}, 20*time.Second, 10*time.Millisecond, "the job, its child that left the session, and the orphan: %+v", got)
}

// powerlevel10k starts gitstatusd, on Linux, in a group of its own in the shell's session, with the shell that waits for it: no close asks
// about that group, and it does about the others.
func TestTheGroupThatGitstatusdRunsInIsThePrompts(t *testing.T) {
	row := func(pid, ppid, pgid int) procInfo {
		return procInfo{pid: pid, ppid: ppid, pgid: pgid, session: 100, start: 9, tty: 0, state: 'S'}
	}
	shell := row(100, 1, 100)
	rows := []procInfo{shell, row(150, 1, 150), row(151, 150, 150), row(170, 100, 170)}
	names := map[int]string{150: "zsh", 151: "gitstatusd-linu", 170: "npm"}

	groups := jobGroups(shell, rows, nil, func(pid int) string { return names[pid] })

	require.Len(t, groups, 1)
	assert.Equal(t, 170, groups[0].pgid)
}

// What a startup file starts in the shell's session is the person's, and is asked about; the worker zsh-async starts (a zpty, in a session of
// its own) is not.
func TestACloseAsksAboutAJobAStartupFileStartedAndNotAboutAPromptWorker(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not on this machine")
	}
	home := quietHome(t)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	require.NoError(t, os.WriteFile(filepath.Join(home, ".zshrc"), []byte("zmodload zsh/zpty\nzpty worker sleep 601\nsleep 600 &\necho y > "+started+"\n"), 0o600))
	m := newChunkManager(t, newChunkSink())
	info, err := m.Start(Options{Command: []string{zsh}}, nil)
	require.NoError(t, err)
	waitFile(t, started)
	var got Foreground
	theJobAlone := func() bool {
		got, err = m.Busy(info.ID)
		return err == nil && got.Cause == CauseChildren && got.Jobs == 1 && got.Name == "sleep"
	}
	require.Eventually(t, theJobAlone, 20*time.Second, 10*time.Millisecond, "before the person typed: %+v", got)

	typed := filepath.Join(dir, "typed")
	send(t, m, info.ID, "echo y > "+typed)
	waitFile(t, typed)
	require.Eventually(t, theJobAlone, 20*time.Second, 10*time.Millisecond, "after the first Enter: %+v", got)
}

// A signal the system refuses leaves the process running (a `sudo` job): the close names it.
func TestWhatTheSystemRefusesToSignalIsNamed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("the system refuses root nothing")
	}
	l := newLineage(os.Getpid(), 0, nil)
	// Signal 0 asks and sends nothing; process 1 is another user's.
	l.kill(1, 0)
	left := l.stillRunning()
	require.Len(t, left, 1)
	assert.Contains(t, left[0], "(pid 1)")
}
