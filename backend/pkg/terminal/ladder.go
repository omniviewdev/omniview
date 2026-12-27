//go:build !windows

package terminal

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// procInfo is a process as the system's table says it is. start is the system's own stamp of when the process began: with the pid
// it names one process for good, so that a pid that was reused is not taken for the one it was.
type procInfo struct {
	pid, ppid, pgid int
	// session is the id of the process's session, the pid of its leader. Zero is unknown.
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
	// refused is the processes the system did not let the host signal, each with its start time.
	refused map[int]uint64
	// list reads the table and kill sends a signal: the system's, unless a test puts its own in their place.
	list       func() ([]procInfo, bool)
	startOf    func(pid int) (uint64, bool)
	holders    func() ([]int, uint64)
	shellStart uint64
	// reapedAt says when the shell was reaped, as a process\'s start time is written: zero until then.
	reapedAt func() uint64
	kill     func(pid int, sig syscall.Signal) error
	// sessionPids lists the processes of a session by one system call each (getsid), without reading a row of the table: a quick scan then
	// finds what the shell's death orphaned and left in the session. Where the system is not asked it lists none, and the scan reads the whole table.
	sessionPids func(session uint64) ([]int, bool)
	// tree reads the rows of a process (zero: none) and its descendants, and of the pids given: nil where the system cannot say.
	tree func(root int, extra []int) ([]procInfo, bool)
	// ticket numbers the scans in the order they began, committed is the number of the newest one whose result was kept, and afterRead (a
	// test's hook, nil otherwise) is called between a scan's reading of the table and its taking of the lock.
	ticket    atomic.Uint64
	committed uint64
	afterRead func()
	// ownPid and ownGroup are the host's: never listed as a member, and its group never signalled.
	ownPid, ownGroup int
	// listing says that the system can list processes at all: where it cannot, the ladder falls back to the shell and the foreground
	// group, and an unreadable table is the way things are and not a failure that may pass.
	listing bool
}

func newLineage(shell int, shellStart uint64, master *os.File) *lineage {
	l := &lineage{
		shell: shell, shellStart: shellStart, mu: sync.Mutex{}, session: 0, tty: 0, known: map[int]procInfo{}, refused: map[int]uint64{},
		list: processTable, tree: treeRows, sessionPids: sessionPids, startOf: processStart, holders: func() ([]int, uint64) { return ptyHolders(master) },
		kill:     syscall.Kill,
		reapedAt: func() uint64 { return 0 },
		ticket:   atomic.Uint64{}, committed: 0, afterRead: nil,
		ownPid: os.Getpid(), ownGroup: syscall.Getpgrp(), listing: listingSupported,
	}
	l.learnSession()
	return l
}

// stillRunning names what the system refused to signal and is still there (a `sudo` job of another user): "name (pid N)".
func (l *lineage) stillRunning() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var left []string
	for pid, start := range l.refused {
		if now, runs := runningStart(pid); runs && now == start {
			left = append(left, processName(pid)+" (pid "+strconv.Itoa(pid)+")")
		}
	}
	slices.Sort(left)
	return left
}

// snapshot is what one reading of the table found: the terminal's processes, and the session and controlling terminal they were
// judged by, which are the values of that reading and no later one's.
type snapshot struct {
	members      []procInfo
	session, tty uint64
	// complete says that no process of the user was missing from the table that was read: where it is false the members are what could
	// be seen, and nothing can be said of the absence of a process.
	complete bool
}

// owned says whether a process is in the terminal's own session or has its controlling terminal: the group of such a process is
// the terminal's (a group lies in one session). A process found by what it holds, or as a descendant of one that left the session, says
// nothing of its group, which may hold what is not the terminal's.
func (s snapshot) owned(p procInfo) bool {
	return (s.session != 0 && p.session == s.session) || (s.tty != 0 && p.tty == s.tty)
}

