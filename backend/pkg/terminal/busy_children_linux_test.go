//go:build linux

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// THE BUSY FACT AND THE CHILDREN OF THE SHELL (#698 item 5, B-106). The host says why a terminal is busy: a program holds the foreground, the shell
// said a command runs, or the shell has live children in groups of their own (a job that is stopped or runs in the background). A close then asks, as
// in VS Code. Real processes: the shell is dash on a pty with job control, the jobs are `sleep`, vim and this test binary.

// busyManager is a manager on a HOME with no startup files, and a shell that starts on it.
func busyManager(t *testing.T) (*Manager, Session) {
	t.Helper()
	quietHome(t)
	m := newChunkManager(t, newChunkSink())
	info, err := m.Start(Options{Command: []string{sh(t)}}, nil)
	require.NoError(t, err)
	return m, info
}

// busyWhen waits until the busy fact satisfies ok and returns it: the fork, the stop and the reap are not instants.
func busyWhen(t *testing.T, m *Manager, id string, ok func(Foreground) bool, why string) Foreground {
	t.Helper()
	var last Foreground
	var lastErr error
	deadline := time.Now().Add(20 * time.Second)
	for {
		last, lastErr = m.Busy(id)
		if lastErr == nil && ok(last) {
			return last
		}
		if time.Now().After(deadline) {
			require.FailNowf(t, "the busy fact never held", "%s; the last answer was %+v (error: %v)", why, last, lastErr)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// requireEnded waits for the process to have ended: gone, or a zombie that its parent (a shell that reaps at its next prompt) has not waited for.
func requireEnded(t *testing.T, pid int, what string) {
	t.Helper()
	require.Eventually(t, func() bool { return ended(pid) }, 10*time.Second, 5*time.Millisecond, "%s (pid %d) is still alive", what, pid)
}

func idleNow(f Foreground) bool { return f.State == StateIdle }

// holdingChildren is the answer for a shell that holds the foreground and has jobs below it.
func holdingChildren(jobs, stopped int) func(Foreground) bool {
	return func(f Foreground) bool {
		return f.State == StateBusy && f.Cause == CauseChildren && f.Jobs == jobs && f.Stopped == stopped
	}
}

// A background job is a live child of the shell: the close asks. `kill %1` ends it and the count goes back to nothing, so the close asks nothing.
func TestABackgroundJobIsALiveChildThatMakesTheTerminalBusyUntilItEnds(t *testing.T) {
	m, info := busyManager(t)
	pidFile := filepath.Join(t.TempDir(), "job")
	send(t, m, info.ID, "echo ready-$((1000+6))")
	busyWhen(t, m, info.ID, idleNow, "a shell at its prompt")

	send(t, m, info.ID, "sleep 61001 & echo $! > "+pidFile)
	job := pidIn(t, pidFile)
	// The job is named for the program once it has executed it: between the fork and the exec it is the shell's copy.
	got := busyWhen(t, m, info.ID, func(f Foreground) bool { return holdingChildren(1, 0)(f) && f.Name == "sleep" }, "a background job is a child that a close would end, and the one job is named")
	assert.Zero(t, got.PGID, "no foreground group holds the terminal: the shell does")
	assert.Empty(t, got.Reason)

	send(t, m, info.ID, "kill %1")
	requireEnded(t, job, "the job that was killed")
	got = busyWhen(t, m, info.ID, idleNow, "with the job gone the terminal has nothing to lose")
	assert.Equal(t, CauseIdle, got.Cause)
	assert.Zero(t, got.Jobs)
	assert.Zero(t, got.Stopped)
}

// A program stopped with Ctrl+Z is a live child too, and the fact says it is stopped.
func TestAStoppedProgramIsALiveChildCountedAsStopped(t *testing.T) {
	m, info := busyManager(t)
	pidFile := filepath.Join(t.TempDir(), "job")
	send(t, m, info.ID, "sh -c 'echo $$ > "+pidFile+"; exec sleep 61002'")
	job := pidIn(t, pidFile)
	busyWhen(t, m, info.ID, func(f Foreground) bool {
		return f.State == StateBusy && f.Cause == CauseForeground && f.Name == "sleep"
	}, "the program holds the foreground first")
	require.NoError(t, m.Write(info.ID, 0, []byte{0x1a})) // Ctrl+Z

	busyWhen(t, m, info.ID, func(f Foreground) bool { return holdingChildren(1, 1)(f) && f.Name == "sleep" }, "a stopped program is a child that a close would end, and it is named")

	send(t, m, info.ID, "kill -KILL %1")
	requireEnded(t, job, "the stopped program that was killed")
	busyWhen(t, m, info.ID, idleNow, "with the stopped program gone the terminal has nothing to lose")
}

// A vim that was sent `:stop` is the case of the issue: the shell prints its prompt and holds the foreground, and vim is still there.
func TestAVimThatWasStoppedIsAStoppedChildNamedVim(t *testing.T) {
	if _, err := exec.LookPath("vim"); err != nil {
		t.Skip("vim is not on this machine: the :stop case is not run here (a stopped sleep covers the same state)")
	}
	m, info := busyManager(t)
	send(t, m, info.ID, "TERM=xterm vim -u NONE -N -n")
	busyWhen(t, m, info.ID, func(f Foreground) bool { return f.State == StateBusy && f.Name == "vim" }, "vim holds the foreground")
	require.NoError(t, m.Write(info.ID, 0, []byte(":stop\r")))

	busyWhen(t, m, info.ID, func(f Foreground) bool { return holdingChildren(1, 1)(f) && f.Name == "vim" }, "a vim that was stopped is a child that a close would end, and it is named")

	send(t, m, info.ID, "kill -KILL %1")
	busyWhen(t, m, info.ID, idleNow, "with vim gone the terminal has nothing to lose")
}

// Two jobs are two; a pipeline is one job however many processes it has; one of the two stopped is told apart.
func TestJobsAreCountedByGroupAndStoppedOnesAreTold(t *testing.T) {
	m, info := busyManager(t)
	dir := t.TempDir()
	send(t, m, info.ID, "sleep 61003 & echo $! > "+filepath.Join(dir, "a"))
	send(t, m, info.ID, "sleep 61004 | sleep 61005 &")
	pidIn(t, filepath.Join(dir, "a"))
	got := busyWhen(t, m, info.ID, holdingChildren(2, 0), "a background command and a background pipeline are two jobs")
	assert.Empty(t, got.Name, "two jobs have no one name")

	send(t, m, info.ID, "kill -STOP %1")
	got = busyWhen(t, m, info.ID, holdingChildren(2, 1), "one of the two is stopped")
	assert.Empty(t, got.Name)

	send(t, m, info.ID, "kill -KILL %1 %2")
	busyWhen(t, m, info.ID, idleNow, "both are gone")
}

// A builtin loop is the shell itself: no child of it, so nothing to count (a shell without integration cannot say a command runs; the marks of
// the integration say it, and the tests of the marks assert `command`). It is not a job.
func TestABuiltinLoopIsTheShellItselfAndHasNoChildren(t *testing.T) {
	m, info := busyManager(t)
	send(t, m, info.ID, "while :; do :; done")
	// The loop starts after the line is read: nothing in the table can say it, so what is asserted is the absence of children over a while.
	for range 20 {
		got, err := m.Busy(info.ID)
		require.NoError(t, err)
		assert.Zero(t, got.Jobs, "a builtin loop forks nothing")
		assert.NotEqual(t, CauseChildren, got.Cause)
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, m.Write(info.ID, 0, []byte{3})) // Ctrl+C
	busyWhen(t, m, info.ID, idleNow, "the shell has the terminal back")
}

// `exec sleep` replaces the shell: the shell's pid is sleep and its group is the foreground, which the group comparison cannot tell from a shell at its prompt.
// The producer knows which program it started: another program in the shell's place is a program that holds the terminal.
func TestAShellReplacedByExecIsAProgramThatHoldsTheForeground(t *testing.T) {
	m, info := busyManager(t)
	send(t, m, info.ID, "exec sleep 61006")
	got := busyWhen(t, m, info.ID, func(f Foreground) bool { return f.Cause == CauseForeground && f.Name == "sleep" }, "the program that took the shell's place holds the terminal, and it is named")
	assert.Equal(t, StateBusy, got.State)
	assert.Zero(t, got.Jobs)
}

// A job that has ended and is not reaped is not alive: a process of its own group that is a zombie is no job. The job here is this test binary,
// which starts a child in a group of its own and never waits for it.
func TestAZombieInAGroupOfItsOwnIsNotAJob(t *testing.T) {
	m, info := busyManager(t)
	dir := t.TempDir()
	zombieFile := filepath.Join(dir, "zombie")
	self, err := os.Executable()
	require.NoError(t, err)
	send(t, m, info.ID, "OMNIVIEW_BUSY_HELPER="+zombieFile+" "+self+" -test.run='^TestBusyHelperProcess$' &")
	zombie := pidIn(t, zombieFile)
	require.Eventually(t, func() bool { return zombieState(zombie) }, 20*time.Second, 5*time.Millisecond, "the helper's child is a zombie")
	got := busyWhen(t, m, info.ID, holdingChildren(1, 0), "the helper is the one job; its zombie is no second")
	assert.Equal(t, 1, got.Jobs)
	send(t, m, info.ID, "kill %1")
	busyWhen(t, m, info.ID, idleNow, "the helper ended, and what it left is a zombie")
}

// zombieState says that the process is a zombie.
func zombieState(pid int) bool {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	row, ok := parseStat(pid, raw)
	return ok && row.state == 'Z'
}

// TestBusyHelperProcess is a program the tests above start: it starts a child in a group of its own, which ends at once and is never waited for
// (a zombie), writes the child's pid to the file the test names, and waits.
func TestBusyHelperProcess(t *testing.T) {
	file := os.Getenv("OMNIVIEW_BUSY_HELPER")
	if file == "" {
		t.Skip("a helper of the tests, not a test")
	}
	child := exec.Command("true")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Minute)
}

// countJobs counts the jobs of jobGroups and says how many of them are stopped.
func countJobs(shell procInfo, rows []procInfo) (int, int) {
	stopped := 0
	groups := jobGroups(shell, rows)
	for _, g := range groups {
		if g.stopped {
			stopped++
		}
	}
	return len(groups), stopped
}

// A worker that lives in a session of its own (the async worker of zsh prompt themes) and a setsid child are no jobs of the terminal.
func TestAProcessInAnotherSessionIsNoJobOfTheShell(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 1, pgid: 100, session: 100, start: 7, tty: 0, state: 'S'}
	worker := procInfo{pid: 150, ppid: 100, pgid: 150, session: 150, start: 9, tty: 0, state: 'S'}
	jobs, _ := countJobs(shell, []procInfo{shell, worker})
	assert.Zero(t, jobs)
}

func TestARealSessionLeaderWorkerAndASetsidChildAreNotJobsButARealJobIs(t *testing.T) {
	m, info := busyManager(t)
	dir := t.TempDir()
	send(t, m, info.ID, "setsid -w sleep 61010 &")
	send(t, m, info.ID, "(setsid sleep 61011 &) ; echo ready > "+filepath.Join(dir, "r"))
	waitFile(t, filepath.Join(dir, "r"))
	for range 20 {
		got, err := m.Busy(info.ID)
		require.NoError(t, err)
		// `setsid -w sleep &` is one job of the shell (the setsid process, in its job's group and the shell's session) and its sleep is in another session.
		assert.LessOrEqual(t, got.Jobs, 1, "the child that left the session is not a second job: %+v", got)
		time.Sleep(10 * time.Millisecond)
	}
	got := busyWhen(t, m, info.ID, holdingChildren(1, 0), "the setsid -w that the shell waits for is the one job")
	assert.Equal(t, 1, got.Jobs)
}

// `exec zsh` in a bash profile: the shell at the pid is another shell, and at its prompt it holds nothing.
func TestAShellThatExecsAnotherShellInItsProfileIsStillTheShellAtItsPrompt(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not on this machine")
	}
	bash, err := exec.LookPath("bash")
	require.NoError(t, err)
	home := quietHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("exec "+zsh+" -f\n"), 0o600))
	m := newChunkManager(t, newChunkSink())
	info, startErr := m.Start(Options{Command: []string{bash}}, nil)
	require.NoError(t, startErr)
	send(t, m, info.ID, "echo up-$((40+2))")
	require.Eventually(t, func() bool { return processName(info.PID) == "zsh" }, 20*time.Second, 5*time.Millisecond, "the profile replaced bash with zsh")
	got := busyWhen(t, m, info.ID, idleNow, "zsh at its prompt is the shell")
	assert.Equal(t, CauseIdle, got.Cause)
}

