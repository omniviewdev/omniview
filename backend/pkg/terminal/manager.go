//go:build !windows

package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal/linkresolve"
	"github.com/omniviewdev/omniview/backend/pkg/terminal/marks"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/shellenv"
	"github.com/omniviewdev/omniview/internal/version"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

const (
	// DefaultReadBufferSize is the size of one read of a shell's output: one event is at most this big.
	DefaultReadBufferSize = 20480

	// drainWait is how long the master is still read once the shell has exited, counted from the last
	// byte: what the shell wrote before it exited is delivered, then the session ends.
	drainWait = time.Second
	// discardSweep and discardMax bound what the host reads and throws away at the drain cap, to count it.
	discardSweep = 100 * time.Millisecond
	discardMax   = 4 << 20
	// exitGrace is how long a shell may outlive the end of its pty before the host ends it.
	exitGrace = 2 * time.Second
	// killGrace is how long the host waits for a shell it killed to be reaped.
	killGrace = 2 * time.Second
	// closeWait is how long a close waits for the session to be gone: longer than HangupGrace, which
	// it has to cover.
	closeWait = 5 * time.Second
)

// errShuttingDown is why a terminal does not start once the host has begun to shut down.
var errShuttingDown = errors.New("the host is shutting down")

// Manager runs the local terminals. Its one lock guards the map of sessions and is never held across
// I/O: a session whose shell does not read costs its own input queue and nothing else.
type Manager struct {
	// base is the environment a shell starts from (shellenv.LaunchEnvironment), resolve picks the shell
	// (shellenv.Resolve) and probe says how the host's login-environment probe went (shellenv.Probe):
	// fields, so that a test can state a machine. Nothing else changes them.
	base    func() ([]string, error)
	resolve func(command []string) (string, []string, error)
	probe   func() shellenv.ProbeResult

	// integrationOn says whether the user has the shell integration on (the setting `terminal.shellIntegration`):
	// SetIntegration sets it before sessions start, and it is on until then.
	integrationOn func() (bool, error)
	// bashVersion asks a bash which version it is (the integration needs 4.1 or later): a field, so that a test can state a machine.
	bashVersion func(path string) (major, minor int, err error)

	ctx  context.Context
	log  logging.Logger
	sink Sink
	// reported is whether the sink says itself when the transport took the output (DeliveryReporter); if
	// not, the return of Output is taken for it.
	reported bool
	// closing is set when the host shuts down: no terminal starts after it.
	closing atomic.Bool
	// launching counts the starts in progress. A shell that is starting is not in sessions yet, and a
	// shutdown waits for it, so that it ends with the others.
	launching sync.WaitGroup
	// shutdown runs Shutdown's one end.
	shutdown sync.Once
	// flowStall is how long a pause on the transport's credit waits before the watchdog steps
	// (flowControl); a field so that a test can state it. SetFlowStall sets it before sessions start.
	flowStall time.Duration
	// closeWait is how long a close waits for the sessions to be gone (the const closeWait): a field, so that a
	// test can state a short one. Nothing else changes it, and a test sets it before it starts a terminal.
	closeWait time.Duration
	// drainCap bounds the post-exit drain. Tests may shorten it before starting a session.
	drainCap time.Duration
	// readyWait, when set, is how long a launch waits for the shell's word that the integration loaded, in place of the kind's own wait: a test
	// that asserts the word waits for it however slow the machine is.
	readyWait time.Duration
	// replayBytes is how much of a terminal's output its replay ring keeps (ReplayBytes): a field, so that a test
	// can state it.
	replayBytes int
	// channel are the numbers of a channel terminal's ring and pacing (ChannelRingBytes and the others): a field, so
	// that a test can state them. Nothing else changes them, and a test sets them before it starts a terminal.
	channel channelLimits
	// tee is a seam of the tests. When it is set (before any terminal starts: nothing else sets it) it is given, in order and before
	// anything else of the host has seen them, the bytes of every read of a pty master with the id of the session: what the kernel gave
	// the host, which a test can hold the host's delivery to. It must not keep the slice it is given. It is nil in the host.
	tee func(id string, data []byte)
	// links resolves the candidate links of the channel terminals' output (links.go): one cache for the host, bounded.
	links *linkresolve.Resolver
	// linkSlots bound the stuck questions of where a shell is, that a link resolution asks first (links.go).
	linkSlots chan struct{}
	// offsets is the sink as an OffsetSink when it is one: a terminal with a page key is delivered through it.
	offsets OffsetSink
	// detachments is the sink as a DetachmentSink when it is one: it is told when a page lost its terminal.
	detachments DetachmentSink

	mu       sync.RWMutex
	sessions map[string]*session
	starting map[string]struct{}
	// ended remembers the ids of the last sessions that ended, oldest first, endedMemory at most, so that an
	// acknowledgement that arrives after its session is gone is told from one for a session that never was.
	ended []string
	// tombs are the terminals with a page key that ended by themselves while no page was attached, oldest first,
	// TombstoneLimit at most: the page that comes back finds how they ended and what they wrote.
	tombs []*tombstone
	// tombTimer waits for the tombstone that expires first, to free it: nil when there is none, and once the host
	// shuts down.
	tombTimer timer
	// clock is the time that the leases and the tombstones are kept in: the wall clock, unless a test sets another
	// before it starts a terminal (clock.go).
	clock clock
	// ladders are the close ladders that run.
	ladders *ladderBook
	// onLadderWait, when set, is called each time Shutdown begins to wait for the ladders that run (the tests' view of it).
	onLadderWait func()
	// onAppliedLook, when set, is called between a sender's two looks at whether it owes an applied frame (a test's hook).
	onAppliedLook func()
}

// endedMemory is how many ended sessions' ids the manager remembers.
const endedMemory = 256

// rememberEnded notes that a session ended and forgets the oldest of the last endedMemory. The caller holds
// m.mu.
func (m *Manager) rememberEnded(id string) {
	m.ended = append(m.ended, id)
	if len(m.ended) > endedMemory {
		m.ended = slices.Delete(m.ended, 0, len(m.ended)-endedMemory)
	}
}

// SetIntegration sets how the manager asks whether the user has the shell integration on, once for every terminal that
// starts. It is called before any terminal starts.
func (m *Manager) SetIntegration(on func() (bool, error)) { m.integrationOn = on }

