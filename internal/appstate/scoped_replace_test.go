package appstate

import (
	"errors"
	"runtime"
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
