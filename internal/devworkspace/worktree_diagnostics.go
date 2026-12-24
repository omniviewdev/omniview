package devworkspace

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	currentHeadKey       = "current"
	userCommitsCode      = "user_commits"
	ownershipChangedCode = "ownership_changed"
)

func historyBlocker(r *resource, target devcontract.Repository, head, code string) *devcontract.Error {
	failure := devcontract.Fail(sourceConflictExit, "non_fast_forward", "cannot prove a fast-forward: target must contain the recorded base commit")
	if code == userCommitsCode {
		failure = devcontract.Fail(sourceConflictExit, userCommitsCode, "source ref edit would replace user commits or the branch tip is unreadable")
	}
	failure.Message = fmt.Sprintf("repository %q branch %q recorded %s current %q target %s (ref %q): %s; create a sibling workspace at the desired refs or review integration preserving branch ancestry", r.Repository.ID, r.Repository.Branch, r.Repository.BaseCommit, head, target.BaseCommit, target.BaseRef, failure.Message)
	failure.Details = map[string]any{diagnosticRepository: r.Repository.ID, "branch": r.Repository.Branch, "recorded": r.Repository.BaseCommit, currentHeadKey: head, "target": target.BaseCommit, "ref": target.BaseRef}
	return failure
}

func branchRetentionError(r *resource, tip string) error {
	return devcontract.Fail(sourceConflictExit, userCommitsCode, fmt.Sprintf("repository %q: branch deletion cannot discard changed branches or user commits; review refs/heads/%s (tip %q, recorded %s) and marker %s; for a new removal omit --delete-branches to retain branches", r.Repository.ID, r.Repository.Branch, tip, r.Repository.BaseCommit, r.Marker))
}

// Do not interpret a failed ref read as proof that deletion already completed.
func inspectOwnedBranch(ctx context.Context, r *resource) (string, string, error) {
	var tip, marker string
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
			return "", "", devcontract.Fail(sourceConflictExit, ownershipChangedCode, "cannot verify a direct owned ref: "+name)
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
				return devcontract.Fail(sourceConflictExit, "occupied_branch", fmt.Sprintf("repository %q branch %q in %q: source ref namespace conflicts with existing Git ref %q; no existing branch was attached", r.Repository.ID, r.Repository.Branch, r.CommonDir, existing))
			}
		}
	}
	return ctx.Err()
}

func reservationFailure(ctx context.Context, r *resource, stage string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return devcontract.Fail(sourceFailureExit, "worktree_reservation_failed", fmt.Sprintf("repository %q branch %q in %q: Git %s failed; source requires writable refs and worktree administration directories; check access, locks and space or use a writable private clone", r.Repository.ID, r.Repository.Branch, r.CommonDir, stage))
}

type worktreeCounts struct{ staged, unstaged, ignored, untracked int }

func (c *worktreeCounts) add(kind byte, xy string) {
	switch kind {
	case '?':
		c.untracked++
	case '!':
		c.ignored++
	default:
		if xy[0] != '.' {
			c.staged++
		}
		if xy[1] != '.' {
			c.unstaged++
		}
	}
}

func dirtyWorktree(r *resource, status string) error {
	const maxExamples = 5
	const maxBytes = 160
	var counts worktreeCounts
	var examples []string
	truncated := false
	for status != "" {
		record, rest, ok := strings.Cut(status, "\x00")
		if !ok || record == "" {
			return devcontract.Fail(sourceConflictExit, "git_state_unreadable", "incomplete removal status")
		}
		status = rest
		path, xy, err := parseGitStatusRecord(record)
		if err != nil {
			return err
		}
		counts.add(record[0], xy)
		if record[0] == '2' {
			var original string
			original, status, ok = strings.Cut(status, "\x00")
			if !ok || original == "" {
				return devcontract.Fail(sourceConflictExit, "git_state_unreadable", "incomplete rename status")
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
	failure := devcontract.Fail(sourceConflictExit, "dirty_worktree", fmt.Sprintf("repository %q at %q contains changes: staged=%d unstaged=%d untracked=%d ignored=%d; examples (truncated=%t): %s; preserve changes before removal; no forced cleanup is allowed", r.Repository.ID, r.Path, counts.staged, counts.unstaged, counts.untracked, counts.ignored, truncated, strings.Join(examples, ", ")))
	failure.Details = map[string]any{diagnosticRepository: r.Repository.ID, diagnosticPath: r.Path, "staged": counts.staged, "unstaged": counts.unstaged, "untracked": counts.untracked, "ignored": counts.ignored, "examples": examples, "truncated": truncated}
	return failure
}
