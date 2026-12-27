//go:build darwin

package terminal

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// sessionOf is the id of the process's session, which is the pid of its leader: the shell's own for what is in its terminal. XNU leaves e_sess empty, so the system is asked. The
// controlling terminal's device is no key of a session: it is given to the next terminal as soon as this one's master is closed. Zero, which no session is, where the system does not say.
func sessionOf(pid int) uint64 {
	sid, err := unix.Getsid(pid)
	if err != nil || sid <= 0 {
		return 0
	}
	return uint64(sid)
}

func startOf(p *unix.KinfoProc) uint64 {
	return uint64(p.Proc.P_starttime.Sec)*1_000_000 + uint64(p.Proc.P_starttime.Usec) //nolint:gosec // a time since the epoch
}

// listingSupported: see lineage.listing.
const listingSupported = true

// sstop is the P_stat of a process that a signal stopped.
const sstop = 4

// exited says that a process is one that has exited and is only waiting to be reaped: the table leaves those out, and no row says so.
func exited(byte) bool { return false }

// stateOf is the system's letter for what a process is doing, as far as the host reads it: a stop is 'T', the same letter Linux gives it.
func stateOf(p *unix.KinfoProc) byte {
	if p.Proc.P_stat == sstop {
		return 'T'
	}
	return 0
}

// processTable lists the processes with one sysctl.
func processTable() ([]procInfo, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	table := make([]procInfo, 0, len(procs))
	for i := range procs {
		p := &procs[i]
		if p.Proc.P_stat == zombie {
			continue
		}
		table = append(table, procInfo{
			pid: int(p.Proc.P_pid), ppid: int(p.Eproc.Ppid), pgid: int(p.Eproc.Pgid), session: sessionOf(int(p.Proc.P_pid)), start: startOf(p), tty: 0, state: stateOf(p),
		})
	}
	return table, true
}

// processStart is the start time of one process.
func processStart(pid int) (uint64, bool) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, false
	}
	return startOf(p), true
}

// runningStart is the start time of a process that has not exited.
func runningStart(pid int) (uint64, bool) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || p.Proc.P_stat == zombie {
		return 0, false
	}
	return startOf(p), true
}

// ptyHolders: finding the processes that hold a pts open needs proc_pidinfo (PROC_PIDLISTFDS), which the host's
// pure-Go build cannot call; on macOS the processes of the terminal are the session's and the tree's.
func ptyHolders(*os.File) ([]int, uint64) { return nil, 0 }

// treeRows: the system is not asked for a shell's descendants alone here, and a scan reads the whole table (see lineage.tree).
func treeRows(int, []int) ([]procInfo, bool) { return nil, false }

// sessionPids: the system is not asked for a session's processes alone here; a scan reads the whole table (see lineage.tree).
func sessionPids(uint64) ([]int, bool) { return nil, true }

// stampNow is this moment as startOf writes a start time: microseconds since the epoch.
func stampNow() uint64 {
	return uint64(time.Now().UnixMicro())
}
