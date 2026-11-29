//go:build !windows

package terminal

import (
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordedLadder is a ladder on a fake clock whose signals are written down: the steps and their instants are what it is about.
type recordedLadder struct {
	*ladder
	clock  *fakeClock
	mu     sync.Mutex
	sent   []syscall.Signal
	via    []string
	killed int
	exited chan struct{}
	// checked is closed when the ladder first asked whether anything of the terminal is left.
	checked chan struct{}
	present bool
	reach   bool
	// unreadable makes the listing of the terminal's processes fail, which is not the same as finding none.
	unreadable bool
	exitOnce   sync.Once
	// events is what the ladder did, in order: "kill" and "finish".
	events []string
}

// event writes down what the ladder did.
func (r *recordedLadder) event(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, what)
}

func (r *recordedLadder) happened() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// exit says the shell has ended, once: the observer of the ladder is released when the test ends.
func (r *recordedLadder) exit() { r.exitOnce.Do(func() { close(r.exited) }) }

func newRecordedLadder() *recordedLadder {
	r := &recordedLadder{clock: newFakeClock(), exited: make(chan struct{}), checked: make(chan struct{}), present: true, reach: true}
	r.ladder = &ladder{
		clock: r.clock, term: HangupTerm, grace: HangupGrace,
		signal: func(sig syscall.Signal, _ int) bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.reach {
				r.sent = append(r.sent, sig)
			}
			return r.reach
		},
		fallback: func(sig syscall.Signal) int {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.via = append(r.via, sig.String())
			return 0
		},
		prime: func() {},
		empty: func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			select {
			case <-r.checked:
			default:
				close(r.checked)
			}
			return !r.present && !r.unreadable
		},
		kill: func() {
			r.mu.Lock()
			r.killed++
			r.mu.Unlock()
			r.event("kill")
		},
		finish: func() { r.event("finish") }, arrived: nil, terminate: newTermGate(), delivery: sync.Mutex{}, mu: sync.Mutex{}, timers: nil, stopped: false,
	}
	return r
}

// waitChecked waits for the ladder to have looked at whether anything of the terminal is left.
func (r *recordedLadder) waitChecked(t *testing.T) {
	t.Helper()
	select {
	case <-r.checked:
	case <-time.After(20 * time.Second):
		require.FailNow(t, "the ladder never asked whether anything of the terminal is left once its shell had ended")
	}
}

func (r *recordedLadder) signals() []syscall.Signal {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]syscall.Signal(nil), r.sent...)
}

func TestTheLadderSendsHangupAtOnceTerminateAtItsInstantAndKillAtTheGraceAndNotBefore(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	r.run(r.exited)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP}, r.signals(), "the hangup is sent at once")
	assert.Equal(t, 2, r.clock.pending())

	r.clock.Advance(HangupTerm - time.Millisecond)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP}, r.signals(), "no terminate before its instant")
	r.clock.Advance(time.Millisecond)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM}, r.signals(), "the terminate at its instant")
	r.clock.Advance(HangupGrace - HangupTerm - time.Millisecond)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM}, r.signals(), "no kill before the grace")
	assert.Zero(t, r.killed)
	r.clock.Advance(time.Millisecond)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGKILL}, r.signals(), "the kill at the grace")
	assert.Equal(t, 1, r.killed, "the shell's context is cancelled after the kill")
	assert.Zero(t, r.clock.pending())
}

func TestALadderWhoseShellEndedWithNothingLeftStopsItsTimersAndSendsNothingMore(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	r.run(r.exited)
	r.mu.Lock()
	r.present = false
	r.mu.Unlock()
	r.exit()
	r.waitChecked(t)
	require.Eventually(t, func() bool { return r.clock.pending() == 0 }, 20*time.Second, time.Millisecond, "the ladder kept its timers")
	r.clock.Advance(HangupGrace)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP}, r.signals(), "nothing is sent to a terminal that has nothing left")
	assert.Zero(t, r.killed)
}

// What outlives its shell (a job, a process that left the session) is still ended: the ladder does not stop with the shell.
func TestALadderWhoseShellEndedWithAProcessLeftStillTerminatesAndKillsIt(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	r.run(r.exited)
	r.exit()
	r.waitChecked(t)
	// The ladder has seen the shell gone and a process left: the two timers are still there, and the steps run.
	r.clock.Advance(HangupGrace)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGKILL}, r.signals())
	assert.Zero(t, r.clock.pending())
}

