package main

import "syscall"

func processCPU() (int64, bool) {
	p, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, false
	}
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(p, &creation, &exit, &kernel, &user); err != nil {
		return 0, false
	}
	// These FILETIMEs are durations in 100 ns ticks, not timestamps.
	nanos := func(t syscall.Filetime) int64 { return (int64(t.HighDateTime)<<32 | int64(t.LowDateTime)) * 100 }
	return nanos(user) + nanos(kernel), true
}
