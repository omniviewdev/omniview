package devoutputs

import (
	"context"
	"os"
	"path/filepath"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// AttestedChanges reports only individual changed leaves matching the recorded
// publication, including explicit tombstones. Never use it to authorize writes:
// siblings and unrequested paths have not been checked.
func AttestedChanges(ctx context.Context, w devcontract.ResolvedWorkspace, changes map[string]bool) (map[string]bool, error) {
	s, err := newScope(w)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(s.path); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	matched := make(map[string]bool)
	err = locked(ctx, s, func(j *journal) error {
		if j.Restoring {
			return nil
		}
		var reader snapshotReader
		reader.source.ctx = ctx
		for _, entry := range j.Entries {
			if entry.Pending != nil || entry.Cleanup != nil || entry.Preservation != nil || len(entry.Live) != 0 {
				continue
			}
			for path, deleted := range changes {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !contains(entry.Spec.Target, path) {
					continue
				}
				relative, err := filepath.Rel(entry.Spec.Target, path)
				if err != nil {
					continue
				}
				want, ok := entry.Expected[relative]
				if !ok || (want.Kind == "absent") != deleted {
					continue
				}
				if _, err := cleanPath(path); err != nil {
					continue
				}
				info, err := observeSnapshotPath(path)
				if deleted && os.IsNotExist(err) {
					matched[path] = true
				} else if err == nil && info.Mode().IsRegular() && want.Kind == "file" {
					if actual, err := reader.item(path, info, false); err == nil && actual == want {
						matched[path] = true
					}
				}
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	return matched, nil
}