// NewManager makes a manager whose events go to sink. Its sessions end when ctx ends, the way a close
// ends them (Shutdown): the host's application context is cancelled first when it quits.
func NewManager(ctx context.Context, log logging.Logger, sink Sink) *Manager {
	_, reported := sink.(DeliveryReporter)
	offsets, _ := sink.(OffsetSink)
	detachments, _ := sink.(DetachmentSink)
	m := &Manager{
		base: shellenv.LaunchEnvironment, resolve: shellenv.Resolve, probe: shellenv.Probe, integrationOn: func() (bool, error) { return true, nil }, bashVersion: probeBashVersion,
		ctx: ctx, log: log.Named("TerminalManager"), sink: sink, reported: reported, closing: atomic.Bool{}, launching: sync.WaitGroup{}, shutdown: sync.Once{}, flowStall: FlowStall, closeWait: closeWait, drainCap: drainCap, readyWait: 0,
		replayBytes: ReplayBytes, channel: defaultChannelLimits(), links: linkresolve.NewDefault(), linkSlots: make(chan struct{}, linkDirectorySlots), offsets: offsets, detachments: detachments,
		mu: sync.RWMutex{}, sessions: make(map[string]*session), starting: make(map[string]struct{}), ended: nil, tombs: nil, tombTimer: nil, clock: wallClock{}, ladders: newLadderBook(), onLadderWait: nil, onAppliedLook: nil,
	}
	go m.forwardSignals()
	go m.shutdownWhenDone()
	return m
}

// fate is what decides how a session is told to have ended: the first of the shell's own end, a
// request of the host and a failure of the pty settles it, and a later one changes nothing.
type fate struct {
	set      bool
	closedBy ClosedBy
	failure  *Failure
}

// exitStatus is what the system said when the shell was reaped.
type exitStatus struct {
	code       int
	signal     syscall.Signal
	coreDumped bool
	err        error
}

type session struct {
	id      string
	info    Session
	command []string
	labels  map[string]string
	params  map[string]string
	// pageKey is the key the terminal was opened with, empty when it has none: a terminal with a key outlives its
	// window. lease is how long it is kept once it is detached.
	pageKey string
	lease   time.Duration

	// nonce is the secret of the session's shell integration: the host keeps it (the scanner of step 4 believes the marks that
	// carry it) and it is in no answer, event, log or error. Zero when the shell has no integration.
	nonce marks.Nonce
	// injection is the host's directory and channel of the session's integration while they exist: the end of the session
	// removes what is left of it.
	injection *injection
	// reaped has the result of the shell's Wait, once: the reaper of the shell runs from its start.
	reaped <-chan error
	// reapedAt is when the shell was reaped, as a process's start time is written (stampNow): zero until then.
	reapedAt *atomic.Uint64

	cmd    *exec.Cmd
	master *os.File
	cancel context.CancelFunc
	// shellStart is the shell's start time as the system tells it, taken at the spawn (0 where the host cannot tell): with its pid it names
	// the shell for good, which the ladder needs when the pid may have been reused.
	shellStart uint64
	// ladderDone is closed when the close ladder has nothing more to do; ladders is the manager's book of the ladders that run.
	ladderOnce sync.Once
	ladderDone chan struct{}
	ladders    *ladderBook
	// outMu orders the output: the offset of a read, the replay ring and the credit counted for the read are one
	// step under it, and an attach takes its snapshot under it, so the snapshot and the events that follow it
	// meet at one offset.
	outMu sync.Mutex
	// emitMu orders the hand-over of a read to the sink with an attach, for a terminal that has a page key: the
	// reader holds it from the moment it numbers a read until the sink has the event, and an attach takes it
	// first, so that every read the replay holds is out before the attach answers, and none is numbered between
	// the snapshot and the answer. It is the outermost lock: before Manager.mu, mu and outMu.
	emitMu sync.Mutex
	ring   *replayRing
	queue  *inputQueue
	// flow is the credit that paces the session's output.
	flow *flowControl

	// ending is set as soon as the session is on its way out: it is no longer found, listed or written to.
	ending atomic.Bool
	// startup is the processes under the terminal at the first Enter, by pid and start time (see beforeInput); nil before it.
	startup atomic.Pointer[map[int]uint64]
	log     logging.Logger
	// exited is closed when the shell has been reaped; status is read after it.
	exited chan struct{}
	status exitStatus
	// drainEnd is when the host stops reading the pty after the shell has exited, in Unix nanoseconds: set
	// before exited is closed.
	drainEnd atomic.Int64
	// capped and dropped are what the reader found at the drain cap. Only the reader goroutine writes them
	// and finish, which runs on it, reads them.
	capped  bool
	dropped int
	// done is closed when the session is gone: its CLOSE delivered and its resources released.
	done chan struct{}

	// mu guards what changes as pages come and go. The order of the locks is emitMu, Manager.mu, mu, outMu, flow.
	mu       sync.Mutex
	fate     fate
	attached bool
	// owner is the window the terminal belongs to: none while it is detached. detached says no page is attached
	// and the lease is running: leaseGen numbers the leases, so that a timer that fires for a lease that was
	// ended (an attach came first) finds it was, leaseTimer is the running one, leaseEnd is when it ends and
	// leaseLen is how long it is.
	owner      Owner
	detached   bool
	leaseGen   uint64
	leaseTimer timer
	leaseEnd   time.Time
	leaseLen   time.Duration
	// clock is the manager's: a lease runs on it.
	clock clock
	// attachment numbers the attachments of the terminal: 0 for the window that opened it, and one more for
	// every attach (Attached.Attachment).
	attachment uint64
	// channel is set for a terminal opened with Options.Channel: the capability that reaches it, who holds it and what the host
	// counted of its output (channel.go). A channel terminal has no owner, no window and no event of the events lane.
	channel *channelState
}

func (s *session) decide(f fate) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fate.set {
		return false
	}
	s.fate = f
	return true
}

// decideReadFailure records that a read of the pty failed. A shell that was reaped before the reader got there has recorded its own
// exit (a fate with nothing in it): the pty failing was what killed it (the kernel hangs the shell up when the master closes),
// so the failure stands over that. A close the host asked for stands over it. (No failure exists before this one: settle is the first to record one.)
func (s *session) decideReadFailure(failure *Failure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fate.set && s.fate.closedBy != "" {
		return
	}
	s.fate = fate{set: true, closedBy: "", failure: failure}
}

func (s *session) settled() fate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fate
}

// beginClose ends the shell at the host's request, unless it had already ended by itself: then its own
// end stands. The end is a hangup first, as when a real terminal closes (hangup).
func (s *session) beginClose(by ClosedBy) {
	if !s.decide(fate{set: true, closedBy: by, failure: nil}) {
		return
	}
	s.startClose()
}

// startClose is what follows the decision that the host ends the shell: the session is on its way out, the
// pacing stops, and the shell is hung up.
func (s *session) startClose() {
	s.ending.Store(true)
	// A session whose client stopped taking its output is paused for credit, or held for its page. A dying shell has to be read
	// to finish exiting (on macOS a process cannot exit while the pty it holds has output nobody reads, and
	// the host closes the master only after the shell has exited), so the pacing stops for good.
	s.flow.release()
	if s.channel != nil {
		s.channel.signalPump()
	}

	s.ladders.add(s.ladderDone)
	go s.hangup(HangupTerm, HangupGrace)
}

