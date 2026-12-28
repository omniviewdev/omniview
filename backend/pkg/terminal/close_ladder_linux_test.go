//go:build linux

package terminal

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// THE CLOSE LADDER: SIGHUP at once, SIGTERM at HangupTerm, SIGKILL at HangupGrace, on the manager's clock, to every process of the
// session (its groups, and a process that left them with setsid), with the shell's own state as the only thing the shell decides.
// These tests move a fake clock, so a step is where the test puts it and not where a busy machine finds it.

// ladderManager is a manager on a fake clock, with a HOME that has no startup files.
func ladderManager(t *testing.T) (*Manager, *fakeClock) {
	t.Helper()
	quietHome(t)
	m := newChunkManager(t, newChunkSink())
	return m, withFakeClock(m)
}

// linesOf is the lines of a file the shell writes: empty when there is none yet.
func linesOf(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Fields(string(data))
}

// signalsSeen is what a program recorded, with a hangup that came twice in a row as one: the kernel hangs up a foreground group
// when its session leader exits, and the host's own hangup comes with it; any other repeat is the host signalling twice.
func signalsSeen(path string) []string {
	var seen []string
	for _, line := range linesOf(path) {
		if line == "HUP" && len(seen) > 0 && seen[len(seen)-1] == "HUP" {
			continue
		}
		seen = append(seen, line)
	}
	return seen
}

// waitSignals waits for the program to have recorded exactly these signals (see signalsSeen).
func waitSignals(t *testing.T, path string, want ...string) {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Join(signalsSeen(path), " ") == strings.Join(want, " ") }, 20*time.Second, 5*time.Millisecond,
		"the signals of %s are %v, not %v", path, signalsSeen(path), want)
}

// waitLines waits for the file to hold want as its lines.
func waitLines(t *testing.T, path string, want ...string) {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Join(linesOf(path), " ") == strings.Join(want, " ") }, 20*time.Second, 5*time.Millisecond,
		"the lines of %s are %v, not %v", path, linesOf(path), want)
}

