package devoutputs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

type preservation struct {
	Path                 string   `json:"Path"`
	ParentIdentity       string   `json:"ParentIdentity"`
	SourceParentIdentity string   `json:"SourceParentIdentity"`
	Before               snapshot `json:"Before"`
	Head                 string   `json:"Head"`
}

type Reconciliation struct {
	Target           string `json:"target"`
	PreservedAt      string `json:"preservedAt"`
	RestoredBaseline bool   `json:"restoredBaseline"`
}

// Reconcile preserves one explicitly selected producer boundary by renaming it to
// a new external path. Unowned bytes receive only preservation authority, never
// admission as producer output. The caller holds lifecycle and stopped guards.
// A durable intent makes an interrupted preservation retryable with exact args.
func Reconcile(ctx context.Context, w devcontract.ResolvedWorkspace, consumer, producer, preserveAt string) (Reconciliation, error) {
	report := Reconciliation{PreservedAt: preserveAt}
	kind, err := producerKind(producer)
	if err != nil {
		return report, err
	}
	s, err := newScope(w)
	if err != nil {
		return report, err
	}
	spec, err := s.spec(consumer, kind)
	if err != nil {
		return report, err
	}
	report.Target = spec.Target
	if err = ctx.Err(); err != nil {
		return report, err
	}
	if err = validatePreservationLeaves(filepath.Base(spec.Target), filepath.Base(preserveAt)); err != nil {
		return report, err
	}
	parent := filepath.Dir(preserveAt)
	if err = preservationRecipient(preserveAt); err != nil {
		return report, err
	}
	collection := filepath.Dir(filepath.Dir(w.Root))
	if contains(collection, preserveAt) || contains(preserveAt, collection) || w.StateRoot != "" && (contains(w.StateRoot, preserveAt) || contains(preserveAt, w.StateRoot)) {
		return report, errors.New("preservation path must be outside the collection and profile")
	}
	if err = devsession.ValidatePrivateDirectory(parent); err != nil {
		return report, fmt.Errorf("preservation destination %q needs an existing private parent %q: %w", preserveAt, parent, err)
	}
	parentIdentity, err := PreservationParentIdentity(parent)
	if err != nil {
		return report, err
	}
	err = locked(ctx, s, func(j *journal) error {
		entry := j.Entries[keyOf(spec)]
		if e := checkPreservationScope(ctx, j, spec); e != nil {
			return e
		}
		if entry == nil {
			files, e := tracked(ctx, spec)
			if e != nil {
				return e
			}
			baseline := baselineSnapshot(files)
			entry = &outputEntry{Spec: spec, Expected: baseline, Original: baseline, Live: map[string]bool{}}
			j.Entries[keyOf(spec)] = entry
			if spec.Consumer == w.Root {
				j.RootIdentity = s.rootIdentity
			}
		}
		if j.Restoring || len(entry.Live) > 0 || entry.Cleanup != nil {
			return entryConflict(entry, "reconciliation", nil, errors.New("finish existing producer/restoration work first"))
		}
		if entry.Preservation == nil {
			if entry.Pending != nil {
				return entryConflict(entry, "reconciliation", nil, errors.New("pending producer publication must be resolved first"))
			}
			if _, e := os.Lstat(preserveAt); !os.IsNotExist(e) {
				return fmt.Errorf("preservation destination must not exist: %s", preserveAt)
			}
			current, e := snapshotPathContext(ctx, spec, nil)
			if e != nil {
				return e
			}
			if len(current) == 0 {
				return errors.New("producer output is absent; nothing to preserve")
			}
			revision, e := specHead(ctx, spec)
			if e != nil {
				return e
			}
			sourceParentIdentity, e := PreservationParentIdentity(filepath.Dir(spec.Target))
			if e != nil {
				return e
			}
			if e = checkPreservationVolume(filepath.Dir(spec.Target), parent); e != nil {
				return e
			}
			entry.Preservation = &preservation{Path: preserveAt, ParentIdentity: parentIdentity, SourceParentIdentity: sourceParentIdentity, Before: current, Head: revision}
			if e = save(s, j); e != nil {
				return e
			}
		}
		p := entry.Preservation
		if p.Path != preserveAt || p.ParentIdentity != parentIdentity {
			return errors.New("retry reconciliation with the original exact preservation path and parent")
		}
		revision, e := specHead(ctx, spec)
		if e != nil {
			return e
		}
		if revision != p.Head {
			return errors.New("source changed during reconciliation; preserve bytes and inspect before continuing")
		}
		if e = validatePreservationParent(parent, p.ParentIdentity); e != nil {
			return e
		}
		preservedSpec := spec
		preservedSpec.Target = preserveAt
		preserved, e := snapshotPathContext(ctx, preservedSpec, nil)
		if e != nil {
			return e
		}
		if len(preserved) == 0 {
			actual, snapshotErr := snapshotPathContext(ctx, spec, nil)
			if snapshotErr != nil {
				return snapshotErr
			}
			if !sameSnapshot(actual, p.Before) {
				return entryConflict(entry, "preservation", actual, errors.New("producer changed after preservation intent"))
			}
			if e = validatePreservationParent(parent, p.ParentIdentity); e != nil {
				return e
			}
			if e = ctx.Err(); e != nil {
				return e
			}
			// Atomic exclusion refuses even an empty foreign destination directory.
			if e = preserveRename(spec.Target, preserveAt, p.SourceParentIdentity, p.ParentIdentity); e != nil {
				return e
			}
			preserved, e = snapshotPathContext(ctx, preservedSpec, nil)
			if e != nil {
				return e
			}
		}
		if !sameSnapshot(preserved, p.Before) {
			return errors.New("preserved output changed; refusing reconciliation")
		}
		if entry.Pending == nil {
			actual, snapshotErr := snapshotPathContext(ctx, spec, nil)
			if snapshotErr != nil {
				return snapshotErr
			}
			if len(actual) != 0 {
				return entryConflict(entry, "preservation", actual, errors.New("producer target reappeared after preservation"))
			}
			identity, e := directoryIdentity(filepath.Dir(spec.Target))
			if e != nil {
				return e
			}
			if identity != p.SourceParentIdentity {
				return errors.New("producer parent changed after preservation")
			}
			if dependencyBoundary(kind) {
				// Retire receipts only after verifying the whole preserved image and
				// absence at the original boundary. Never adopt the displaced tree.
				for key, other := range j.Entries {
					if contains(spec.Target, other.Spec.Target) {
						forgetEntry(j, key)
					}
				}
				if e = save(s, j); e != nil {
					return e
				}
				report.RestoredBaseline = true
				return nil
			}
			token := uuid.NewString()
			entry.Pending = &publication{Token: token, Directory: filepath.Join(filepath.Dir(spec.Target), ".omniview-output-"+token), ParentIdentity: identity, Head: revision, Backup: filepath.Join(backupDirectory(spec), ".omniview-before-"+token), Before: snapshot{}}
			entry.Pending.setState(restoreAllocating)
			files, e := tracked(ctx, spec)
			if e != nil {
				return e
			}
			if len(files) == 0 {
				entry.Pending.After = snapshot{}
				entry.Pending.setState(removalCaptured)
			}
			if e = save(s, j); e != nil {
				return e
			}
		}
		inspection, e := inspectPublication(ctx, entry)
		if e != nil {
			return e
		}
		if inspection.action == resumeRestoreAllocation {
			if e = os.Mkdir(entry.Pending.Directory, 0700); e != nil {
				return e
			}
			entry.Pending.ContainerIdentity, e = directoryIdentity(entry.Pending.Directory)
			if e != nil {
				return e
			}
			entry.Pending.setState(restorePreparing)
			if e = save(s, j); e != nil {
				return e
			}
		}
		if inspection.action == prepareRestoration || inspection.action == resumeRestoreAllocation {
			if e = finishRestoringStage(ctx, s, j, entry); e != nil {
				return e
			}
		}
		// Complete only this explicit producer, never unrelated pending outputs.
		if e = completePublication(ctx, s, j, keyOf(spec)); e != nil {
			return e
		}
		report.RestoredBaseline = true
		return nil
	})
	return report, err
}

