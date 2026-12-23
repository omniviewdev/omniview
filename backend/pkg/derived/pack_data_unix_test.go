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

	file, err := BundleFS(root).Open("pipe.json")
	require.NoError(t, err)
	defer file.Close()
	info, err := file.Stat()
	require.NoError(t, err)
	require.Equal(t, fs.ModeNamedPipe, info.Mode().Type())

	_, err = BundleFS(root).Open("../pipe.json")
	require.ErrorIs(t, err, fs.ErrInvalid)
}
