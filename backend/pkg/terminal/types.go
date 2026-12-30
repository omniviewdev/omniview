// Package terminal runs the host's local terminals: a shell on a pseudo-terminal of this machine.
// It says what it knows about each terminal instead of leaving a reader to guess: which shell
// started and where, what size the shell started at, whether a program other than the shell holds
// the terminal, which directory it is in, and how the session ended. A terminal is reached by the
// capability that the answer of its start carries, and by nothing else.
package terminal

import "time"

// Launch is the second argument of CreateTerminal: where the terminal starts, how big it is, and how
// long it is kept. Every field is optional; zero is "not given".
type Launch struct {
	// Cols and Rows are the size of the terminal in cells. The pty is opened at this size before the
	// shell starts, so the shell lays out its first prompt for it. Zero is "not given" and becomes the
	// default (DefaultCols by DefaultRows), each dimension on its own; a dimension below zero or over
	// MaxDimension is refused, naming it.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
	// Cwd is the directory the shell starts in: an absolute path to a directory that exists. Empty: the
	// user's home. Anything else is refused, naming the field.
	Cwd string `json:"cwd,omitempty"`
	// Env is extra environment for the shell: name to value, added to the launch environment the shell starts from
	// (T1-go.md 2.8.1), a name that is already there takes the value given. It is not the shell's login environment:
	// the shell computes that itself, and the user's startup files may overwrite a name given here. A name is POSIX
	// ([A-Za-z_][A-Za-z0-9_]*, at most MaxEnvName bytes) and is not one the host sets or strips (OMNIVIEW_*, PLUGIN_*,
	// WAILS_*, GOWORK, the launching terminal's variables, TERM, COLORTERM, TERM_PROGRAM, TERM_PROGRAM_VERSION, PWD,
	// SHELL); a value has no NUL and at most MaxEnvValue bytes; there are at most MaxEnvEntries names and MaxEnvBytes
	// bytes of names and values in all. Anything else refuses the whole start, naming `launch.env.<NAME>`, and
	// nothing starts. An error never carries a value.
	Env map[string]string `json:"env,omitempty"`
	// LeaseMs is how long the terminal is kept, in milliseconds, once no stream holds it. Zero is LeaseDefault; above
	// LeaseMax is refused, naming the field.
	LeaseMs int `json:"lease_ms,omitempty"`
}

// Options is what the manager starts a terminal from. CreateTerminal builds it from the SDK's session
// options (the id, the command, the labels and params) and the Launch.
type Options struct {
	// ID is the session id the caller chose: a label that opens nothing. Empty: the host makes one. An id that is in use is refused.
	ID string
	// Command names the shell. Empty is the account's login shell. The first element is a shell's
	// name or path and the rest are arguments that follow the login flags. A program that is not a
	// shell is refused.
	Command []string
	Cols    int
	Rows    int
	Cwd     string
	// Env is the Launch's.
	Env map[string]string
	// LeaseMs is the Launch's.
	LeaseMs int
	// Labels and Params are what the caller attached to the session; ListChannels lists them with it.
	Labels map[string]string
	Params map[string]string
}

// Shell names the program that runs in a terminal.
type Shell struct {
	// Requested is the shell the caller asked for when another one started in its place: the one asked for
	// is not installed or not executable, so the next shell of the stated order started (the caller's
	// setting, $SHELL, the account's shell, bash, sh). Empty when the shell that started is the one asked for.
	Requested string `json:"requested,omitempty"`
	// Path is the absolute path of the executable that started.
	Path string `json:"path"`
	// Name is the shell's own name (`zsh`, `bash`), the one a tab can show: the file a symlink
	// points at, not the name of the link.
	Name string `json:"name"`
}