func preservationRecipient(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("preservation destination %q must be an absolute canonical path", path)
	}
	resolved, err := devcontract.CanonicalPath(path)
	if err != nil {
		return fmt.Errorf("resolve preservation destination %q: %w", path, err)
	}
	if resolved != path {
		return fmt.Errorf("preservation destination %q resolves to %q (resolved parent %q); use an unused child of an existing private canonical parent on the same filesystem outside the collection and profile", path, resolved, filepath.Dir(resolved))
	}
	return nil
}

func dependencyBoundary(kind Producer) bool {
	return kind == modules || kind == typeCache || kind == loaderCache || kind == viteCache
}

func moduleCachePair(a, b Producer) bool {
	if a == modules {
		a, b = b, a
	}
	return b == modules && (a == typeCache || a == loaderCache)
}

func checkPreservationScope(ctx context.Context, j *journal, spec specification) error {
	for _, other := range j.Entries {
		if other.Spec == spec || other.Spec.Kind == loaderFiles && contains(other.Spec.Target, spec.Target) {
			continue
		}
		if !contains(spec.Target, other.Spec.Target) && !contains(other.Spec.Target, spec.Target) {
			continue
		}
		if other.Preservation != nil || other.Pending != nil || other.Cleanup != nil || len(other.Live) != 0 {
			return entryConflict(other, "preservation", nil, errors.New("overlapping output writer or recovery is unfinished"))
		}
		// Only the two independent cache children can be retired with a
		// modules tree. Refuse nested packages or unrelated producer roots.
		if other.Spec.Consumer != spec.Consumer || !moduleCachePair(spec.Kind, other.Spec.Kind) {
			return fmt.Errorf("preservation overlaps another producer at %s", other.Spec.Target)
		}
	}
	if !dependencyBoundary(spec.Kind) {
		return nil
	}
	if spec.Kind == loaderCache || spec.Kind == typeCache {
		if j.Entries[keyOf(spec)] == nil {
			return errors.New("cache has no independent receipt; inspect the parent modules boundary instead")
		}
	}
	return checkUntrackedDependency(ctx, spec, "HEAD")
}

func checkUntrackedDependency(ctx context.Context, spec specification, revision string) error {
	if spec.Repository != "" && spec.Kind != viteCache {
		path := filepath.ToSlash(spec.Relative)
		for _, args := range [][]string{{"--literal-pathspecs", "ls-files", "-z", "--", path}, {"--literal-pathspecs", "ls-tree", "-r", "-z", revision, "--", path}} {
			raw, err := runGit(ctx, spec.Repository, args...)
			if err != nil {
				return err
			}
			if len(raw) != 0 {
				return fmt.Errorf("dependency operation would move tracked or staged files at %s", spec.Target)
			}
		}
	}
	return nil
}

func validatePreservationParent(parent, expected string) error {
	if err := preservationRecipient(parent); err != nil {
		return err
	}
	if err := devsession.ValidatePrivateDirectory(parent); err != nil {
		return err
	}
	actual, err := directoryIdentity(parent)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("preservation parent was replaced; refusing to move output")
	}
	return nil
}
