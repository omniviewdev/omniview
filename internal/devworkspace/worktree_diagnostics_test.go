package devworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

func TestWorktreeRestoreRequiresAbsentRegistrationAndReplaysOwnLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := fixtureManager(t, "omniview")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "restore"})
	j, err := loadJournal(w.Root)
	require.NoError(t, err)
	r := &j.Resources[0]
	_, err = m.RestoreWorktree(ctx, "restore", r.Repository.ID)
	require.ErrorContains(t, err, "never adopt")
	moved := filepath.Join(w.Root, "preserved")
	require.NoError(t, os.Rename(r.Path, moved))
	_, err = m.RestoreWorktree(ctx, "restore", r.Repository.ID)
	require.ErrorContains(t, err, "registration remains")
	require.NoError(t, os.Rename(moved, r.Path))
	fixtureGit(t, r.CommonDir, "worktree", "remove", r.Path)
	require.ErrorContains(t, verifyWorktree(ctx, r, false), "--restore-worktree")
	interrupted := errors.New("interrupted after Git attached")
	m.afterDurablePhase = func(kind, phase string) error {
		if kind == "restore" && phase == "attached" {
			return interrupted
		}
		return nil
	}
	_, err = m.RestoreWorktree(ctx, "restore", r.Repository.ID)
	require.ErrorIs(t, err, interrupted)
	m.afterDurablePhase = nil
	_, err = m.Resume(ctx, "restore")
	require.Error(t, err, "ordinary resume must not authorize a repair")
	restored, err := m.RestoreWorktree(ctx, "restore", r.Repository.ID)
	require.NoError(t, err)
	require.Equal(t, "complete", restored.Phase)
	require.Equal(t, r.Repository.BaseCommit, fixtureGit(t, r.Path, "rev-parse", "HEAD"))
	require.NotContains(t, fixtureGit(t, r.CommonDir, "worktree", "list", "--porcelain"), "locked")
}

func TestWorktreeRestoreRejectsChangedTip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "omniview")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "changed"})
	j, err := loadJournal(w.Root)
	require.NoError(t, err)
	r := &j.Resources[0]
	fixtureGit(t, r.CommonDir, "worktree", "remove", r.Path)
	tip := upstreamCommit(t, filepath.Join(root, "omniview"), "file", "next")
	fixtureGit(t, r.CommonDir, "update-ref", "refs/heads/"+r.Repository.Branch, tip)
	_, err = m.RestoreWorktree(ctx, "changed", "omniview")
	require.ErrorContains(t, err, "recorded base")
	require.NoDirExists(t, r.Path)
	err = deleteOwnedBranch(ctx, r)
	require.ErrorContains(t, err, "omit --delete-branches")
	require.ErrorContains(t, err, tip)
	require.Equal(t, tip, fixtureGit(t, r.CommonDir, "rev-parse", r.Repository.Branch))
}

func TestWorktreeReservationDistinguishesWriteFailureFromCollision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "omniview")
	reg, err := readRegistry(ctx, root)
	require.NoError(t, err)
	manifest, err := m.plan(ctx, reg, CreateOptions{Slug: "reservation"})
	require.NoError(t, err)
	j := newJournal(filepath.Join(root, "workspaces", "reservation"), manifest, reg)
	r := &j.Resources[0]
	// A missing object makes the atomic transaction fail even as root, without
	// pretending a chmod fixture is read-only on every test host.
	r.Repository.BaseCommit = "0000000000000000000000000000000000000001"
	var failure *devcontract.Error
	require.ErrorAs(t, m.addWorktree(ctx, j.Root, j, r), &failure)
	require.Equal(t, "worktree_reservation_failed", failure.Code)
	require.Contains(t, failure.Message, "writable refs")
	fixtureGit(t, r.CommonDir, "branch", r.Repository.Branch, "main")
	require.ErrorAs(t, m.addWorktree(ctx, j.Root, j, r), &failure)
	require.Equal(t, "occupied_branch", failure.Code)
	require.NoDirExists(t, r.Path)
}

func TestWorktreeRemovalReportsNULSafeClasses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "omniview")
	upstreamCommit(t, filepath.Join(root, "omniview"), ".gitignore", "ignored\n")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "dirty"})
	checkout := filepath.Join(w.Root, "omniview")
	fixtureGit(t, checkout, "mv", "README", "renamed\nfile")
	for _, name := range []string{"ignored", "unknown", "renamed\nfile"} {
		require.NoError(t, os.WriteFile(filepath.Join(checkout, name), []byte("private bytes"), 0600))
	}
	_, err := m.Remove(ctx, "dirty", RemoveOptions{})
	var failure *devcontract.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "dirty_worktree", failure.Code)
	for _, class := range []string{"staged", "unstaged", "ignored", "untracked"} {
		require.Equal(t, 1, failure.Details[class])
	}
	require.ErrorContains(t, err, `renamed\nfile`)
	require.NotContains(t, failure.Message, "private bytes")
	require.FileExists(t, filepath.Join(checkout, "ignored"))
}

