//go:build !windows

package terminal

import (
	"bytes"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// THE BUSY FACT. A close asks when the terminal holds something it would end, and the producer says what: the foreground group is a program
// (CauseForeground, the shell itself replaced by `exec` included), the shell said a command runs (CauseCommand, a builtin loop), or a close would
// end jobs (CauseChildren: one that is stopped, as vim is after `:stop`, or runs in the background, or has left the shell's tree or session). The
// page words the fact and infers nothing.

// holding is the fact "what holds the terminal now", read from the system and from what the shell said, outside every lock.
func (s *session) holding() Foreground {
	return childrenUnlessForeground(s.withMarks(s.pulled()), s.withChildren, s.pulled)
}

// childrenUnlessForeground adds the jobs under the shell to an answer that says nothing is held, unless one of them holds the terminal by then. The
// foreground and the processes are two reads: a command that starts between them is under the shell, in a group of its own, and was not in the
// foreground yet. So where the processes say a job, the foreground is asked again.
func childrenUnlessForeground(fg Foreground, withChildren func(Foreground) Foreground, pulled func() Foreground) Foreground {
	if fg.State == StateBusy {
		return fg
	}
	with := withChildren(fg)
	if with.Cause != CauseChildren {
		return with
	}
	if again := pulled(); again.Cause == CauseForeground {
		return again
	}
	return with
}

// pulled is what the system says holds the terminal: the foreground group against the shell's own, and whether the process at the shell's pid is
// still the shell the host started.
func (s *session) pulled() Foreground {
	shell, group, known := s.groups()
	if !known {
		return UnknownForeground(ReasonQueryFailed)
	}
	fg := foregroundOf(shell, group)
	if fg.State == StateIdle {
		if name := s.replacedBy(); name != "" {
			return Foreground{State: StateBusy, Cause: CauseForeground, Name: name, PGID: group, Jobs: 0, Stopped: 0, Reason: ""}
		}
	}
	return fg
}

// replacedBy is the name of the program that took the shell's place (`exec sleep`: the shell's pid and group are then the program's, which the
// comparison of the groups cannot tell from a shell at its prompt), or empty when the process is the shell that was started or the system would not
// name it. The kernel names a process by the file it executed, as it names the shell the host started by the path it started it with.
func (s *session) replacedBy() string {
	got := processName(s.cmd.Process.Pid)
	want := filepath.Base(s.cmd.Path)
	got = strings.TrimPrefix(got, "-")
	if got == "" || sameProgram(got, want) || knownShell(got) {
		return ""
	}
	return got
}

// sameProgram says that the name the system gives a process is the name of the file it was started from: exactly, or, where the system cuts the
// name (Linux comm is 15 bytes, macOS 16), the first bytes of it when the name is as long as the cut. A name that only begins with the shell's
// (`dash-worker` for `dash`) is another program.
func sameProgram(got, want string) bool {
	const linuxCut, darwinCut = 15, 16
	return got == want || ((len(got) == linuxCut || len(got) == darwinCut) && strings.HasPrefix(want, got))
}

// knownShell says that a name is one of the shells the host starts: a shell that took the place of the shell (`exec zsh` in a bash profile) is the
// shell at its prompt, not a program that holds the terminal.
func knownShell(name string) bool {
	switch name {
	case "zsh", "bash", "fish", "sh", "dash", "ksh", "nu", "xonsh", "csh", "tcsh", "pwsh":
		return true
	}
	return false
}

// withChildren adds the jobs a close would end to an answer that says nothing is held: one makes the terminal busy, and a table that could not be
// read makes an idle terminal unknown. The processes are the list the close ladder signals (members), not the shell's tree alone: what was
// handed to init or called setsid ends with the terminal too.
func (s *session) withChildren(fg Foreground) Foreground {
	if !listingSupported {
		return fg
	}
	var atStartup map[int]uint64
	if at := s.startup.Load(); at != nil {
		atStartup = *at
	}
	snap, ok := s.members(true)
	return childrenFact(fg, snap, ok, s.cmd.Process.Pid, atStartup, processName)
}

// members is the terminal's processes as the close ladder finds them; holders says to look for what holds the pts too, the dear half (on Linux
// a pass over the open files of all the user's processes).
func (s *session) members(holders bool) (snapshot, bool) {
	l := newLineage(s.cmd.Process.Pid, s.shellStart, s.master)
	l.reapedAt = s.reapedAt.Load
	return l.scanWith(!s.hasExited(), holders, true)
}

// beforeInput is told what is about to be written to the pty. At the person's first input nothing they typed has run yet, so a process of
// another session that is under the terminal then is the shell's own (the async worker of a prompt theme): a close ends it and does not ask,
// as the next terminal starts it again. It is learned once, before the write, and needs no mark of the shell's. A key can run a line without
// an end of line (Ctrl+O, a binding), so any input counts but what begins with ESC and ends no line: a terminal's replies to the queries a
// shell makes as it starts, which can come before the worker is there. It is on the typing path, so it reads the shell's own tree and not
// what holds the pts: such a helper is a child of the shell.
func (s *session) beforeInput(data []byte) {
	if s.startup.Load() != nil || len(data) == 0 || (data[0] == '\x1b' && !bytes.ContainsAny(data, "\r\n")) {
		return
	}
	ran := map[int]uint64{}
	if listingSupported {
		if snap, ok := s.members(false); ok {
			for _, p := range snap.members {
				ran[p.pid] = p.start
			}
		}
	}
	s.startup.Store(&ran)
}

// childrenFact is withChildren for the rows that were read (snap, and ok: whether a table could be read at all) of the shell with the pid, what
// ran at the first input (nil before it), and the system's name of a process.
func childrenFact(fg Foreground, snap snapshot, ok bool, shellPid int, atStartup map[int]uint64, nameOf func(pid int) string) Foreground {
	if !ok {
		return unlessIdle(fg)
	}
	shell, found := shellRow(snap.members, shellPid)
	if !found {
		// The shell is not in the table: it has been reaped, or it could not be read. A row that could not be read says nothing of a child.
		if snap.complete {
			return fg
		}
		return unlessIdle(fg)
	}
	groups := jobGroups(shell, snap.members, atStartup, nameOf)
	if len(groups) == 0 {
		if snap.complete {
			return fg
		}
		return unlessIdle(fg)
	}
	out := Foreground{State: StateBusy, Cause: CauseChildren, Name: "", PGID: 0, Jobs: len(groups), Stopped: 0, Reason: ""}
	for _, g := range groups {
		if g.stopped {
			out.Stopped++
		}
	}
	if len(groups) == 1 {
		out.Name = nameOf(groups[0].member)
	}
	return out
}

// unlessIdle is an answer that cannot be said idle: what is not known is not nothing.
func unlessIdle(fg Foreground) Foreground {
	if fg.State == StateIdle {
		return UnknownForeground(ReasonQueryFailed)
	}
	return fg
}

// shellRow is the row of the shell's pid in the rows read.
func shellRow(rows []procInfo, pid int) (procInfo, bool) {
	i := slices.IndexFunc(rows, func(p procInfo) bool { return p.pid == pid })
	if i < 0 {
		return procInfo{pid: 0, ppid: 0, pgid: 0, session: 0, start: 0, tty: 0, state: 0}, false
	}
	return rows[i], true
}

// jobGroup is a process group of the terminal that is not the shell's own.
type jobGroup struct {
	pgid int
	// member is the process the group is named by: its leader, or, where that has exited, its first.
	member  int
	stopped bool
}

// stoppedState says that the system's letter for a process is a stop: by a signal, or by a tracer.
func stoppedState(state byte) bool { return state == 'T' || state == 't' }

// jobGroups are the jobs a close would end, by group number: the live process groups among the terminal's processes but the shell's own and the
// shell's helpers (shellsOwn). A job is a process group (a command, a pipeline, a program that was stopped), with every process it started. A
// process in the shell's own group is no job: it is what the shell forks for a command substitution, a subshell or a prompt hook, and it ends
// with the line that made it. A process that has exited and is not reaped is not alive. A group is stopped when every live process of it is.
// What is stopped is no helper: a prompt does not stop its own.
func jobGroups(shell procInfo, rows []procInfo, atStartup map[int]uint64, nameOf func(pid int) string) []jobGroup {
	own := shellsOwn(shell, rows, atStartup, nameOf)
	live := map[int]jobGroup{}
	for _, p := range rows {
		if _, helper := own[p.pid]; (helper && !stoppedState(p.state)) || p.pid == shell.pid || p.pgid == shell.pgid || exited(p.state) {
			continue
		}
		g, seen := live[p.pgid]
		if !seen {
			g = jobGroup{pgid: p.pgid, member: p.pid, stopped: true}
		}
		if p.pid == p.pgid {
			g.member = p.pid
		}
		g.stopped = g.stopped && stoppedState(p.state)
		live[p.pgid] = g
	}
	return slices.SortedFunc(maps.Values(live), func(a, b jobGroup) int { return a.pgid - b.pgid })
}

// gitstatusdGroups is the process groups, other than the shell's own, that gitstatusd runs in.
func gitstatusdGroups(shell procInfo, rows []procInfo, nameOf func(pid int) string) map[int]bool {
	groups := map[int]bool{}
	for _, p := range rows {
		if p.pgid != shell.pgid && strings.HasPrefix(nameOf(p.pid), "gitstatusd") {
			groups[p.pgid] = true
		}
	}
	return groups
}

// apartAtStartup says that a process is of another session than the shell's and ran at the first input; before it, any such process did.
func apartAtStartup(shell, p procInfo, atStartup map[int]uint64) bool {
	if p.session == shell.session || p.session == 0 {
		return false
	}
	start, ran := atStartup[p.pid]
	return atStartup == nil || (ran && start == p.start)
}

// shellsOwn is the pids of the shell's helpers: a process of another session than the shell's that ran at the first input (before it, any
// such process: the async worker of zsh-async), with what descends from it or is in a session it leads; and the group that powerlevel10k's
// gitstatusd runs in, which on Linux is one of its own in the shell's session, without what is below it in other groups. Anything else that
// a startup file or a profile's arguments started in the shell's session is the person's, and a close asks about it.
func shellsOwn(shell procInfo, rows []procInfo, atStartup map[int]uint64, nameOf func(pid int) string) map[int]struct{} {
	own := map[int]struct{}{}
	for _, p := range rows {
		if p.pid != shell.pid && apartAtStartup(shell, p, atStartup) {
			own[p.pid] = struct{}{}
		}
	}
	for grown := true; grown; {
		grown = false
		for _, p := range rows {
			if _, found := own[p.pid]; found || p.pid == shell.pid {
				continue
			}
			_, child := own[p.ppid]
			_, led := own[int(p.session)] //nolint:gosec // a session id is a pid
			if child || (led && p.session != shell.session) {
				own[p.pid] = struct{}{}
				grown = true
			}
		}
	}
	prompts := gitstatusdGroups(shell, rows, nameOf)
	for _, p := range rows {
		if p.pid != shell.pid && prompts[p.pgid] {
			own[p.pid] = struct{}{}
		}
	}
	return own
}