func firstLine(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// startClose closes the session on its own goroutine, and waits until the ladder has put its steps on the clock.
func startClose(t *testing.T, m *Manager, clock *fakeClock, id string) <-chan error {
	t.Helper()
	closed := make(chan error, 1)
	go func() { closed <- m.closeByID(id) }()
	require.Eventually(t, func() bool { return len(clock.dueIn()) > 0 }, 20*time.Second, 5*time.Millisecond,
		"the close put no step of its ladder on the manager's clock: the SIGTERM and the SIGKILL are not timed by it")
	return closed
}

// awaitLadder lets the time of a session's close ladder pass until the ladder is over. A ladder whose shell is gone but whose terminal
// still has a process (a child the shell had just forked, orphaned by the shell's death, that has not yet had its hangup) is not over
// until its kill, and the manager's clock is the test's: waiting for the ladder alone would wait for a time that never comes.
func awaitLadder(t *testing.T, clock *fakeClock, s *session) {
	t.Helper()
	require.Eventually(t, func() bool {
		select {
		case <-s.ladderDone:
			return true
		default:
			clock.Advance(HangupGrace)
			return false
		}
	}, 30*time.Second, 5*time.Millisecond, "the close ladder never finished, though its time passed")
}

// shq quotes a path for the shell the host typed into: one word, whatever the path holds.
func shq(path string) string { return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'" }

// ptyDescriptors counts the descriptors of this process that are a pty: the master side (/dev/ptmx) and a slave (/dev/pts/N).
func ptyDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	require.NoError(t, err)
	count := 0
	for _, entry := range entries {
		target, linkErr := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if linkErr == nil && (target == "/dev/ptmx" || strings.HasPrefix(target, "/dev/pts/")) {
			count++
		}
	}
	return count
}

// A program that survives the hangup and the terminate gets exactly those two, in that order, and the kill at the grace: its shell, which
// does not ignore the hangup, is gone at once, and the ladder goes on for the program.
func TestTheCloseLadderHangsUpAtOnceTerminatesAtHalfASecondAndKillsAtTheGrace(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	record, pidFile, sleepFile := filepath.Join(dir, "signals"), filepath.Join(dir, "pid"), filepath.Join(dir, "sleep")
	// A failed assertion must not leave the program's sleep (it ignores HUP and TERM) for ever: the clock is moved past the kill and
	// the recorded pid, which is this test's own, is killed.
	t.Cleanup(func() {
		clock.Advance(HangupGrace)
		if pid, convErr := strconv.Atoi(strings.TrimSpace(firstLine(sleepFile))); convErr == nil && pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	bash, lookErr := exec.LookPath("bash")
	require.NoError(t, lookErr, "the program of this test is bash: dash defers a trap until its wait ends")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	// The program records each signal it is sent and stays; its sleep ignores both, so that only the program's own traps are seen.
	send(t, m, info.ID, bash+` -c 'trap "echo HUP >> \"$1\"" HUP; trap "echo TERM >> \"$1\"" TERM; echo $$ > "$2"; (trap "" HUP TERM; exec sleep 60020) & echo $! > "$3"; echo READY >> "$1"; while :; do wait; done' bash `+
		shq(record)+" "+shq(pidFile)+" "+shq(sleepFile))
	waitLines(t, record, "READY")
	program := pidIn(t, pidFile)

	closed := startClose(t, m, clock, info.ID)
	waitSignals(t, record, "READY", "HUP")
	requireGone(t, info.PID, "the shell, which does not ignore the hangup")
	require.NoError(t, <-closed)
	assert.False(t, ended(program), "the program survived the hangup and lives until the kill")

	clock.Advance(HangupTerm)
	waitSignals(t, record, "READY", "HUP", "TERM")
	assert.False(t, ended(program), "the program survived the terminate and lives until the kill")

	clock.Advance(HangupGrace - HangupTerm)
	requireGone(t, program, "the program that ignored the hangup and the terminate")
	assert.Equal(t, []string{"READY", "HUP", "TERM"}, signalsSeen(record), "each signal once: a terminate that comes twice is the host signalling a process by its group and by its pid")
	assert.Zero(t, clock.pending(), "no step of the ladder is left on the clock")
}

// A shell that ignores the hangup and the terminate, with a background job that does too (it inherited the ignoring): both are killed
// at the grace, and the job, which is in a group of its own, is not left to live on after its shell.
func TestTheCloseLadderKillsAShellThatIgnoresHangupAndTerminateAndItsBackgroundJob(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	jobPid := filepath.Join(dir, "job")
	ready := filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, "trap '' HUP TERM")
	send(t, m, info.ID, "set -m")
	send(t, m, info.ID, "sleep 60021 & echo $! > "+shq(jobPid))
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	job := pidIn(t, jobPid)
	require.False(t, ended(job))

	closed := startClose(t, m, clock, info.ID)
	clock.Advance(HangupTerm)
	assert.False(t, ended(info.PID), "the shell ignores the terminate")
	assert.False(t, ended(job), "the job ignores the terminate")
	clock.Advance(HangupGrace - HangupTerm)
	requireGone(t, info.PID, "the shell")
	requireGone(t, job, "the background job")
	require.NoError(t, <-closed)
	assert.Zero(t, clock.pending())
}

// A child that called setsid is in no group and no session of the terminal; the host still ends it, by the tree of the shell it was
// found in (it holds no descriptor of the terminal, so only the tree finds it; setsid -w keeps its parent: a daemon that forks and lets its parent exit has left the tree too, and no host can find it). It ignores the hangup and the terminate, so only the kill does, and the shell that started it is long gone by then.
func TestTheCloseLadderKillsAChildThatLeftTheSessionWithSetsidAfterItsShellIsGone(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	childPid := filepath.Join(dir, "child")
	ready := filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, `setsid -w sh -c 'trap "" HUP TERM; echo $$ > "$1"; exec sleep 60022' sh `+shq(childPid)+` </dev/null >/dev/null 2>&1 &`)
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	child := pidIn(t, childPid)
	require.False(t, ended(child))

	closed := startClose(t, m, clock, info.ID)
	requireGone(t, info.PID, "the shell, which does not ignore the hangup")
	require.NoError(t, <-closed)
	assert.False(t, ended(child), "the child ignores the hangup, and its time has not come")
	clock.Advance(HangupGrace)
	requireGone(t, child, "the child that left the session")
	assert.Zero(t, clock.pending())
}

// A hammer of the whole life of a terminal: a thousand starts and closes leave the host's ptys, goroutines and clock where they began
// (Gemini lost every new terminal at the system's pty limit: a pty that is not released is a terminal that cannot be opened later).
func TestAThousandOpenAndCloseCyclesLeaveNoPtyNoGoroutineNoTimerAndNoProcess(t *testing.T) {
	m, clock := ladderManager(t)
	shell := sh(t)
	settle := func() int {
		runtime.GC()
		return runtime.NumGoroutine()
	}
	// One cycle first: the manager and the runtime start what they keep for good (a poller, a reaper) on the first terminal.
	warm, err := m.Start(Options{Command: []string{shell}})
	require.NoError(t, err)
	warmSession := m.session(t, warm.ID)
	require.NoError(t, m.closeByID(warm.ID))
	// CloseSession can return while the ladder's observer is still running: the baseline is taken once it has finished.
	awaitLadder(t, clock, warmSession)
	startPtys, startGoroutines := ptyDescriptors(t), settle()
	// The count #698 asks for is 1,000; a short run (`go test -short`) does 50.
	cycles := 1000
	if testing.Short() {
		cycles = 50
	}
	pids := make([]int, 0, cycles)
	for range cycles {
		info, startErr := m.Start(Options{Command: []string{shell}})
		require.NoError(t, startErr)
		pids = append(pids, info.PID)
		require.NoError(t, m.closeByID(info.ID))
	}
	for _, pid := range pids {
		require.True(t, ended(pid), "the shell %s is still alive", strconv.Itoa(pid))
	}
	assert.Empty(t, m.running(), "no session is left")
	// A ladder stops its timers when its shell is gone and nothing of the terminal is left; one whose process was still on its way out
	// at that instant keeps them for its kill, which is the only step that still matters, so the time of the ladder passes here.
	clock.Advance(HangupGrace)
	assert.Zero(t, clock.pending(), "a timer of a ladder is left")
	assert.Equal(t, startPtys, ptyDescriptors(t), "no pty descriptor is left")
	// Polled here and not by require.Eventually, whose own goroutine would be counted. One reading both ends the wait and is asserted:
	// a second one can count a goroutine that lives for a moment, as a timer's function does.
	left := settle()
	for deadline := time.Now().Add(20 * time.Second); left > startGoroutines && time.Now().Before(deadline); left = settle() {
		time.Sleep(10 * time.Millisecond)
	}
	if left > startGoroutines {
		assert.Fail(t, "the goroutines are not back at the baseline", "%d before, %d now\n%s", startGoroutines, left, allStacks())
	}
}

// A daemon (setsid from a job-control shell: the shell forks, the parent leaves) is in no group, no session and no tree of the terminal,
// yet its descriptors 0, 1 and 2 are the terminal's pts: it is ended by that. It ignores the hangup and the terminate.
func TestTheCloseLadderKillsADaemonThatLeftEveryGroupButStillHoldsTheTerminal(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	daemonPid, ready := filepath.Join(dir, "daemon"), filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, "set -m")
	send(t, m, info.ID, `setsid sh -c 'trap "" HUP TERM; echo $$ > "$1"; exec sleep 60023' sh `+shq(daemonPid)+` &`)
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	daemon := pidIn(t, daemonPid)
	// The daemon is no descendant of anything of the terminal once the shell that forked it is gone.
	closed := startClose(t, m, clock, info.ID)
	requireGone(t, info.PID, "the shell")
	require.NoError(t, <-closed)
	assert.False(t, ended(daemon), "the daemon ignores the hangup")
	clock.Advance(HangupGrace)
	requireGone(t, daemon, "the daemon that holds the terminal's pts")
}

