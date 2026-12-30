package devoutputs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

type publicationAction uint8

const (
	discardAllocation publicationAction = iota
	resumeRestoreAllocation
	prepareRestoration
	discardAbortedStage
	backupDestination
	publishCapturedStage
	recordPublication
	retirePublication
)

// publicationInspection authorizes just one next action, with the snapshots
// that justify it. It is not a capability to mutate later: execution repeats
// this read-only inspection immediately before every action, including after
// persisting a rename. Both full-workspace preflight and execution use it.
type publicationInspection struct {
	state           publicationState
	action          publicationAction
	current, backup snapshot
}

// Dependency removals publish no source. An unrelated commit cannot invalidate
// their exact before image, but a newly tracked or staged path must fence them.
func checkPublicationHead(ctx context.Context, entry *outputEntry, state publicationState) error {
	revision, err := specHead(ctx, entry.Spec)
	if err != nil {
		return err
	}
	p := entry.Pending
	if revision == p.Head {
		return nil
	}
	if state.operation() == produceOutput {
		return errors.New("source commit changed before producer publication")
	}
	if state.operation() == removeOutput && dependencyBoundary(entry.Spec.Kind) &&
		p.Head != "" && len(p.After) == 0 && len(p.Container) == 0 && sameSnapshot(p.Before, entry.Expected) {
		return checkUntrackedDependency(ctx, entry.Spec, revision)
	}
	return errors.New("committed source advanced during pending restoration; refusing historical source publication")
}

func inspectPublication(ctx context.Context, entry *outputEntry) (result publicationInspection, resultErr error) {
	defer func() {
		if resultErr != nil {
			var conflicted *Conflict
			if !errors.As(resultErr, &conflicted) {
				resultErr = entryConflict(entry, "publication", result.current, resultErr)
			}
		}
	}()
	p := entry.Pending
	state, err := p.state()
	if err != nil {
		return publicationInspection{}, err
	}
	inspection := publicationInspection{state: state}
	if state.operation() != produceOutput {
		if err = checkPublicationHead(ctx, entry, state); err != nil {
			return inspection, err
		}
	}
	switch state {
	case producerWriting:
		return inspection, errors.New("repository producer was interrupted before authenticated completion")
	case producerAllocating, restoreAllocating:
		if _, err := os.Lstat(p.Directory); err == nil {
			return inspection, errors.New("interrupted allocation has no authenticated directory identity")
		} else if !os.IsNotExist(err) {
			return inspection, err
		}
		inspection.current, err = snapshotPathContext(ctx, entry.Spec, entry.Exclude)
		if err != nil {
			return inspection, err
		}
		if !sameSnapshot(inspection.current, p.Before) {
			return inspection, errors.New("allocation destination changed")
		}
		inspection.action = discardAllocation
		if state == restoreAllocating {
			inspection.action = resumeRestoreAllocation
		}
		return inspection, nil
	case restorePreparing:
		inspection.action = prepareRestoration
		return inspection, validateRestoringStage(ctx, entry)
	case producerAborting:
		spec := entry.Spec
		spec.Mode = treeMode
		spec.Target = p.Directory
		actual, snapshotErr := snapshotPathContext(ctx, spec, nil)
		if snapshotErr != nil {
			return inspection, snapshotErr
		}
		for path, value := range actual {
			if p.After[path] != value {
				return inspection, errors.New("interrupted stage cleanup has foreign bytes")
			}
		}
		inspection.action = discardAbortedStage
		return inspection, nil
	}
	inspection.current, err = snapshotPathContext(ctx, entry.Spec, entry.Exclude)
	if err != nil {
		return inspection, err
	}
	backupSpec := entry.Spec
	backupSpec.Target = p.Backup
	inspection.backup, err = snapshotPathContext(ctx, backupSpec, nil)
	if err != nil {
		return inspection, err
	}
	for path, value := range inspection.backup {
		if p.Before[path] != value {
			return inspection, errors.New("publication backup contains foreign bytes")
		}
	}
	removed := state.operation() == removeOutput
	if sameSnapshot(inspection.current, p.After) || removed && len(inspection.current) == 0 {
		inspection.action = retirePublication
		// A removal publishes no stage: its durable intent/rename already
		// permits exact retirement, including recovery of partial cleanup.
		if !removed && state != state.operation().published() {
			inspection.action = recordPublication
		}
		return inspection, validateRetiredStage(ctx, entry)
	}
	if err = checkPublicationHead(ctx, entry, state); err != nil {
		return inspection, err
	}
	parent, err := directoryIdentity(filepath.Dir(entry.Spec.Target))
	if err != nil {
		return inspection, err
	}
	if parent != p.ParentIdentity {
		return inspection, errors.New("publication destination parent was replaced")
	}
	if removed {
		err = validateRetiredStage(ctx, entry)
	} else {
		err = validateCapturedStage(ctx, entry)
	}
	if err != nil {
		return inspection, err
	}
	if len(inspection.current) > 0 {
		if !sameSnapshot(inspection.current, p.Before) || len(inspection.backup) > 0 {
			return inspection, errors.New("publication destination contains foreign changes or an occupied backup")
		}
		inspection.action = backupDestination
		return inspection, nil
	}
	if len(p.Before) > 0 && !sameSnapshot(inspection.backup, p.Before) {
		return inspection, errors.New("publication lost its exact original backup")
	}
	inspection.action = publishCapturedStage
	return inspection, nil
}