// A host that cannot list processes signals the shell and its foreground group at each step, as it did before the ladder.
func TestALadderThatCannotListProcessesFallsBackToTheShellAndItsForeground(t *testing.T) {
	r := newRecordedLadder()
	r.reach = false
	r.run(r.exited)
	r.clock.Advance(HangupGrace)
	assert.Equal(t, []string{"hangup", "terminated", "killed"}, r.via)
	assert.Empty(t, r.signals())
}

// kills is what a lineage sent: "pid signal" and "-group signal".
type kills struct {
	mu   sync.Mutex
	sent []string
}

func (k *kills) send(pid int, sig syscall.Signal) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sent = append(k.sent, strconv.Itoa(pid)+" "+strconv.Itoa(int(sig)))
}

func (k *kills) all() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Sorted(slices.Values(k.sent))
}

// lineageOn is a lineage of shell 100 over a table that the test replaces between steps.
func lineageOn(table *[]procInfo, k *kills) *lineage {
	l := newLineage(100, 10, nil)
	l.holders = nil
	l.tree = nil // the fixtures are whole tables
	l.sessionPids = nil
	l.session = 0 // not whatever session pid 100 has on the machine the test runs on
	l.list = func() ([]procInfo, bool) { return slices.Clone(*table), true }
	l.startOf = func(pid int) (uint64, bool) {
		for _, p := range *table {
			if p.pid == pid {
				return p.start, true
			}
		}
		return 0, false
	}
	l.kill = k.send
	// The host's identity is a fixture's too, so that no test depends on the pid and group the runner has.
	l.ownPid, l.ownGroup, l.listing = hostPid, hostGroup, true
	return l
}

// The host of the fixtures: a pid and a group that no fixture process has.
const (
	hostPid   = 7777
	hostGroup = 7776
)

// One shell, its job in a group of its own (same session), a child that called setsid and a grandchild of that child, a stranger's
// process, and the host's own: the terminal's are the first four, signalled by pid and by group, and the host's group never.
func TestALineageSignalsTheSessionAndTheTreeAndByGroupAndNothingElse(t *testing.T) {
	table := []procInfo{
		{pid: 1, ppid: 0, pgid: 1, session: 1, start: 1},
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},            // the shell, the leader of its session
		{pid: 101, ppid: 100, pgid: 101, session: 100, start: 11},           // a job in a group of its own
		{pid: 102, ppid: 1, pgid: 102, session: 100, start: 12},             // a daemonized job: handed to init, still in the session
		{pid: 200, ppid: 100, pgid: 200, session: 200, start: 20},           // called setsid
		{pid: 201, ppid: 200, pgid: 200, session: 200, start: 21},           // its child
		{pid: 300, ppid: 1, pgid: 300, session: 300, start: 30},             // a stranger's
		{pid: hostPid, ppid: 100, pgid: hostGroup, session: 100, start: 40}, // the host's own: in the session, and never signalled
	}
	k := &kills{}
	l := lineageOn(&table, k)
	require.True(t, l.signalWith(syscall.SIGTERM, true, false, true, false, 0))
	// A process of the terminal's own session is signalled once, by its group; one outside it (it called setsid) by its pid alone.
	want := []string{"-100 15", "-101 15", "-102 15", "200 15", "201 15"}
	slices.Sort(want)
	assert.Equal(t, want, k.all())
}

// The shell is reaped and its pid may be anyone's: the tree is not walked from it, the session's members and what was seen before are
// still the terminal's, and a pid that was reused by another process (another start time) is not.
func TestALineageAfterItsShellIsReapedKeepsWhatItSawAndNeverATakenPid(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 200, ppid: 100, pgid: 200, session: 200, start: 20}, // called setsid
		{pid: 102, ppid: 1, pgid: 102, session: 100, start: 12},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	require.True(t, l.signalWith(syscall.SIGHUP, true, false, true, false, 0))

	// The shell is gone; the setsid child lives on under init; pid 100 and a pid 201 now belong to strangers; 102 is still there.
	table = []procInfo{
		{pid: 100, ppid: 1, pgid: 100, session: 900, start: 99},
		{pid: 200, ppid: 1, pgid: 200, session: 200, start: 20},
		{pid: 201, ppid: 200, pgid: 200, session: 200, start: 21},
		{pid: 102, ppid: 1, pgid: 102, session: 100, start: 12},
	}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	// Pid 100 is a stranger now, so the session is no longer trusted: the job that was seen is signalled by its pid, not by its group.
	want := []string{"102 9", "200 9", "201 9"}
	slices.Sort(want)
	assert.Equal(t, want, k.all(), "the reused pid 100 is not the shell, and what the child of 200 is, it is by its parent")
}

