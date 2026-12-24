package devoutputs

import (
	"context"
	"fmt"
	"os"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// PreservationParentIdentity returns the opaque directory identity used in
// output preservation receipts. It does not grant authority to move files.
func PreservationParentIdentity(path string) (string, error) {
	return directoryIdentity(path)
}

// ValidateJournalIdentity checks output authority before recording teardown
// intent. It never creates metadata or upgrades the on-disk journal. Writers
// repeat these checks under the output lock before mutating anything.
func ValidateJournalIdentity(ctx context.Context, w devcontract.ResolvedWorkspace) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := newScope(w)
	if err != nil {
		return err
	}
	if err = devsession.ValidatePrivateDirectory(s.directory); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer observeVolumes()()
	_, err = readJournal(s)
	return err
}

func identityMismatch(s scope, path, recorded, observed string) error {
	return fmt.Errorf("repository output directory identity changed: journal %q, path %q, recorded %q, observed %q; keep the journal and outputs intact; reopen the original workspace on its original volume or create a fresh workspace", s.path, path, recorded, observed)
}

func verifyScopeIdentities(s scope) error {
	root, rootErr := directoryIdentity(s.workspace.Root)
	if rootErr != nil {
		return rootErr
	}
	if root != s.rootIdentity {
		return identityMismatch(s, s.workspace.Root, s.rootIdentity, root)
	}
	for id, path := range s.repos {
		actual, err := directoryIdentity(path)
		if os.IsNotExist(err) {
			actual = absentKind
		} else if err != nil {
			return err
		}
		if actual != s.identities[id] {
			return identityMismatch(s, path, s.identities[id], actual)
		}
	}
	return nil
}