// A host that quits waits for the ladder: a process that ignores the hangup and the terminate and outlives its shell is killed before
// Shutdown returns, not left to a kill that is due after the host is gone.
func TestShutdownWaitsForTheLadderAndEndsWhatOutlivesItsShell(t *testing.T) {
	quietHome(t)
	m := newChunkManager(t, newChunkSink())
	dir := t.TempDir()
	jobPid, ready := filepath.Join(dir, "job"), filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	// The job says it is ready once it has its traps: a hangup that came before them would end it and the test would prove nothing.
	send(t, m, info.ID, "(trap '' HUP TERM; echo READY >> "+shq(ready)+"; exec sleep 60024) & echo $! > "+shq(jobPid))
	waitLines(t, ready, "READY")
	job := pidIn(t, jobPid)
	s := m.session(t, info.ID)
	m.Shutdown()
	// The ladder is finished when Shutdown returns, and it finishes after its kill is sent: the signal was delivered before the return.
	select {
	case <-s.ladderDone:
	default:
		assert.Fail(t, "Shutdown returned before the close ladder had sent its kill")
	}
	requireGone(t, job, "the process that ignored the hangup and the terminate")
}

// A close ladder that runs while its session is no longer in the manager's table (the output has been read to the end, the process that
// ignored the hangup waits for its kill) is waited for by Shutdown all the same: the manager keeps a book of the ladders.
func TestShutdownWaitsForALadderWhoseSessionHasLeftTheTable(t *testing.T) {
	m, _ := newTestManager(t)
	running := make(chan struct{})
	m.ladders.add(running)
	// Shutdown says when it begins to wait for the ladders that run: the test releases the ladder only after that, so that a Shutdown
	// that does not look at the book cannot pass.
	waiting := make(chan struct{})
	var once sync.Once
	m.onLadderWait = func() { once.Do(func() { close(waiting) }) }
	returned := make(chan struct{})
	go func() { m.Shutdown(); close(returned) }()
	select {
	case <-waiting:
	case <-time.After(settle):
		require.FailNow(t, "Shutdown never began to wait for the close ladder that runs")
	}
	select {
	case <-returned:
		require.FailNow(t, "Shutdown returned with a close ladder still running")
	default:
	}
	m.ladders.remove(running)
	close(running)
	select {
	case <-returned:
	case <-time.After(settle):
		require.FailNow(t, "Shutdown did not return once the ladder had finished")
	}
}

