package devworkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func refValue(ctx context.Context, common, ref string) string {
	out, _ := git(ctx, common, "", "rev-parse", "--verify", "--end-of-options", ref)
	return out
}

// preflightWorktreeAddition checks an absent/newly reselected resource without
// reserving refs or attaching a checkout. Rename uses it before output cleanup.
func preflightWorktreeAddition(ctx context.Context, root string, r *resource) error {
	path, err := devcontract.CanonicalPath(r.Path)
	if err != nil {
		return err
	}
	if path != r.Path || !inside(root, path) {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "owned worktree path was redirected")
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree destination already exists before source selection")
	}
	marker := refValue(ctx, r.CommonDir, r.Marker)
	branch := "refs/heads/" + r.Repository.Branch
	tip := refValue(ctx, r.CommonDir, branch)
	if err = ctx.Err(); err != nil {
		return err
	}
	if marker == "" {
		return refConflict(ctx, r)
	}
	if marker != r.Repository.BaseCommit || tip == "" || (tip != r.Repository.BaseCommit && !r.Removed) {
		return devcontract.Fail(sourceConflictExit, ownershipChangedCode, "reserved feature branch or ownership marker changed")
	}
	attached, err := branchAttachments(ctx, r)
	if err != nil {
		return err
	}
	if attached != 0 {
		return devcontract.Fail(sourceConflictExit, "occupied_branch", "owned branch is attached to a foreign worktree")
	}
	return nil
}

func prepareAttachment(root string, j *journal, r *resource) error {
	r.GitDir = ""
	r.Attachment = &worktreeAttachment{Nonce: uuid.NewString(), Checkout: "", Admin: ""}
	return saveJournal(root, j)
}

func (m *Manager) addWorktree(ctx context.Context, root string, j *journal, r *resource) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := devcontract.CanonicalPath(r.Path)
	if err != nil {
		return err
	}
	if path != r.Path || !inside(root, path) {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "owned worktree path was redirected")
	}
	marker := refValue(ctx, r.CommonDir, r.Marker)
	branchRef := "refs/heads/" + r.Repository.Branch
	if marker == "" {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree destination already exists without ownership")
		}
		// Persist the nonce before reserving either ref. If interrupted between
		// reservation and add, a checkout created elsewhere is not ours.
		if r.Attachment == nil || r.GitDir != "" {
			if err = prepareAttachment(root, j, r); err != nil {
				return err
			}
		}
		// Atomic create-if-absent of both refs distinguishes our interrupted
		// creation from an identically named user branch, even at the same commit.
		transaction := fmt.Sprintf("start\ncreate %s %s\ncreate %s %s\nprepare\ncommit\n", branchRef, r.Repository.BaseCommit, r.Marker, r.Repository.BaseCommit)
		if _, err = git(ctx, r.CommonDir, transaction, "update-ref", "--no-deref", "--stdin"); err != nil {
			if conflict, ok := errors.AsType[*devcontract.Error](refConflict(ctx, r)); ok && conflict.Code == "occupied_branch" {
				return conflict
			}
			return reservationFailure(ctx, r, "atomic ref reservation")
		}
		marker = r.Repository.BaseCommit
	}
	tip := refValue(ctx, r.CommonDir, branchRef)
	if marker != r.Repository.BaseCommit || tip == "" || (tip != r.Repository.BaseCommit && !r.Removed) {
		return devcontract.Fail(sourceConflictExit, ownershipChangedCode, "reserved feature branch or ownership marker changed")
	}
	if _, err = os.Lstat(path); os.IsNotExist(err) {
		if r.Attachment == nil || r.GitDir != "" {
			if err = prepareAttachment(root, j, r); err != nil {
				return err
			}
		}
		if _, err = git(ctx, r.CommonDir, "", "-c", "core.hooksPath="+os.DevNull, "worktree", "add", "--lock", "--reason", r.Attachment.Nonce, "--", path, r.Repository.Branch); err != nil {
			return reservationFailure(ctx, r, "worktree add")
		}
	} else if err != nil {
		return err
	} else if r.Removed && r.GitDir != "" {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "removed worktree destination became occupied before reselection")
	}
	if err = verifyWorktree(ctx, r, false); err != nil {
		return err
	}
	r.GitDir, err = git(ctx, path, "", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	r.GitDir, err = devcontract.CanonicalPath(r.GitDir)
	if err != nil {
		return err
	}
	if a := r.Attachment; a != nil {
		if err = a.finish(ctx, r, false); err != nil {
			return err
		}
	}
	r.Removed = false
	return saveJournal(root, j)
}

