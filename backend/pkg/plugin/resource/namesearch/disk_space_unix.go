//go:build !windows

package namesearch

import (
	"errors"
	"syscall"
)

func diskFilesystemFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC)
}