// tty_nr is printed signed by the kernel: a high minor sets bit 31 and the row is still read, with the device's bits.
func TestAStatRowWhoseTtyNumberIsNegativeIsStillRead(t *testing.T) {
	row := []byte("123 (a b) c) S 1 123 123 -2147483648 123 4194304 1 2 3 4 5 6 7 8 20 0 1 0 987654 0 0")
	p, ok := parseStat(123, row)
	require.True(t, ok, "the row is read")
	assert.Equal(t, uint64(0x80000000), p.tty)
	assert.Equal(t, uint64(987654), p.start)
}

// The holders of a terminal's pts are looked for only while its master is open: a pts number is free for another terminal once the
// master is closed, and a scan after that would take the next terminal's processes for this one's.
func TestThePtyHoldersAreFoundWhileTheMasterIsOpenAndNeverAfter(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	holder := exec.Command("sleep", "60025")
	holder.Stdin = slave
	require.NoError(t, holder.Start())
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	require.NoError(t, slave.Close())

	holders, _ := ptyHolders(master)
	assert.Equal(t, []int{holder.Process.Pid}, holders, "the process that has the slave as its input is a holder")
	require.NoError(t, master.Close())
	holdersAfter, _ := ptyHolders(master)
	assert.Empty(t, holdersAfter, "nothing is looked for once the master is closed")
}

// The owner's numbers, as literals: the terminate falls due 500 ms after the close began and the kill 1,500 ms after it (#698 item 3).
func TestTheCloseLadderIsDueAtHalfASecondAndAtOneAndAHalfAndNotAtAnythingElse(t *testing.T) {
	m, clock := ladderManager(t)
	// A shell that ignores the hangup stays, so that its ladder has both steps armed.
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, "trap '' HUP")
	ready := filepath.Join(t.TempDir(), "ready")
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	_ = startClose(t, m, clock, info.ID)
	require.Eventually(t, func() bool { return len(clock.dueIn()) == 2 }, 20*time.Second, 5*time.Millisecond, "the ladder arms two steps")
	assert.Equal(t, []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond}, clock.dueIn())
	clock.Advance(1500 * time.Millisecond)
	requireGone(t, info.PID, "the shell that ignored the hangup")
}