// Limits are the bounds the host holds a session to, stated so that a caller never hard-codes them.
type Limits struct {
	// MaxDimension is the largest number of columns or rows a size may have.
	MaxDimension int `json:"max_dimension"`
	// PendingOps and PendingBytes bound the input operations (writes and resizes) a session holds while it applies
	// them one at a time. Past either bound the stream's next input waits for room, and nothing is dropped.
	PendingOps   int `json:"pending_ops"`
	PendingBytes int `json:"pending_bytes"`
	// HangupGraceMs is how long a closing session gets, in milliseconds, between the hangup it is sent
	// and the kill (the terminate comes at HangupTerm, between them).
	HangupGraceMs int `json:"hangup_grace_ms"`
	// DrainCapMs is the most the host reads from the pty once the shell has exited, in milliseconds: a
	// process of the shell's session that keeps the pty open and writing does not keep the session alive.
	DrainCapMs int `json:"drain_cap_ms"`
	// LeaseDefaultMs and LeaseMaxMs are how long a terminal that no stream holds is kept (Launch.LeaseMs) and the most
	// a caller may ask for.
	LeaseDefaultMs int `json:"lease_default_ms"`
	LeaseMaxMs     int `json:"lease_max_ms"`
	// ChannelRingBytes is how much output a terminal keeps whatever its page does; ChannelHighBytes and
	// ChannelLowBytes are the marks between which the shell is paced while its page is alive; ChannelStallMs is how long
	// a page may make no progress before the shell is let go; ChannelInflightBytes is the most a page that acknowledges
	// holds unacknowledged; ChannelFrameBytes is the largest output frame and ChannelMaxInputBytes the largest input
	// frame (the channel's protocol is in docs/ui-next/terminal-channel-protocol.md).
	ChannelRingBytes     int `json:"channel_ring_bytes"`
	ChannelHighBytes     int `json:"channel_high_bytes"`
	ChannelLowBytes      int `json:"channel_low_bytes"`
	ChannelStallMs       int `json:"channel_stall_ms"`
	ChannelInflightBytes int `json:"channel_inflight_bytes"`
	ChannelFrameBytes    int `json:"channel_frame_bytes"`
	ChannelMaxInputBytes int `json:"channel_max_input_bytes"`
}

// Session is what the host says about a terminal it started.
type Session struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	// PID is the shell's process id.
	PID int `json:"pid"`
	// Shell is the shell that started.
	Shell Shell `json:"shell"`
	// Cwd is the directory the shell started in.
	Cwd string `json:"cwd"`
	// Cols and Rows are the size the pty was opened at: the size asked for, or the default.
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	// Limits are the bounds that hold the session.
	Limits Limits `json:"limits"`
	// Environment says where the shell's environment came from and how the host's login probe went.
	Environment Environment `json:"environment"`
	// Integration says whether the shell tells the host where its commands start and end (shell integration), and
	// when it does not, why not. The page reads it and never guesses.
	Integration Integration `json:"integration"`
	// LeaseMs is how long the terminal is kept for its page once no stream holds it, in
	// milliseconds.
	LeaseMs int `json:"lease_ms"`
	// Cap is the terminal's capability, set only in the answer of CreateTerminal:
	// 32 random bytes of the host's, base64url, one for the terminal. It is the only way to reach the terminal, it is
	// answered once, and nothing lists it, logs it, puts it in a URL or an error.
	Cap string `json:"cap,omitempty"`
}

// EndReason says how a session ended. It is the one field every End has.
type EndReason string

const (
	// EndExited: the shell exited by itself; ExitCode is its status.
	EndExited EndReason = "exited"
	// EndSignaled: a signal the host did not send killed the shell; Signal names it.
	EndSignaled EndReason = "signaled"
	// EndClosed: the host ended the session; ClosedBy says who asked.
	EndClosed EndReason = "closed"
	// EndFailed: the pty or the wait for the shell failed; Failure says where.
	EndFailed EndReason = "failed"
)

// ClosedBy says who asked the host to end a session.
type ClosedBy string

const (
	// ClosedByRequest: a caller closed the session (the user pressed Close).
	ClosedByRequest ClosedBy = "request"
	// ClosedByShutdown: the host is shutting down.
	ClosedByShutdown ClosedBy = "shutdown"
	// ClosedByDetachTimeout: no page attached again before the lease of a terminal its page left ran out. (The
	// word the exec lane's SDK uses for the same end.)
	ClosedByDetachTimeout ClosedBy = "detach-timeout"
)

// FailureStage says where a session failed.
type FailureStage string