// The terminal is empty and its session id is recycled for a stranger: the stranger is not the terminal's.
func TestALineageForgetsItsSessionWhenNothingOfItIsLeft(t *testing.T) {
	table := []procInfo{{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}}
	k := &kills{}
	l := lineageOn(&table, k)
	require.True(t, l.signalWith(syscall.SIGHUP, true, false, true, false, 0))
	table = nil
	_, ok := l.scan(false)
	require.True(t, ok)
	// Nothing is left of the terminal, and a stranger's session has the id (its leader has gone, its member has not): not trusted.
	table = []procInfo{{pid: 101, ppid: 1, pgid: 100, session: 100, start: 100}}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Empty(t, k.all(), "a stranger's session that took the id is not signalled")
}

// A pid whose process changed between the reading of the table and the signal is not signalled.
func TestALineageDoesNotSignalAProcessThatWasReplacedAfterTheTableWasRead(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 101, ppid: 100, pgid: 101, session: 100, start: 11},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.list = func() ([]procInfo, bool) {
		read := slices.Clone(table)
		table = []procInfo{table[0], {pid: 101, ppid: 1, pgid: 101, session: 7, start: 500}}
		return read, true
	}
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Equal(t, []string{"-100 9"}, k.all(), "101 was replaced by a stranger: only the shell's group")
}

// A process that holds the terminal's pts is the terminal's, whatever its session, group and parent.
func TestALineageTakesAProcessThatHoldsTheTerminalForItsOwn(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 300, ppid: 1, pgid: 300, session: 300, start: 30},
		{pid: 301, ppid: 1, pgid: 301, session: 301, start: 31},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.holders = func() ([]int, uint64) { return []int{300}, 0 }
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Equal(t, []string{"-100 9", "300 9"}, k.all(), "a holder is signalled by its pid, not by its group")
}

// The shell's pid is held by another process (it has another start time than the shell was spawned with): it is not walked.
func TestALineageDoesNotTakeAProcessThatHasTheShellsPidButNotItsStartTime(t *testing.T) {
	table := []procInfo{{pid: 100, ppid: 1, pgid: 100, session: 100, start: 99}, {pid: 101, ppid: 100, pgid: 101, session: 100, start: 100}}
	k := &kills{}
	l := lineageOn(&table, k)
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Empty(t, k.all())
}

// Terminal A's shell is gone and a terminal B has taken the tty (the key of the session): A's kill reaches A's survivors only, found
// while its shell lived, and never B (on macOS the key is the tty's device, which another terminal gets once A's master is closed).
func TestALineageNeverSignalsATerminalThatTookTheSessionKeyAfterItsShellWasGone(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 777, start: 10},
		{pid: 101, ppid: 1, pgid: 101, session: 777, start: 11},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.stableSession = false // the key is a tty's device, which another terminal gets
	require.True(t, l.signalWith(syscall.SIGHUP, true, false, true, false, 0))

	table = []procInfo{
		{pid: 101, ppid: 1, pgid: 101, session: 777, start: 11},
		{pid: 300, ppid: 50, pgid: 300, session: 777, start: 30},
		{pid: 301, ppid: 300, pgid: 301, session: 777, start: 31},
	}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"-101 9"}, k.all(), "only A's survivor: B has the session key now, and is not A")
}

// A process that holds the terminal's pts counts only when it has no controlling terminal (a daemon) or this terminal's: another
// terminal's shell, or a watcher in its group, that holds this pts is that terminal's, and is not signalled.
func TestALineageTakesAHolderThatHasNoTerminalOrThisOnesAndNotAnotherTerminalsShell(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10, tty: 4000},
		{pid: 300, ppid: 50, pgid: 300, session: 300, start: 30, tty: 5000},  // another terminal's shell
		{pid: 301, ppid: 300, pgid: 300, session: 300, start: 31, tty: 5000}, // its watcher, in its group
		{pid: 302, ppid: 1, pgid: 302, session: 302, start: 32, tty: 0},      // a daemon
		{pid: 303, ppid: 1, pgid: 100, session: 100, start: 33, tty: 4000},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.holders = func() ([]int, uint64) { return []int{300, 301, 302, 303}, 4000 }
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Equal(t, []string{"-100 9", "302 9"}, k.all())
}