// A process of the same user in ANOTHER devpts instance (rootless podman, toolbox, flatpak) may hold a pts of the same number: it is not
// this terminal's, and the close leaves it alone. Needs `unshare -rm`, a devpts mount in it and python3: skipped where the machine has none.
func TestTheCloseLadderLeavesAProcessThatHoldsTheSameNumberInAnotherDevptsInstance(t *testing.T) {
	unshare, err := exec.LookPath("unshare")
	if err != nil {
		t.Skip("no unshare on this machine: not run")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 on this machine: not run")
	}
	// The probe: the namespace and the mount, by themselves. The test is skipped only when the machine refuses them (a container whose
	// seccomp profile or capabilities forbid it, a kernel with user namespaces off), and the error is quoted; anything else is a failure.
	const mountDevpts = "mount --make-rprivate / && mount -t devpts -o newinstance,ptmxmode=0666 devpts /dev/pts"
	probe, probeErr := exec.Command(unshare, "-rm", "sh", "-c", mountDevpts).CombinedOutput()
	if probeErr != nil {
		refusals := []string{"Operation not permitted", "Permission denied", "No space left on device"}
		for _, refusal := range refusals {
			if strings.Contains(string(probe), refusal) {
				t.Skipf("this machine does not let this user unshare a mount namespace and mount a devpts of its own (%v: %s): not run", probeErr, strings.TrimSpace(string(probe)))
			}
		}
		require.FailNow(t, "the namespace probe failed for a reason that is not a refusal", "%v: %s", probeErr, probe)
	}
	m, clock := ladderManager(t)
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	number := -1
	require.NoError(t, control(m.session(t, info.ID).master, func(fd int) error {
		n, ioctlErr := unix.IoctlGetInt(fd, unix.TIOCGPTN)
		number = n
		return ioctlErr
	}))
	dir := t.TempDir()
	script, pidFile := filepath.Join(dir, "holder.py"), filepath.Join(dir, "pid")
	require.NoError(t, os.WriteFile(script, []byte(`import os, sys, time, resource
resource.setrlimit(resource.RLIMIT_NOFILE, resource.getrlimit(resource.RLIMIT_NOFILE)[1:] * 2)
number, keep = int(sys.argv[1]), []
while True:
    master, slave = os.openpty()
    keep.append((master, slave))
    if os.ttyname(slave) == "/dev/pts/%d" % number:
        break
    if len(keep) > 20000:
        sys.exit(3)
open(sys.argv[2], "w").write(str(os.getpid()))
time.sleep(600)
`), 0o600))
	// The shell's text is fixed and the paths are its arguments: a path with a space in it stays one word.
	holder := exec.Command(unshare, "-rm", "sh", "-c", mountDevpts+` && exec "$@"`,
		"sh", python, script, strconv.Itoa(number), pidFile)
	var holderOutput bytes.Buffer
	holder.Stdout, holder.Stderr = &holderOutput, &holderOutput
	require.NoError(t, holder.Start())
	// Wait's result is kept and a channel is closed after it: the readiness loop and the cleanup both look, and neither takes it from the other.
	var holderWaitErr error
	holderEnded := make(chan struct{})
	go func() { holderWaitErr = holder.Wait(); close(holderEnded) }()
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		<-holderEnded
	})
	// The probe passed, so the holder must write its pid: one that ends first is a failure, with what it said.
	setup := time.After(60 * time.Second)
	for waiting := true; waiting; {
		select {
		case <-setup:
			require.FailNow(t, "the holder neither held a pts of the number nor ended within 60 s")
		case <-holderEnded:
			require.FailNow(t, "the holder ended before it held a pts of the number", "%v: %s", holderWaitErr, strings.TrimSpace(holderOutput.String()))
		case <-time.After(10 * time.Millisecond):
			_, statErr := os.Stat(pidFile)
			waiting = statErr != nil
		}
	}
	pid := pidIn(t, pidFile)

	// Nothing of this terminal is left once its shell is gone, so its ladder may stop before a poll could see a step on the clock: the
	// close is not waited for by its steps.
	closed := make(chan error, 1)
	go func() { closed <- m.closeByID(info.ID) }()
	requireGone(t, info.PID, "the shell")
	clock.Advance(HangupGrace)
	select {
	case closeErr := <-closed:
		require.NoError(t, closeErr)
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the close did not return")
	}
	assert.False(t, ended(pid), "the process of another devpts instance, which holds a pts of the same number, was ended")
}

