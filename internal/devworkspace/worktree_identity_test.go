package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestWorktreeLegacyRenameDoesNotAdoptAndRestoreBindsIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	legacy := fixtureWorkspace(t, m, CreateOptions{Slug: "legacy"})
	renamed := "renamed"
	w, err := m.Edit(ctx, legacy.Manifest.WorkspaceID, EditOptions{Slug: &renamed})
	require.NoError(t, err)
	j, err := loadJournal(w.Root)
	require.NoError(t, err)
	r := j.Resources[0]
	require.Nil(t, r.Attachment, "rename cannot prove the identity of an older checkout")
	fixtureGit(t, r.CommonDir, "worktree", "remove", r.Path)
	_, err = m.RestoreWorktree(ctx, renamed, r.Repository.ID)
	require.NoError(t, err)
	again := "again"
	_, err = m.Edit(ctx, renamed, EditOptions{Slug: &again})
	require.NoError(t, err)
	_, err = m.Remove(ctx, again, RemoveOptions{DeleteBranches: true})
	require.NoError(t, err)
	require.Empty(t, refValue(ctx, r.CommonDir, r.Marker))
}

func TestWorktreeReplacementAtSamePathsRefusesRemoval(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"recreate", "restore", "checkout-only", "receipt-only"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			m, _ := fixtureManager(t, "omniview")
			w, err := m.Create(ctx, CreateOptions{Slug: "owned"})
			require.NoError(t, err)
			j, err := loadJournal(w.Root)
			require.NoError(t, err)
			r := j.Resources[0]
			switch scenario {
			case "checkout-only":
				old := filepath.Join(t.TempDir(), "preserved")
				require.NoError(t, os.Rename(r.Path, old))
				require.NoError(t, os.CopyFS(r.Path, os.DirFS(old)))
			case "receipt-only":
				require.NoError(t, os.Remove(r.Attachment.receipt(r.GitDir)))
			default:
				if scenario == "restore" {
					fixtureGit(t, r.CommonDir, "worktree", "remove", r.Path)
					_, err = m.RestoreWorktree(ctx, "owned", r.Repository.ID)
					require.NoError(t, err)
				}
				fixtureGit(t, r.CommonDir, "worktree", "remove", r.Path)
				fixtureGit(t, r.CommonDir, "worktree", "add", r.Path, r.Repository.Branch)
				require.Equal(t, r.GitDir, fixtureGit(t, r.Path, "rev-parse", "--absolute-git-dir"))
			}
			_, err = m.Remove(ctx, "owned", RemoveOptions{DeleteBranches: true})
			require.ErrorContains(t, err, "identity changed")
			require.FileExists(t, filepath.Join(r.Path, "README"))
			require.Equal(t, r.Repository.BaseCommit, refValue(ctx, r.CommonDir, r.Marker))
		})
	}
}

func TestWorktreeIdentityRejectsBranchSubstitutionAndDetachedHEAD(t *testing.T) {
	t.Parallel()
	for _, sourceName := range []string{"source with spaces", "source\nwith spaces"} {
		t.Run(sourceName, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			source := fixtureRepo(t, t.TempDir(), sourceName, "")
			root := filepath.Join(t.TempDir(), "collection")
			_, err := Init(ctx, InitOptions{Root: root, Sources: []SourceSpec{{ID: "omniview", Path: source, DefaultRef: "main"}}})
			require.NoError(t, err)
			manager, err := Open(root, Options{Home: t.TempDir()})
			require.NoError(t, err)
			workspace, err := manager.Create(ctx, CreateOptions{Slug: "identity"})
			require.NoError(t, err)
			journal, err := loadJournal(workspace.Root)
			require.NoError(t, err)
			owned := &journal.Resources[0]
			require.NoError(t, verifyWorktree(ctx, owned, true))
			fixtureGit(t, owned.Path, "checkout", "-b", "foreign-branch")
			assertForeign := func() {
				t.Helper()
				err := verifyWorktree(ctx, owned, false)
				var failure *devcontract.Error
				require.ErrorAs(t, err, &failure)
				require.Equal(t, "foreign_worktree", failure.Code)
			}
			assertForeign()
			fixtureGit(t, owned.Path, "checkout", owned.Repository.Branch)
			require.NoError(t, verifyWorktree(ctx, owned, true))
			fixtureGit(t, owned.Path, "checkout", "--detach")
			assertForeign()
		})
	}
}
