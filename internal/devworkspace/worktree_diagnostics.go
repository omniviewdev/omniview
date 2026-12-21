package devworkspace

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func historyBlocker(r *resource, target devcontract.Repository, head, code string) *devcontract.Error {
	failure := devcontract.Fail(4, "non_fast_forward", "cannot prove a fast-forward: target must contain the recorded base commit")
	if code == "user_commits" {
		failure = devcontract.Fail(4, "user_commits", "source ref edit would replace user commits or the branch tip is unreadable")
	}
	failure.Message = fmt.Sprintf("repository %q branch %q recorded %s current %q target %s (ref %q): %s; create a sibling workspace at the desired refs or review integration preserving branch ancestry", r.Repository.ID, r.Repository.Branch, r.Repository.BaseCommit, head, target.BaseCommit, target.BaseRef, failure.Message)
	failure.Details = map[string]any{"repository": r.Repository.ID, "branch": r.Repository.Branch, "recorded": r.Repository.BaseCommit, "current": head, "target": target.BaseCommit, "ref": target.BaseRef}
	return failure
}

func branchRetentionError(r *resource, tip string) error {
	return devcontract.Fail(4, "user_commits", fmt.Sprintf("repository %q: branch deletion cannot discard changed branches or user commits; review refs/heads/%s (tip %q, recorded %s) and marker %s; for a new removal omit --delete-branches to retain branches", r.Repository.ID, r.Repository.Branch, tip, r.Repository.BaseCommit, r.Marker))
}

// Do not interpret a failed ref read as proof that deletion already completed.
func inspectOwnedBranch(ctx context.Context, r *resource) (tip, marker string, err error) {
	branch := "refs/heads/" + r.Repository.Branch
	refs, err := git(ctx, r.CommonDir, "", "for-each-ref", "--format=%(refname) %(objectname) %(symref)", "--", branch, r.Marker)
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(refs, "\n") {
		name, rest, _ := strings.Cut(line, " ")
		if name != branch && name != r.Marker {
			continue
		}
		value, symbolic, _ := strings.Cut(rest, " ")
		if symbolic != "" || !IsPinnedRef(value) {
			return "", "", devcontract.Fail(4, "ownership_changed", "cannot verify a direct owned ref: "+name)
		}
		if name == branch {
			tip = value
		} else {
			marker = value
		}
	}
	return tip, marker, ctx.Err()
}

func refConflict(ctx context.Context, r *resource) error {
	refs, err := git(ctx, r.CommonDir, "", "for-each-ref", "--format=%(refname)")
	if err != nil {
		return err
	}
	for _, existing := range strings.Split(refs, "\n") {
		for _, planned := range []string{"refs/heads/" + r.Repository.Branch, r.Marker} {
			if existing == planned || strings.HasPrefix(existing, planned+"/") || strings.HasPrefix(planned, existing+"/") {
				return devcontract.Fail(4, "occupied_branch", fmt.Sprintf("repository %q branch %q in %q: source ref namespace conflicts with existing Git ref %q; no existing branch was attached", r.Repository.ID, r.Repository.Branch, r.CommonDir, existing))
			}
		}
	}
	return ctx.Err()
}

func reservationFailure(ctx context.Context, r *resource, stage string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return devcontract.Fail(5, "worktree_reservation_failed", fmt.Sprintf("repository %q branch %q in %q: Git %s failed; source requires writable refs and worktree administration directories; check access, locks and space or use a writable private clone", r.Repository.ID, r.Repository.Branch, r.CommonDir, stage))
}

func dirtyWorktree(r *resource, status string) error {
	const maxExamples = 5
	const maxBytes = 160
	var staged, unstaged, ignored, untracked int
	var examples []string
	truncated := false
	for status != "" {
		record, rest, ok := strings.Cut(status, "\x00")
		if !ok || record == "" {
			return devcontract.Fail(4, "git_state_unreadable", "incomplete removal status")
		}
		status = rest
		path, xy, err := parseGitStatusRecord(record)
		if err != nil {
			return err
		}
		switch record[0] {
		case '?':
			untracked++
		case '!':
			ignored++
		default:
			if xy[0] != '.' {
				staged++
			}
			if xy[1] != '.' {
				unstaged++
			}
		}
		if record[0] == '2' {
			var original string
			original, status, ok = strings.Cut(status, "\x00")
			if !ok || original == "" {
				return devcontract.Fail(4, "git_state_unreadable", "incomplete rename status")
			}
			path = original + " -> " + path
		}
		if len(examples) >= maxExamples {
			truncated = true
			continue
		}
		if len(path) > maxBytes {
			path = path[:maxBytes]
			truncated = true
		}
		examples = append(examples, strconv.Quote(path))
	}
	failure := devcontract.Fail(4, "dirty_worktree", fmt.Sprintf("repository %q at %q contains changes: staged=%d unstaged=%d untracked=%d ignored=%d; examples (truncated=%t): %s; preserve changes before removal; no forced cleanup is allowed", r.Repository.ID, r.Path, staged, unstaged, untracked, ignored, truncated, strings.Join(examples, ", ")))
	failure.Details = map[string]any{"repository": r.Repository.ID, "path": r.Path, "staged": staged, "unstaged": unstaged, "untracked": untracked, "ignored": ignored, "examples": examples, "truncated": truncated}
	return failure
}