// Two terminals; B holds A's pts open (a descriptor of its shell, and a watcher in its shell's group): closing A never ends B's shell.
// The clock is moved to the instant of the kill, which shows B's shell outliving the moment the KILL would come; the ladder's own KILL
// step is not what is observed here (A has nothing left, so its ladder may have stopped).
func TestTheCloseLadderNeverEndsAnotherTerminalsShellThatHoldsThisTerminalsPts(t *testing.T) {
	m, clock := ladderManager(t)
	a, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	number := -1
	require.NoError(t, control(m.session(t, a.ID).master, func(fd int) error {
		n, ioctlErr := unix.IoctlGetInt(fd, unix.TIOCGPTN)
		number = n
		return ioctlErr
	}))
	pts := "/dev/pts/" + strconv.Itoa(number)
	b, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	ready := filepath.Join(t.TempDir(), "ready")
	send(t, m, b.ID, "exec 3>"+pts)
	send(t, m, b.ID, "set +m; cat "+pts+" >/dev/null &")
	send(t, m, b.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")

	// A's shell ends at the hangup and nothing of A is left, so its ladder may stop before a poll could see a step on the clock: the close
	// is not waited for by its steps. The clock is moved to the kill afterwards, which is when B's shell would be ended.
	closed := make(chan error, 1)
	go func() { closed <- m.closeByID(a.ID) }()
	requireGone(t, a.PID, "A's shell")
	clock.Advance(HangupGrace)
	select {
	case closeErr := <-closed:
		require.NoError(t, closeErr)
	case <-time.After(settle):
		require.FailNow(t, "A's close did not return")
	}
	assert.False(t, ended(b.PID), "B's shell holds A's pts and is another terminal's: it lives")
	send(t, m, b.ID, "echo STILL-ALIVE >> "+shq(ready))
	waitLines(t, ready, "READY", "STILL-ALIVE")
}

// The holders are named by the device their descriptor leads to, never by the text of the link: two devpts instances give the same
// "/dev/pts/N". A fake /proc whose two processes both link "/dev/pts/9", of which only the first leads to the slave's device.
func TestScanHoldersComparesTheDeviceAndNotTheTextOfTheLink(t *testing.T) {
	root := t.TempDir()
	for _, pid := range []string{"100", "101"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, pid, "fd"), 0o700))
		require.NoError(t, os.Symlink("/dev/pts/9", filepath.Join(root, pid, "fd", "0")))
	}
	ours, theirs := fileID{dev: 5, rdev: 9}, fileID{dev: 6, rdev: 9}
	at := func(path string) (fileID, bool) {
		if strings.Contains(path, "/101/") {
			return theirs, true
		}
		return ours, true
	}
	assert.Equal(t, []int{100}, scanHolders(root, ours, at))
}

// A process that has exited and is waiting to be reaped is not a process of the terminal: the table leaves it out, so that it cannot
// keep a ladder waiting for a kill that has nothing to end.
func TestTheProcessTableLeavesOutAProcessThatHasExitedAndIsNotReaped(t *testing.T) {
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child")
	// The outer shell becomes `sleep`, which never waits: its child, which writes its pid and exits, stays a zombie. The shell's text is
	// fixed and the file is its argument (a path with a space in it stays one word).
	holder := exec.Command("sh", "-c", `sh -c 'echo $$ > "$1"' sh "$1" & exec sleep 60026`, "sh", childFile)
	require.NoError(t, holder.Start())
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	child := pidIn(t, childFile)
	require.Eventually(t, func() bool { return exitedUnreaped(child) }, settle, 5*time.Millisecond, "the child never became a zombie")
	table, ok := processTable()
	require.True(t, ok)
	for _, p := range table {
		assert.NotEqual(t, child, p.pid, "a zombie is in the table")
	}
	assert.True(t, slices.ContainsFunc(table, func(p procInfo) bool { return p.pid == holder.Process.Pid }), "the live parent is")
}

