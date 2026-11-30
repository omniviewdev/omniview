//go:build !windows

package terminal

import (
	"path/filepath"
	"slices"
	"strings"
)

// THE BUSY FACT. A close asks when the terminal holds something it would end, and the producer says what: the foreground group is a program
// (CauseForeground, the shell itself replaced by `exec` included), the shell said a command runs (CauseCommand, a builtin loop), or the shell has
// live children in groups of their own (CauseChildren: a job that is stopped, as vim is after `:stop`, or runs in the background). The page words
// the fact and infers nothing.

// holding is the fact "what holds the terminal now", read from the system and from what the shell said, outside every lock.
func (s *session) holding() Foreground {
	fg := s.withMarks(s.pulled())
	if fg.State == StateBusy {
		return fg
	}
	return s.withChildren(fg)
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

// withChildren adds the shell's live children to an answer that says nothing is held: a job below the shell makes the terminal busy, and a table that
// could not be read makes an idle terminal unknown. The rows are the shell's own tree, read through the process table of the close ladder and the
// identity checks of its lineage (the shell is the process that has its pid and the start time it had at its spawn, and only while it is not reaped).
func (s *session) withChildren(fg Foreground) Foreground {
	if !listingSupported {
		return fg
	}
	l := newLineage(s.cmd.Process.Pid, s.shellStart, nil)
	l.holders = nil
	shellLives := true
	select {
	case <-s.exited:
		shellLives = false
	default:
	}
	snap, ok := l.scanWith(shellLives, false, true)
	return childrenFact(fg, snap, ok, s.cmd.Process.Pid, processName)
}

// childrenFact is withChildren for the rows that were read (snap, and ok: whether a table could be read at all) of the shell with the pid, and
// the system's name of a process group.
func childrenFact(fg Foreground, snap snapshot, ok bool, shellPid int, nameOf func(pgid int) string) Foreground {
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
	groups := jobGroups(shell, snap.members)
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
		out.Name = nameOf(groups[0].pgid)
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

// jobGroup is a process group below the shell that is not the shell's own.
type jobGroup struct {
	pgid    int
	stopped bool
}

// stoppedState says that the system's letter for a process is a stop: by a signal, or by a tracer.
func stoppedState(state byte) bool { return state == 'T' || state == 't' }

// jobGroups are the live process groups of the descendants of the shell other than the shell's own, by group number: a job is a process group
// (a command, a pipeline, a program that was stopped), with every process it started. A process in the shell's own group is no job: it is what the
// shell forks for a command substitution, a subshell or a prompt hook, and it ends with the line that made it. A process that has exited and is not
// reaped is not alive. A group is stopped when every live process of it is.
func jobGroups(shell procInfo, rows []procInfo) []jobGroup {
	below := descendantsOf(shell.pid, rows)
	live := map[int]bool{} // group -> every live process of it so far is stopped
	for _, p := range rows {
		if _, isBelow := below[p.pid]; !isBelow || p.pid == shell.pid || p.pgid == shell.pgid || exited(p.state) {
			continue
		}
		// A process in another session is no job of this terminal's shell: a worker that lives in a session of its own (the async worker of a
		// prompt theme) or a `setsid` child has left the terminal's job control.
		if shell.session != 0 && p.session != shell.session {
			continue
		}
		all, seen := live[p.pgid]
		live[p.pgid] = (all || !seen) && stoppedState(p.state)
	}
	groups := make([]jobGroup, 0, len(live))
	for pgid, stopped := range live {
		groups = append(groups, jobGroup{pgid: pgid, stopped: stopped})
	}
	slices.SortFunc(groups, func(a, b jobGroup) int { return a.pgid - b.pgid })
	return groups
}

// descendantsOf is the pids of the process and everything that descends from it in the rows.
func descendantsOf(root int, rows []procInfo) map[int]struct{} {
	below := map[int]struct{}{root: {}}
	for grown := true; grown; {
		grown = false
		for _, p := range rows {
			if _, parent := below[p.ppid]; !parent || p.pid == root {
				continue
			}
			if _, seen := below[p.pid]; !seen {
				below[p.pid] = struct{}{}
				grown = true
			}
		}
	}
	return below
}
