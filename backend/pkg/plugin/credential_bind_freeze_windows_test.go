//go:build windows

package plugin

// freezeSupported reports whether a test can stop a process with a signal on this OS: it cannot on Windows.
func freezeSupported() bool { return false }

func freezeProcess(int) error { return nil }

func processStopped(int) (bool, bool) { return false, false }
