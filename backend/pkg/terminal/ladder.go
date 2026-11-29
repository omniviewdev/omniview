//go:build !windows

package terminal

import (
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// procInfo is a process as the system's table says it is. start is the system's own stamp of when the process began: with the pid
// it names one process for good, so that a pid that was reused is not taken for the one it was.
type procInfo struct {
	pid, ppid, pgid int
	// session names the process's session: the session leader's pid on Linux, the kernel's session record on macOS. Zero is unknown.
	session uint64
	start   uint64
	// tty names the process's controlling terminal (the device number the system gives it); zero when it has none.
	tty uint64
	// state is the system's letter for what the process is doing ('Z' is one that has exited and is not reaped yet); zero where unknown.
	state byte
}

// lineage is every process that belongs to a terminal: those of the shell's session (the shell, its foreground program, its jobs,
// each in a group of its own), and the descendants of any of them, which is what finds a process that left its session with setsid.
// What was seen at one step is kept for the next, so that a process whose parent has since ended (it was handed to init) is still
// the terminal's.
type lineage struct {
	shell int
	mu    sync.Mutex
	// session and tty are the shell's session and controlling terminal, learned while the shell is in the table.
	session uint64
	tty     uint64
	known   map[int]procInfo
	// stableSession says that the key of a session cannot be another terminal's while a process of the session lives (Linux: the id is
	// its leader's pid, which is not reused while the session has a member); macOS keys it by the tty's device, which another terminal
	// gets once this terminal's master is closed.
	stableSession bool
	// list reads the table and kill sends a signal: the system's, unless a test puts its own in their place.
	list       func() ([]procInfo, bool)
	startOf    func(pid int) (uint64, bool)
	holders    func() ([]int, uint64)
	shellStart uint64
	kill       func(pid int, sig syscall.Signal)
	// ownPid and ownGroup are the host's: never listed as a member, and its group never signalled.
	ownPid, ownGroup int
	// listing says that the system can list processes at all: where it cannot, the ladder falls back to the shell and the foreground
	// group, and an unreadable table is the way things are and not a failure that may pass.
	listing bool
}

func newLineage(shell int, shellStart uint64, master *os.File) *lineage {
	return &lineage{
		shell: shell, shellStart: shellStart, mu: sync.Mutex{}, session: 0, tty: 0, known: map[int]procInfo{}, stableSession: sessionKeyIsStable,
		list: processTable, startOf: processStart, holders: func() ([]int, uint64) { return ptyHolders(master) },
		kill:   func(pid int, sig syscall.Signal) { _ = syscall.Kill(pid, sig) },
		ownPid: os.Getpid(), ownGroup: syscall.Getpgrp(), listing: listingSupported,
	}
}

// snapshot is what one reading of the table found: the terminal's processes, and the session and controlling terminal they were
// judged by, which are the values of that reading and no later one's.
type snapshot struct {
	members      []procInfo
	session, tty uint64
}

// owned says whether a process is in the terminal's own session or has its controlling terminal: the group of such a process is
// the terminal's (a group lies in one session). A process found by what it holds, or as a descendant of one that left the session, says
// nothing of its group, which may hold what is not the terminal's.
func (s snapshot) owned(p procInfo) bool {
	return (s.session != 0 && p.session == s.session) || (s.tty != 0 && p.tty == s.tty)
}

// refresh reads the table and returns the terminal's processes now, and whether the table could be read.
func (l *lineage) refresh(shellLives bool) ([]procInfo, bool) {
	snap, ok := l.scan(shellLives)
	return snap.members, ok
}

// scan reads the table and finds the terminal's processes. The shell is the process with its pid and the start time it had at its spawn,
// and only while it has not been reaped (a reaped shell's pid may be anyone's); where the key of a session is stable the session's
// members are found after the shell is gone too. What was seen before counts while it is the same process (same start time). It keeps
// nothing but the table and the set it returns (no index of the table): it runs after the terminal has ended, when the host's heap is read.
func (l *lineage) scan(shellLives bool) (snapshot, bool) {
	scansRunning.Add(1)
	defer scansRunning.Add(-1)
	table, ok := l.list()
	if !ok {
		return snapshot{members: nil, session: 0, tty: 0}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	members := &memberSet{own: l.ownPid, byPid: map[int]procInfo{}}
	l.seed(members, table, shellLives)
	members.descend(table)
	// Nothing is left of the terminal: its session id is free for anyone, and is not trusted again.
	if len(members.byPid) == 0 {
		l.session = 0
	}
	l.known = members.byPid
	out := make([]procInfo, 0, len(members.byPid))
	for _, p := range members.byPid {
		out = append(out, p)
	}
	return snapshot{members: out, session: l.session, tty: l.tty}, true
}

// scansRunning counts the reads of the process table that are going on: a table is alive for a moment, and a reading of the host's heap
// (a test's baseline) waits until none is, so that it measures what the host keeps and not the scan of a terminal that is ending.
var scansRunning atomic.Int64 //nolint:gochecknoglobals // one count for every manager, read by the tests' heap readings

// memberSet is the processes found to be the terminal's.
type memberSet struct {
	own   int
	byPid map[int]procInfo
}

// add takes a process in, unless it is in, is init, or is the host.
func (m *memberSet) add(p procInfo) bool {
	if _, seen := m.byPid[p.pid]; seen || p.pid <= 1 || p.pid == m.own {
		return false
	}
	m.byPid[p.pid] = p
	return true
}

// descend adds what descends from a member: passes over the table until a pass finds nothing new.
func (m *memberSet) descend(table []procInfo) {
	for grown := true; grown; {
		grown = false
		for _, p := range table {
			if _, parent := m.byPid[p.ppid]; parent && m.add(p) {
				grown = true
			}
		}
	}
}

// seed adds what is the terminal's without being a descendant of anything found yet: the shell, what was seen before and is the same
// process, the members of the session (while the shell lives; and, where the key of a session is stable, while a member that was
// seen before and is still the same process keeps the session alive, which finds a process that forked into it after the shell went),
// and the processes that hold the terminal's pts and have no controlling terminal or this one: a process that has another terminal's
// belongs to that terminal, which holds this pts by its own doing, and is left alone.
func (l *lineage) seed(members *memberSet, table []procInfo, shellLives bool) {
	holders, tty := l.holderSet()
	for _, p := range table {
		if p.pid == l.shell && shellLives && (l.shellStart == 0 || p.start == l.shellStart) {
			if l.session == 0 {
				l.session, l.tty = p.session, p.tty
			}
			members.add(p)
		}
	}
	sessionOpen := shellLives || (l.stableSession && l.sessionHeld(table))
	for _, p := range table {
		_, held := holders[p.pid]
		isHolder := held && (p.tty == 0 || p.tty == tty)
		kept, wasSeen := l.known[p.pid]
		inSession := sessionOpen && l.session != 0 && p.session == l.session
		if isHolder || (wasSeen && kept.start == p.start) || inSession {
			members.add(p)
		}
	}
}

// holderSet is the pids that hold the terminal's pts and the terminal's number as a controlling terminal.
func (l *lineage) holderSet() (map[int]struct{}, uint64) {
	if l.holders == nil {
		return nil, 0
	}
	pids, tty := l.holders()
	set := make(map[int]struct{}, len(pids))
	for _, pid := range pids {
		set[pid] = struct{}{}
	}
	return set, tty
}

// sessionHeld says whether a process that was seen before, and is still the same process, is in the session.
func (l *lineage) sessionHeld(table []procInfo) bool {
	if l.session == 0 {
		return false
	}
	for _, p := range table {
		if kept, wasSeen := l.known[p.pid]; wasSeen && kept.start == p.start && p.session == l.session {
			return true
		}
	}
	return false
}

// empty says that the table could be read and nothing of the terminal is in it: a table that could not be read says nothing.
func (l *lineage) empty(shellLives bool) bool {
	if !l.listing {
		// The system cannot list processes: nothing but the shell is known, and it is gone when it has been reaped.
		return !shellLives
	}
	members, ok := l.refresh(shellLives)
	return ok && len(members) == 0
}

// signal sends sig to every process of the terminal once, and says whether it could (the table was read). The group of a process
// that is in the terminal's own session or has its controlling terminal is signalled as a whole (a pipeline it forked); a process that is
// not (a daemon found by what it holds, a descendant of one that left the session) by its pid alone, whatever else is in its group; and
// the host's own group never. Each process is looked at again right before its signal and one that is not the process that was
// listed (its pid was reused) is not signalled: what remains is the moment between that look and the kill(2) itself, which the
// system's numeric kill cannot close. A stopped process gets no signal but a kill until it is continued, so cont continues them after.
func (l *lineage) signal(sig syscall.Signal, shellLives, cont bool) bool {
	snap, ok := l.scan(shellLives)
	if !ok {
		return false
	}
	members, own := snap.members, l.ownGroup
	groups := map[int][]procInfo{}
	for _, p := range members {
		if snap.owned(p) && p.pgid > 1 && p.pgid != own {
			groups[p.pgid] = append(groups[p.pgid], p)
		}
	}
	for group, of := range groups {
		if l.anySame(of) {
			l.deliver(-group, sig, cont)
		}
	}
	for _, p := range members {
		if _, covered := groups[p.pgid]; covered && snap.owned(p) {
			continue
		}
		if l.same(p) {
			l.deliver(p.pid, sig, cont)
		}
	}
	return true
}

// deliver sends the signal to a pid, or to a group when the number is negative, and the continue after it when asked.
func (l *lineage) deliver(target int, sig syscall.Signal, cont bool) {
	l.kill(target, sig)
	if cont {
		l.kill(target, syscall.SIGCONT)
	}
}

// anySame says whether one of the processes is still the process that was listed.
func (l *lineage) anySame(of []procInfo) bool {
	for _, p := range of {
		if l.same(p) {
			return true
		}
	}
	return false
}

// same says whether the process listed is still the process that has its pid.
func (l *lineage) same(p procInfo) bool {
	if l.startOf == nil {
		return true
	}
	start, found := l.startOf(p.pid)
	return found && start == p.start
}

// ladder is how the host ends a terminal's processes when it closes it: SIGHUP at once, as when a real terminal closes; SIGTERM at
// HangupTerm to what ignored it; SIGKILL at HangupGrace to what ignored both. The steps are timed by the manager's clock. The
// ladder does not end when the shell does: a job or a process that left the session may outlive its shell, and the kill still comes
// for it. It ends when nothing of the terminal is left, or after the kill.
type ladder struct {
	clock clock
	// term and grace are when the SIGTERM and the SIGKILL are sent, from the start of the ladder.
	term, grace time.Duration
	// signal delivers sig to the terminal's processes, and says whether it could.
	signal func(sig syscall.Signal) bool
	// fallback delivers sig the way the host did before it could list processes: to the shell and its foreground group.
	fallback func(sig syscall.Signal)
	// empty says that the terminal's processes could be listed and none is left: not that they could not be listed.
	empty func() bool
	// kill is what follows the SIGKILL: the shell's context is cancelled.
	kill func()
	// finish is called once, when the ladder has nothing more to do: after its kill, or when nothing of the terminal was left.
	finish func()

	// arrived, when set, is told of every step as it begins to wait for its turn (the tests' view of the order).
	arrived func(sig syscall.Signal)
	// termDone is closed when the terminate step is over (delivered, or cancelled): the kill waits for it, so that the terminate always
	// comes before it whenever it is pending.
	termDone chan struct{}
	termOnce sync.Once

	// delivery orders the steps: a step is delivered only after the one before it is, whatever the clock says.
	delivery sync.Mutex
	mu       sync.Mutex
	timers   []timer
	stopped  bool
}

// run sends the hangup now and arms the two steps that follow (armed first and held back by the delivery lock until the hangup is
// delivered, so that a slow reading of the table cannot let the terminate overtake it). exited is closed when the shell has been reaped.
func (l *ladder) run(exited <-chan struct{}) {
	l.delivery.Lock()
	defer l.delivery.Unlock()
	l.mu.Lock()
	l.timers = []timer{
		l.clock.AfterFunc(l.term, func() { l.step(syscall.SIGTERM) }),
		l.clock.AfterFunc(l.grace, func() { l.step(syscall.SIGKILL) }),
	}
	l.mu.Unlock()
	l.send(syscall.SIGHUP)
	go func() {
		<-exited
		if l.empty() {
			// After the step that is being delivered, if one is: the ladder is not over while a signal is on its way.
			l.delivery.Lock()
			defer l.delivery.Unlock()
			l.stop()
		}
	}()
}

func (l *ladder) send(sig syscall.Signal) {
	if !l.signal(sig) {
		l.fallback(sig)
	}
}

func (l *ladder) step(sig syscall.Signal) {
	if l.arrived != nil {
		l.arrived(sig)
	}
	switch sig { //nolint:exhaustive // only the two steps that come late
	case syscall.SIGKILL:
		<-l.termDone
	case syscall.SIGTERM:
		defer l.endTerm()
	}
	l.delivery.Lock()
	defer l.delivery.Unlock()
	l.mu.Lock()
	stopped := l.stopped
	l.mu.Unlock()
	if stopped {
		return
	}
	l.send(sig)
	if sig == syscall.SIGKILL {
		l.kill()
		l.stop()
	}
}

// endTerm says that the terminate step is over.
func (l *ladder) endTerm() { l.termOnce.Do(func() { close(l.termDone) }) }

// stop ends the ladder: its steps that have not run are cancelled.
func (l *ladder) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.stopped {
		l.stopped = true
		l.finish()
	}
	for _, t := range l.timers {
		t.Stop()
	}
	l.endTerm()
}

// ladderBook is the close ladders that have started and not finished, whatever became of their sessions: a host that quits waits for
// them, and a session that has ended already (its output read to the end) is not in the manager's table any more.
type ladderBook struct {
	mu   sync.Mutex
	open map[chan struct{}]struct{}
}

func newLadderBook() *ladderBook {
	return &ladderBook{mu: sync.Mutex{}, open: map[chan struct{}]struct{}{}}
}

func (b *ladderBook) add(done chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.open[done] = struct{}{}
}

func (b *ladderBook) remove(done chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.open, done)
}

// pending is the ladders that have not finished.
func (b *ladderBook) pending() []chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]chan struct{}, 0, len(b.open))
	for done := range b.open {
		out = append(out, done)
	}
	return out
}