const (
	// StageRead: reading the shell's output failed while the shell was running.
	StageRead FailureStage = "read"
	// StageWait: waiting for the shell's status failed.
	StageWait FailureStage = "wait"
	// StagePty: the pty closed while the shell was still running.
	StagePty FailureStage = "pty"
)

// Failure is what went wrong when a session failed.
type Failure struct {
	Stage FailureStage `json:"stage"`
	// Message is the system's own words, for a person to read. Nothing branches on it.
	Message string `json:"message"`
}

// End says how a session ended, as typed fields. Which fields are set depends on Reason:
// exited has ExitCode, signaled has Signal and SignalNumber, closed has ClosedBy, failed has
// Failure. It is the payload of the session's one CLOSE event, which follows the last output.
type End struct {
	Reason EndReason `json:"reason"`
	// ExitCode is the shell's exit status. A pointer, because zero is a status.
	ExitCode *int `json:"exit_code,omitempty"`
	// Signal is the name of the signal that killed the shell (`SIGTERM`), SignalNumber its number.
	Signal       string   `json:"signal,omitempty"`
	SignalNumber int      `json:"signal_number,omitempty"`
	CoreDumped   bool     `json:"core_dumped,omitempty"`
	ClosedBy     ClosedBy `json:"closed_by,omitempty"`
	Failure      *Failure `json:"failure,omitempty"`
	// DrainCapped says the host stopped reading at the drain cap although the pty was still open and
	// written to: a process of the shell's session (a background job) holds it. What that process writes
	// after the cap is not delivered.
	DrainCapped bool `json:"drain_capped,omitempty"`
	// DroppedBytes is how many bytes the host read after the cap and discarded: a lower bound, because
	// what the process writes after the host closes the pty is lost to the kernel and cannot be counted.
	DroppedBytes int `json:"dropped_bytes,omitempty"`
	// LastOffset is one past the last byte of output the session wrote: the length of its output, in the numbering
	// of the stream's frames. A page that has taken in LastOffset bytes
	// has it all.
	LastOffset uint64 `json:"last_offset"`
}

// clone is a copy of the end that shares nothing with it: its pointers are copies too, so that a caller that changes what it was
// given changes its own copy.
func (e End) clone() End {
	if e.ExitCode != nil {
		code := *e.ExitCode
		e.ExitCode = &code
	}
	if e.Failure != nil {
		failure := *e.Failure
		e.Failure = &failure
	}
	return e
}

// State is the answer to "is something other than the shell in the foreground of the terminal?".
// It has three values on purpose: a platform that cannot tell says so instead of guessing.
type State string

const (
	// StateIdle: the shell itself holds the foreground and nothing is left running or stopped under it.
	StateIdle State = "idle"
	// StateBusy: the terminal holds something a close would end: Cause says what.
	StateBusy State = "busy"
	// StateUnknown: the host cannot tell; Reason says why. A caller that has to decide asks.
	StateUnknown State = "unknown"
)

// UnknownReason says why a Foreground or a Directory is unknown.
type UnknownReason string

const (
	// ReasonUnsupported: this build cannot run local terminals (Windows: the host has no ConPTY
	// backend, and a ConPTY has no foreground process group to ask about), or the platform has no
	// cheap way to read the fact.
	ReasonUnsupported UnknownReason = "unsupported"
	// ReasonQueryFailed: the system refused the question.
	ReasonQueryFailed UnknownReason = "query-failed"
	// ReasonRemote: the session runs on another machine; the host holds no terminal for it.
	ReasonRemote UnknownReason = "remote"
	// ReasonEnded: the terminal ended; there is no shell to ask.
	ReasonEnded UnknownReason = "ended"
)

// BusyCause says why a terminal is busy, or that it is not: the producer states the fact and the page words it.
type BusyCause string

const (
	// CauseIdle: the shell holds the foreground, no command the shell said it started is running, and no live process descends from
	// the shell in a group of its own.
	CauseIdle BusyCause = "idle"
	// CauseForeground: a program other than the shell holds the foreground (the shell replaced by `exec` is such a program).
	CauseForeground BusyCause = "foreground"
	// CauseCommand: the shell said a command is running and holds the foreground itself (a builtin loop).
	CauseCommand BusyCause = "command"
	// CauseChildren: the shell holds the foreground and has live descendants in groups of their own: jobs, stopped or in the
	// background. Jobs counts them.
	CauseChildren BusyCause = "children"
)