func TestUpdatePlanLocalChoiceAndFailedPlan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "omniview")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "local"})
	target := upstreamCommit(t, filepath.Join(root, "omniview"), "file", "next")
	plan, err := m.PlanUpdate(ctx, "local", UpdateOptions{})
	require.NoError(t, err)
	require.Equal(t, updateBlocked, plan.Result)
	choice := plan.Repositories[0].LocalPin
	require.NotNil(t, choice)
	require.Equal(t, target, choice.TargetSHA)
	require.Contains(t, choice.NextArgv, "omniview="+target)
	require.Equal(t, w.Manifest.Repositories[0].BaseCommit, fixtureGit(t, filepath.Join(w.Root, "omniview"), "rev-parse", "HEAD"))
	require.NoError(t, os.WriteFile(filepath.Join(w.Root, ".local", "links.json"), []byte("{"), 0600))
	plan, err = m.PlanUpdate(ctx, "local", UpdateOptions{})
	require.Error(t, err)
	require.Equal(t, updateBlocked, plan.Result)
}

func TestEditPreflightReportsAllDivergedBranches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "plugin-sdk")
	refs := map[string]string{}
	for _, id := range []string{"omniview", "plugin-sdk"} {
		source := filepath.Join(root, id)
		refs[id] = fixtureGit(t, source, "rev-parse", "HEAD")
		upstreamCommit(t, source, "next", "committed")
	}
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "cohort", Repositories: []string{"plugin-sdk"}})
	err := m.PreflightEdit(ctx, "cohort", EditOptions{Refs: refs})
	for _, repository := range w.Manifest.Repositories {
		require.ErrorContains(t, err, repository.ID)
		require.ErrorContains(t, err, repository.Branch)
		require.ErrorContains(t, err, repository.BaseCommit)
		require.ErrorContains(t, err, refs[repository.ID])
		require.Equal(t, repository.BaseCommit, fixtureGit(t, filepath.Join(w.Root, repository.Directory), "rev-parse", "HEAD"))
	}
}

func TestInterruptedOverlayUsesReceiptEvidence(t *testing.T) {
	t.Parallel()
	w, _ := linkInstallerFixture(t)
	links := compositionJournalFixture(t, w)
	var failure *devcontract.Error
	require.ErrorAs(t, interruptedOverlay(w, links), &failure)
	require.Equal(t, "applying", failure.Details["linkPhase"])
	require.Equal(t, workspaceRecoveryCommand(w, "ownership"), failure.Details["recoveryCommand"])
	m := &Manager{Root: filepath.Dir(filepath.Dir(w.Root))}
	intent := sourceUpdateIntent{WorkspaceID: w.Manifest.WorkspaceID, Root: w.Root, Plan: UpdatePlan{WorkspaceID: w.Manifest.WorkspaceID}, Phase: sourceUpdatePrepared}
	fixtureJSON(t, sourceUpdatePath(m, w), intent)
	require.ErrorAs(t, interruptedOverlay(w, links), &failure)
	require.Equal(t, workspaceRecoveryCommand(w, "recover"), failure.Details["recoveryCommand"])
	require.Contains(t, failure.Message, "stop and restart")
}

func TestCheckoutChangesDistinguishPublishedDeletionAndStaging(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "omniview")
	source := filepath.Join(root, "omniview")
	upstreamCommit(t, source, "package.json", `{"name":"fixture"}`)
	upstreamCommit(t, source, ".gitignore", "dist/*\n!dist/.gitkeep\n")
	require.NoError(t, os.Mkdir(filepath.Join(source, "dist"), 0700))
	upstreamCommit(t, source, "dist/.gitkeep", "")
	w := fixtureWorkspace(t, m, CreateOptions{Slug: "publication"})
	checkout := filepath.Join(w.Root, "omniview")
	stage, err := devoutputs.Prepare(ctx, w.ResolvedWorkspace, checkout, devoutputs.Distribution)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(stage.Directory, "index.js"), []byte("generated"), 0600))
	require.NoError(t, devoutputs.Publish(ctx, stage))
	before := checkoutStatuses(ctx, w)["omniview"]
	require.True(t, before.Dirty)
	require.Equal(t, 1, before.AttestedChanges)
	require.Zero(t, before.AuthoredOrUnknown)
	fixtureGit(t, checkout, "add", "-u", "dist")
	after := checkoutStatuses(ctx, w)["omniview"]
	require.True(t, after.Dirty)
	require.Zero(t, after.AttestedChanges)
	require.Equal(t, 1, after.AuthoredOrUnknown)
	require.NotEqual(t, before.SourceDigest, after.SourceDigest)
}
