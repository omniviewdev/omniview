//go:build !darwin || !cgo || ios || server || purego

package quit

// DiscardFinished does nothing: only the native macOS build ever left a crash marker after a normal quit.
func DiscardFinished(_, _, _ string) error { return nil }
