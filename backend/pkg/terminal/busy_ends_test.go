//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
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
	}, 20*time.Second, 10*time.Millisecond, "a process that was handed to init is in the shell's session, and a close ends it: %+v", &got)

	send(t, m, info.ID, sessionChild(ready+"-session")+" &")
	waitFile(t, ready+"-session")
	require.Eventually(t, func() bool {
		got, err = m.Busy(info.ID)
		return err == nil && got.Jobs == 3
	}, 20*time.Second, 10*time.Millisecond, "the job, its child that left the session, and the orphan: %+v", &got)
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
	require.Eventually(t, theJobAlone, 20*time.Second, 10*time.Millisecond, "before the person typed: %+v", &got)

	typed := filepath.Join(dir, "typed")
	send(t, m, info.ID, "echo y > "+typed)
	waitFile(t, typed)
	require.Eventually(t, theJobAlone, 20*time.Second, 10*time.Millisecond, "after the first Enter: %+v", &got)
}

// Ctrl+O runs a line in bash with no end of line: what it starts is the person's, though it leaves the shell's session. A terminal's reply to
// a query is not the person's input.
func TestACloseAsksAboutWhatALineThatNoEnterRanStarted(t *testing.T) {
	bash, err := exec.LookPath("bash")
	require.NoError(t, err)
	home := quietHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("PS1='omniready$ '\n"), 0o600))
	sink := newChunkSink()
	m := newChunkManager(t, sink)
	info, err := m.Start(Options{Command: []string{bash}}, nil)
	require.NoError(t, err)
	sink.waitFor(t, info.ID, "omniready$ ")
	s := m.session(t, info.ID)
	s.beforeInput([]byte("\x1b[?1;2c"))
	require.Nil(t, s.startup.Load(), "a reply is not the person's input")
	ready := filepath.Join(t.TempDir(), "ready")

	require.NoError(t, m.Write(info.ID, 0, []byte(sessionChild(ready)+" &\x0f")))
	waitFile(t, ready)

	var got Foreground
	require.Eventually(t, func() bool {
		got, err = m.Busy(info.ID)
		return err == nil && got.Jobs == 2
	}, 20*time.Second, 10*time.Millisecond, "the job and its child that left the session: %+v", &got)
}

// What the system refused to signal and still runs is named: every member of a refused group, and neither one that has exited and is not
// reaped nor a process that has the pid of one that was refused.
func TestWhatTheSystemRefusesToSignalIsNamed(t *testing.T) {
	run := func(name string, args ...string) procInfo {
		t.Helper()
		cmd := exec.Command(name, args...)
		require.NoError(t, cmd.Start())
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		start, ok := processStart(cmd.Process.Pid)
		require.True(t, ok)
		return procInfo{pid: cmd.Process.Pid, ppid: os.Getpid(), pgid: 7, session: 7, start: start, tty: 0, state: 'S'}
	}
	one, two, done := run("sleep", "60"), run("sleep", "61"), run("true")
	require.Eventually(t, func() bool { _, runs := runningStart(done.pid); return !runs }, 20*time.Second, 5*time.Millisecond)
	earlier := run("sleep", "62")
	earlier.start--
	l := newLineage(os.Getpid(), 0, nil)
	l.kill = func(int, syscall.Signal) error { return syscall.EPERM }

	l.deliver(-7, []procInfo{one, two, done, earlier}, syscall.SIGKILL, false)

	want := []string{"sleep (pid " + strconv.Itoa(one.pid) + ")", "sleep (pid " + strconv.Itoa(two.pid) + ")"}
	slices.Sort(want)
	assert.Equal(t, want, l.stillRunning())
}