// Foreground is the fact "what holds the terminal now". It is a snapshot: it can change the moment
// it is read.
type Foreground struct {
	State State `json:"state"`
	// Cause is why the state is idle or busy; empty when it is unknown.
	Cause BusyCause `json:"cause,omitempty"`
	// Name is the busy process's name, when the platform gives it (see foreground_*.go); for CauseChildren, the name of the job when
	// there is one. Empty: the platform did not say, which does not make the state less true.
	Name string `json:"name,omitempty"`
	// PGID is the foreground process group, when busy for CauseForeground.
	PGID int `json:"pgid,omitempty"`
	// Jobs is the number of live process groups below the shell that are not its own (CauseChildren): a job is a pipeline, a
	// background command or a stopped program, with every process it started. A zombie is not alive.
	Jobs int `json:"jobs,omitempty"`
	// Stopped is how many of those jobs are stopped.
	Stopped int `json:"stopped,omitempty"`
	// Reason is set when State is unknown.
	Reason UnknownReason `json:"reason,omitempty"`
}

// UnknownForeground is the answer of a host that cannot tell.
func UnknownForeground(reason UnknownReason) Foreground {
	return Foreground{State: StateUnknown, Cause: "", Name: "", PGID: 0, Jobs: 0, Stopped: 0, Reason: reason}
}

// Directory is the fact "where is the shell now": its current working directory, read from the system
// when asked (`/proc/<pid>/cwd` on Linux, `proc_info` on macOS), so a new terminal can open here and a
// tab can show the directory. It is a snapshot.
type Directory struct {
	// Path is the shell's current directory, when known.
	Path string `json:"path,omitempty"`
	// Reason is set when it is not known.
	Reason UnknownReason `json:"reason,omitempty"`
}

// Command is one command of a terminal's record: what the shell's integration said about it (the marks of package marks), with the offsets of
// the output it printed. The offsets are those of the terminal's output stream (the `offset` of an output frame): `[output_start, output_end)` is
// what the command printed. Times are on the host's clock when it read the marks.
//
// `command_line` and `cwd` are the user's data: the command line is here only when the shell sent it with the session's nonce (`command_trust`
// `nonce`), and the directory says in `cwd_trust` how far it can be believed. A mark any program could have printed gives neither.
type Command struct {
	ID string `json:"id"`
	// State is prompt, input, running or ended. Ran is false for a prompt that ended with no command (Ctrl-C at an empty prompt).
	State string `json:"state"`
	Ran   bool   `json:"ran"`
	// CommandLine is the line as the shell sent it, empty without the nonce.
	CommandLine  string `json:"command_line,omitempty"`
	CommandTrust string `json:"command_trust"`
	Cwd          string `json:"cwd,omitempty"`
	CwdTrust     string `json:"cwd_trust"`
	// ExitCode is absent while the command runs and for a shell that sends none (pwsh).
	ExitCode *int32 `json:"exit_code,omitempty"`
	// StartedUnixMs and EndedUnixMs are absent for a time that has not come.
	StartedUnixMs int64  `json:"started_unix_ms,omitempty"`
	EndedUnixMs   int64  `json:"ended_unix_ms,omitempty"`
	PromptOffset  uint64 `json:"prompt_offset"`
	OutputStart   uint64 `json:"output_start"`
	OutputEnd     uint64 `json:"output_end"`
}

// Commands is the record of a terminal: the newest commands the shell's integration told of, oldest first, at most 512.
type Commands struct {
	// Integration is the state of the shell integration of the terminal: the record is empty for off, skipped and failed (unconfirmed has a scanner).
	Integration IntegrationState `json:"integration"`
	// Running is the id of the command that has started and not ended, empty when none has.
	Running string `json:"running,omitempty"`
	// Cwd is the directory the shell last said it is in, and CwdTrust how far that can be believed (`nonce`, or empty when it said none).
	Cwd      string `json:"cwd,omitempty"`
	CwdTrust string `json:"cwd_trust,omitempty"`
	// End is the length of the output the record was read at.
	End      uint64    `json:"end"`
	Commands []Command `json:"commands"`
}