// A process of the user's own whose row cannot be read is not a process that is not there: the table is then partial, so that the ladder falls back to
// the shell and the foreground group, while a process that has gone is skipped. (A directory where the stat file should be cannot be
// read by anyone, whatever user the test runs as.)
func TestTheProcessTableIsIncompleteWhenARowCannotBeRead(t *testing.T) {
	root := t.TempDir()
	row := "1 (init) S 0 1 1 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 100 0 0"
	require.NoError(t, os.MkdirAll(filepath.Join(root, "1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "1", "stat"), []byte(row), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "2"), 0o700)) // a process that is gone: no stat file in its directory
	uid := os.Getuid()
	table, complete := readTable(root, uid)
	require.True(t, complete, "a process that has gone is skipped")
	assert.Len(t, table, 1)

	require.NoError(t, os.MkdirAll(filepath.Join(root, "3", "stat"), 0o700)) // a row that is there and cannot be read
	table, complete = readTable(root, uid)
	assert.False(t, complete, "a row of the user's own that cannot be read makes the table partial")
	assert.Len(t, table, 1, "and what could be read is still given")

	// With /proc mounted hidepid=1 another user's directory is shown and what is in it is denied: it is not the terminal's to miss.
	table, complete = readTable(root, uid+1)
	assert.True(t, complete, "a row that cannot be read and is not the user's own leaves the table whole")
	assert.Len(t, table, 1)
}

// The state letter of a row is kept, and the letters of a process that has exited are told from the others.
func TestAStatRowKeepsItsStateAndAZombieIsExited(t *testing.T) {
	p, ok := parseStat(7, []byte("7 (x) Z 1 7 7 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 100 0 0"))
	require.True(t, ok)
	assert.Equal(t, byte('Z'), p.state)
	assert.True(t, exited(p.state))
	assert.False(t, exited('S'))
}

// The master of a pty says when nothing holds the slave any longer (a hangup): one system call that tells a close with nothing left to find
// from one that has to look at every descriptor of the user's processes.
func TestThePtyMasterSaysWhenNoProcessHoldsTheSlave(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _ = master.Close() })
	closedWhile := true
	require.NoError(t, control(master, func(fd int) error { closedWhile = slaveClosed(fd); return nil }))
	assert.False(t, closedWhile, "the slave is open")
	require.NoError(t, slave.Close())
	afterwards := false
	require.NoError(t, control(master, func(fd int) error { afterwards = slaveClosed(fd); return nil }))
	assert.True(t, afterwards, "nothing holds the slave")
	holders, _ := ptyHolders(master)
	assert.Empty(t, holders)
}

// A row that cannot be read for want of permission is another user's (with hidepid the directories of their processes are listed and what
// is in them is denied): skipped, and the table stays whole. (A user that owns the file is never denied, so the test is for a user that is
// not root.)
func TestTheProcessTableSkipsARowThatIsDeniedAndStaysWhole(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every row: not run as root")
	}
	root := t.TempDir()
	row := "1 (init) S 0 1 1 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 100 0 0"
	require.NoError(t, os.MkdirAll(filepath.Join(root, "1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "1", "stat"), []byte(row), 0o600))
	denied := filepath.Join(root, "2")
	require.NoError(t, os.MkdirAll(denied, 0o700))
	require.NoError(t, os.Chmod(denied, 0)) // listed, and nothing in it can be reached
	t.Cleanup(func() { _ = os.Chmod(denied, 0o700) })
	table, complete := readTable(root, os.Getuid())
	assert.True(t, complete, "a row that is denied is not the user's own")
	assert.Len(t, table, 1)
}

// The tree of a process as the kernel keeps it: a shell, its job, and the job's child, and nothing else of the machine.
func TestTheTreeOfAShellIsTheShellItsJobsAndTheirChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pids")
	shell := exec.Command("sh", "-c", `sh -c 'sleep 60028 & echo $$ $! > "$1"; wait' sh "$1" & wait`, "sh", pidFile)
	require.NoError(t, shell.Start())
	t.Cleanup(func() { _ = shell.Process.Kill(); _ = shell.Wait() })
	var job, sleep int
	require.Eventually(t, func() bool {
		f := strings.Fields(strings.Join(fileLines(pidFile), " "))
		if len(f) != 2 {
			return false
		}
		job, _ = strconv.Atoi(f[0])
		sleep, _ = strconv.Atoi(f[1])
		return job > 0 && sleep > 0
	}, settle, 5*time.Millisecond)
	t.Cleanup(func() { _ = syscall.Kill(sleep, syscall.SIGKILL) })
	rows, ok := treeRows(shell.Process.Pid, nil)
	require.True(t, ok)
	var pids []int
	for _, p := range rows {
		pids = append(pids, p.pid)
	}
	slices.Sort(pids)
	want := []int{shell.Process.Pid, job, sleep}
	slices.Sort(want)
	assert.Equal(t, want, pids)
	extra, ok := treeRows(0, []int{sleep})
	require.True(t, ok)
	assert.Len(t, extra, 1, "a pid that was seen before is a row of its own")
}

// A job that the shell's death orphans: `( (cmd &) )` hands it to init at once, it stays in the terminal's session, and it holds no
// descriptor of the terminal. It ignores the hangup and the terminate, and is ended by the kill (the idiom of the user who closes a terminal
// on something they started "in the background" and wanted to outlive nothing).
func TestTheCloseLadderKillsAJobThatWasOrphanedBeforeTheCloseAndHoldsNoDescriptorOfTheTerminal(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	jobFile, ready := filepath.Join(dir, "job"), filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, `( ( sh -c 'trap "" HUP TERM; echo $$ > "$1"; exec sleep 60029' sh `+shq(jobFile)+` </dev/null >/dev/null 2>&1 & ) )`)
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	job := pidIn(t, jobFile)

	// Nothing the shell has is left but the job, which no tree and no descriptor names: its ladder must not stop when the shell is gone.
	closed := make(chan error, 1)
	go func() { closed <- m.closeByID(info.ID) }()
	requireGone(t, info.PID, "the shell")
	assert.False(t, ended(job), "the job ignores the hangup")
	clock.Advance(HangupGrace)
	select {
	case closeErr := <-closed:
		require.NoError(t, closeErr)
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the close did not return")
	}
	requireGone(t, job, "the job that was orphaned before the close")
}

// dueIn is when each step of a close ladder that is still armed falls due, counted from now, in order. The lease of a terminal nobody holds
// is on the same clock and is not one: it is due long after the kill.
func (c *fakeClock) dueIn() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	var due []time.Duration
	for _, t := range c.timers {
		if in := t.at.Sub(c.now); t.live && in <= HangupGrace {
			due = append(due, in)
		}
	}
	slices.Sort(due)
	return due
}

