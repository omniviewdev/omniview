//go:build !windows

package update

import "golang.org/x/sys/unix"

// writableByUser asks the system without creating anything: a file made inside a signed bundle breaks its seal.
func writableByUser(path string) bool { return unix.Access(path, unix.W_OK) == nil }

// directoryIsWritable creates nothing either: a probe file beside an app on the Desktop is seen by the person.
func directoryIsWritable(dir string) bool { return writableByUser(dir) }