const (
	// DefaultCols and DefaultRows are the size of a terminal the caller gave none for.
	DefaultCols = 80
	DefaultRows = 24
	// MaxDimension is the largest number of columns or rows a size may have.
	MaxDimension = 1000

	// MaxPendingOps and MaxPendingBytes bound the input a session holds while it applies it one
	// operation at a time. A single input is taken in whatever its size when nothing waits.
	MaxPendingOps   = 256
	MaxPendingBytes = 1 << 20

	// HangupGrace is how long a closing session gets between the hangup its processes are sent and the kill
	// of what ignored both the hangup and the terminate.
	HangupGrace = 1500 * time.Millisecond

	// HangupTerm is when the terminate is sent to what ignored the hangup.
	HangupTerm = 500 * time.Millisecond

	// drainCap is the most the host reads from the pty once the shell has exited, counted from the exit and
	// not per read: a process that keeps the pty open and writing (a background job) cannot keep the session
	// alive. The CLOSE comes at the cap, with the shell's exit facts.
	drainCap = 3 * time.Second

	// LeaseDefault is how long a terminal that no stream holds is kept, and LeaseMax is the most a caller
	// may ask for.
	LeaseDefault = 5 * time.Minute
	LeaseMax     = 30 * time.Minute
	// ChannelTombstoneLimit is how many ends of terminals the host remembers, so that the page that comes back can still read how
	// they ended. The oldest goes first, even before its lease is over, so the time an end is listed with is not a promise that it
	// is still there.
	ChannelTombstoneLimit = 16
	// The channel of a terminal (docs/ui-next/terminal-channel-protocol.md): the host
	// reads the shell into a ring of ChannelRingBytes whatever the page does, and the ring overwrites its oldest
	// bytes, counting them, when it is full. A stream's sender reads the ring in frames of at most ChannelFrameBytes
	// at the pace of its page. While the page is alive (a frame was taken or acknowledged within ChannelStall) and
	// more than ChannelHighBytes wait unsent the shell is paced until ChannelLowBytes wait (lossless); a page that
	// made no progress for ChannelStall, or none attached, never holds the shell. A page that acknowledges holds at
	// most ChannelInflightBytes sent and not acknowledged. ChannelMaxInputBytes bounds one input frame.
	ChannelRingBytes     = 8 << 20
	ChannelHighBytes     = 1 << 20
	ChannelLowBytes      = 256 << 10
	ChannelStall         = 2 * time.Second
	ChannelInflightBytes = 1 << 20
	ChannelFrameBytes    = 64 << 10
	ChannelMaxInputBytes = 1 << 20
	// MaxListedCaps bounds the capabilities one ListChannels call may carry.
	MaxListedCaps = 1024

	maxIDLength = 128
)

// defaultLimits states the bounds above.
func defaultLimits() Limits {
	return Limits{
		MaxDimension:         MaxDimension,
		PendingOps:           MaxPendingOps,
		PendingBytes:         MaxPendingBytes,
		HangupGraceMs:        int(HangupGrace / time.Millisecond),
		DrainCapMs:           int(drainCap / time.Millisecond),
		LeaseDefaultMs:       int(LeaseDefault / time.Millisecond),
		LeaseMaxMs:           int(LeaseMax / time.Millisecond),
		ChannelRingBytes:     ChannelRingBytes,
		ChannelHighBytes:     ChannelHighBytes,
		ChannelLowBytes:      ChannelLowBytes,
		ChannelStallMs:       int(ChannelStall / time.Millisecond),
		ChannelInflightBytes: ChannelInflightBytes,
		ChannelFrameBytes:    ChannelFrameBytes,
		ChannelMaxInputBytes: ChannelMaxInputBytes,
	}
}

// LinkKind says what a candidate link names.
type LinkKind string

const (
	// LinkFile is a regular file.
	LinkFile LinkKind = "file"
	// LinkDir is a directory.
	LinkDir LinkKind = "dir"
	// LinkUnknown is no answer; LinkResolution.Reason says why.
	LinkUnknown LinkKind = "unknown"
)

