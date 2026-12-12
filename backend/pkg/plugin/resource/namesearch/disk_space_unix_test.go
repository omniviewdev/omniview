//go:build !windows

package namesearch

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiskFilesystemFullUnix(t *testing.T) {
	t.Parallel()
	require.True(t, diskFilesystemFull(&os.PathError{Op: "write", Path: "index", Err: syscall.EDQUOT}))
	require.True(t, diskFilesystemFull(&os.PathError{Op: "write", Path: "index", Err: syscall.ENOSPC}))
	require.False(t, diskFilesystemFull(&os.PathError{Op: "write", Path: "index", Err: syscall.EIO}))
}
