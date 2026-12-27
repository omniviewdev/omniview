//go:build linux

package terminal

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The fields of /proc/<pid>/stat after the command name, counted from the state.
const (
	statPpid      = 1
	statPgrp      = 2
	statSession   = 3
	statTTY       = 4
	statStarttime = 19
)

// parseStat reads the fields of one /proc/<pid>/stat.
func parseStat(pid int, raw []byte) (procInfo, bool) {
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return procInfo{pid: 0, ppid: 0, pgid: 0, session: 0, start: 0, tty: 0, state: 0}, false
	}
	fields := bytes.Fields(raw[end+1:])
	// state ppid pgrp session tty_nr tpgid flags minflt cminflt majflt cmajflt utime stime cutime cstime priority nice threads itrealvalue starttime
	if len(fields) <= statStarttime {
		return procInfo{pid: 0, ppid: 0, pgid: 0, session: 0, start: 0, tty: 0, state: 0}, false
	}
	state := fields[0][0]
	ppid, e1 := strconv.Atoi(string(fields[statPpid]))
	pgid, e2 := strconv.Atoi(string(fields[statPgrp]))
	session, e3 := strconv.ParseUint(string(fields[statSession]), 10, 64)
	start, e4 := strconv.ParseUint(string(fields[statStarttime]), 10, 64)
	// tty_nr is printed as a signed number: a high minor sets bit 31. Its bits are what a device number compares by.
	ttySigned, e5 := strconv.ParseInt(string(fields[statTTY]), 10, 64)
	tty := uint64(ttySigned) & 0xffffffff //nolint:gosec,mnd // the low 32 bits of the printed value are the encoded device
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
		return procInfo{pid: 0, ppid: 0, pgid: 0, session: 0, start: 0, tty: 0, state: 0}, false
	}
	return procInfo{pid: pid, ppid: ppid, pgid: pgid, session: session, start: start, tty: tty, state: state}, true
}

// listingSupported says that the host can list the system's processes (see lineage.listing).
const listingSupported = true

// exited says that a process is one that has exited and is only waiting to be reaped (or is on its way out): it is no process of the
// terminal that anything can still end, and it must not keep a ladder waiting.
func exited(state byte) bool { return state == 'Z' || state == 'X' || state == 'x' }

// processTable lists the processes from /proc, with the parent, group, session and start time of each: the fields after the command
// name in /proc/<pid>/stat (the name is in parentheses and may hold anything, so the line is read from its last parenthesis). Processes
// that have exited are left out. The second result says that the table is whole: a process that is gone by the time its row is read is
// skipped, and so is a row of another user's that cannot be read (a /proc mounted with hidepid shows the directory and denies what is in
// it); a row of the user's own that cannot be read or understood makes the table partial: what could be read is still returned, with
// false. A listing that could not be made at all is nil and false.
func processTable() ([]procInfo, bool) { return readTable("/proc", os.Getuid()) }

// readTable is processTable of a /proc at root, for the processes of the user uid.
func readTable(root string, uid int) ([]procInfo, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, false
	}
	table := make([]procInfo, 0, len(entries))
	complete := true
	for _, entry := range entries {
		pid, convErr := strconv.Atoi(entry.Name())
		if convErr != nil {
			continue
		}
		dir := root + "/" + entry.Name()
		raw, readErr := os.ReadFile(dir + "/stat")
		var p procInfo
		ok := readErr == nil
		if ok {
			p, ok = parseStat(pid, raw)
		} else if errors.Is(readErr, fs.ErrNotExist) || errors.Is(readErr, syscall.ESRCH) || errors.Is(readErr, fs.ErrPermission) {
			// Gone, or denied: with hidepid the directories of other users' processes are listed and what is in them is not, and the
			// user's own are always readable.
			continue
		}
		if !ok {
			if ownedBy(dir, uid) {
				complete = false
			}
			continue
		}
		if !exited(p.state) {
			table = append(table, p)
		}
	}
	return table, complete
}

// ownedBy says whether the directory is the user's: what cannot be read of a process that is not is not the terminal's to miss.
func ownedBy(dir string, uid int) bool {
	var info unix.Stat_t
	return unix.Stat(dir, &info) != nil || int(info.Uid) == uid
}