// Where the key of a session is stable, a process that forks into the session after the shell is gone is found while a member that was
// seen before is still there: its parent may have exited and its descriptors of the terminal may be closed, so no tree and no holder
// names it.
func TestALineageOnAStableSessionKeyFindsAProcessThatForkedIntoTheSessionAfterItsShellWasGone(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 101, ppid: 1, pgid: 101, session: 100, start: 11},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.stableSession = true
	require.True(t, l.signalWith(syscall.SIGHUP, true, false, true, false, 0))

	table = []procInfo{
		{pid: 101, ppid: 1, pgid: 101, session: 100, start: 11},
		{pid: 150, ppid: 1, pgid: 150, session: 100, start: 15}, // a child of 101 that was handed to init, in the session
	}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"-101 9", "-150 9"}, k.all())

	// A process of the session that is none of those seen is a member too: a session id is not reused while a process of it lives.
	table = []procInfo{{pid: 151, ppid: 1, pgid: 151, session: 100, start: 16}}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"-151 9"}, k.all(), "a member of the session, found after the shell is gone")

	// Once a whole scan finds nothing of it, the session key is nobody's.
	table = []procInfo{}
	_, ok := l.scan(false)
	require.True(t, ok)
	table = []procInfo{{pid: 152, ppid: 1, pgid: 152, session: 100, start: 17}}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Empty(t, k.all(), "nothing of the session was left: the key may be a stranger's")
}

// The quick look reads the processes of the session too, where its key is stable, by pid (a cheap listing, not the table): what the
// shell's death orphaned is in no tree and holds no descriptor of the terminal, and the end of a ladder does not wait for the kill that
// it needs.
func TestAnEmptyQuickLookIsNotTheEndWhileAProcessOfTheSessionLives(t *testing.T) {
	table := []procInfo{}
	l := lineageOn(&table, &kills{})
	l.stableSession = true
	l.session = 100
	l.holders = func() ([]int, uint64) { return nil, 0 }
	orphan := procInfo{pid: 160, ppid: 1, pgid: 160, session: 100, start: 60}
	living := true
	l.sessionPids = func(session uint64) ([]int, bool) {
		if session == 100 && living {
			return []int{160}, true
		}
		return nil, true
	}
	l.tree = func(_ int, extra []int) ([]procInfo, bool) {
		if slices.Contains(extra, 160) && living {
			return []procInfo{orphan}, true
		}
		return []procInfo{}, true
	}
	assert.False(t, l.empty(false), "the tree and what was seen are empty and a process of the session is not")
	living = false
	assert.True(t, l.empty(false), "nothing of the session is left")
}

// The identity of a process is looked at right before its own signal, not once for the list: a process that was replaced while an
// earlier signal of the same call was being delivered is not signalled.
func TestALineageLooksAtEachProcessRightBeforeItsOwnSignal(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 300, ppid: 1, pgid: 300, session: 300, start: 30, tty: 0},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.holders = func() ([]int, uint64) { return []int{300}, 0 }
	l.kill = func(pid int, sig syscall.Signal) {
		k.send(pid, sig)
		// The first signal takes a moment, in which 300 is replaced by another process that has its pid.
		table = []procInfo{table[0], {pid: 300, ppid: 1, pgid: 300, session: 9, start: 999}}
	}
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Equal(t, []string{"-100 9"}, k.all(), "300 was replaced after the list was made: it is not signalled")
}

// A helper that holds the terminal's pts and has no terminal is signalled by its pid: the rest of its group (a service of the user's, with
// no part in the terminal) is not.
func TestALineageDoesNotSignalTheGroupOfAHolderThatIsNotInTheTerminalsSession(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 400, ppid: 1, pgid: 400, session: 400, start: 40},   // a service: the leader of its group, no part in the terminal
		{pid: 401, ppid: 400, pgid: 400, session: 400, start: 41}, // its helper, which holds the pts
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.holders = func() ([]int, uint64) { return []int{401}, 0 }
	require.True(t, l.signalWith(syscall.SIGKILL, true, false, true, false, 0))
	assert.Equal(t, []string{"-100 9", "401 9"}, k.all())
}