// The ladder of a terminal that has a process outliving its shell is over at its kill, which the manager's clock times: the helper that
// waits for a ladder lets that time pass (the warm-up of the thousand-cycle test failed one run in a few hundred, when the shell's own
// child was still running at the instant its shell was reaped, and waited for a kill that the fake clock never reached).
func TestAwaitingALadderLetsItsKillComeWhenAProcessOutlivesItsShell(t *testing.T) {
	m, clock := ladderManager(t)
	dir := t.TempDir()
	jobFile, ready := filepath.Join(dir, "job"), filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	send(t, m, info.ID, `setsid -w sh -c 'trap "" HUP TERM; echo $$ > "$1"; exec sleep 60031' sh `+shq(jobFile)+` </dev/null >/dev/null 2>&1 &`)
	send(t, m, info.ID, "echo READY >> "+shq(ready))
	waitLines(t, ready, "READY")
	job := pidIn(t, jobFile)
	s := m.session(t, info.ID)
	require.NoError(t, m.closeByID(info.ID))
	select {
	case <-s.ladderDone:
		require.FailNow(t, "the ladder was over before its time: the process that ignores hangup and terminate is still there")
	default:
	}
	awaitLadder(t, clock, s)
	requireGone(t, job, "the process that outlived its shell")
}
