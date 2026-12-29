//go:build !darwin && !windows

package update

// hideFolder does nothing: a folder is hidden by its name here, and Wails chooses it.
func hideFolder(string) {}
