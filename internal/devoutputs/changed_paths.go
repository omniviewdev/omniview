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
	s, scopeErr := newScope(w)
	if scopeErr != nil {
		return nil, scopeErr
	}
	if _, scopeErr = os.Lstat(s.path); os.IsNotExist(scopeErr) {
		return map[string]bool{}, nil
	} else if scopeErr != nil {
		return nil, scopeErr
	}
	matched := make(map[string]bool)
	lockErr := locked(ctx, s, func(j *journal) error {
		return matchChanges(ctx, j, changes, matched)
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return matched, nil
}

func (reader *snapshotReader) matchesChange(entry *outputEntry, path string, deleted bool) bool {
	if !contains(entry.Spec.Target, path) {
		return false
	}
	relative, err := filepath.Rel(entry.Spec.Target, path)
	if err != nil {
		return false
	}
	want, ok := entry.Expected[relative]
	if !ok || (want.Kind == absentKind) != deleted {
		return false
	}
	if _, err = cleanPath(path); err != nil {
		return false
	}
	info, err := observeSnapshotPath(path)
	if deleted {
		return os.IsNotExist(err)
	}
	if err != nil || !info.Mode().IsRegular() || want.Kind != fileKindName {
		return false
	}
	actual, err := reader.item(path, info, false)
	return err == nil && actual == want
}

func matchChanges(ctx context.Context, j *journal, changes, matched map[string]bool) error {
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
			if reader.matchesChange(entry, path, deleted) {
				matched[path] = true
			}
		}
	}
	return ctx.Err()
}
