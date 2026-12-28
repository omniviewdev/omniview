package update

import "golang.org/x/sys/unix"

// hideFolder keeps the folder out of sight for the seconds it exists; a failure only leaves it visible.
func hideFolder(path string) { _ = unix.Chflags(path, unix.UF_HIDDEN) }