// hangup ends the shell the way closing a real terminal does, and what it started with it: the ladder of ladder.go. Every process of
// the terminal gets SIGHUP (the kernel sends it to the foreground program and the shell when the master of a pty closes; the host
// sends it itself, to the jobs too, as a terminal window that is closed does), SIGTERM at HangupTerm to what ignored it and SIGKILL at
// HangupGrace to what ignored both. So `nohup` and `disown`, which keep a job from the hangup, do not keep it here: a closed terminal
// leaves nothing of its own running (#834), and the close asks before it ends a job (busy.go). A process of the terminal is a member of
// its session, or a descendant of one: a process that called setsid or setpgid is still found. What was not found when the shell started
// a process of its own after the hangup began is found at the next step. What the system refuses to signal (`sudo`) stays, and is logged.
func (s *session) hangup(term, grace time.Duration) {
	// The closures hold what the ladder needs and not the session: its ring is not kept in memory while the ladder looks for survivors.
	cmd, master, exited, cancel := s.cmd, s.master, s.exited, s.cancel
	ladderDone, once, book, log := s.ladderDone, &s.ladderOnce, s.ladders, s.log
	l := newLineage(cmd.Process.Pid, s.shellStart, master)
	l.reapedAt = s.reapedAt.Load
	shellLives := func() bool {
		select {
		case <-exited:
			return false
		default:
			return true
		}
	}
	lad := &ladder{
		clock: s.clock, term: term, grace: grace,
		signal: func(sig syscall.Signal, skipGroup int) bool {
			// What holds the pts is looked for from the terminate on, and at the hangup only once the shell is gone: while it lives the
			// session is what holds the terminal, and the pass over every descriptor of the user's processes is the dear half.
			return l.signalWith(sig, shellLives(), sig != syscall.SIGKILL, sig != syscall.SIGHUP || !shellLives(), sig == syscall.SIGHUP, skipGroup)
		},
		fallback: func(sig syscall.Signal) int {
			return fallbackGroupAndShell(cmd, master, sig, sig != syscall.SIGKILL)
		},
		prime: func() { _, _ = l.scanWith(shellLives(), false, true) },
		empty: func() bool { return l.empty(shellLives()) },
		kill:  cancel,
		finish: func() {
			once.Do(func() {
				if left := l.stillRunning(); len(left) > 0 {
					log.Warnw(context.Background(), "still running after their terminal was closed: the system refused to end them", "processes", left)
				}
				close(ladderDone)
				book.remove(ladderDone)
			})
		},
		arrived: nil, terminate: newTermGate(), delivery: sync.Mutex{}, mu: sync.Mutex{},
		timers:  nil,
		stopped: false,
	}
	lad.run(exited)
}

// fallbackGroupAndShell signals the pty's foreground process group, read now, when that is a group of the shell's session other than the
// shell's own, and the shell (through its handle, which knows when it has been reaped). A stopped process handles neither the hangup nor
// the terminate until it continues, so cont, true for those two steps and not for the kill, continues them after, as the listing path does.
// It says which group it signalled (zero: none).
func fallbackGroupAndShell(cmd *exec.Cmd, master *os.File, sig syscall.Signal, cont bool) int {
	send := func(target int, signal syscall.Signal) {
		if target == cmd.Process.Pid {
			_ = cmd.Process.Signal(signal)
			return
		}
		_ = syscall.Kill(target, signal)
	}
	group := ownForegroundOf(cmd, master)
	fallbackSignals(cmd.Process.Pid, group, sig, cont, send)
	return group
}

// ownForegroundOf is the foreground group of the pty when it is a group of the shell's session other than the shell's own, or zero.
func ownForegroundOf(cmd *exec.Cmd, master *os.File) int {
	group, err := foregroundGroup(master)
	if err != nil || group <= 0 {
		return 0
	}
	shellGroup, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil || group == shellGroup || !owns(cmd.Process.Pid, group) {
		return 0
	}
	return group
}

// fallbackSignals sends sig to the group (when there is one, as a negative target) and to the shell, each followed by a continue when cont.
func fallbackSignals(shell, group int, sig syscall.Signal, cont bool, send func(target int, sig syscall.Signal)) {
	for _, target := range []int{-group, shell} {
		if target == 0 {
			continue
		}
		send(target, sig)
		if cont {
			send(target, syscall.SIGCONT)
		}
	}
}

// owns reports whether a process group belongs to the session of the shell with this pid. The foreground group of the session's pty
// always does (the kernel lets only a session's own groups be the foreground of its terminal); this asks again, through the session
// id of the group's leader when the leader is still there, so that a group the session does not own is never signalled. The host's
// own group, and the groups 0 and 1, never are.
func owns(shell, group int) bool {
	if group <= 1 || group == syscall.Getpgrp() {
		return false
	}
	sid, err := unix.Getsid(group)
	switch {
	case err == nil:
		return sid == shell
	case errors.Is(err, syscall.ESRCH):
		// The leader is gone and the group lives on: it is the pty's foreground group.
		return true
	default:
		return false
	}
}

func (s *session) awaitExit(wait time.Duration) bool {
	select {
	case <-s.exited:
		return true
	case <-time.After(wait):
		return false
	}
}

func (s *session) hasExited() bool {
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

// snapshot is the session as the exec lane's other callers know it.
func (s *session) snapshot() *sdkexec.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &sdkexec.Session{
		ID: s.id, Command: slices.Clone(s.command), Labels: nonNil(s.labels), Params: nonNil(s.params),
		Attached: s.attached, CreatedAt: s.info.CreatedAt,
	}
}

// nonNil is a copy of m that is a map even when m is none, so that a session is listed with {} and not null.
func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return maps.Clone(m)
}

// live returns a session that is running: one that is ending is not found.
func (m *Manager) live(id string) (*session, error) {
	m.mu.RLock()
	s := m.sessions[id]
	m.mu.RUnlock()
	if s == nil || s.ending.Load() || s.channel != nil {
		return nil, apperror.SessionNotFound(id)
	}
	return s, nil
}

// GetSession returns a running session by its ID.
func (m *Manager) GetSession(sessionID string) (*sdkexec.Session, error) {
	s, err := m.live(sessionID)
	if err != nil {
		return nil, err
	}
	return s.snapshot(), nil
}

// ListSessions returns the running sessions.
func (m *Manager) ListSessions() []*sdkexec.Session {
	m.mu.RLock()
	sessions := make([]*sdkexec.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if !s.ending.Load() && s.channel == nil {
			sessions = append(sessions, s.snapshot())
		}
	}
	m.mu.RUnlock()
	m.log.Debugw(context.Background(), "listed sessions", "count", len(sessions))
	return sessions
}

