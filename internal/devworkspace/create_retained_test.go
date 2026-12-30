package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestCreateRejectsInvalidProfileBeforeSourceAccess(t *testing.T) {
	t.Parallel()
	m, root := fixtureManager(t, "omniview")
	require.NoError(t, os.Remove(filepath.Join(root, ".omniview-dev", "repositories.json")))
	container := filepath.Join(m.options.Home, "foreign")
	require.NoError(t, os.Mkdir(container, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(container, "keep"), []byte("mine"), 0600))
	for _, path := range []string{"relative", filepath.Join(container, "state"), filepath.Join(m.options.Home, "wrong")} {
		_, err := m.Create(context.Background(), CreateOptions{Slug: "invalid", StateRoot: path})
		require.ErrorContains(t, err, "/state")
	}
	require.NoDirExists(t, filepath.Join(root, "workspaces"))
	require.NoDirExists(t, filepath.Join(m.options.Home, ".omniview-dev"))
	require.FileExists(t, filepath.Join(container, "keep"))
}

func TestResumeCreateBindsStagedProfileAndIsolatesDegradedListEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	state := filepath.Join(m.options.Home, "dedicated", "state")
	opts := CreateOptions{Slug: "custom", StateRoot: state, LaunchPreferences: &LaunchPreferences{Mode: "browser", Watch: true}}
	require.NoError(t, m.PreflightCreateProfile(&opts))
	registry, err := readRegistry(ctx, m.Root)
	require.NoError(t, err)
	manifest, err := m.plan(ctx, registry, opts)
	require.NoError(t, err)
	_, _, err = m.stageCreate(manifest, registry, opts)
	require.NoError(t, err)
	w, err := m.Resume(ctx, opts.workspaceID)
	require.NoError(t, err)
	require.Equal(t, state, w.StateRoot)
	require.NoDirExists(t, state)
	require.NoError(t, devcontract.ValidateCustomProfileClaim(state, opts.workspaceID, m.options.Home))
	var preferences LaunchPreferences
	require.NoError(t, readLaunchJSON(launchPath(w, preferencesFile), &preferences))
	require.Equal(t, *opts.LaunchPreferences, preferences)
	slug := "custom-renamed"
	w, err = m.Edit(ctx, opts.workspaceID, EditOptions{Slug: &slug})
	require.NoError(t, err)
	defaults, err := LaunchDefaults(w)
	require.NoError(t, err)
	require.True(t, defaults.Watch)
	require.Equal(t, "browser", defaults.Mode)
	other := fixtureWorkspace(t, m, CreateOptions{Slug: "other"})
	marker := filepath.Join(filepath.Dir(state), ".omniview-profile.json")
	require.NoError(t, os.Remove(marker))
	items, err := m.List(ctx)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, opts.workspaceID, items[0].Manifest.WorkspaceID)
	require.Equal(t, "degraded", items[0].Phase)
	require.Contains(t, items[0].InspectionError, "owner marker")
	require.Equal(t, other.Manifest.WorkspaceID, items[1].Manifest.WorkspaceID)
	_, err = m.Remove(ctx, opts.workspaceID, RemoveOptions{PurgeState: true})
	require.Error(t, err)
	require.NoFileExists(t, marker)
	require.DirExists(t, w.Root)
	_, err = m.Inspect(ctx, other.Manifest.WorkspaceID)
	require.NoError(t, err)
}

func TestRetainedPurgeRefusesDetachedGitOperations(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"rebase", "bisect"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			m, root := fixtureManager(t, "omniview")
			w := fixtureWorkspace(t, m, CreateOptions{Slug: "retained"})
			id := w.Manifest.WorkspaceID
			result, err := m.Remove(ctx, id, RemoveOptions{})
			require.NoError(t, err)
			b := result.Retained.Branches[0]
			branch := w.Manifest.Repositories[0].Branch
			dir := filepath.Join(root, "omniview")
			if operation == "rebase" {
				dir = filepath.Join(t.TempDir(), "linked")
				fixtureGit(t, b.CommonDir, "worktree", "add", dir, branch)
				_, err = git(ctx, dir, "", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "rebase", "--root", "--exec", "false")
				require.Error(t, err)
				require.FileExists(t, fixtureGit(t, dir, "rev-parse", "--git-path", "rebase-merge/head-name"))
			} else {
				fixtureGit(t, dir, "checkout", branch)
				fixtureGit(t, dir, "bisect", "start")
				fixtureGit(t, dir, "checkout", "--detach")
			}
			require.Equal(t, "HEAD", fixtureGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
			for _, plan := range []bool{true, false} {
				_, err = m.PurgeRetained(ctx, id, plan)
				require.ErrorContains(t, err, "reserved by an ongoing Git")
			}
			require.Equal(t, b.BaseCommit, refValue(ctx, b.CommonDir, b.Ref))
			require.Equal(t, b.BaseCommit, refValue(ctx, b.CommonDir, b.Marker))
			require.DirExists(t, result.Retained.DefaultProfile)
			if operation == "rebase" {
				fixtureGit(t, dir, "rebase", "--abort")
				fixtureGit(t, b.CommonDir, "worktree", "remove", dir)
			} else {
				fixtureGit(t, dir, "bisect", "reset")
				fixtureGit(t, dir, "checkout", "main")
			}
			_, err = m.PurgeRetained(ctx, id, false)
			require.NoError(t, err)
		})
	}
}