// The name of the process at the shell's pid is the shell's own only when it is the name of the file started (or its cut): a program whose name begins
// with the shell's is another program.
func TestAProgramWhoseNameBeginsWithTheShellsIsNotTheShell(t *testing.T) {
	assert.True(t, sameProgram("dash", "dash"), "an exact name")
	assert.False(t, sameProgram("dash-worker", "dash"), "a name that begins with the shell's")
	assert.False(t, sameProgram("da", "dash"), "a name that is the beginning of the shell's")
	long := "a-very-long-shell-name"
	assert.True(t, sameProgram(long[:15], long), "a name cut at 15 bytes")
	assert.False(t, sameProgram(long[:14], long), "a name cut at 14 is no cut the system makes")
	assert.False(t, sameProgram("a-very-long-she-x", long))
}

func TestARealExecOfAProgramNamedForTheShellIsAProgramThatHoldsTheTerminal(t *testing.T) {
	m, info := busyManager(t)
	dir := t.TempDir()
	worker := filepath.Join(dir, filepath.Base(sh(t))+"-worker")
	require.NoError(t, os.Symlink("/bin/sleep", worker))
	send(t, m, info.ID, "exec "+worker+" 61020")
	// The exec has happened when the kernel names the shell's pid for the file it executed (comm is cut at 15 bytes): until then it is the shell, or
	// what the shell's startup runs.
	comm := filepath.Base(worker)
	comm = comm[:min(15, len(comm))]
	var seen string
	require.Eventually(t, func() bool { seen = processName(info.PID); return seen == comm }, 20*time.Second, 2*time.Millisecond,
		"the shell's pid is named %q once it has exec'd the worker; it was last named %q", comm, seen)
	got := busyWhen(t, m, info.ID, func(f Foreground) bool { return f.Cause == CauseForeground && f.Name == comm }, "a program that took the shell's place holds the terminal, and it is named")
	assert.Equal(t, StateBusy, got.State)
}

