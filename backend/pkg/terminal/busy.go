//go:build !windows

package terminal

// jobsBelow is not written yet.
func jobsBelow(shell procInfo, rows []procInfo) (jobs, stopped int) { return 0, 0 }