// Start starts a shell on a pty of the size asked for and returns what the host knows about it. The
// session belongs to owner: it ends with it, or, when it was opened with a page key, is detached and kept
// for its lease (ReleaseOwned); a nil owner is none.
func (m *Manager) Start(opts Options, owner Owner) (Session, error) {
	if !m.admitLaunch() {
		return Session{}, startError(errShuttingDown)
	}
	defer m.launching.Done()
	cols, rows, err := resolveSize(opts.Cols, opts.Rows)
	if err != nil {
		return Session{}, err
	}
	lease, err := resolveKeep(opts)
	if err != nil {
		return Session{}, err
	}
	if err = checkLaunchEnv(opts.Env); err != nil {
		return Session{}, err
	}
	if opts.Channel && owner != nil {
		return Session{}, invalidError("a channel terminal belongs to no window: it takes no owner.")
	}
	secret, err := mintCapability(opts.Channel)
	if err != nil {
		return Session{}, startError(err)
	}
	id, err := m.reserve(opts.ID, owner)
	if err != nil {
		return Session{}, err
	}
	s, err := m.launch(id, opts, cols, rows, owner, lease, secret)
	if err != nil {
		m.mu.Lock()
		delete(m.starting, id)
		m.mu.Unlock()
		return Session{}, err
	}
	m.mu.Lock()
	delete(m.starting, id)
	m.sessions[id] = s
	m.mu.Unlock()
	// A channel terminal that no stream holds is on its lease from the moment it is made: a page that is gone before it
	// opens the stream leaves no shell behind.
	s.beginLease()
	go m.wait(s)
	go m.pump(s)
	if m.closing.Load() {
		// The host began to shut down while the shell started: it ends with the others.
		s.beginClose(ClosedByShutdown)
	}
	m.log.Debugw(context.Background(), "session started", "session", id, "shell", s.info.Shell.Path, "cols", cols, "rows", rows)
	// The capability is in this answer and in no other: it is not part of what the session says of itself.
	info := s.info
	info.Cap = secret.reveal()
	return info, nil
}

// reserve takes an id for a session that is about to start, so that two starts cannot share it.
func (m *Manager) reserve(requested string, owner Owner) (string, error) {
	if err := checkOwner(owner); err != nil {
		return "", err
	}
	if len(requested) > maxIDLength {
		return "", invalidError(fmt.Sprintf("id must be at most %d bytes; got %d.", maxIDLength, len(requested)))
	}
	id := requested
	if id == "" {
		id = uuid.NewString()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.sessions[id]; taken {
		return "", IDInUse(id)
	}
	if _, taken := m.starting[id]; taken {
		return "", IDInUse(id)
	}
	// A new terminal takes the id of one that ended and was kept: that one is superseded.
	m.dropTombstoneLocked(id)
	m.starting[id] = struct{}{}
	return id, nil
}

// startDirectory is where a shell starts: the directory the caller named, which has to be an absolute
// path to a directory that exists, or the user's home. The path comes back as it was validated, byte for
// byte: a cleaned form is another path when a component is a link (`/work/link/..` is the parent of what the
// link points at, and its cleaned form is `/work`).
func startDirectory(requested string) (string, error) {
	if requested == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", startError(fmt.Errorf("cannot determine the terminal's home directory: %w", err))
		}
		return home, nil
	}
	if !filepath.IsAbs(requested) {
		return "", invalidError("cwd must be an absolute path; got " + strconv.Quote(requested) + ".")
	}
	info, err := os.Stat(requested)
	if err != nil || !info.IsDir() {
		return "", invalidError("cwd must be a directory that exists; " + strconv.Quote(requested) + " is not one.")
	}
	return requested, nil
}

// launch starts the process on a pty that already has its size.
func (m *Manager) launch(id string, opts Options, cols, rows uint16, owner Owner, lease time.Duration, secret capability) (*session, error) {
	path, args, err := m.resolve(opts.Command)
	if err != nil {
		return nil, shellError(err)
	}
	dir, err := startDirectory(opts.Cwd)
	if err != nil {
		return nil, err
	}
	launched, err := m.base()
	if err != nil {
		return nil, launchEnvironmentError(err)
	}
	env, err := instance.RestoreNativeChildEnvironment(launched)
	if err != nil {
		return nil, startError(err)
	}
	env = withLaunchEnv(env, opts.Env)
	size := &pty.Winsize{Rows: rows, Cols: cols, X: 0, Y: 0}
	started, err := m.spawnIntegrated(id, path, args, dir, env, size)
	if err != nil {
		return nil, err
	}
	cmd, polled := started.cmd, started.master
	requested := requestedShell(opts.Command, path)
	abs, absErr := filepath.Abs(path)
	if absErr != nil {
		abs = path
	}
	shellStart, _ := processStart(cmd.Process.Pid)
	s := &session{
		id: id, shellStart: shellStart, command: slices.Clone(opts.Command), labels: maps.Clone(opts.Labels), params: maps.Clone(opts.Params),
		pageKey: opts.PageKey, lease: lease, clock: m.clock,
		info: Session{
			ID: id, CreatedAt: time.Now(), PID: cmd.Process.Pid, Shell: Shell{Path: abs, Name: shellenv.Name(path), Requested: requested},
			Cwd: dir, Cols: int(cols), Rows: int(rows), Limits: m.limits(), Environment: environmentOf(m.probe()),
			Integration: started.fact, LeaseMs: int(lease / time.Millisecond), Cap: "",
		},
		nonce: started.nonce, injection: started.pending, reaped: started.reaped, reapedAt: started.reapedAt,
		cmd: cmd, master: polled, cancel: started.cancel, ladderDone: make(chan struct{}), ladders: m.ladders, outMu: sync.Mutex{}, emitMu: sync.Mutex{},
		ring:  newReplayRing(m.ringLimit(opts), Size{Cols: int(cols), Rows: int(rows)}),
		queue: nil, flow: m.newCredit(id),
		ending: atomic.Bool{}, startup: atomic.Pointer[map[int]uint64]{}, log: m.log, exited: make(chan struct{}), status: exitStatus{code: 0, signal: 0, coreDumped: false, err: nil},
		drainEnd: atomic.Int64{}, capped: false, dropped: 0, done: make(chan struct{}),
		mu: sync.Mutex{}, fate: fate{set: false, closedBy: "", failure: nil}, attached: false,
		owner: owner, detached: false, leaseGen: 0, leaseTimer: nil, leaseEnd: time.Time{}, leaseLen: 0, attachment: 0, channel: newChannelState(opts.Channel, secret),
	}
	if !started.nonce.IsZero() {
		s.ring.marks = newMarkStore(started.nonce)
	}
	if opts.Channel {
		s.ring.title = newTitleTracker()
	}
	s.queue = newInputQueue(ptyDevice{master: polled, applied: s.noteSize, entering: s.beforeInput}, queueLimits{ops: MaxPendingOps, bytes: MaxPendingBytes, ahead: MaxSeqAhead, gapWait: GapWait})
	return s, nil
}

// process is a shell that was started on a pty: the host reaps it on its own goroutine from the moment it starts, so that
// the start of a shell with the integration can see it end.
type process struct {
	cmd    *exec.Cmd
	master *os.File
	cancel context.CancelFunc
	// reaped has the result of the shell's Wait, once, and reapedAt the stamp of that moment (session.reapedAt).
	reaped   chan error
	reapedAt *atomic.Uint64
}

// discard ends a shell that has already been reaped and lets its pty go.
func (p *process) discard() {
	p.cancel()
	_ = p.master.Close()
}

