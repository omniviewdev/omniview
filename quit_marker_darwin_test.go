//go:build darwin && cgo && !ios && !server && !purego

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDiscardFinishedQuitAsksTheLockFileOnce(t *testing.T) {
	uniqueID := "com.omniview.quit-marker-test-" + strconv.Itoa(os.Getpid())
	// The test's TMPDIR may be another directory than the one Wails asks macOS for.
	lock := filepath.Join(temporaryDirectory(), uniqueID+".lock")
	t.Cleanup(func() { _ = os.Remove(lock) })
	start := func(t *testing.T) (string, string) {
		t.Helper()
		crashDir := filepath.Join(t.TempDir(), "crashes")
		require.NoError(t, os.Mkdir(crashDir, 0o700))
		meta := `{"session_id":"previous","service":"omniview","start_time":"` + time.Now().UTC().Format(time.RFC3339Nano) + `"}`
		require.NoError(t, os.WriteFile(filepath.Join(crashDir, "previous.json"), []byte(meta), 0o600))
		marker := filepath.Join(crashDir, "previous.running")
		// No process has this id.
		require.NoError(t, os.WriteFile(marker, []byte("2147483646\n"), 0o600))
		return crashDir, marker
	}

	killed, killedMarker := start(t)
	require.NoError(t, os.WriteFile(lock, nil, 0o600))
	require.NoError(t, discardFinishedQuit(killed, "current", uniqueID))
	require.FileExists(t, killedMarker, "the lock file is left: the session was killed")

	require.NoError(t, os.Remove(lock))
	require.NoError(t, discardFinishedQuit(killed, "current", uniqueID))
	require.FileExists(t, killedMarker, "only the first start looks")

	quit, quitMarker := start(t)
	require.NoError(t, discardFinishedQuit(quit, "current", uniqueID))
	require.NoFileExists(t, quitMarker, "the lock file is gone: the session had quit")
}