// LinkReason says why a candidate link has no answer. A page shows no link for any of them, and the page's wording for 'gone' is "no longer there".
type LinkReason string

const (
	// LinkNotFound: nothing the text can name exists where it was looked for.
	LinkNotFound LinkReason = "not-found"
	// LinkGone: the text was answered a moment ago and the file is no longer there.
	LinkGone LinkReason = "gone"
	// LinkNoDirectory: the host does not know where the command ran (an unknown directory is never home).
	LinkNoDirectory LinkReason = "no-directory"
	// LinkUnvouched: the row's directory is not one the shell proved or is in now: the host does not resolve against a directory a page names alone.
	LinkUnvouched LinkReason = "unvouched"
	// LinkRemote: the terminal's shell is on another machine, and a path of it is not a path of this disk.
	LinkRemote LinkReason = "remote"
	// LinkInvalid: the text is empty, holds a control character or is not UTF-8.
	LinkInvalid LinkReason = "invalid"
	// LinkTooLong: the text is over 2,048 bytes or its path over 1,024.
	LinkTooLong LinkReason = "too-long"
	// LinkURL: the text is a URL, which is never a path.
	LinkURL LinkReason = "url"
	// LinkDenied: the path is under /dev, /proc or /sys, which are never looked at.
	LinkDenied LinkReason = "denied"
	// LinkOutside: the path, with its links followed, is outside the directory of the row and the roots.
	LinkOutside LinkReason = "outside"
	// LinkSpecial: the path is a pipe, a socket or a device: never opened.
	LinkSpecial LinkReason = "special"
	// LinkLoop: the path runs through a loop of links.
	LinkLoop LinkReason = "loop"
	// LinkAmbiguous: more than one file ends with the text.
	LinkAmbiguous LinkReason = "ambiguous"
	// LinkTimeout: the call used its time, or the file system is stuck.
	LinkTimeout LinkReason = "timeout"
)

// LinkResolution is what the host says of a candidate link: the real absolute path of the file or directory the text names, with the line and
// column the text gave (zero when it gave none), or kind `unknown` with a reason. The fact is the host's: the page never guesses that a file exists.
type LinkResolution struct {
	Kind LinkKind `json:"kind"`
	// Path is the real path, with every link followed, when Kind is file or dir.
	Path string `json:"path,omitempty"`
	// Line and Col are 1-based, and absent when the text gave none.
	Line int `json:"line,omitempty"`
	Col  int `json:"col,omitempty"`
	// Reason is set when Kind is unknown.
	Reason LinkReason `json:"reason,omitempty"`
}

// UnknownLink is an answer of no link.
func UnknownLink(reason LinkReason) LinkResolution {
	return LinkResolution{Kind: LinkUnknown, Path: "", Line: 0, Col: 0, Reason: reason}
}

// RevealReason says why a file was not revealed in the file manager. The reasons of a link that did not resolve (LinkReason) are used as they are; the others are
// those of the reveal itself.
type RevealReason string

const (
	// RevealMismatch: the path is not the real path the host resolved (a relative path, a link, a path with a position): the page sends the path of a resolution as it was answered.
	RevealMismatch RevealReason = "mismatch"
	// RevealServerMode: the host runs as a server with no desktop of its own.
	RevealServerMode RevealReason = "server-mode"
	// RevealUnsupported: the platform has no way to reveal a file.
	RevealUnsupported RevealReason = "unsupported"
	// RevealTimeout: the file manager did not answer in time; it may still show the file, so nothing else was tried.
	RevealTimeout RevealReason = "file-manager-timeout"
	// RevealFailed: the file manager could not be started.
	RevealFailed RevealReason = "failed"
	// RevealInvalid: the path is not one a file manager can be asked to show.
	RevealInvalid RevealReason = "invalid"
)

// RevealResult is the answer of a reveal: revealed, or the reason it was not.
type RevealResult struct {
	Revealed bool         `json:"revealed"`
	Reason   RevealReason `json:"reason,omitempty"`
}

// Named is a terminal that runs, in words that tell a person which it is.
type Named struct {
	ID, Name string
	// AtPrompt says that nothing is held besides the shell at its prompt. A shell the system cannot say it of holds something.
	AtPrompt bool
}
