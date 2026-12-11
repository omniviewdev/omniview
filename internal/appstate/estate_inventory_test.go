package appstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devsession"
)

func TestEstateInventorySessionIsolation(t *testing.T) {
	const childRoot = "OMNIVIEW_TEST_ESTATE_INVENTORY_ROOT"
	if root := os.Getenv(childRoot); root != "" {
		state, err := New(WithRoot(root))
		if state != nil {
			require.NoError(t, state.Close())
		}
		require.ErrorContains(t, err, "holds the lock")
		return
	}

	state := estateInventoryTestState(t, t.TempDir())
	other := estateInventoryTestState(t, t.TempDir())
	db, _, err := state.OpenEstateInventoryFile()
	require.NoError(t, err)
	info, err := devsession.StatPrivateHandle(db)
	require.NoError(t, err)
	require.Zero(t, info.Size())
	_, err = db.WriteString("private abandoned inventory")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEstateInventorySessionIsolation$")
	cmd.Env = append(os.Environ(), childRoot+"="+state.Root())
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)

	dbPath := filepath.Join(state.Root(), estateInventoryDir, estateInventoryDB)
	require.NoError(t, other.CleanupEstateInventory())
	require.NoDirExists(t, filepath.Join(other.Root(), estateInventoryDir))
	raw, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	require.Equal(t, "private abandoned inventory", string(raw))

	// A process exit without its cleanup releases the lock, but leaves the files.
	require.NoError(t, state.Close())
	restarted := estateInventoryTestState(t, state.Root())
	require.NoError(t, restarted.CleanupEstateInventory())
	require.NoDirExists(t, filepath.Dir(dbPath))

	db, cleanup, err := restarted.OpenEstateInventoryFile()
	require.NoError(t, err)
	info, err = db.Stat()
	require.NoError(t, err)
	require.Zero(t, info.Size())
	require.NoError(t, db.Close())
	require.NoError(t, cleanup())
	require.NoDirExists(t, filepath.Dir(dbPath))
}

func TestEstateInventoryCleanupPreservesUnrelatedFiles(t *testing.T) {
	state := estateInventoryTestState(t, t.TempDir())
	db, cleanup, err := state.OpenEstateInventoryFile()
	require.NoError(t, err)
	require.NoError(t, db.Close())
	dir := filepath.Join(state.Root(), estateInventoryDir)
	unrelated := filepath.Join(dir, "unrelated")
	const contents = "preserve these bytes"
	require.NoError(t, os.WriteFile(unrelated, []byte(contents), 0o600))
	require.Error(t, cleanup(), "removing a nonempty directory must fail")
	require.NoFileExists(t, filepath.Join(dir, estateInventoryDB))
	raw, err := os.ReadFile(unrelated)
	require.NoError(t, err)
	require.Equal(t, contents, string(raw))
}

func TestEstateInventoryRejectsRedirectedStorage(t *testing.T) {
	for _, redirectDB := range []bool{false, true} {
		name := "directory"
		if redirectDB {
			name = "database"
		}
		t.Run(name, func(t *testing.T) {
			state := estateInventoryTestState(t, t.TempDir())
			targetDir := t.TempDir()
			targetFile := filepath.Join(targetDir, estateInventoryDB)
			const contents = "outside the instance root"
			require.NoError(t, os.WriteFile(targetFile, []byte(contents), 0o600))

			link, target := filepath.Join(state.Root(), estateInventoryDir), targetDir
			if redirectDB {
				db, _, err := state.OpenEstateInventoryFile()
				require.NoError(t, err)
				require.NoError(t, db.Close())
				link, target = filepath.Join(link, estateInventoryDB), targetFile
				require.NoError(t, os.Remove(link))
			}
			if err := os.Symlink(target, link); err != nil && runtime.GOOS == "windows" {
				t.Skipf("symlink creation unavailable: %v", err)
			} else {
				require.NoError(t, err)
			}
			require.Error(t, state.CleanupEstateInventory())
			_, _, err := state.OpenEstateInventoryFile()
			require.Error(t, err)
			raw, err := os.ReadFile(targetFile)
			require.NoError(t, err)
			require.Equal(t, contents, string(raw))
		})
	}
}

func estateInventoryTestState(t *testing.T, root string) *Service {
	t.Helper()
	state, err := New(WithRoot(root))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, state.Close()) })
	return state
}
