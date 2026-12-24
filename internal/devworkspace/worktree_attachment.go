package devworkspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

// Older journals have only the Git path, branch and ref marker. Keep their
// original checks, but never backfill an identity from an existing checkout.
// A fresh Git attachment is required to acquire stronger ownership evidence.
type worktreeAttachment struct {
	Nonce    string `json:"nonce"`
	Checkout string `json:"checkout,omitempty"`
	Admin    string `json:"admin,omitempty"`
}

func attachmentMismatch() error {
	return devcontract.Fail(sourceConflictExit, "foreign_worktree", "checkout or Git administrative identity changed")
}

func (a worktreeAttachment) observe(path, admin string) (worktreeAttachment, error) {
	checkoutID, err := devoutputs.PreservationParentIdentity(path)
	if err != nil {
		return a, err
	}
	adminID, err := devoutputs.PreservationParentIdentity(admin)
	if err != nil {
		return a, err
	}
	return worktreeAttachment{Nonce: a.Nonce, Checkout: checkoutID, Admin: adminID}, nil
}

// The admin receipt survives unlock but not Git removal. It distinguishes a
// replacement even when the filesystem recycles both directory inode numbers.
func (a worktreeAttachment) receipt(admin string) string {
	return filepath.Join(admin, "omniview-dev-"+a.Nonce+".json")
}

func (a worktreeAttachment) locked(admin string) (bool, error) {
	path := filepath.Join(admin, "locked")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return false, attachmentMismatch()
	}
	reason, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(reason)) != a.Nonce {
		return false, attachmentMismatch()
	}
	return true, nil
}

func (a worktreeAttachment) verify(path, admin string) error {
	file := a.receipt(admin)
	info, err := os.Lstat(file)
	if os.IsNotExist(err) && a.Admin == "" {
		if locked, lockErr := a.locked(admin); lockErr == nil && locked {
			return nil
		}
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return attachmentMismatch()
	}
	observed, err := a.observe(path, admin)
	if err != nil || a.Admin != "" && observed != a {
		return attachmentMismatch()
	}
	data, err := os.ReadFile(file)
	var recorded worktreeAttachment
	if err != nil || json.Unmarshal(data, &recorded) != nil || observed != recorded {
		return attachmentMismatch()
	}
	return nil
}

// Publish both identities before unlocking. Replay after unlock requires the
// same receipt; a new checkout at the old path cannot acquire a new receipt.
func (a *worktreeAttachment) finish(ctx context.Context, r *resource, legacyRestore bool) error {
	locked, err := a.locked(r.GitDir)
	if err != nil {
		return err
	}
	observed, err := a.observe(r.Path, r.GitDir)
	if err != nil {
		return err
	}
	file := a.receipt(r.GitDir)
	if _, err = os.Lstat(file); os.IsNotExist(err) && (locked || legacyRestore) {
		if err = atomicOwnedJSON(file, observed, a.Nonce); err != nil {
			return err
		}
	}
	if err = observed.verify(r.Path, r.GitDir); err != nil {
		return err
	}
	if locked {
		if _, err = git(ctx, r.CommonDir, "", "worktree", "unlock", "--", r.Path); err != nil {
			return err
		}
	}
	*a = observed
	return nil
}