// A step is delivered only after the one before it is: a reading of the table for the hangup that takes longer than the terminate's
// instant does not let the terminate overtake it. The test waits for the terminate to be waiting for its turn (the ladder says so), then
// for it not to be delivered meanwhile (a wait for something not to happen can only get weaker on a busy machine).
func TestALadderDeliversTheTerminateOnlyAfterTheHangupIsDelivered(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	hangupStarted, release := make(chan struct{}), make(chan struct{})
	inner := r.signal
	terminateTried, terminateWaits := make(chan struct{}), make(chan struct{})
	r.signal = func(sig syscall.Signal, skip int) bool {
		switch sig { //nolint:exhaustive // only the two steps that are ordered
		case syscall.SIGHUP:
			close(hangupStarted)
			<-release
		case syscall.SIGTERM:
			close(terminateTried)
		}
		return inner(sig, skip)
	}
	r.arrived = func(sig syscall.Signal) {
		if sig == syscall.SIGTERM {
			close(terminateWaits)
		}
	}
	ran := make(chan struct{})
	go func() { r.run(r.exited); close(ran) }()
	<-hangupStarted
	advanced := make(chan struct{})
	go func() { r.clock.Advance(HangupTerm); close(advanced) }()
	select {
	case <-terminateWaits:
	case <-time.After(settle):
		require.FailNow(t, "the terminate never came to wait for its turn")
	}
	select {
	case <-terminateTried:
		require.FailNow(t, "the terminate was delivered while the hangup was still being delivered")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-ran
	<-advanced
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM}, r.signals(), "the hangup first, then the terminate")
}

// The kill never overtakes a terminate that is pending: it waits for the terminate to be over (delivered, or cancelled) before it asks for
// its turn, whatever the order the callbacks run in. The test waits for the kill to be PARKED at that wait (the gate counts its waiters
// under the lock it waits on, so a count of one means it has gone to sleep: positive evidence, no time), then delivers the terminate. A
// kill that does not wait is never parked, and the test fails for want of it.
func TestALadderDeliversTheTerminateBeforeTheKillWhenBothWaitForALateHangup(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	var steps sync.WaitGroup
	steps.Add(1)
	go func() { defer steps.Done(); r.step(syscall.SIGKILL) }() // the kill comes first, the terminate has not been delivered
	require.Eventually(t, func() bool { return r.terminate.parked() == 1 }, settle, time.Millisecond, "the kill never waited for the terminate")
	r.step(syscall.SIGTERM)
	steps.Wait()
	assert.Equal(t, []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}, r.signals(), "terminate, then kill")
}

// The ladder is not over while a signal is on its way: the observer that finds nothing left waits for the step that is being delivered,
// and the kill is sent before the ladder reports that it has finished.
func TestALadderThatIsDoneWaitsForTheStepThatIsBeingDelivered(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	r.present = false
	killStarted, release := make(chan struct{}), make(chan struct{})
	inner := r.signal
	r.signal = func(sig syscall.Signal, skip int) bool {
		if sig == syscall.SIGKILL {
			close(killStarted)
			<-release
		}
		return inner(sig, skip)
	}
	r.run(r.exited)
	stepped := make(chan struct{})
	go func() { r.step(syscall.SIGTERM); r.step(syscall.SIGKILL); close(stepped) }()
	<-killStarted
	r.exit() // the shell ends: the observer finds nothing left while the kill is on its way
	r.waitChecked(t)
	select {
	case <-time.After(50 * time.Millisecond):
	case <-stepped:
	}
	assert.Equal(t, []string(nil), r.happened(), "the ladder has neither killed nor finished while the kill is being delivered")
	close(release)
	<-stepped
	require.Eventually(t, func() bool { return len(r.happened()) == 2 }, settle, time.Millisecond)
	assert.Equal(t, []string{"kill", "finish"}, r.happened(), "the kill, then the end of the ladder")
}

// Where the system cannot list processes the ladder is over when the shell is: nothing else is known of the terminal.
func TestALineageWhereProcessesCannotBeListedIsEmptyWhenTheShellHasEnded(t *testing.T) {
	table := []procInfo{}
	l := lineageOn(&table, &kills{})
	l.listing = false
	assert.False(t, l.empty(true), "the shell lives")
	assert.True(t, l.empty(false), "the shell has ended and there is nothing else to look for")
}

// What one reading found is judged by what that reading knew: a later reading that finds nothing and forgets the session does not change
// it.
func TestASnapshotKeepsTheSessionItWasJudgedBy(t *testing.T) {
	table := []procInfo{{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10, tty: 5}}
	l := lineageOn(&table, &kills{})
	snap, ok := l.scan(true)
	require.True(t, ok)
	table = nil
	_, ok = l.scan(false) // finds nothing: the lineage forgets its session
	require.True(t, ok)
	assert.Equal(t, uint64(100), snap.session)
	assert.True(t, snap.owned(procInfo{pid: 100, pgid: 100, session: 100, start: 10, tty: 5, ppid: 50, state: 0}))
}