// The rows of a table, by hand: the shell, its jobs and what is not a job. The fact is a function of the rows and of nothing else.
func TestTheJobsBelowAShellAreTheLiveGroupsThatAreNotItsOwn(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 1, pgid: 100, session: 100, start: 7, tty: 0, state: 'S'}
	row := func(pid, ppid, pgid int, state byte) procInfo {
		return procInfo{pid: pid, ppid: ppid, pgid: pgid, session: 100, start: 9, tty: 0, state: state}
	}
	t.Run("a subshell in the shell's own group is not a job", func(t *testing.T) {
		jobs, stopped := countJobs(shell, []procInfo{shell, row(101, 100, 100, 'S')})
		assert.Zero(t, jobs)
		assert.Zero(t, stopped)
	})
	t.Run("a job and the processes it started are one job", func(t *testing.T) {
		jobs, stopped := countJobs(shell, []procInfo{shell, row(101, 100, 101, 'S'), row(102, 101, 101, 'S'), row(103, 102, 101, 'S')})
		assert.Equal(t, 1, jobs)
		assert.Zero(t, stopped)
	})
	t.Run("a group is stopped when every process of it is", func(t *testing.T) {
		jobs, stopped := countJobs(shell, []procInfo{shell, row(101, 100, 101, 'T'), row(102, 101, 101, 'T'), row(103, 100, 103, 'T'), row(104, 100, 103, 'S')})
		assert.Equal(t, 2, jobs)
		assert.Equal(t, 1, stopped)
	})
	t.Run("a process that is not a descendant of the shell is not below it", func(t *testing.T) {
		jobs, _ := countJobs(shell, []procInfo{shell, row(200, 1, 200, 'S')})
		assert.Zero(t, jobs)
	})
	t.Run("a zombie is not alive", func(t *testing.T) {
		jobs, _ := countJobs(shell, []procInfo{shell, row(101, 100, 101, 'Z')})
		assert.Zero(t, jobs)
	})
}

