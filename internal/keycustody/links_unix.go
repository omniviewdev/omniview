//go:build unix

package keycustody

import (
	"os"
	"syscall"
)

// hasOneName says that the file has no other name than the one it was opened by: that
// no hard link to it exists. It says no when it cannot tell.
func hasOneName(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
