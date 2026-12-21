package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func branchAttachments(ctx context.Context, r *resource) (int, error) {
	list, err := git(ctx, r.CommonDir, "", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return 0, err
	}
	if err = checkDetachedReservations(ctx, r); err != nil {
		return 0, err
	}
	return strings.Count(list, "\x00branch refs/heads/"+r.Repository.Branch+"\x00"), nil
}

// Porcelain lists detached HEADs without naming branches reserved by a
// rebase or bisect. Check per-worktree state, including the main checkout.
func checkDetachedReservations(ctx context.Context, r *resource) error {
	if err := checkAdminReservation(ctx, r, r.CommonDir); err != nil {
		return err
	}
	dir := filepath.Join(r.CommonDir, "worktrees")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err = checkAdminReservation(ctx, r, filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkAdminReservation(ctx context.Context, r *resource, admin string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, name := range []string{"rebase-merge/head-name", "rebase-apply/head-name", "rebase-merge/update-refs", "BISECT_START"} {
		data, err := os.ReadFile(filepath.Join(admin, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(data)) {
			ref := strings.TrimSpace(line)
			if ref == "refs/heads/"+r.Repository.Branch || name == "BISECT_START" && ref == r.Repository.Branch {
				return devcontract.Fail(sourceConflictExit, "occupied_branch", "refs/heads/"+r.Repository.Branch+" is reserved by an ongoing Git rebase or bisect; finish that operation first")
			}
		}
	}
	return nil
}