// A table that could not be read is not a table that has nothing in it: the ladder keeps its steps.
func TestALadderThatCannotListTheTerminalAfterItsShellEndedKeepsItsSteps(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	r.unreadable = true
	r.run(r.exited)
	r.exit()
	r.waitChecked(t)
	assert.Equal(t, 2, r.clock.pending(), "the terminate and the kill are still armed")
	r.clock.Advance(HangupGrace)
	assert.Equal(t, []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGKILL}, r.signals())
}

// A table that could not be read has not found the terminal empty.
func TestALineageThatCannotReadTheTableIsNotEmpty(t *testing.T) {
	table := []procInfo{}
	l := lineageOn(&table, &kills{})
	assert.True(t, l.empty(true), "a table that was read and has nothing in it")
	l.list = func() ([]procInfo, bool) { return nil, false }
	assert.False(t, l.empty(true), "a table that could not be read says nothing")
}

// Two scans that overlap: the one that read the table first commits last, and must not take back what the newer one found. A descendant
// of a process that left the session is found by the newer scan; it then forks a child that outlives it and is handed to init with no
// descriptor of the terminal: only what the lineage remembers can still name it. The order is forced by the hook between the reading and the
// lock, not by time.
func TestAScanThatReadTheTableFirstAndCommitsLastDoesNotTakeBackWhatANewerScanFound(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}
	daemon := procInfo{pid: 200, ppid: 100, pgid: 200, session: 200, start: 20} // called setsid
	child := procInfo{pid: 201, ppid: 200, pgid: 200, session: 200, start: 21}  // a child of the daemon
	tables := [][]procInfo{
		{shell, daemon},        // read by the older scan, before the child exists
		{shell, daemon, child}, // read by the newer scan
	}
	reads := 0
	table := []procInfo{}
	k := &kills{}
	l := lineageOn(&table, k)
	l.list = func() ([]procInfo, bool) {
		reads++
		return slices.Clone(tables[reads-1]), true
	}
	older := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	l.afterRead = func() {
		calls++
		if calls == 1 { // the older scan, between its reading and its lock
			close(older)
			<-release
		}
	}
	done := make(chan struct{})
	go func() { _, _ = l.scan(true); close(done) }()
	<-older
	_, ok := l.scan(true) // the newer scan reads after the older one and commits first
	require.True(t, ok)
	close(release)
	<-done

	// The daemon is gone with the shell; its child lives on under init, outside the session, and no descriptor of the terminal is open.
	table = []procInfo{{pid: 201, ppid: 1, pgid: 200, session: 200, start: 21}}
	l.list = func() ([]procInfo, bool) { return slices.Clone(table), true }
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"201 9"}, k.all(), "the child that the newer scan found is still the terminal's")
}

// A table that is partial (a row of the user's own could not be read) is scanned for what it shows: those are signalled, nothing is said
// of the absence of the rest, and the fallback is still asked for when the shell itself could not be seen.
func TestAPartialTableIsSignalledForWhatItShowsAndNeverSaysTheTerminalIsEmpty(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}
	job := procInfo{pid: 101, ppid: 100, pgid: 101, session: 100, start: 11}
	table := []procInfo{shell, job}
	k := &kills{}
	l := lineageOn(&table, k)
	partial := true
	l.list = func() ([]procInfo, bool) { return slices.Clone(table), !partial }

	assert.True(t, l.signalWith(syscall.SIGTERM, true, false, true, false, 0), "the shell is in what could be read: nothing more is needed")
	assert.Equal(t, []string{"-100 15", "-101 15"}, k.all())
	assert.False(t, l.empty(true))
	table = []procInfo{}
	assert.False(t, l.empty(false), "a partial table with nothing in it is not an empty terminal")

	table = []procInfo{job} // the shell's own row is the one that could not be read
	k.sent = nil
	assert.False(t, l.signalWith(syscall.SIGTERM, true, false, true, false, 0), "the shell is missing: the fallback is still needed")
	assert.Equal(t, []string{"-101 15"}, k.all(), "and what could be read was signalled")
}

