//go:build unix

package derived

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// The pack decoder looks at a file before it opens it. A file swapped for a pipe in between must not block the open,
// which waits for a writer unless it is told not to.
func TestABundleOpensAPipeWithoutWaiting(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "pipe.json"), 0o600))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()

	info, err := fs.Stat(BundleFS(root), "pipe.json")
	require.NoError(t, err)
	require.Equal(t, fs.ModeNamedPipe, info.Mode().Type())

	file, err := BundleFS(root).Open("pipe.json")
	require.NoError(t, err)
	defer file.Close()
	info, err = file.Stat()
	require.NoError(t, err)
	require.Equal(t, fs.ModeNamedPipe, info.Mode().Type())

	_, err = BundleFS(root).Open("../pipe.json")
	require.ErrorIs(t, err, fs.ErrInvalid)
}

// A look at a file opens nothing: a file that cannot be opened can still be looked at.
func TestABundleStatOpensNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of any mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sealed.json"), nil, 0))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()

	_, err = fs.Stat(BundleFS(root), "sealed.json")
	require.NoError(t, err)
}

// A separator of another system is no part of a name in a bundle, as os.Root's own file system has it there.
func TestABundleRefusesABackslash(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, `a\b.json`), nil, 0o600))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()

	_, err = BundleFS(root).Open(`a\b.json`)
	require.ErrorIs(t, err, fs.ErrInvalid)
	_, err = fs.Stat(BundleFS(root), `a\b.json`)
	require.ErrorIs(t, err, fs.ErrInvalid)
}
