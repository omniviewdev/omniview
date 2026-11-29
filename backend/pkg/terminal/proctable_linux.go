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

// sessionKeyIsStable: see lineage.stableSession.
const sessionKeyIsStable = true

// listingSupported says that the host can list the system's processes (see lineage.listing).
const listingSupported = true

// exited says that a process is one that has exited and is only waiting to be reaped (or is on its way out): it is no process of the
// terminal that anything can still end, and it must not keep a ladder waiting.
func exited(state byte) bool { return state == 'Z' || state == 'X' || state == 'x' }

// processTable lists the processes from /proc, with the parent, group, session and start time of each: the fields after the command
// name in /proc/<pid>/stat (the name is in parentheses and may hold anything, so the line is read from its last parenthesis). Processes
// that have exited are left out. A listing is complete or it is not given: a process that is gone by the time its row is read is
// skipped, any other row that cannot be read or understood makes the table incomplete (false), so that the caller does not take the
// absence of a row for the absence of a process.
func processTable() ([]procInfo, bool) { return readTable("/proc") }

// readTable is processTable of a /proc at root.
func readTable(root string) ([]procInfo, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, false
	}
	table := make([]procInfo, 0, len(entries))
	for _, entry := range entries {
		pid, convErr := strconv.Atoi(entry.Name())
		if convErr != nil {
			continue
		}
		raw, readErr := os.ReadFile(root + "/" + entry.Name() + "/stat")
		if readErr != nil {
			if errors.Is(readErr, fs.ErrNotExist) || errors.Is(readErr, syscall.ESRCH) {
				continue
			}
			return nil, false
		}
		p, ok := parseStat(pid, raw)
		if !ok {
			return nil, false
		}
		if !exited(p.state) {
			table = append(table, p)
		}
	}
	return table, true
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