// The fallback path continues what it hangs up and terminates, as the listing path does, and does not continue after the kill.
func TestTheFallbackContinuesAfterHangupAndTerminateAndNotAfterTheKill(t *testing.T) {
	record := func(sig syscall.Signal, cont bool, group int) []string {
		var sent []string
		fallbackSignals(100, group, sig, cont, func(target int, s syscall.Signal) { sent = append(sent, strconv.Itoa(target)+" "+strconv.Itoa(int(s))) })
		return sent
	}
	c := strconv.Itoa(int(syscall.SIGCONT)) // 18 on Linux, 19 on macOS
	assert.Equal(t, []string{"-300 1", "-300 " + c, "100 1", "100 " + c}, record(syscall.SIGHUP, true, 300))
	assert.Equal(t, []string{"-300 15", "-300 " + c, "100 15", "100 " + c}, record(syscall.SIGTERM, true, 300))
	assert.Equal(t, []string{"-300 9", "100 9"}, record(syscall.SIGKILL, false, 300))
	assert.Equal(t, []string{"100 1", "100 " + c}, record(syscall.SIGHUP, true, 0), "no foreground group of its own: the shell alone")
}

// The hangup is delivered to the shell and its foreground group at once, before the table is read: a scan that takes its time (a
// loaded machine, a long table) does not delay the first thing a close does. The test holds the scan and looks for the hangup meanwhile.
func TestTheHangupIsDeliveredBeforeTheTableIsRead(t *testing.T) {
	r := newRecordedLadder()
	t.Cleanup(r.exit)
	scanning, release := make(chan struct{}), make(chan struct{})
	inner := r.signal
	r.signal = func(sig syscall.Signal, skip int) bool {
		if sig == syscall.SIGHUP {
			close(scanning)
			<-release
		}
		return inner(sig, skip)
	}
	ran := make(chan struct{})
	go func() { r.run(r.exited); close(ran) }()
	<-scanning // the scan for the rest has begun and is held
	r.mu.Lock()
	hungUp := slices.Contains(r.via, "hangup")
	r.mu.Unlock()
	assert.True(t, hungUp, "the shell and its foreground group were hung up before the table was read")
	assert.Empty(t, r.signals(), "and the table has not been used yet")
	close(release)
	<-ran
}

// The group that was hung up at once is not signalled again by the scan that follows, nor what is in it; the rest of the terminal is.
func TestALineageLeavesOutTheGroupThatWasSignalledAlready(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 500, ppid: 100, pgid: 500, session: 100, start: 50}, // the foreground group, hung up already
		{pid: 501, ppid: 500, pgid: 500, session: 100, start: 51},
		{pid: 102, ppid: 100, pgid: 102, session: 100, start: 12}, // a job
	}
	k := &kills{}
	l := lineageOn(&table, k)
	require.True(t, l.signalWith(syscall.SIGHUP, true, true, false, false, 500))
	c := strconv.Itoa(int(syscall.SIGCONT))
	assert.Equal(t, []string{"-100 1", "-100 " + c, "-102 1", "-102 " + c}, k.all())
}

// The look at what holds the pts is left out when it is not asked for.
func TestALineageDoesNotLookAtTheHoldersWhenItIsNotAskedTo(t *testing.T) {
	table := []procInfo{{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}}
	looked := 0
	l := lineageOn(&table, &kills{})
	l.holders = func() ([]int, uint64) { looked++; return nil, 0 }
	_, _ = l.scanWith(true, false, false)
	assert.Zero(t, looked)
	_, _ = l.scanWith(true, true, false)
	assert.Equal(t, 1, looked)
}

// A quick scan reads the shell's descendants and what was seen before, not the table; a table that the quick read cannot give is read
// whole instead.
func TestAQuickScanReadsTheShellsTreeAndWhatWasSeenAndNotTheWholeTable(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 101, ppid: 100, pgid: 101, session: 100, start: 11},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	whole, rooted := 0, []int(nil)
	l.list = func() ([]procInfo, bool) { whole++; return slices.Clone(table), true }
	l.tree = func(root int, _ []int) ([]procInfo, bool) {
		rooted = append(rooted, root)
		return slices.Clone(table), true
	}

	require.True(t, l.signalWith(syscall.SIGHUP, true, true, false, true, 0))
	assert.Zero(t, whole, "the table was not read")
	assert.Equal(t, []int{100}, rooted, "the shell's tree was")
	c := strconv.Itoa(int(syscall.SIGCONT))
	assert.Equal(t, []string{"-100 1", "-100 " + c, "-101 1", "-101 " + c}, k.all())

	assert.False(t, l.empty(false) && false)
	rooted = nil
	table = nil
	assert.True(t, l.empty(false), "nothing of the terminal is left, by the quick read")
	assert.Equal(t, []int{0}, rooted, "the shell is gone: only what was seen is looked at")
	assert.Zero(t, whole)

	l.tree = func(int, []int) ([]procInfo, bool) { return nil, false }
	table = []procInfo{{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}}
	_ = l.signalWith(syscall.SIGHUP, true, true, false, true, 0)
	assert.Equal(t, 1, whole, "where the kernel cannot give the tree, the table is read")
}

