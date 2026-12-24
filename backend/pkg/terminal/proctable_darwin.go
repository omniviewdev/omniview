//go:build darwin

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

// noTerminal is the controlling terminal of a process that has none (e_tdev is -1).
const noTerminal = ^uint32(0)

// session is the key of the process's session: XNU leaves e_sess empty, so it is the controlling terminal's device, which every
// process of a session has and a process that called setsid has not (it is 0, which no session is).
func sessionOf(p *unix.KinfoProc) uint64 {
	if dev := uint32(p.Eproc.Tdev); dev != noTerminal && dev != 0 { //nolint:gosec // the bits of a device number
		return uint64(dev)
	}
	return 0
}

func startOf(p *unix.KinfoProc) uint64 {
	return uint64(p.Proc.P_starttime.Sec)*1_000_000 + uint64(p.Proc.P_starttime.Usec) //nolint:gosec // a time since the epoch
}

// listingSupported: see lineage.listing.
const listingSupported = true

// sessionKeyIsStable: see lineage.stableSession.
const sessionKeyIsStable = false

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
			pid: int(p.Proc.P_pid), ppid: int(p.Eproc.Ppid), pgid: int(p.Eproc.Pgid), session: sessionOf(p), start: startOf(p), tty: sessionOf(p), state: stateOf(p),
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

// ptyHolders: finding the processes that hold a pts open needs proc_pidinfo (PROC_PIDLISTFDS), which the host's
// pure-Go build cannot call; on macOS the processes of the terminal are the session's (by its controlling terminal) and the tree's.
func ptyHolders(*os.File) ([]int, uint64) { return nil, 0 }

// treeRows: the system is not asked for a shell's descendants alone here, and a scan reads the whole table (see lineage.tree).
func treeRows(int, []int) ([]procInfo, bool) { return nil, false }

// sessionPids: the key of a session is not stable here (see lineage.stableSession), and none is listed.
func sessionPids(uint64) ([]int, bool) { return nil, true }
