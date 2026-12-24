package devworkspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

const journalComplete = "complete"

// Git creates the lock with the checkout. A replay before identity capture must
// find that exact nonce, not just a new checkout on a familiar branch.
type worktreeRestore struct {
	Repository string                 `json:"repository"`
	Nonce      string                 `json:"nonce"`
	Checkout   *generatedFileIdentity `json:"checkout,omitempty"`
	Admin      *generatedFileIdentity `json:"admin,omitempty"`
}

// RestoreWorktree is explicit, stopped-only and never invoked by launch or
// general recovery. It cannot recover uncommitted files from a lost checkout.
func (m *Manager) RestoreWorktree(ctx context.Context, name, id string) (Workspace, error) {
	if !safeID(id) {
		return Workspace{}, devcontract.Fail(sourceUsageExit, "invalid_repository", "--restore-worktree requires one selected repository ID")
	}
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return Workspace{}, err
	}
	release, err := withWorkspaceOperation(ctx, w)
	if err != nil {
		return Workspace{}, err
	}
	defer release()
	unlock, err := lockRoot(m.Root)
	if err != nil {
		return Workspace{}, err
	}
	defer unlock()
	j, err := loadJournal(w.Root)
	if err != nil {
		return Workspace{}, err
	}
	if !sameManifest(w.Manifest, j.Manifest) || (j.Phase != journalComplete && j.Phase != workspaceRestorePhase) || (j.Restore != nil && j.Restore.Repository != id) {
		return Workspace{}, devcontract.Fail(sourceConflictExit, "workspace_incomplete", "workspace changed or another operation is pending; resume the original operation first")
	}
	if err = checkManifest(w.Root, j); err != nil {
		return Workspace{}, err
	}
	stopUnlock, err := m.lockStopped(ctx, w.ResolvedWorkspace)
	if err != nil {
		return Workspace{}, err
	}
	defer stopUnlock()
	if err = m.captureProfileBinding(w.ResolvedWorkspace, j); err != nil {
		return Workspace{}, err
	}
	if err = RequireStopped(ctx, w.ResolvedWorkspace); err != nil {
		return Workspace{}, err
	}
	r := ownedUpdateResource(j.Resources, id)
	if r == nil || r.RefTarget != "" || r.GitDir == "" || filepath.Dir(r.GitDir) != filepath.Join(r.CommonDir, "worktrees") {
		return Workspace{}, devcontract.Fail(sourceConflictExit, "foreign_worktree", fmt.Sprintf("repository %q has no selected linked-worktree identity", id))
	}
	if err = m.restorePrerequisites(ctx, w, r); err != nil {
		return Workspace{}, err
	}
	if err = m.restoreCheckout(ctx, j, r); err != nil {
		return Workspace{}, err
	}
	return m.inspectRoot(w.Root)
}

func (m *Manager) restorePrerequisites(ctx context.Context, w Workspace, r *resource) error {
	registered, err := readRegistry(ctx, m.Root)
	if err != nil {
		return err
	}
	matched := false
	for _, repository := range w.Manifest.Repositories {
		if reflect.DeepEqual(repository, r.Repository) {
			matched = true
			break
		}
	}
	if !matched || !strings.HasPrefix(r.Repository.Branch, "feature/") || !strings.HasSuffix(r.Repository.Branch, "-"+w.Manifest.WorkspaceID[:8]) {
		return refuseRestore(r, "resource or owned branch differs from the selected workspace")
	}
	matched = false
	for _, s := range registered.Repositories {
		if s.ID == r.Repository.ID && s.CommonDir == r.CommonDir && s.Directory == r.Repository.Directory {
			if err = verifySource(ctx, s, r.Repository.BaseCommit); err != nil {
				return err
			}
			matched = true
			break
		}
	}
	if !matched {
		return refuseRestore(r, "registered source identity changed")
	}
	if pending, pendingErr := retainedOperation(w); pendingErr != nil || pending {
		return refuseRestore(r, "source or refresh recovery is pending or unreadable")
	}
	if _, err = os.Lstat(OwnershipMetadataPaths(w)["links"]); !os.IsNotExist(err) {
		return refuseRestore(r, "dependency overlays must be fully unlinked first")
	}
	// A checkout replacement must not invalidate a producer journal pinned to
	// the old directory. Never rebind the journal to a new inode.
	if _, err = devoutputs.ValidatedOwnedPaths(ctx, w.ResolvedWorkspace); err != nil {
		return err
	}
	return checkRestoreRefs(ctx, r)
}

func refuseRestore(r *resource, reason string) error {
	return devcontract.Fail(sourceConflictExit, "foreign_worktree", fmt.Sprintf("repository %q at %q: %s; preserve files and Git records for review; use a sibling workspace if ownership cannot be proven", r.Repository.ID, r.Path, reason))
}

