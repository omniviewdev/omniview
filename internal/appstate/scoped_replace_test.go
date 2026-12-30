package appstate

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// The file holds the earlier content or the new one, and no temporary file stays, also when the rename is refused.
func TestReplaceFileLeavesOneWholeFile(t *testing.T) {
	service := NewTestService(t)
	root := service.RootDir()
	require.NoError(t, root.ReplaceFile("record", []byte("first")))
	names := func() []string {
		entries, err := root.ReadDir(".")
		require.NoError(t, err)
		var found []string
		for _, entry := range entries {
			found = append(found, entry.Name())
		}
		return found
	}
	before := names()

	changes := 0
	service.InterruptChanges(func() error {
		// The temporary file is the first change, its rename the second.
		if changes++; changes == 2 {
			return errors.New("interrupted")
		}
		return nil
	})
	require.ErrorContains(t, root.ReplaceFile("record", []byte("second")), "interrupted")

	held, err := root.ReadFile("record")
	require.NoError(t, err)
	require.Equal(t, "first", string(held))
	require.Equal(t, before, names())
	if runtime.GOOS != "windows" { // Windows has no such bits.
		info, statErr := root.Stat("record")
		require.NoError(t, statErr)
		require.Equal(t, "-rw-------", info.Mode().String())
	}
}

// The folder of the file is synced once the new content has its name. An error of that says that the content is in place; a file system that cannot
// sync a folder is no error.
func TestReplaceFileSyncsTheFolderAfterTheRename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no directory flush")
	}
	for _, tc := range []struct {
		name     string
		answered error
		told     bool
	}{
		{"synced", nil, false},
		{"failed", syscall.EIO, true},
		{"cannot: EINVAL", syscall.EINVAL, false},
		{"cannot: ENOTSUP", syscall.ENOTSUP, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := NewTestService(t).RootDir()
			require.NoError(t, root.MkdirAll("folder", 0o700))
			require.NoError(t, root.WriteFile("folder/record", []byte("first"), 0o600))
			folder, err := root.Stat("folder")
			require.NoError(t, err)
			synced := 0
			root.flush = func(directory *os.File) error {
				synced++
				at, statErr := directory.Stat()
				require.NoError(t, statErr)
				require.True(t, os.SameFile(folder, at), "the folder that holds the file")
				held, readErr := root.ReadFile("folder/record")
				require.NoError(t, readErr)
				require.Equal(t, "second", string(held), "after the rename")
				return tc.answered
			}

			err = root.ReplaceFile("folder/record", []byte("second"))
			require.Equal(t, 1, synced)
			if tc.told {
				require.ErrorIs(t, err, ErrDirectoryNotSynced)
				require.ErrorIs(t, err, tc.answered)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// A rename that was refused is not said to have replaced the file.
func TestReplaceFileThatWasNotRenamedSaysNothingOfTheFolder(t *testing.T) {
	service := NewTestService(t)
	changes := 0
	service.InterruptChanges(func() error {
		if changes++; changes == 2 {
			return errors.New("interrupted")
		}
		return nil
	})
	service.RootDir().flush = func(*os.File) error { t.Fatal("synced"); return nil }
	err := service.RootDir().ReplaceFile("record", []byte("first"))
	require.ErrorContains(t, err, "interrupted")
	require.NotErrorIs(t, err, ErrDirectoryNotSynced)
}