func TestRetainedPurgeUsesUUIDAndChecksAllEvidenceBeforeDeletion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	state := filepath.Join(m.options.Home, "custom", "state")
	w, err := m.Create(ctx, CreateOptions{Slug: "reused", StateRoot: state})
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(state, 0700))
	data := filepath.Join(state, "preferences")
	require.NoError(t, os.WriteFile(data, []byte("keep until purge"), 0600))
	id := w.Manifest.WorkspaceID
	result, err := m.Remove(ctx, id, RemoveOptions{})
	require.NoError(t, err)
	require.NotNil(t, result.Retained)
	require.Equal(t, state, result.Retained.StateRoot)
	require.NoFileExists(t, m.retirementPath(id))
	other := fixtureWorkspace(t, m, CreateOptions{Slug: "reused"})
	_, err = m.PurgeRetained(ctx, "reused", false)
	require.Error(t, err)
	plan, err := m.PurgeRetained(ctx, id, true)
	require.NoError(t, err)
	require.FileExists(t, data)
	require.Len(t, plan.Branches, 1)
	branch := plan.Branches[0]
	attached := filepath.Join(t.TempDir(), "attached")
	fixtureGit(t, branch.CommonDir, "worktree", "add", attached, w.Manifest.Repositories[0].Branch)
	_, err = m.PurgeRetained(ctx, id, false)
	require.ErrorContains(t, err, "checked out")
	require.FileExists(t, data)
	fixtureGit(t, branch.CommonDir, "worktree", "remove", attached)
	tree := fixtureGit(t, branch.CommonDir, "rev-parse", branch.BaseCommit+"^{tree}")
	changed := fixtureGit(t, branch.CommonDir, "commit-tree", tree, "-p", branch.BaseCommit, "-m", "user commit")
	fixtureGit(t, branch.CommonDir, "update-ref", branch.Ref, changed)
	_, err = m.PurgeRetained(ctx, id, false)
	require.ErrorContains(t, err, "user commits")
	require.Equal(t, changed, refValue(ctx, branch.CommonDir, branch.Ref))
	require.FileExists(t, data)
	fixtureGit(t, branch.CommonDir, "update-ref", branch.Ref, branch.BaseCommit, changed)
	marker := filepath.Join(filepath.Dir(state), ".omniview-profile.json")
	require.NoError(t, os.Rename(marker, marker+".saved"))
	_, err = m.PurgeRetained(ctx, id, false)
	require.Error(t, err)
	require.FileExists(t, data)
	require.Equal(t, branch.BaseCommit, refValue(ctx, branch.CommonDir, branch.Ref))
	require.NoError(t, os.Rename(marker+".saved", marker))
	fixtureGit(t, branch.CommonDir, "update-ref", "-d", branch.Marker)
	_, err = m.PurgeRetained(ctx, id, false)
	require.Error(t, err)
	require.FileExists(t, data)
	fixtureGit(t, branch.CommonDir, "update-ref", branch.Marker, branch.BaseCommit)
	// Simulate interruption after the atomic ref transaction, before completion.
	plan.Branches[0].Deleting = true
	require.NoError(t, m.saveRetained(plan))
	owned := branch.resource()
	require.NoError(t, deleteOwnedBranch(ctx, &owned))
	_, err = m.PurgeRetained(ctx, id, false)
	require.NoError(t, err)
	require.NoDirExists(t, state)
	require.FileExists(t, marker)
	guard, err := devcontract.ProfileGuardPath(m.options.Home, id)
	require.NoError(t, err)
	require.FileExists(t, guard)
	inventory, err := m.ListRetained(ctx)
	require.NoError(t, err)
	require.Empty(t, inventory)
	require.DirExists(t, other.Root)
	require.Equal(t, other.Manifest.Repositories[0].BaseCommit, refValue(ctx, branch.CommonDir, "refs/heads/"+other.Manifest.Repositories[0].Branch))
}

func TestRetainedDefaultProfileRequiresGuardAndOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "default"})
	id := w.Manifest.WorkspaceID
	profile := filepath.Dir(w.StateRoot)
	sentinel := filepath.Join(profile, "settings")
	require.NoError(t, os.WriteFile(sentinel, []byte("user data"), 0600))
	_, err := m.Remove(ctx, id, RemoveOptions{DeleteBranches: true})
	require.NoError(t, err)
	release, err := devcontract.LockProfile(ctx, m.options.Home, id)
	require.NoError(t, err)
	_, err = m.PurgeRetained(ctx, id, false)
	require.Error(t, err)
	require.NoError(t, release())
	marker := filepath.Join(profile, ".workspace-owner.json")
	require.NoError(t, os.Rename(marker, marker+".saved"))
	_, err = m.PurgeRetained(ctx, id, false)
	require.Error(t, err)
	require.NoFileExists(t, marker)
	require.FileExists(t, sentinel)
	require.NoError(t, os.Rename(marker+".saved", marker))
	_, err = m.PurgeRetained(ctx, id, false)
	require.NoError(t, err)
	require.NoDirExists(t, profile)
	guard, err := devcontract.ProfileGuardPath(m.options.Home, id)
	require.NoError(t, err)
	require.FileExists(t, guard)
}