// processStart is the start time of one process: with its pid it names the process for good.
func processStart(pid int) (uint64, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	p, ok := parseStat(pid, raw)
	return p.start, ok
}

// runningStart is the start time of a process that has not exited.
func runningStart(pid int) (uint64, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	p, ok := parseStat(pid, raw)
	return p.start, ok && !exited(p.state)
}

// fileID names a file by the device it is on and the device it is: a pts of one devpts instance is not a pts of another, whatever the
// path it is reached by says, and two instances give the same numbers.
type fileID struct{ dev, rdev uint64 }

// deviceOf is the file identity a path (or a /proc/<pid>/fd/<n> link, which is followed) leads to.
func deviceOf(path string) (fileID, bool) {
	var info unix.Stat_t
	if unix.Stat(path, &info) != nil {
		return fileID{dev: 0, rdev: 0}, false
	}
	return fileID{dev: uint64(info.Dev), rdev: uint64(info.Rdev)}, true //nolint:unconvert // the width of these fields differs by platform
}

// ttyNumber is the number /proc/<pid>/stat gives a controlling terminal of that device (the kernel's new_encode_dev).
func ttyNumber(rdev uint64) uint64 {
	major, minor := uint64(unix.Major(rdev)), uint64(unix.Minor(rdev))
	const lowMinor, majorShift, highMinorShift = 0xff, 8, 12
	return (minor & lowMinor) | (major << majorShift) | ((minor &^ lowMinor) << highMinorShift)
}

// slaveClosed says that no process holds the slave of the pty any longer: the master then reports a hangup (the kernel's "other end
// closed"). It is one system call, against a pass over the descriptors of every process of the user.
func slaveClosed(fd int) bool {
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN, Revents: 0}} //nolint:gosec // a descriptor fits int32
	n, err := unix.Poll(poll, 0)
	return err == nil && n > 0 && poll[0].Revents&unix.POLLHUP != 0
}

// slaveOf is the device of the slave of the pty whose master descriptor is fd: the peer of the master when the kernel can give it
// (TIOCGPTPEER, Linux 4.13), otherwise the path of its number in this namespace's /dev/pts.
func slaveOf(fd int) (fileID, bool) {
	if peer, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCGPTPEER, uintptr(unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC)); errno == 0 {
		defer func() { _ = unix.Close(int(peer)) }()
		var info unix.Stat_t
		if unix.Fstat(int(peer), &info) == nil {
			return fileID{dev: uint64(info.Dev), rdev: uint64(info.Rdev)}, true //nolint:unconvert // as above
		}
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil || number < 0 {
		return fileID{dev: 0, rdev: 0}, false
	}
	return deviceOf("/dev/pts/" + strconv.Itoa(number))
}

// ptyHolders lists the processes of this user, other than the host, that hold the slave of the pty whose master is given, and the
// number of that terminal as a controlling terminal: a daemon that left every group and session still has the terminal as its
// descriptor 0, 1 or 2. The master is held open for the whole scan (a pts number is free for another terminal only once its master is
// closed), so a descriptor found is this terminal's and never a later one's. Nothing once the master is closed.
func ptyHolders(master *os.File) ([]int, uint64) {
	var holders []int
	var tty uint64
	_ = control(master, func(fd int) error {
		if slaveClosed(fd) {
			return nil
		}
		slave, ok := slaveOf(fd)
		if !ok {
			return nil
		}
		tty = ttyNumber(slave.rdev)
		holders = scanHolders("/proc", slave, deviceOf)
		return nil
	})
	return holders, tty
}

