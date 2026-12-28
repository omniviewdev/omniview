package resource

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
)

func TestGraphHistoryDirectoryIsCreatedWhenFirstAskedForAndPrivate(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	directory := GraphHistoryDirectory(root)
	want := filepath.Join(root.ResolvePath(""), "graph-history")

	_, err := os.Stat(want)
	require.ErrorIs(t, err, fs.ErrNotExist, "a host that records nothing leaves nothing on disk")

	got, err := directory()
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.True(t, filepath.IsAbs(got), "an implementation opens files beside its own, so it is given a path and not a name")
	info, err := os.Stat(got)
	require.NoError(t, err, "the directory is there when the path is returned")
	assert.True(t, info.IsDir())
	if runtime.GOOS != "windows" {
		assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm(), "readable by the current user alone")
	}

	require.NoError(t, os.WriteFile(filepath.Join(got, "history.db"), []byte("kept"), 0o600))
	again, err := directory()
	require.NoError(t, err)
	assert.Equal(t, got, again)
	kept, err := os.ReadFile(filepath.Join(again, "history.db"))
	require.NoError(t, err)
	assert.Equal(t, "kept", string(kept), "asking again changes nothing in a directory that is there")
}

func TestGraphHistoryDirectoryIsCreatedAgainWhenItWasRemoved(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	directory := GraphHistoryDirectory(root)
	got, err := directory()
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(got))

	again, err := directory()
	require.NoError(t, err)
	info, err := os.Stat(again)
	require.NoError(t, err, "what an implementation is told is always a directory that exists")
	assert.True(t, info.IsDir())
}