// What is said when the rows could not be read whole: an idle answer needs a table that was read, and a child that is seen is a child whatever else was not.
func TestTheFactAboutChildrenSaysUnknownWhereItCouldNotLookAndNeverIdle(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 1, pgid: 100, session: 100, start: 7, tty: 0, state: 'S'}
	job := procInfo{pid: 101, ppid: 100, pgid: 101, session: 100, start: 9, tty: 0, state: 'T'}
	idle := Foreground{State: StateIdle, Cause: CauseIdle, Name: "", PGID: 0, Jobs: 0, Stopped: 0, Reason: ""}
	name := func(pgid int) string { return "job" + strconv.Itoa(pgid) }
	t.Run("a table that could not be read at all is not nothing", func(t *testing.T) {
		got := childrenFact(idle, snapshot{members: nil, session: 0, tty: 0, complete: false}, false, 100, name)
		assert.Equal(t, UnknownForeground(ReasonQueryFailed), got)
	})
	t.Run("a table with a row of the user's own that could not be read is not whole: no children seen are not no children", func(t *testing.T) {
		got := childrenFact(idle, snapshot{members: []procInfo{shell}, session: 100, tty: 0, complete: false}, true, 100, name)
		assert.Equal(t, UnknownForeground(ReasonQueryFailed), got)
	})
	t.Run("a table without the shell that is whole says the shell has nothing below it", func(t *testing.T) {
		got := childrenFact(idle, snapshot{members: nil, session: 0, tty: 0, complete: true}, true, 100, name)
		assert.Equal(t, idle, got)
	})
	t.Run("a child that was seen is a child, whatever was not", func(t *testing.T) {
		got := childrenFact(idle, snapshot{members: []procInfo{shell, job}, session: 100, tty: 0, complete: false}, true, 100, name)
		assert.Equal(t, Foreground{State: StateBusy, Cause: CauseChildren, Name: "job101", PGID: 0, Jobs: 1, Stopped: 1, Reason: ""}, got)
	})
	t.Run("what is already unknown stays so, and what is already busy is not asked", func(t *testing.T) {
		unknown := UnknownForeground(ReasonQueryFailed)
		assert.Equal(t, unknown, childrenFact(unknown, snapshot{members: []procInfo{shell}, session: 100, tty: 0, complete: true}, true, 100, name))
	})
	t.Run("a process that is the shell's pid and not the shell that was started is not looked below", func(t *testing.T) {
		other := procInfo{pid: 555, ppid: 1, pgid: 555, session: 555, start: 1, tty: 0, state: 'S'}
		got := childrenFact(idle, snapshot{members: []procInfo{other, job}, session: 100, tty: 0, complete: true}, true, 100, name)
		assert.Equal(t, idle, got, "the rows of a process that is not the shell are not the shell's children")
	})
}