func checkRestoreRefs(ctx context.Context, r *resource) error {
	tip, marker, err := inspectOwnedBranch(ctx, r)
	if err != nil {
		return err
	}
	if tip != r.Repository.BaseCommit || marker != tip {
		return refuseRestore(r, "branch or ownership marker differs from the recorded base")
	}
	return nil
}

func (m *Manager) restoreCheckout(ctx context.Context, j *journal, r *resource) error {
	for _, path := range []string{r.Path, r.GitDir} {
		if canonical, err := devcontract.CanonicalPath(path); err != nil || canonical != path {
			return refuseRestore(r, "checkout or administrative path was redirected")
		}
	}
	_, pathErr := os.Lstat(r.Path)
	if os.IsNotExist(pathErr) {
		if err := m.attachMissingCheckout(ctx, j, r); err != nil {
			return err
		}
	} else if pathErr != nil || j.Restore == nil {
		return refuseRestore(r, "destination exists or is inaccessible; never adopt a recreated checkout")
	}
	return finishWorktreeRestore(ctx, j, r)
}

func (m *Manager) attachMissingCheckout(ctx context.Context, j *journal, r *resource) error {
	if _, err := os.Lstat(r.GitDir); !os.IsNotExist(err) || j.Restore != nil && j.Restore.Admin != nil {
		return refuseRestore(r, "old Git registration remains or an interrupted restoration disappeared")
	}
	if err := checkRestoreRegistration(ctx, r, false); err != nil {
		return err
	}
	if j.Restore == nil {
		j.Phase = workspaceRestorePhase
		j.Restore = &worktreeRestore{Repository: r.Repository.ID, Nonce: uuid.NewString(), Checkout: nil, Admin: nil}
		if err := saveJournal(j.Root, j); err != nil {
			return err
		}
	}
	if err := checkRestoreRefs(ctx, r); err != nil {
		return err
	}
	if _, err := os.Lstat(r.Path); !os.IsNotExist(err) {
		return refuseRestore(r, "destination is no longer absent")
	}
	if _, err := git(ctx, r.CommonDir, "", "-c", "core.hooksPath="+os.DevNull, "worktree", "add", "--lock", "--reason", j.Restore.Nonce, "--", r.Path, r.Repository.Branch); err != nil {
		return reservationFailure(ctx, r, "worktree restore")
	}
	return m.durablePhase(workspaceRestorePhase, "attached")
}

func checkRestoreRegistration(ctx context.Context, r *resource, attached bool) error {
	listing, err := git(ctx, r.CommonDir, "", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	found := false
	for _, block := range strings.Split(listing, "\x00\x00") {
		var path, branch string
		for _, field := range strings.Split(block, "\x00") {
			if strings.HasPrefix(field, "worktree ") {
				path = strings.TrimPrefix(field, "worktree ")
			}
			if strings.HasPrefix(field, "branch ") {
				branch = strings.TrimPrefix(field, "branch ")
			}
		}
		ownsBranch := branch == "refs/heads/"+r.Repository.Branch
		if path == r.Path || ownsBranch {
			if !attached || found || path != r.Path || !ownsBranch {
				return refuseRestore(r, "branch or destination has an existing or ambiguous Git registration")
			}
			found = true
		}
	}
	if found != attached {
		return refuseRestore(r, "Git worktree registration is missing")
	}
	return checkDetachedReservations(ctx, r)
}

func finishWorktreeRestore(ctx context.Context, j *journal, r *resource) error {
	intent := j.Restore
	if intent.Admin == nil {
		admin, err := git(ctx, r.Path, "", "rev-parse", "--absolute-git-dir")
		if err != nil {
			return err
		}
		if filepath.Dir(admin) != filepath.Join(r.CommonDir, "worktrees") {
			return refuseRestore(r, "unexpected Git administration directory")
		}
		r.GitDir = admin
		// Never carry the vanished checkout's identity over to the new one.
		r.Attachment = &worktreeAttachment{Nonce: intent.Nonce, Checkout: "", Admin: ""}
	}
	if err := verifyWorktree(ctx, r, true); err != nil {
		return err
	}
	if err := checkRestoreRegistration(ctx, r, true); err != nil {
		return err
	}
	if err := checkRestoreRefs(ctx, r); err != nil {
		return err
	}
	if intent.Admin != nil {
		// An older interrupted restoration saved mount-local identities before
		// unlocking. Never replace that evidence with a fresh observation.
		if validatePublishedDirectory(r.Path, intent.Checkout) != nil || validatePublishedDirectory(r.GitDir, intent.Admin) != nil {
			return refuseRestore(r, "restored checkout or administrative identity changed")
		}
		r.Attachment = &worktreeAttachment{Nonce: intent.Nonce, Checkout: "", Admin: ""}
	}
	if err := r.Attachment.finish(ctx, r, intent.Admin != nil); err != nil {
		return err
	}
	j.Phase, j.Restore = journalComplete, nil
	return saveJournal(j.Root, j)
}