func verifyWorktree(ctx context.Context, r *resource, clean bool) error {
	err := checkWorktree(ctx, r, clean)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failure, ok := errors.AsType[*devcontract.Error](err); ok && (failure.Code == "foreign_worktree" || failure.Code == ownershipChangedCode) {
		failure.Message = fmt.Sprintf("repository %q at %q: %s; preserve checkout and Git administrative records for review; missing files may include uncommitted changes; create a sibling workspace if identity cannot be proven", r.Repository.ID, r.Path, failure.Message)
		if _, pathErr := os.Lstat(r.Path); os.IsNotExist(pathErr) && r.GitDir != "" {
			if _, adminErr := os.Lstat(r.GitDir); os.IsNotExist(adminErr) {
				argv := []string{recoveryExecutable, recoverySubcommand, "resume", workspaceArg, filepath.Join(filepath.Dir(r.Path), "workspace.json"), "--restore-worktree", r.Repository.ID}
				command := shellCommand(argv)
				failure.Message += "; if stopped and unlinked, restore only the recorded commit with " + command
				failure.Details = map[string]any{diagnosticRepository: r.Repository.ID, diagnosticPath: r.Path, recoveryCommandDetail: command}
			}
		}
	}
	return err
}

func worktreeIdentity(ctx context.Context, path string) (string, string, string, error) {
	// Ask one Git process for one worktree identity snapshot. Do not cache it
	// between operations: every caller must still observe current ownership.
	identity, err := git(ctx, path, "", "rev-parse", "--path-format=absolute", "--git-common-dir", "--absolute-git-dir", "--symbolic-full-name", "HEAD")
	if err != nil {
		return "", "", "", devcontract.Fail(sourceConflictExit, "foreign_worktree", "owned worktree is missing or no longer a Git checkout")
	}
	common, rest, ok := strings.Cut(identity, "\n")
	gitDir, branch, complete := strings.Cut(rest, "\n")
	if !ok || !complete || strings.Contains(branch, "\n") {
		// Git frames these fields with newlines. Preserve support for paths
		// containing newlines by querying ambiguous responses individually.
		common, err = git(ctx, path, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return "", "", "", devcontract.Fail(sourceConflictExit, "foreign_worktree", "owned worktree is missing or no longer a Git checkout")
		}
		gitDir, err = git(ctx, path, "", "rev-parse", "--absolute-git-dir")
		if err != nil {
			return "", "", "", err
		}
		branch, err = git(ctx, path, "", "symbolic-ref", "--quiet", "HEAD")
		if err != nil {
			return "", "", "", devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree is no longer on its owned branch")
		}
	}
	return common, gitDir, branch, nil
}

func checkWorktree(ctx context.Context, r *resource, clean bool) error {
	path, err := devcontract.CanonicalPath(r.Path)
	if err != nil {
		return err
	}
	if path != r.Path {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree path resolves through a symlink")
	}
	common, gitDir, branch, err := worktreeIdentity(ctx, path)
	if err != nil {
		return err
	}
	common, err = devcontract.CanonicalPath(common)
	if err != nil {
		return err
	}
	if common != r.CommonDir {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree now belongs to another Git repository")
	}
	gitDir, err = devcontract.CanonicalPath(gitDir)
	if err != nil {
		return err
	}
	if r.GitDir != "" && gitDir != r.GitDir {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree administrative identity changed")
	}
	if gitDir == common || !inside(filepath.Join(common, "worktrees"), gitDir) {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "resource is not a linked worktree")
	}
	if a := r.Attachment; a != nil {
		if err = a.verify(path, gitDir); err != nil {
			return err
		}
	}
	if branch != "refs/heads/"+r.Repository.Branch {
		return devcontract.Fail(sourceConflictExit, "foreign_worktree", "worktree is no longer on its owned branch")
	}
	marker := refValue(ctx, common, r.Marker)
	if marker != r.Repository.BaseCommit {
		return devcontract.Fail(sourceConflictExit, ownershipChangedCode, "Git ownership marker does not match the journal")
	}
	if clean {
		status, statusErr := git(ctx, path, "", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching")
		if statusErr != nil {
			return statusErr
		}
		if status != "" {
			return dirtyWorktree(r, status)
		}
	}
	return nil
}