// A's survivors die after the terminate, and the pid that was A's session leader comes back as a new session leader of a stranger: A's
// kill does not go into that session. The system gives a pid to a new process only when no process of the old session lives, so a pid in
// use again by a process other than the shell says the session is empty.
func TestALineageForgetsASessionWhoseLeaderPidHasComeBackAsAStrangersLeader(t *testing.T) {
	table := []procInfo{
		{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10},
		{pid: 101, ppid: 100, pgid: 101, session: 100, start: 11},
	}
	k := &kills{}
	l := lineageOn(&table, k)
	l.stableSession = true
	require.True(t, l.signalWith(syscall.SIGTERM, true, true, true, false, 0)) // the session is learned from the shell

	// Everything of A has died; pid 100 is a new session leader, with a member of its own.
	table = []procInfo{
		{pid: 100, ppid: 1, pgid: 100, session: 100, start: 900},
		{pid: 101, ppid: 100, pgid: 101, session: 100, start: 901},
	}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Empty(t, k.all(), "the session of pid 100 is a stranger's now")

	// A table without pid 100 says nothing: the old session may live on, and its members are found.
	l = lineageOn(&table, k)
	l.stableSession = true
	table = []procInfo{{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}, {pid: 101, ppid: 100, pgid: 101, session: 100, start: 11}}
	require.True(t, l.signalWith(syscall.SIGTERM, true, true, true, false, 0))
	table = []procInfo{{pid: 160, ppid: 1, pgid: 160, session: 100, start: 60}}
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"-160 9"}, k.all(), "the leader is gone and nobody has its pid: the session is still A's")
}

// A table that was not whole forgets nothing: a process that was seen and is not in it is remembered, and found by the next whole table
// even though it has been reparented, is in no session of the terminal and holds nothing of it.
func TestAPartialTableDoesNotMakeTheLineageForgetWhatItSaw(t *testing.T) {
	shell := procInfo{pid: 100, ppid: 50, pgid: 100, session: 100, start: 10}
	daemon := procInfo{pid: 200, ppid: 100, pgid: 200, session: 200, start: 20} // called setsid
	table := []procInfo{shell, daemon}
	k := &kills{}
	l := lineageOn(&table, k)
	partial := false
	l.list = func() ([]procInfo, bool) { return slices.Clone(table), !partial }
	require.True(t, l.signalWith(syscall.SIGHUP, true, false, true, false, 0)) // a whole table: the daemon is seen

	partial, table = true, []procInfo{shell} // one that could not read the daemon's row
	require.True(t, l.signalWith(syscall.SIGTERM, true, false, true, false, 0))

	partial, table = false, []procInfo{{pid: 200, ppid: 1, pgid: 200, session: 200, start: 20}} // the daemon, orphaned, with no tie to the terminal
	k.sent = nil
	require.True(t, l.signalWith(syscall.SIGKILL, false, false, true, false, 0))
	assert.Equal(t, []string{"200 9"}, k.all(), "the daemon that was seen is still the terminal's")
}

// A listing of the session that failed is not a session with nobody in it: the quick look is then not whole, and the ladder does not stop.
func TestAFailedSessionListingIsNotAnEmptySession(t *testing.T) {
	table := []procInfo{}
	l := lineageOn(&table, &kills{})
	l.stableSession = true
	l.session = 100
	l.holders = func() ([]int, uint64) { return nil, 0 }
	l.tree = func(int, []int) ([]procInfo, bool) { return []procInfo{}, true }
	listed := false
	l.sessionPids = func(uint64) ([]int, bool) { return nil, listed }
	assert.False(t, l.empty(false), "the listing of the session failed: nothing is said of the session")
	listed = true
	assert.True(t, l.empty(false), "a listing that was made and found nobody")
}