// scan reads the table and finds the terminal's processes. The shell is the process with its pid and the start time it had at its spawn,
// and only while it has not been reaped (a reaped shell's pid may be anyone's); the session's members are found after the shell is gone too (seed). What was seen before counts while it is the same process (same start time). It keeps
// nothing but the table and the set it returns (no index of the table): it runs after the terminal has ended, when the host's heap is read.
// The table is read without the lock, so two scans can overlap: a scan keeps its result only if no scan that began after it has kept
// its own (an older reading must not take back what a newer one found); one that is older is still given what the newer one knew, whose
// processes are looked at again before any signal. A table that is partial (a row of the user's own that could not be read) is scanned
// for what it shows, and says so.
func (l *lineage) scan(shellLives bool) (snapshot, bool) { return l.scanWith(shellLives, true, false) }

// scanWith is scan, with or without the look at what holds the terminal's pts (the dearer half: a pass over the descriptors of the user's
// processes), and, when quick, over the processes that matter at the start and the end of a close (the shell's descendants and what was
// seen before) and not over the whole table: a table of hundreds of rows is the dearest thing a close would otherwise do, and most
// closes have a shell and nothing else. The steps that follow (the terminate and the kill) read the whole table.
func (l *lineage) scanWith(shellLives, withHolders, quick bool) (snapshot, bool) {
	scansRunning.Add(1)
	defer scansRunning.Add(-1)
	ticket := l.ticket.Add(1)
	var holders map[int]struct{}
	var tty uint64
	if withHolders {
		holders, tty = l.holderSet()
	}
	table, complete := l.readTable(shellLives, quick, holders)
	if table == nil && !complete {
		return snapshot{members: nil, session: 0, tty: 0, complete: false}, false
	}
	if l.afterRead != nil {
		l.afterRead()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.forgetASessionWhoseIDIsAnotherProcess(table)
	members := &memberSet{own: l.ownPid, byPid: map[int]procInfo{}}
	l.seed(members, table, shellLives, holders, tty)
	members.descend(table)
	if ticket < l.committed {
		for _, p := range l.known {
			members.add(p)
		}
	} else {
		// Nothing is left of the terminal: its session id is free for anyone, and is not trusted again.
		if len(members.byPid) == 0 && complete && !quick {
			l.session = 0
		}
		l.known = l.remembered(members.byPid, complete)
		l.committed = ticket
	}
	out := make([]procInfo, 0, len(members.byPid))
	for _, p := range members.byPid {
		out = append(out, p)
	}
	return snapshot{members: out, session: l.session, tty: l.tty, complete: complete}, true
}

// learnSession takes the shell's session before anything is signalled, so that what a shell that dies of the first hangup leaves in it is found. The shell was started as the leader
// of a session of its own, so the id is its pid, which the system gives to no other process while a process of that session lives. Only while the pid is still the shell.
func (l *lineage) learnSession() {
	if start, ok := processStart(l.shell); ok && start == l.shellStart {
		l.session = uint64(l.shell) //nolint:gosec // a pid
	}
}

// remembered is what the lineage knows after a scan found these: just these after a whole table, and, after one that was not, what was
// seen before as well (a table that was not whole says nothing of what it did not show; every record is looked at again, by start time,
// before any signal, so that a pid that has been reused is not admitted).
func (l *lineage) remembered(found map[int]procInfo, complete bool) map[int]procInfo {
	if complete {
		return found
	}
	kept := make(map[int]procInfo, len(found)+len(l.known))
	maps.Copy(kept, l.known)
	maps.Copy(kept, found)
	return kept
}

// forgetASessionWhoseIDIsAnotherProcess (called with the lock held) stops trusting the session once its id (the pid of the shell, its leader) is a process that is not
// the shell: the system does not give a pid to a new process while a process of the session lives, so a pid that is in use again says
// the old session is empty, and the id may be a stranger's session now. A table without that pid says nothing (the session may live on).
func (l *lineage) forgetASessionWhoseIDIsAnotherProcess(table []procInfo) {
	if l.session == 0 || l.shellStart == 0 {
		return
	}
	for _, p := range table {
		if uint64(p.pid) == l.session && p.start != l.shellStart { //nolint:gosec // a pid
			l.session = 0
			return
		}
	}
}

// readTable reads what a scan looks at: the whole table, or, when quick and the system can say it, the shell's descendants, what was seen
// before, what holds the pts and, in the look that asks about the holders (the end of a close), what is in the session: each as a row of
// its own.
func (l *lineage) readTable(shellLives, quick bool, holders map[int]struct{}) ([]procInfo, bool) {
	if quick && l.tree != nil {
		if table, complete, ok := l.quickTable(shellLives, holders); ok {
			return table, complete
		}
	}
	return l.list()
}

// quickTable is the quick read: ok is false where the kernel cannot give the tree (the whole table is read instead), and complete false
// where the listing of the session could not be made.
func (l *lineage) quickTable(shellLives bool, holders map[int]struct{}) ([]procInfo, bool, bool) {
	l.mu.Lock()
	extra := make([]int, 0, len(l.known)+len(holders)+1)
	for pid := range l.known {
		extra = append(extra, pid)
	}
	session := l.session
	l.mu.Unlock()
	for pid := range holders {
		extra = append(extra, pid)
	}
	complete := true
	if holders != nil && l.sessionPids != nil && session != 0 {
		listed, listedOK := l.sessionPids(session)
		complete = listedOK
		extra = append(extra, listed...)
	}
	root := 0
	if shellLives {
		root = l.shell
	}
	table, ok := l.tree(root, extra)
	return table, complete, ok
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
// process, the members of the session (see below), and the processes that hold the terminal's pts and have no controlling terminal or this
// one: a process that has another terminal's belongs to that terminal, which holds this pts by its own doing, and is left alone.
//
// The session's number is the shell's pid, and no other session can have it while the shell is not reaped. So a process of the session is
// the terminal's when the shell is not reaped yet, or when the process started before it was: seen before or not, as a job that was orphaned
// before the close. After the reap the number is free once the session is empty, and a process that started later may be a stranger's (the
// child of a new session leader that took the number and is gone): it is the terminal's only while a member that was seen before is there.
func (l *lineage) seed(members *memberSet, table []procInfo, shellLives bool, holders map[int]struct{}, tty uint64) {
	for _, p := range table {
		if p.pid == l.shell && shellLives && (l.shellStart == 0 || p.start == l.shellStart) {
			if l.session == 0 {
				l.session, l.tty = p.session, p.tty
			}
			members.add(p)
		}
	}
	// Asked after the table was read: a shell that is not reaped now was not while it was.
	reapedAt := l.reapedAt()
	open := (shellLives && reapedAt == 0) || slices.ContainsFunc(table, func(p procInfo) bool {
		kept, wasSeen := l.known[p.pid]
		return wasSeen && kept.start == p.start && p.session == l.session
	})
	for _, p := range table {
		_, held := holders[p.pid]
		isHolder := held && (p.tty == 0 || p.tty == tty)
		kept, wasSeen := l.known[p.pid]
		inSession := l.session != 0 && p.session == l.session && (open || p.start <= reapedAt)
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

// empty says that the table could be read and nothing of the terminal is in it: a table that could not be read says nothing.
func (l *lineage) empty(shellLives bool) bool {
	if !l.listing {
		// The system cannot list processes: nothing but the shell is known, and it is gone when it has been reaped.
		return !shellLives
	}
	snap, ok := l.scanWith(shellLives, true, true)
	return ok && snap.complete && len(snap.members) == 0
}

// signal sends sig to every process of the terminal once, and says whether it could (the table was read). The group of a process
// that is in the terminal's own session or has its controlling terminal is signalled as a whole (a pipeline it forked); a process that is
// not (a daemon found by what it holds, a descendant of one that left the session) by its pid alone, whatever else is in its group; and
// the host's own group never. Each process is looked at again right before its signal and one that is not the process that was
// listed (its pid was reused) is not signalled: what remains is the moment between that look and the kill(2) itself, which the
// system's numeric kill cannot close. A stopped process gets no signal but a kill until it is continued, so cont continues them after.
// signalWith is signal, with or without the look at the holders of the pts, quick or over the whole table, and leaving out the group skipGroup (and what is in it),
// which has been signalled already.
func (l *lineage) signalWith(sig syscall.Signal, shellLives, cont, withHolders, quick bool, skipGroup int) bool {
	snap, ok := l.scanWith(shellLives, withHolders, quick)
	if !ok {
		return false
	}
	members, own := snap.members, l.ownGroup
	groups := map[int][]procInfo{}
	for _, p := range members {
		if snap.owned(p) && p.pgid > 1 && p.pgid != own && p.pgid != skipGroup {
			groups[p.pgid] = append(groups[p.pgid], p)
		}
	}
	for group, of := range groups {
		if l.anySame(of) {
			l.deliver(-group, of, sig, cont)
		}
	}
	for _, p := range members {
		if _, covered := groups[p.pgid]; (covered && snap.owned(p)) || (skipGroup != 0 && p.pgid == skipGroup) {
			continue
		}
		if l.same(p) {
			l.deliver(p.pid, []procInfo{p}, sig, cont)
		}
	}
	// A table that was not whole has said nothing of the shell if its own row was one that could not be read: the fallback is still needed.
	return snap.complete || slices.ContainsFunc(members, func(p procInfo) bool { return p.pid == l.shell })
}

// deliver sends the signal to a pid, or to a group when the number is negative, and the continue after it when asked. Where the system refuses, which for a group
// says that it refused every member, the processes it was for are remembered.
func (l *lineage) deliver(target int, of []procInfo, sig syscall.Signal, cont bool) {
	if errors.Is(l.kill(target, sig), syscall.EPERM) {
		l.mu.Lock()
		for _, p := range of {
			l.refused[p.pid] = p.start
		}
		l.mu.Unlock()
	}
	if cont {
		_ = l.kill(target, syscall.SIGCONT)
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
	// signal delivers sig to the terminal's processes, leaving out the group skipGroup, which has been signalled already, and says whether
	// it could.
	signal func(sig syscall.Signal, skipGroup int) bool
	// fallback delivers sig the way the host did before it could list processes: to the shell and its foreground group, which it returns.
	fallback func(sig syscall.Signal) int
	// prime looks at the terminal's processes before anything is signalled (the shell's tree, a few rows), so that what the hangup is about to
	// end is known after it has: a shell that dies of it leaves orphans nobody could find by it.
	prime func()
	// empty says that the terminal's processes could be listed and none is left: not that they could not be listed.
	empty func() bool
	// kill is what follows the SIGKILL: the shell's context is cancelled.
	kill func()
	// finish is called once, when the ladder has nothing more to do: after its kill, or when nothing of the terminal was left.
	finish func()

	// arrived, when set, is told of every step as it begins to wait for its turn (the tests' view of the order).
	arrived func(sig syscall.Signal)
	// term is open until the terminate step is over (delivered, or cancelled): the kill waits for it, so that the terminate always comes
	// before it whenever it is pending.
	terminate *termGate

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
	// The hangup goes to the shell and its foreground group at once, as it did before the ladder looked for anything else (after a look at
	// the shell's own tree, a few rows); what is found beyond them is hung up after, and the steps that follow read the whole table.
	l.prime()
	covered := l.fallback(syscall.SIGHUP)
	l.signal(syscall.SIGHUP, covered)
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
	if !l.signal(sig, 0) {
		l.fallback(sig)
	}
}

func (l *ladder) step(sig syscall.Signal) {
	if l.arrived != nil {
		l.arrived(sig)
	}
	switch sig { //nolint:exhaustive // only the two steps that come late
	case syscall.SIGKILL:
		l.terminate.wait()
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
func (l *ladder) endTerm() { l.terminate.finish() }

// termGate holds back what waits for the terminate step. It counts those that wait, under the lock they wait on, so that a test can tell
// that one has gone to sleep.
type termGate struct {
	mu      sync.Mutex
	cond    *sync.Cond
	over    bool
	waiters int
}

func newTermGate() *termGate {
	g := &termGate{mu: sync.Mutex{}, cond: nil, over: false, waiters: 0}
	g.cond = sync.NewCond(&g.mu)
	return g
}

// wait returns once the terminate step is over.
func (g *termGate) wait() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for !g.over {
		g.waiters++
		g.cond.Wait()
		g.waiters--
	}
}

// finish says the terminate step is over, and lets the waiters go.
func (g *termGate) finish() {
	g.mu.Lock()
	g.over = true
	g.mu.Unlock()
	g.cond.Broadcast()
}

// parked is the number of those that wait.
func (g *termGate) parked() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.waiters
}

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
