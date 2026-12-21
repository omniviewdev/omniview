package devworkspace

import (
	"context"
	"path/filepath"

	"github.com/omniviewdev/omniview/internal/devoutputs"
)

// Only unstaged leaf changes are candidates. Staging, renames and conflicts
// always remain authored or unknown, even if the bytes match a publication.
type checkoutChanges struct {
	repositories map[string]string
	deleted      map[string]bool
}

func (c *checkoutChanges) add(path, id string, deleted bool) {
	if c.repositories == nil {
		c.repositories = make(map[string]string)
		c.deleted = make(map[string]bool)
	}
	c.repositories[path], c.deleted[path] = id, deleted
}

func (c checkoutChanges) classify(ctx context.Context, w Workspace, result map[string]CheckoutStatus) {
	if len(c.repositories) == 0 {
		return
	}
	// Unavailable or interrupted receipts prove nothing. Never let an
	// observation grant cleanup rights or weaken the raw Git digest.
	if links, err := loadLinkJournal(w); err == nil && links.Phase == linkPhaseLinked {
		for _, file := range links.Files {
			path := filepath.Join(w.Root, file.Path)
			id, changed := c.repositories[path]
			if !changed || file.Pending || ctx.Err() != nil {
				continue
			}
			current, snapshotErr := snapshotLinkFile(w.Root, path)
			if snapshotErr == nil && current.OriginalHash == file.AppliedHash && current.OriginalExists != c.deleted[path] && (!current.OriginalExists || current.Mode == file.Mode) {
				countAttested(result, id)
				delete(c.deleted, path)
			}
		}
	}
	if len(c.deleted) == 0 || ctx.Err() != nil {
		return
	}
	matched, err := devoutputs.AttestedChanges(ctx, w.ResolvedWorkspace, c.deleted)
	if err == nil {
		for path := range matched {
			countAttested(result, c.repositories[path])
		}
	}
}

func countAttested(result map[string]CheckoutStatus, id string) {
	state := result[id]
	if state.Error == "" {
		state.AuthoredOrUnknown--
		state.AttestedChanges++
		result[id] = state
	}
}

func sameCheckout(a, b CheckoutStatus) bool {
	a.AttestedChanges, b.AttestedChanges = 0, 0
	a.AuthoredOrUnknown, b.AuthoredOrUnknown = 0, 0
	return a == b
}