// The end state: a hundred terminals with a job, a stopped job and a close leave no process, no pty and no goroutine more than the first left.
func TestAskingWhatABusyTerminalHoldsLeavesNoProcessNoPtyAndNoGoroutine(t *testing.T) {
	quietHome(t)
	m := newChunkManager(t, newChunkSink())
	shell := sh(t)
	settleGoroutines := func() int {
		runtime.GC()
		return runtime.NumGoroutine()
	}
	cycle := func(dir string) (int, int) {
		info, err := m.Start(Options{Command: []string{shell}}, nil)
		require.NoError(t, err)
		pidFile := filepath.Join(dir, "job"+strconv.Itoa(info.PID))
		send(t, m, info.ID, "sleep 61007 & echo $! > "+pidFile)
		job := pidIn(t, pidFile)
		busyWhen(t, m, info.ID, holdingChildren(1, 0), "the job")
		send(t, m, info.ID, "kill -STOP %1")
		busyWhen(t, m, info.ID, holdingChildren(1, 1), "the job, stopped")
		require.NoError(t, m.CloseSession(info.ID))
		return info.PID, job
	}
	warmShell, warmJob := cycle(t.TempDir())
	requireEnded(t, warmShell, "the warm-up shell")
	requireEnded(t, warmJob, "the warm-up job")
	startPtys, startGoroutines := ptyDescriptors(t), settleGoroutines()
	cycles := 100
	if testing.Short() {
		cycles = 20
	}
	dir := t.TempDir()
	var pids []int
	for range cycles {
		shellPid, job := cycle(dir)
		pids = append(pids, shellPid, job)
	}
	for _, pid := range pids {
		requireEnded(t, pid, "a process of a terminal that was closed")
	}
	assert.Empty(t, m.running(), "no session is left")
	assert.Equal(t, startPtys, ptyDescriptors(t), "no pty descriptor is left")
	// One reading both ends the wait and is asserted: a second one can count a goroutine that lives for a moment, as a timer's function does.
	left := settleGoroutines()
	for deadline := time.Now().Add(20 * time.Second); left > startGoroutines && time.Now().Before(deadline); left = settleGoroutines() {
		time.Sleep(10 * time.Millisecond)
	}
	if left > startGoroutines {
		assert.Fail(t, "the goroutines are not back at the baseline", "%d before, %d now\n%s", startGoroutines, left, allStacks())
	}
}