func (m *Manager) updateRef(ctx context.Context, root string, j *journal, r *resource, desired devcontract.Repository) error {
	return m.updateRefChecked(ctx, root, j, r, desired, true)
}

// updateRefChecked permits the source transaction to retain separately validated
// generated outputs while preserving all branch and marker protections.
func (m *Manager) updateRefChecked(
	ctx context.Context, root string, j *journal, r *resource, desired devcontract.Repository, clean bool,
) error {
	head := refValue(ctx, r.CommonDir, "refs/heads/"+r.Repository.Branch)
	marker := refValue(ctx, r.CommonDir, r.Marker)
	probe := *r
	if r.RefTarget == desired.BaseCommit && head == desired.BaseCommit && marker == desired.BaseCommit {
		probe.Repository.BaseCommit = desired.BaseCommit
	}
	if err := verifyWorktree(ctx, &probe, clean); err != nil {
		return err
	}
	if head != r.Repository.BaseCommit && !(r.RefTarget == desired.BaseCommit && head == desired.BaseCommit) {
		return historyBlocker(r, desired, head, userCommitsCode)
	}
	if head != desired.BaseCommit {
		if _, err := git(ctx, r.CommonDir, "", "merge-base", "--is-ancestor", r.Repository.BaseCommit, desired.BaseCommit); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return historyBlocker(r, desired, head, "non_fast_forward")
		}
	}
	if r.RefTarget == "" {
		r.RefTarget = desired.BaseCommit
		if err := saveJournal(root, j); err != nil {
			return err
		}
	}
	if head != desired.BaseCommit {
		// Fast-forward only: never reset, force-checkout or rewrite a user branch.
		if _, err := git(ctx, r.Path, "", "-c", "core.hooksPath="+os.DevNull, "merge", "--ff-only", "--no-edit", desired.BaseCommit); err != nil {
			return err
		}
	}
	if marker != desired.BaseCommit {
		if _, err := git(ctx, r.CommonDir, "", "update-ref", r.Marker, desired.BaseCommit, r.Repository.BaseCommit); err != nil {
			return err
		}
	}
	r.Repository = desired
	r.RefTarget = ""
	return saveJournal(root, j)
}

func removeWorktree(ctx context.Context, r *resource) error {
	if _, err := os.Lstat(r.Path); os.IsNotExist(err) {
		// A crash after Git removal is safe to resume only if the original admin
		// directory disappeared too. A manually moved worktree is not ours to prune.
		if r.GitDir != "" {
			if _, e := os.Stat(r.GitDir); !os.IsNotExist(e) {
				return devcontract.Fail(sourceConflictExit, "foreign_worktree", fmt.Sprintf("repository %q at %q: owned worktree was moved or its Git registration remains at %q; preserve administrative records and inspect before removal", r.Repository.ID, r.Path, r.GitDir))
			}
		}
		return nil
	} else if err != nil {
		return err
	}
	if err := verifyWorktree(ctx, r, true); err != nil {
		return err
	}
	// Rollback can reach an interrupted add before its first identity save.
	if a := r.Attachment; a != nil && a.Admin == "" {
		admin, err := git(ctx, r.Path, "", "rev-parse", "--absolute-git-dir")
		if err != nil {
			return err
		}
		r.GitDir = admin
		if err = a.finish(ctx, r, false); err != nil {
			return err
		}
	}
	_, err := git(ctx, r.CommonDir, "", "worktree", "remove", "--", r.Path)
	return err
}

func deleteOwnedBranch(ctx context.Context, r *resource) error {
	branch := "refs/heads/" + r.Repository.Branch
	tip, marker, err := inspectOwnedBranch(ctx, r)
	if err != nil {
		return err
	}
	if marker == "" && tip == "" {
		return nil
	}
	if marker != r.Repository.BaseCommit || tip != r.Repository.BaseCommit {
		return branchRetentionError(r, tip)
	}
	// Refuse deletion if a user attached the retained branch to another worktree.
	attached, err := branchAttachments(ctx, r)
	if err != nil {
		return err
	}
	if attached != 0 {
		return devcontract.Fail(sourceConflictExit, "occupied_branch", "owned branch remains checked out in another worktree")
	}
	transaction := fmt.Sprintf("start\ndelete %s %s\ndelete %s %s\nprepare\ncommit\n", branch, tip, r.Marker, marker)
	_, err = git(ctx, r.CommonDir, transaction, "update-ref", "--no-deref", "--stdin")
	return err
}
