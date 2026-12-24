//go:build !windows

package plugin

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// freezeSupported reports whether a test can stop a process with a signal on this OS.
func freezeSupported() bool { return true }

// freezeProcess stops a process as a signal that cannot be caught does: it stays alive and answers nothing.
func freezeProcess(pid int) error { return syscall.Kill(pid, syscall.SIGSTOP) }

// processStopped says whether the system reports the process as stopped, and whether the system said anything of it.
func processStopped(pid int) (bool, bool) {
	if text, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		// The state is the first field after the name of the program, which is in brackets and may hold anything.
		stat := string(text)
		fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
		return len(fields) > 0 && (fields[0] == "T" || fields[0] == "t"), len(fields) > 0
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false, false
	}
	state := strings.TrimSpace(string(out))
	return strings.HasPrefix(state, "T"), state != ""
}