// launched is a shell that was started and what the host did around it.
type launched struct {
	*process
	// fact is what the create answer says of the integration.
	fact Integration
	// nonce is the session's, zero when the shell has no integration.
	nonce marks.Nonce
	// pending is the injection that still has a directory to remove when the session ends: nil when it has been removed
	// (the shell said it is ready, or there is none).
	pending *injection
}

// spawnIntegrated starts the shell with the integration the user's setting and the shell allow, and says what became of it.
// A shell that has the integration and ends before it says it is ready is started once more, without it: once, whatever
// happens to that one.
func (m *Manager) spawnIntegrated(id, path string, args []string, dir string, env []string, size *pty.Winsize) (launched, error) {
	on, settingErr := m.integrationOn()
	kind, fact := integrationPlan(on, path, args, env)
	if settingErr != nil {
		// Not a yes: the user's shell is left alone.
		m.log.Warnw(m.ctx, "the shell integration setting could not be read: the shell starts without it", "session", id)
		kind, fact = kindNone, skipped(SkipSettingUnreadable)
	}
	if kind == kindBash {
		if reason := m.bashSkip(path); reason != "" {
			kind, fact = kindNone, skipped(reason)
		}
	}
	var inj *injection
	if kind != kindNone {
		var err error
		if inj, err = prepareInjection(kind, env); err != nil {
			telemetryutil.LogError(m.ctx, m.log, logging.LevelWarn, "the shell integration could not be prepared: the shell starts without it", err,
				"session", id)
			fact = Integration{State: IntegrationFailed, Reason: FailSetup}
		} else if m.readyWait > 0 {
			inj.readyWait = m.readyWait
		}
	}
	first, err := m.spawn(id, path, args, dir, env, size, inj)
	if err != nil {
		inj.close()
		return launched{}, err
	}
	if inj == nil {
		return launched{process: first, fact: fact, nonce: marks.Nonce{}, pending: nil}, nil
	}
	result, _ := inj.await(m.ctx, first.reaped)
	switch result {
	case outcomeReady:
		// Every startup file has run: the directory has done its work.
		inj.close()
		return launched{process: first, fact: fact, nonce: inj.nonce, pending: nil}, nil
	case outcomeSlow:
		// Not ready and not gone: the host does not know whether the script ran, so it does not say `on`.
		fact = Integration{State: IntegrationUnconfirmed, Reason: NoReady}
		return launched{process: first, fact: fact, nonce: inj.nonce, pending: inj}, nil
	case outcomeGone:
	}
	first.discard()
	inj.close()
	m.log.Debugw(m.ctx, "the shell ended within moments of its start with the integration: started once more without it", "session", id)
	second, err := m.spawn(id, path, args, dir, env, size, nil)
	if err != nil {
		return launched{}, err
	}
	return launched{process: second, fact: Integration{State: IntegrationFailed, Reason: FailExitedEarly}, nonce: marks.Nonce{}, pending: nil}, nil
}

// spawn starts the shell on a pty of the given size, with the injection's variables and channel when it has one.
func (m *Manager) spawn(id, path string, args []string, dir string, env []string, size *pty.Winsize, inj *injection) (*process, error) {
	// The shell's context is not the host's: when the host's context ends the sessions are closed the way a
	// close does it (Shutdown), with a hangup the shell can pass on to its jobs. The context kills the shell
	// outright, and only at the end of the grace.
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = terminalEnvironment(env, path, dir, version.Version)
	if inj != nil && inj.args != nil {
		cmd.Args = append([]string{path}, inj.args...)
	}
	if inj != nil {
		cmd.Env = replaceEnvironment(cmd.Env, inj.env)
		cmd.ExtraFiles = []*os.File{inj.child}
	}

	// The pty is made ready before the process starts: its size, so the shell's first prompt is laid out for it, and its UTF-8 flag. A shell
	// changes the terminal's modes from its first moments (an `stty` of its own, readline), and the flag is set by reading the modes and
	// writing them back: done while the shell runs, that loses a change the shell made in between, or falls between an `stty`'s write and
	// the read it makes to check it, and `stty` then says on the terminal that it could not do all it was asked. This is pty.StartWithSize,
	// with the flag set before the start.
	master, tty, err := pty.Open()
	if err == nil {
		err = pty.Setsize(master, size)
	}
	if err == nil {
		if utf8Err := utf8Input(master); utf8Err != nil {
			m.log.Debugw(m.ctx, "could not mark the pty as UTF-8", "session", id, "error", utf8Err)
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		err = cmd.Start()
	}
	// The shell has its end of the terminal now, and of the channel; the host's copies are not its to keep.
	if tty != nil {
		_ = tty.Close()
	}
	if inj != nil {
		_ = inj.child.Close()
	}
	if err != nil {
		cancel()
		if master != nil {
			_ = master.Close()
		}
		return nil, startError(err)
	}
	polled, err := pollable(master)
	if err != nil {
		cancel()
		_ = master.Close()
		_ = cmd.Wait()
		return nil, startError(err)
	}
	reaped := make(chan error, 1)
	reapedAt := &atomic.Uint64{}
	go func() {
		waitErr := cmd.Wait()
		// Before the result is handed over: whoever knows that the shell is reaped finds the stamp.
		reapedAt.Store(stampNow())
		reaped <- waitErr
	}()
	return &process{cmd: cmd, master: polled, cancel: cancel, reaped: reaped, reapedAt: reapedAt}, nil
}

// replaceEnvironment is env with the entries of set in place of the ones that have the same names.
func replaceEnvironment(env, set []string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(set, func(replacement string) bool { return strings.HasPrefix(replacement, name+"=") }) {
			out = append(out, entry)
		}
	}
	return append(out, set...)
}

// withLaunchEnv is the environment a shell starts from with the caller's names set: a name already there takes the
// value given. It is the base of terminalEnvironment and of the shell integration, which hands a ZDOTDIR or an
// XDG_DATA_DIRS given here back to the shell as the user's.
func withLaunchEnv(env []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return env
	}
	set := make([]string, 0, len(extra))
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		set = append(set, name+"="+extra[name])
	}
	return replaceEnvironment(env, set)
}

// wait reaps the shell and tells the reader the shell is gone.
func (m *Manager) wait(s *session) {
	s.status = statusOf(<-s.reaped)
	if m.ctx.Err() != nil || m.closing.Load() {
		s.decide(fate{set: true, closedBy: ClosedByShutdown, failure: nil})
	} else {
		s.decide(fate{set: true, closedBy: "", failure: nil})
	}
	now := time.Now()
	s.drainEnd.Store(now.Add(m.drainCap).UnixNano())
	s.ending.Store(true)
	close(s.exited)
	// What the shell wrote before it exited is still in the pty: the reader gets drainWait to read it.
	_ = s.master.SetReadDeadline(now.Add(drainWait))
}

