package devworkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

// ProtocolEvidence reuses acceptance proof, not an attestation of installed
// dependencies. Link and build gates still check current source inputs.
func (m *Manager) ProtocolEvidence(ctx context.Context, name string) (LinkProtocolEvidence, error) {
	j, err := m.provenLinkJournal(ctx, name)
	if err != nil {
		return LinkProtocolEvidence{}, err
	}
	return j.Evidence, nil
}

func (m *Manager) provenLinkJournal(ctx context.Context, name string) (*linkJournal, error) {
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	j, err := loadLinkJournal(w)
	if err != nil {
		return nil, err
	}
	if err = j.Evidence.validateRoots(j.Plan.Roots); err != nil {
		return nil, err
	}
	return j, nil
}

// RecoverLinks preserves changed bytes before retiring the old graph. Unknown
// installer bytes are never adopted as a successful installation.
func (m *Manager) RecoverLinks(ctx context.Context, name string) (LinkReport, error) {
	w, unlock, err := m.linkWorkspace(ctx, name)
	if err != nil {
		return LinkReport{}, err
	}
	defer unlock()
	j, err := loadLinkJournal(w)
	if os.IsNotExist(err) {
		return LinkReport{WorkspaceID: w.Manifest.WorkspaceID, Phase: "unlinked"}, nil
	}
	if err != nil {
		return LinkReport{}, err
	}
	if err = devoutputs.ValidateJournalIdentity(ctx, w.ResolvedWorkspace); err != nil {
		return LinkReport{}, err
	}
	backupRoot := filepath.Join(m.Root, ".omniview-dev", "recovery", w.Manifest.WorkspaceID)
	canonical, err := devcontract.CanonicalPath(backupRoot)
	if err != nil {
		return LinkReport{}, err
	}
	if canonical != backupRoot {
		return LinkReport{}, devcontract.Fail(4, "foreign_recovery", "recovery directory cannot be redirected")
	}
	var conflicts []string
	var receipts []string
	observed := make([]string, len(j.Files))
	for i := range j.Files {
		if err = ctx.Err(); err != nil {
			return LinkReport{}, err
		}
		e := &j.Files[i]
		current, snapshotErr := snapshotLinkFile(w.Root, filepath.Join(w.Root, e.Path))
		if snapshotErr != nil {
			return LinkReport{}, snapshotErr
		}
		observed[i] = current.OriginalHash
		if current.OriginalHash != e.AppliedHash && current.OriginalHash != e.OriginalHash {
			// Content-addressed receipts include path, absence and mode. Publishing
			// and syncing the receipt precedes every destructive restoration.
			key := linkHash([]byte(e.Path+"\x00"+current.OriginalHash), true)
			receipt := struct {
				linkFile
				Owned linkFile `json:"owned"`
			}{current, *e}
			receiptPath := filepath.Join(backupRoot, key+".json")
			if err = atomicOwnedJSON(receiptPath, receipt, w.Manifest.WorkspaceID); err != nil {
				return LinkReport{}, err
			}
			receipts = append(receipts, receiptPath)
			var mergeErr error
			if !e.OriginalExists && current.OriginalExists && e.Pending {
				// The synced receipt preserves unattested installer output.
				// Restore recorded absence; never accept these bytes as installed.
			} else if !e.OriginalExists || !current.OriginalExists {
				mergeErr = errOverlayOverlap
			} else {
				var merged []byte
				merged, mergeErr = standaloneLinkBytes(ctx, *e, current.Original)
				if mergeErr == nil {
					e.Original = merged
					e.OriginalHash = linkHash(merged, true)
					e.Mode = current.Mode
				}
			}
			if mergeErr != nil {
				if !errors.Is(mergeErr, errOverlayOverlap) {
					return LinkReport{}, fmt.Errorf("merge dependency overlay %s (receipt %s): %w", e.Path, receiptPath, mergeErr)
				}
				candidate := "recorded standalone absence"
				if e.OriginalExists {
					candidate, err = exportStandalone(backupRoot, *e)
					if err != nil {
						return LinkReport{}, err
					}
				}
				conflicts = append(conflicts, fmt.Sprintf("%s (receipt %s; standalone: %s)", e.Path, receiptPath, candidate))
			}
		}
		e.Applied = current.Original
		e.AppliedHash = current.OriginalHash
		e.Pending = false
	}
	if len(conflicts) != 0 {
		failure := devcontract.Fail(workspaceConflictExit, "link_merge_conflict", "dependency overlay requires reconciliation; active files unchanged. Review the private standalone versions against your edits while stopped. Preserve your edits separately, resolve conflicting SDK replacements or generated files, then retry the interrupted operation. Do not edit receipts. Conflicts: "+strings.Join(conflicts, "; "))
		failure.Details = map[string]any{"conflicts": conflicts, "receipts": receipts, linkPhaseDetail: j.Phase}
		return LinkReport{}, failure
	}
	// Check every input again before committing the batch. A concurrent edit
	// must not become the baseline for a different file in the same overlay.
	for i, e := range j.Files {
		if err = ctx.Err(); err != nil {
			return LinkReport{}, err
		}
		current, readErr := snapshotLinkFile(w.Root, filepath.Join(w.Root, e.Path))
		if readErr != nil {
			return LinkReport{}, readErr
		}
		if current.OriginalHash != observed[i] {
			return LinkReport{}, devcontract.Fail(workspaceConflictExit, linkConflictCode, "dependency file changed during recovery: "+e.Path)
		}
	}
	j.Phase = "unlinking"
	if err = saveLinkJournal(j); err != nil {
		return LinkReport{}, err
	}
	if err = restoreLinkFiles(w.Root, j); err != nil {
		return LinkReport{}, err
	}
	// Output ownership is validated by normal Unlink; do not claim recovered
	// installer bytes attest the installed composition.
	return LinkReport{WorkspaceID: j.WorkspaceID, Protocol: j.Evidence.Protocol, Phase: "unlinking"}, nil
}

// Merge current user changes onto the pre-overlay source. The applied overlay
// is the common ancestor, so only the journal-owned delta is removed.
func removeOwnedLinkDelta(ctx context.Context, original, applied, current []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "omniview-link-merge-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for name, data := range map[string][]byte{"current": current, "applied": applied, "original": original} {
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, "git", "merge-file", "-p", "--", "current", "applied", "original") //nolint:gosec // Literal arguments only; user content is written to files in a private scratch directory.
	cmd.Dir = dir
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() <= 127 && len(out) > 0 {
		return nil, errOverlayOverlap
	}
	return out, err
}