// scanHolders reads the descriptors of every process of this user under root (/proc), other than the host, and names those that lead
// to the device want. The device is what is compared, never the text of the link: a process in another devpts instance (rootless
// podman, toolbox, flatpak) can hold a "/dev/pts/17" of its own.
func scanHolders(root string, want fileID, deviceAt func(path string) (fileID, bool)) []int {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	uid, own := os.Getuid(), os.Getpid()
	var holders []int
	for _, entry := range entries {
		pid, convErr := strconv.Atoi(entry.Name())
		if convErr != nil || pid == own {
			continue
		}
		dir := root + "/" + entry.Name()
		var info unix.Stat_t
		if unix.Stat(dir, &info) != nil || int(info.Uid) != uid {
			continue
		}
		fds, readErr := os.ReadDir(dir + "/fd")
		if readErr != nil {
			continue
		}
		for _, fd := range fds {
			link := dir + "/fd/" + fd.Name()
			// A descriptor that is a socket, a pipe or an anonymous inode has no path: only a file has a device worth the stat.
			if target, linkErr := os.Readlink(link); linkErr != nil || !strings.HasPrefix(target, "/") {
				continue
			}
			if got, found := deviceAt(link); found && got == want {
				holders = append(holders, pid)
				break
			}
		}
	}
	return holders
}

// treeRows reads the rows of root (zero: none) and everything that descends from it, and of the pids in extra and what descends from
// them, through the kernel's list of the children of each task (/proc/<pid>/task/<tid>/children): the work of a close is then the size of
// the terminal and not the size of the machine. It says nil and false where the kernel does not keep that list, or the tree is
// unreasonably large, and the caller reads the whole table.
func treeRows(root int, extra []int) ([]procInfo, bool) {
	const limit = 2048
	queue := make([]int, 0, 1+len(extra))
	if root > 0 {
		queue = append(queue, root)
	}
	queue = append(queue, extra...)
	seen := make(map[int]struct{}, len(queue))
	rows := make([]procInfo, 0, len(queue))
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if _, done := seen[pid]; done {
			continue
		}
		seen[pid] = struct{}{}
		if len(seen) > limit {
			return nil, false
		}
		row, found, ok := rowOfPid(pid)
		if !ok {
			return nil, false
		}
		if !found {
			continue
		}
		if !exited(row.state) {
			rows = append(rows, row)
		}
		kids, ok := childrenOfPid(pid)
		if !ok {
			return nil, false
		}
		queue = append(queue, kids...)
	}
	return rows, true
}

// rowOfPid reads the row of one process: found is false for one that is gone or denied, ok false for one that could not be understood.
func rowOfPid(pid int) (procInfo, bool, bool) {
	none := procInfo{pid: 0, ppid: 0, pgid: 0, session: 0, start: 0, tty: 0, state: 0}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) || errors.Is(err, fs.ErrPermission) {
			return none, false, true
		}
		return none, false, false
	}
	row, ok := parseStat(pid, raw)
	return row, ok, ok
}

// childrenOfPid reads the children of every task of a process. It says false where the kernel keeps no list of them.
func childrenOfPid(pid int) ([]int, bool) {
	dir := "/proc/" + strconv.Itoa(pid)
	tasks, err := os.ReadDir(dir + "/task")
	if err != nil {
		return nil, true
	}
	var kids []int
	for _, task := range tasks {
		raw, readErr := os.ReadFile(dir + "/task/" + task.Name() + "/children")
		if readErr != nil {
			if errors.Is(readErr, fs.ErrNotExist) && task.Name() == strconv.Itoa(pid) {
				return nil, false // no CONFIG_PROC_CHILDREN
			}
			continue
		}
		for _, field := range strings.Fields(string(raw)) {
			if child, convErr := strconv.Atoi(field); convErr == nil {
				kids = append(kids, child)
			}
		}
	}
	return kids, true
}

// sessionPids lists the processes of a session: one getsid(2) for each pid that /proc names, which costs a system call and no read of
// a file, against three and a parse for a row of the table. The second result is false where the listing could not be made.
func sessionPids(session uint64) ([]int, bool) {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, false
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, false
	}
	var pids []int
	for _, name := range names {
		pid, convErr := strconv.Atoi(name)
		if convErr != nil {
			continue
		}
		if sid, sidErr := unix.Getsid(pid); sidErr == nil && uint64(sid) == session { //nolint:gosec // a session id is a pid
			pids = append(pids, pid)
		}
	}
	return pids, true
}

// stampNow is this moment as processStart writes a start time: ticks since boot. USER_HZ is 100 on every architecture the host is built for.
func stampNow() uint64 {
	var now unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_BOOTTIME, &now)
	return uint64(now.Nano()) / uint64(time.Second/100) //nolint:gosec,mnd // a time since boot
}