func statusOf(err error) exitStatus {
	none := exitStatus{code: 0, signal: 0, coreDumped: false, err: nil}
	if err == nil {
		return none
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		none.err = err
		return none
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return exitStatus{code: 0, signal: status.Signal(), coreDumped: status.CoreDump(), err: nil}
	}
	return exitStatus{code: exit.ExitCode(), signal: 0, coreDumped: false, err: nil}
}

// pump reads the shell's output until the pty ends, then settles how the session ended.
func (m *Manager) pump(s *session) {
	m.finish(s, m.read(s))
}

// read delivers the shell's output, in order and untouched (a multi-byte character may be cut between
// two events: the caller decodes), and returns the error that ended it. It stops reading while the output
// it delivered is uncredited past the high mark (flowControl). Once the shell has exited it reads what is
// left for at most drainCap from the exit: a process that keeps the pty open and writing cannot keep the
// session alive.
func (m *Manager) read(s *session) error {
	buf := make([]byte, DefaultReadBufferSize)
	for {
		if s.channel != nil {
			m.waitChannelRoom(s)
		} else {
			s.flow.wait(s.exited)
		}
		var end time.Time
		if s.hasExited() {
			// The shell is gone: keep reading while bytes come, stop when none have for drainWait, and in
			// any case at the cap.
			end = time.Unix(0, s.drainEnd.Load())
			now := time.Now()
			if !now.Before(end) {
				s.capDrain()
				return os.ErrDeadlineExceeded
			}
			deadline := now.Add(drainWait)
			if deadline.After(end) {
				deadline = end
			}
			_ = s.master.SetReadDeadline(deadline)
		}
		n, err := s.master.Read(buf)
		if n > 0 {
			if m.tee != nil {
				m.tee(s.id, buf[:n])
			}
			// The event owns its bytes: the read buffer is reused.
			data := slices.Clone(buf[:n])
			m.deliver(s, data)
			if s.channel == nil && !m.reported {
				// A sink that returns when the transport has taken the bytes has delivered them.
				s.flow.delivered(n)
			}
		}
		if err != nil {
			if !end.IsZero() && errors.Is(err, os.ErrDeadlineExceeded) && !time.Now().Before(end) {
				s.capDrain()
			}
			return err
		}
	}
}

// capDrain is what the host does at the drain cap: it notes that it stopped reading with the pty still
// open, and reads what is there for a moment, to throw it away and count it.
func (s *session) capDrain() {
	s.capped = true
	buf := make([]byte, DefaultReadBufferSize)
	_ = s.master.SetReadDeadline(time.Now().Add(discardSweep))
	for s.dropped < discardMax {
		n, err := s.master.Read(buf)
		s.dropped += n
		if err != nil {
			return
		}
	}
}

// readEnded reports whether a read error is the ordinary end of a pty's output: end of file on macOS,
// input/output error on Linux, and the deadline the host sets once the shell has exited.
func readEnded(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrDeadlineExceeded)
}

// finish ends a session whose output has ended: it waits for the shell, closes the input, delivers the
// one CLOSE after the last output, and lets the id go.
func (m *Manager) finish(s *session, readErr error) {
	s.ending.Store(true)
	end := m.settle(s, readErr)
	if s.capped {
		end.DrainCapped = true
		end.DroppedBytes = s.dropped
	}
	end.LastOffset = s.next()
	s.queue.close(apperror.SessionNotFound(s.id))
	// Closing the master wakes a write that is still blocked in the kernel.
	_ = s.master.Close()
	// What a page that comes back needs of a terminal that ended by itself is kept before its CLOSE goes out and
	// before its id is free.
	m.keepTombstone(s, end)
	if s.channel != nil {
		m.channelEnded(s, end)
	} else {
		m.sink.Closed(s.id, end)
	}
	m.mu.Lock()
	delete(m.sessions, s.id)
	if s.channel == nil {
		m.rememberEnded(s.id)
	}
	m.mu.Unlock()
	s.stopLease()
	s.cancel()
	s.injection.close()
	close(s.done)
	m.log.Debugw(context.Background(), "session terminated", "session", s.id, "reason", end.Reason)
}

// settle waits for the shell and decides how the session ended. A shell that outlives its pty, or a
// read that failed, ends the session: the shell is killed.
func (m *Manager) settle(s *session, readErr error) End {
	if !readEnded(readErr) {
		s.decideReadFailure(&Failure{Stage: StageRead, Message: readErr.Error()})
	}
	exited := s.awaitExit(exitGrace)
	if !exited {
		s.decide(fate{set: true, closedBy: "", failure: &Failure{Stage: StagePty, Message: "the pty closed while the shell was still running"}})
	}
	if !exited || s.settled().failure != nil {
		s.cancel()
		exited = s.awaitExit(killGrace)
	}
	f := s.settled()
	switch {
	case f.closedBy != "":
		return endClosed(f.closedBy)
	case f.failure != nil:
		return endFailed(f.failure.Stage, f.failure.Message)
	case !exited:
		return endFailed(StageWait, "the shell did not exit after it was killed")
	}
	return endOfStatus(s.status)
}

func endOfStatus(status exitStatus) End {
	switch {
	case status.err != nil:
		return endFailed(StageWait, status.err.Error())
	case status.signal != 0:
		name := unix.SignalName(status.signal)
		if name == "" {
			name = "SIG" + strconv.Itoa(int(status.signal))
		}
		return End{
			Reason: EndSignaled, ExitCode: nil, Signal: name, SignalNumber: int(status.signal), CoreDumped: status.coreDumped,
			ClosedBy: "", Failure: nil, DrainCapped: false, DroppedBytes: 0,
		}
	}
	code := status.code
	return End{
		Reason: EndExited, ExitCode: &code, Signal: "", SignalNumber: 0, CoreDumped: false,
		ClosedBy: "", Failure: nil, DrainCapped: false, DroppedBytes: 0,
	}
}

func endClosed(by ClosedBy) End {
	return End{
		Reason: EndClosed, ExitCode: nil, Signal: "", SignalNumber: 0, CoreDumped: false,
		ClosedBy: by, Failure: nil, DrainCapped: false, DroppedBytes: 0,
	}
}

func endFailed(stage FailureStage, message string) End {
	return End{
		Reason: EndFailed, ExitCode: nil, Signal: "", SignalNumber: 0, CoreDumped: false,
		ClosedBy: "", Failure: &Failure{Stage: stage, Message: message}, DrainCapped: false, DroppedBytes: 0,
	}
}

// Write applies input to a session's shell. seq is the caller's sequence number, or zero (see
// inputQueue). It returns when the input has been written.
func (m *Manager) Write(sessionID string, seq uint64, data []byte) error {
	s, err := m.live(sessionID)
	if err != nil {
		return err
	}
	return s.queue.write(seq, data)
}

// Resize sets the size of a session's terminal, in the order of the session's other input.
func (m *Manager) Resize(sessionID string, seq uint64, rows, cols int) error {
	r, c, err := checkSize(rows, cols)
	if err != nil {
		return err
	}
	s, err := m.live(sessionID)
	if err != nil {
		return err
	}
	return s.queue.resize(seq, r, c)
}

