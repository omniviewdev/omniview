//go:build !windows && (!linux || android) && (!darwin || !cgo || ios)

package atscreen

func here() bool { return true }
