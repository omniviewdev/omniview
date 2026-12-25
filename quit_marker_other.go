//go:build !darwin || !cgo || ios || server || purego

package main

// discardFinishedQuit does nothing: only the native macOS build ever left a crash marker after a normal quit.
func discardFinishedQuit(_, _, _ string) error { return nil }