// Ack tells the host that the client has taken in n more bytes of the session's output. The first call
// makes the client's acknowledgements the only credit that paces the session (see flowControl): it reports
// what the client parsed, which is stronger than what the transport took, and a client that stops
// acknowledging pauses the shell at the high mark. A session that is ending, or that is one of the last
// endedMemory that ended, takes the acknowledgement and credits nothing: the client's last acknowledgement of
// a shell that exited races the CLOSE it is answering. An older session is not remembered and is not found,
// as one that never was.
func (m *Manager) Ack(sessionID string, n int) error {
	if n < 0 {
		return invalidError("bytes must not be negative.")
	}
	m.mu.RLock()
	s := m.sessions[sessionID]
	if s != nil && s.channel != nil {
		s = nil // a channel terminal is nobody's by its id: the call is told what an id that never was is told
	}
	ended := s == nil && slices.Contains(m.ended, sessionID)
	m.mu.RUnlock()
	switch {
	case s != nil && !s.ending.Load():
		s.flow.ack(n)
		return nil
	case s != nil || ended:
		return nil
	default:
		return apperror.SessionNotFound(sessionID)
	}
}

// SetFlowStall states how long a pause on the transport's credit waits before the watchdog steps; zero turns
// the watchdog off. The exec lane never calls it: a test does, before it starts a session.
func (m *Manager) SetFlowStall(stall time.Duration) { m.flowStall = stall }

// newCredit makes the credit of a session, whose watchdog warns in the log when it has to step.
func (m *Manager) newCredit(id string) *flowControl {
	return newFlowControl(m.flowStall, func(stepped int) {
		m.log.Warnw(m.ctx, "no credit came for a terminal's output: the transport did not take it for a while; stepping so that the terminal does not freeze",
			"session", id, "stepped", stepped, "ceiling", FlowStallCeilingBytes)
	})
}

// Credit is the right to credit the output of one session: the one that was running under the id when the sink
// asked for it. It is bound to that session itself, not to its id, so a late report of a session that ended
// never reaches a new session that took the id. The zero Credit credits nothing.
type Credit struct{ flow *flowControl }

// Delivered tells the host that the transport has taken n bytes of the session's output on their way to the
// client. It may be called from another goroutine and later than Output returned, and after the session ended
// (it then changes nothing); it credits the session unless the client has taken over the credit (Ack).
func (c Credit) Delivered(n int) {
	if c.flow != nil && n > 0 {
		c.flow.delivered(n)
	}
}

// DeliveryCredit is what a sink that implements DeliveryReporter asks for, from inside Output, to report the
// delivery of what Output was handed: the Credit of the session that is running under sessionID now. Output is
// called for a session before its Closed, and the id is free only after that, so inside Output the id is that of
// the session whose output it is. A session that is not running has a Credit that credits nothing.
func (m *Manager) DeliveryCredit(sessionID string) Credit {
	m.mu.RLock()
	s := m.sessions[sessionID]
	m.mu.RUnlock()
	if s == nil {
		return Credit{flow: nil}
	}
	return Credit{flow: s.flow}
}

// Busy says whether the terminal holds something a close would end, and why (holding): a program in the foreground process group of
// the pty (TIOCGPGRP on its master, against the shell's own), a command the shell said is running, or a live child of the shell in a
// group of its own (a job that is stopped or in the background). Nothing polls: the answer is read when it is asked for.
func (m *Manager) Busy(sessionID string) (Foreground, error) {
	s, err := m.live(sessionID)
	if err != nil {
		return Foreground{}, err
	}
	fg := s.holding()
	if s.ending.Load() {
		// The session ended while it was asked: the descriptor is closed, or about to be.
		return Foreground{}, apperror.SessionNotFound(sessionID)
	}
	return fg, nil
}

// groups reads the shell's process group and the pty's foreground group. It reports false when the
// system would not say either.
func (s *session) groups() (int, int, bool) {
	foreground, groupErr := foregroundGroup(s.master)
	shell, shellErr := syscall.Getpgid(s.cmd.Process.Pid)
	return shell, foreground, groupErr == nil && shellErr == nil && foreground > 0
}

// foregroundOf compares the foreground group with the shell's.
func foregroundOf(shellGroup, foreground int) Foreground {
	if foreground == shellGroup {
		return Foreground{State: StateIdle, Cause: CauseIdle, Name: "", PGID: 0, Jobs: 0, Stopped: 0, Reason: ""}
	}
	return Foreground{State: StateBusy, Cause: CauseForeground, Name: processName(foreground), PGID: foreground, Jobs: 0, Stopped: 0, Reason: ""}
}

// Cwd says which directory the shell is in now: its own current working directory, read from the system
// when asked (`/proc/<pid>/cwd` on Linux, proc_info on macOS), so that a new terminal can open here and a
// tab can show it. Nothing polls.
func (m *Manager) Cwd(sessionID string) (Directory, error) {
	s, err := m.live(sessionID)
	if err != nil {
		return Directory{}, err
	}
	path, reason := s.directory()
	if s.ending.Load() {
		return Directory{}, apperror.SessionNotFound(sessionID)
	}
	return Directory{Path: path, Reason: reason}, nil
}

// namesTheShellsDirectory says whether path, which exists and is the directory `info`, is where the shell is. Only Linux
// names a removed directory with a ` (deleted)` suffix, and a sibling may be literally named so: there the path is the
// shell's own only when it is the very inode the process's cwd link follows to (`live`). Elsewhere the system's answer
// is taken as it is: a live directory whose name ends so is a real one.
func namesTheShellsDirectory(path string, info os.FileInfo, goos string, live func() (os.FileInfo, error)) bool {
	if goos != "linux" || !strings.HasSuffix(path, " (deleted)") {
		return true
	}
	cwd, err := live()
	return err == nil && os.SameFile(cwd, info)
}

// directory is where the shell is: the directory it said it is in with the session's nonce, when its integration is on and that is a directory
// here, and otherwise what the system says of the shell's process.
func (s *session) directory() (string, UnknownReason) {
	pulled, reason := s.pulledDirectory()
	tracked, ok := s.trackedDirectory()
	switch {
	case !ok:
		return pulled, reason
	case reason == ReasonUnsupported:
		// The system cannot say where the shell is: what the shell proved is all there is.
		return tracked, ""
	case pulled == "":
		return pulled, reason
	}
	// The shell proved a directory; the system says where its process is. A shell that was replaced (`exec zsh` has no integration) or that moved
	// while a command ran has left it: the proof is believed only where it names the very directory the process is in, in the shell's own spelling.
	trackedInfo, trackedErr := os.Stat(tracked)
	pulledInfo, pulledErr := os.Stat(pulled)
	if trackedErr == nil && pulledErr == nil && os.SameFile(trackedInfo, pulledInfo) {
		return tracked, ""
	}
	return pulled, reason
}

func (s *session) pulledDirectory() (string, UnknownReason) {
	path, err := processCwd(s.cmd.Process.Pid)
	switch {
	case err == nil:
		// The system still names a directory that was removed under the shell (Linux reads `<path> (deleted)`), and a
		// terminal cannot start in it: a path that is not a directory now is not a fact worth passing on.
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			return "", ReasonQueryFailed
		}
		if !namesTheShellsDirectory(path, info, runtime.GOOS, func() (os.FileInfo, error) {
			return os.Stat("/proc/" + strconv.Itoa(s.cmd.Process.Pid) + "/cwd")
		}) {
			return "", ReasonQueryFailed
		}
		return path, ""
	case errors.Is(err, errors.ErrUnsupported):
		return "", ReasonUnsupported
	default:
		return "", ReasonQueryFailed
	}
}

// AttachSession marks a session as attached and returns its current output buffer. The caller renders
// the returned buffer; it is not also sent on the output stream, where any viewer already listening
// would print it twice. This matches plugin sessions, whose SDK manager only returns the buffer. An
// attach also forgets the credit debt: the client starts from the buffer, so what was in flight before it,
// and what was emitted while no client was listening, no longer holds the shell.
func (m *Manager) AttachSession(sessionID string) (*sdkexec.Session, []byte, error) {
	s, err := m.live(sessionID)
	if err != nil {
		return nil, nil, err
	}
	data := s.retained()
	s.flow.reset()
	s.mu.Lock()
	s.attached = true
	s.mu.Unlock()
	m.log.Debugw(context.Background(), "session attached", "session", sessionID, "bufferSize", len(data))
	return s.snapshot(), data, nil
}

// DetachSession marks a session as not attached.
func (m *Manager) DetachSession(sessionID string) (*sdkexec.Session, error) {
	s, err := m.live(sessionID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.attached = false
	s.mu.Unlock()
	m.log.Debugw(context.Background(), "session detached", "session", sessionID)
	return s.snapshot(), nil
}

// CloseSession ends a session at its caller's request. When it returns nil the session is gone: the shell
// is reaped, no event follows the CLOSE and the id is free. When the wait for that ended first (a sink that
// holds the last output) it answers CLOSE_TIMEOUT: the session is still ending, and its CLOSE may still come.
func (m *Manager) CloseSession(sessionID string) error {
	s, err := m.live(sessionID)
	if err != nil {
		if m.dropTombstone(sessionID) {
			// The page that has read how a terminal ended dismisses it.
			return nil
		}
		return err
	}
	s.beginClose(ClosedByRequest)
	if m.awaitGone([]*session{s}) != nil {
		return closeTimeoutError(sessionID, m.closeWait)
	}
	return nil
}

// Shutdown ends every session the way a close does (SIGHUP to the foreground group and the shell, SIGKILL
// at the end of the grace for what ignored it), with ClosedByShutdown, so that the jobs of a shell that
// passes the hangup on end with their terminal, and returns when the sessions are gone or closeWait has
// passed, which is one wait in all, however many things do not end, and however often it is called. A shell that is still
// starting is waited for and ended with the others, and no terminal starts
// after it. The host's own context ending calls it, and so does its service shutdown, which Wails runs
// after cancelling that context.
func (m *Manager) Shutdown() { m.shutdown.Do(m.end) }

func (m *Manager) end() {
	ctx, cancel := context.WithTimeout(context.Background(), m.closeWait)
	defer cancel()
	m.mu.Lock()
	m.closing.Store(true)
	// The host is quitting: no page comes back for the end of a terminal, and no timer is left to free it.
	m.tombs = nil
	m.armTombstoneTimerLocked(m.clock.Now())
	m.mu.Unlock()
	m.awaitLaunches(ctx)
	m.mu.RLock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()
	for _, s := range sessions {
		s.beginClose(ClosedByShutdown)
	}
	m.awaitGoneUntil(ctx, sessions)
	m.awaitLadders(ctx)
}

// awaitLadders waits, until ctx ends, for every close ladder that runs: a process that ignored the hangup and outlived its
// shell is killed at the end of the grace, and a host that is gone by then never kills it. The ladders are the book's, not the
// sessions': a session whose output has been read to the end is not in the table while its ladder still waits for its kill.
func (m *Manager) awaitLadders(ctx context.Context) {
	for {
		running := m.ladders.pending()
		if len(running) == 0 {
			return
		}
		if m.onLadderWait != nil {
			m.onLadderWait()
		}
		for _, done := range running {
			select {
			case <-done:
			case <-ctx.Done():
				m.log.Warnw(m.ctx, "a terminal's close ladder was still running when the host stopped waiting")
				return
			}
		}
	}
}

// admitLaunch counts a start in progress, unless the host is shutting down: Shutdown waits for the starts it
// admitted before it began, because a shell that is starting is not in sessions yet.
func (m *Manager) admitLaunch() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing.Load() || m.ctx.Err() != nil {
		return false
	}
	m.launching.Add(1)
	return true
}

// awaitLaunches waits, until ctx ends, for the starts in progress to hand their sessions over.
func (m *Manager) awaitLaunches(ctx context.Context) {
	handed := make(chan struct{})
	go func() {
		m.launching.Wait()
		close(handed)
	}()
	select {
	case <-handed:
	case <-ctx.Done():
		m.log.Warnw(m.ctx, "a terminal was still starting when the host shut down")
	}
}

func (m *Manager) shutdownWhenDone() {
	<-m.ctx.Done()
	m.Shutdown()
}

// awaitGone waits, for at most closeWait in all, until the sessions are gone. It returns the first session that
// was not gone when the wait ended, or nil when all were.
func (m *Manager) awaitGone(sessions []*session) *session {
	ctx, cancel := context.WithTimeout(context.Background(), m.closeWait)
	defer cancel()
	return m.awaitGoneUntil(ctx, sessions)
}

// awaitGoneUntil is awaitGone with the wait's end in ctx.
func (m *Manager) awaitGoneUntil(ctx context.Context, sessions []*session) *session {
	for _, s := range sessions {
		select {
		case <-s.done:
		case <-ctx.Done():
			m.log.Warnw(m.ctx, "a terminal session was still ending after a close", "session", s.id)
			return s
		}
	}
	return nil
}

// forwardSignals listens for host-process signals once and forwards them to all active terminal child
// processes. Runs for the lifetime of the Manager. SIGQUIT is not among them: a host that is sent it must dump its goroutines and
// exit, as Go does when no one asks for the signal (B-90). The shell's Ctrl+\ is the pty's, not the host's.
func (m *Manager) forwardSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(ch)

	for {
		select {
		case sig := <-ch:
			m.mu.RLock()
			for id, s := range m.sessions {
				if s.cmd.Process == nil {
					continue
				}
				if err := s.cmd.Process.Signal(sig); err != nil {
					m.log.Debugw(m.ctx, "failed to forward signal", "signal", sig, "session", id, "error", err)
				}
			}
			m.mu.RUnlock()
		case <-m.ctx.Done():
			return
		}
	}
}
