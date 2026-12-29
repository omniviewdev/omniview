package devoutputs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

type journal struct {
	Version              int                     `json:"Version"`
	WorkspaceID          string                  `json:"WorkspaceID"`
	Root                 string                  `json:"Root"`
	RootIdentity         string                  `json:"RootIdentity"`
	Repositories         map[string]string       `json:"Repositories"`
	RepositoryIdentities map[string]string       `json:"RepositoryIdentities"`
	Entries              map[string]*outputEntry `json:"Entries"`
	Restoring            bool                    `json:"Restoring"`
}
type outputEntry struct {
	Spec         specification   `json:"Spec"`
	Expected     snapshot        `json:"Expected"`
	Original     snapshot        `json:"Original"`
	Exclude      []string        `json:"Exclude"`
	Live         map[string]bool `json:"Live"`
	Pending      *publication    `json:"Pending"`
	Cleanup      *cleanup        `json:"Cleanup"`
	Preservation *preservation   `json:",omitempty"`
}

// Phase, Restore and Remove retain the existing journal encoding. All runtime
// interpretation and transitions go through publicationState, not these fields.
type publication struct {
	Token             string   `json:"Token"`
	Directory         string   `json:"Directory"`
	ContainerIdentity string   `json:"ContainerIdentity"`
	ParentIdentity    string   `json:"ParentIdentity"`
	Head              string   `json:"Head"`
	Backup            string   `json:"Backup"`
	Phase             string   `json:"Phase"`
	Before            snapshot `json:"Before"`
	After             snapshot `json:"After"`
	Container         snapshot `json:"Container"`
	Restore           bool     `json:"Restore"`
	Remove            bool     `json:"Remove"`
}

type Stage struct {
	Directory  string
	s          scope
	key, token string
	mu         sync.Mutex
	closed     bool
	digest     string
}

// PublicationDigest identifies the bytes published by this stage, not their
// current state. Call Published instead when checking ownership or reuse.
func (stage *Stage) PublicationDigest() string {
	stage.mu.Lock()
	defer stage.mu.Unlock()
	return stage.digest
}

// Metadata parents must already be private or be exclusively created here.
// Check the complete canonical boundary before any chmod-capable helper or lock.
func ensureMetadataDirectory(s scope, directory string) error {
	if directory != s.directory && directory != filepath.Join(s.directory, "cache") {
		return errors.New("unknown repository-output metadata directory")
	}
	if _, err := cleanPath(directory); err != nil {
		return err
	}
	paths := []string{filepath.Dir(filepath.Dir(s.directory)), filepath.Dir(s.directory), s.directory}
	if directory != s.directory {
		paths = append(paths, directory)
	}
	for _, path := range paths {
		if err := devsession.ValidatePrivateDirectory(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, path := range paths {
		err := os.Mkdir(path, 0700)
		if err != nil && !os.IsExist(err) {
			return err
		}
		if err == nil {
			// Only a directory this invocation exclusively created may have its
			// initial permissions/Windows ACL established, never an existing leaf.
			if _, err = cleanPath(path); err != nil {
				return err
			}
			canonical, err := devsession.EnsurePrivateDirectory(path)
			if err != nil {
				return err
			}
			if canonical != path {
				return errors.New("repository-output metadata directory was redirected")
			}
		}
		if err = devsession.ValidatePrivateDirectory(path); err != nil {
			return err
		}
	}
	return nil
}

func locked(ctx context.Context, s scope, action func(*journal) error) error {
	if err := ensureMetadataDirectory(s, s.directory); err != nil {
		return err
	}
	lock, err := devsession.AcquirePrivateLock(ctx, s.directory, "journal.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	defer observeVolumes()()
	if err = verifyScopeIdentities(s); err != nil {
		return err
	}
	j, err := readJournal(s)
	if err != nil {
		return err
	}
	return decorateConflict(s, action(&j))
}
func keyOf(spec specification) string { return spec.Target + "|" + string(spec.Kind) }

// physical returns a read-only view. Installed modules and caches have no
// tombstones, so comparing them never needs another copy of the whole store.
func physical(expected snapshot) snapshot {
	for _, value := range expected {
		if value.Kind == absentKind {
			result := make(snapshot, len(expected))
			for path, value := range expected {
				if value.Kind != absentKind {
					result[path] = value
				}
			}
			return result
		}
	}
	return expected
}

func applied(expected, before, after snapshot) snapshot {
	result := make(snapshot, len(after))
	for path, value := range after {
		result[path] = value
	}
	for _, previous := range []snapshot{expected, before} {
		for path := range previous {
			if _, ok := after[path]; !ok {
				result[path] = item{Kind: absentKind, Hash: "", Link: "", Identity: "", Mode: 0}
			}
		}
	}
	return result
}

func Prepare(ctx context.Context, w devcontract.ResolvedWorkspace, consumer string, kind Producer) (*Stage, error) {
	if kind != Distribution && kind != Bindings && kind != Shims && kind != YAMLWorker {
		return nil, errors.New("producer is not a staged repository output")
	}
	s, scopeErr := newScope(w)
	if scopeErr != nil {
		return nil, scopeErr
	}
	spec, scopeErr := s.spec(consumer, kind)
	if scopeErr != nil {
		return nil, scopeErr
	}
	var prepared *Stage
	err := locked(ctx, s, func(j *journal) error {
		if j.Restoring {
			return errors.New("repository restoration must finish before a producer starts")
		}
		if err := recoverPublications(ctx, s, j); err != nil {
			return err
		}
		key := keyOf(spec)
		entry := j.Entries[key]
		current, err := snapshotPathContext(ctx, spec, nil)
		if err != nil {
			return err
		}
		baselineFiles, err := tracked(ctx, spec)
		if err != nil {
			return err
		}
		baseline := baselineSnapshot(baselineFiles)
		if entry == nil {
			if err = requireBaseline(current, baseline); err != nil {
				return conflict(spec, "unowned", "admission", current, baseline, err)
			}
			entry = &outputEntry{Spec: spec, Expected: current, Original: current, Live: map[string]bool{}}
			j.Entries[key] = entry
		} else {
			if entry.Preservation != nil || entry.Pending != nil || len(entry.Live) > 0 {
				return entryConflict(entry, "admission", current, errors.New("repository producer already has an unfinished writer"))
			}
			if err = matchesOwnedOrCommitted(current, entry.Expected, baseline); err != nil {
				return entryConflict(entry, "admission", current, err)
			}
		}
		sourceHead, err := head(ctx, spec.Repository)
		if err != nil {
			return err
		}
		if err = allocatePublication(s, j, entry, sourceHead, current, false); err != nil {
			return err
		}
		prepared = &Stage{Directory: entry.Pending.Directory, s: s, key: key, token: entry.Pending.Token}
		return nil
	})
	return prepared, err
}

func stageSpec(entry *outputEntry) specification {
	spec := entry.Spec
	spec.Target = entry.Pending.Directory
	if entry.Spec.Mode == fileKindName {
		spec.Target = filepath.Join(spec.Target, filepath.Base(entry.Spec.Target))
	}
	return spec
}
func checkStage(entry *outputEntry) error {
	p := entry.Pending
	if p == nil {
		return errors.New("no prepared producer stage")
	}
	if filepath.Dir(p.Directory) != filepath.Dir(entry.Spec.Target) || filepath.Base(p.Directory) == "." || len(filepath.Base(p.Directory)) < len(".omniview-output-") || filepath.Base(p.Directory)[:len(".omniview-output-")] != ".omniview-output-" {
		return errors.New("producer staging path differs from its selected sibling boundary")
	}
	identity, err := directoryIdentity(p.Directory)
	if err != nil {
		return err
	}
	if identity != p.ContainerIdentity {
		return errors.New("producer staging directory was replaced")
	}
	parent, err := directoryIdentity(filepath.Dir(entry.Spec.Target))
	if err != nil {
		return err
	}
	if parent != p.ParentIdentity {
		return errors.New("producer destination parent was replaced")
	}
	return nil
}

// Publish preflights every supplied destination before any source publication.
// Captured after-images and rename progress survive interruption for exact retry.
func Publish(ctx context.Context, stages ...*Stage) error {
	if len(stages) == 0 {
		return nil
	}
	ordered := append([]*Stage(nil), stages...)
	for _, stage := range ordered {
		if stage == nil {
			return errors.New("nil producer capability")
		}
	}
	sort.Slice(ordered, func(i, k int) bool { return ordered[i].key < ordered[k].key })
	for i, stage := range ordered {
		if i > 0 && ordered[i-1].key == stage.key {
			return errors.New("duplicate producer capability")
		}
	}
	for _, stage := range ordered {
		stage.mu.Lock()
	}
	defer func() {
		for i := len(ordered) - 1; i >= 0; i-- {
			ordered[i].mu.Unlock()
		}
	}()
	first := stages[0]
	return locked(ctx, first.s, func(j *journal) error {
		for _, stage := range stages {
			if stage.s.path != first.s.path || stage.closed {
				return errors.New("producer capabilities have different or closed ownership")
			}
			entry := j.Entries[stage.key]
			if err := requireWriting(entry, stage.token); err != nil {
				return err
			}
			if err := checkStage(entry); err != nil {
				return err
			}
			current, err := snapshotPathContext(ctx, entry.Spec, entry.Exclude)
			if err != nil {
				return err
			}
			if !sameSnapshot(current, entry.Pending.Before) {
				return entryConflict(entry, "generation", current, errors.New("producer source/destination changed during generation"))
			}
			currentHead, err := head(ctx, entry.Spec.Repository)
			if err != nil {
				return err
			}
			if currentHead != entry.Pending.Head {
				return entryConflict(entry, "generation", current, errors.New("source commit changed during generation"))
			}
			if err = captureStage(ctx, entry, false); err != nil {
				return err
			}
			if entry.Spec.Mode == fileKindName && len(entry.Pending.After) != 1 {
				return errors.New("producer did not create its selected output file")
			}
			if entry.Spec.Mode == fileKindName && len(entry.Pending.Container) != 2 {
				return errors.New("single-file producer wrote additional paths")
			}
		}
		// Persist every exact after-image before the first rename.
		for _, stage := range stages {
			j.Entries[stage.key].Pending.setState(producerCaptured)
		}
		if err := save(first.s, j); err != nil {
			return err
		}
		// Preflight the first stage last: completePublication inspects it
		// immediately before its first action. Later stages must pass both
		// this batch check and fresh admission at their own transitions.
		for _, stage := range stages[1:] {
			if _, err := inspectPublication(ctx, j.Entries[stage.key]); err != nil {
				return err
			}
		}
		for _, stage := range stages {
			after := j.Entries[stage.key].Pending.After
			if err := completePublication(ctx, first.s, j, stage.key); err != nil {
				return err
			}
			stage.closed = true
			stage.digest = contentDigest(after)
		}
		return nil
	})
}

func completePublication(ctx context.Context, s scope, j *journal, key string) error {
	for {
		entry := j.Entries[key]
		if entry == nil || entry.Pending == nil {
			return nil
		}
		// A preflight result never authorizes later mutation. Reinspect the
		// destination, stage, backup and source revision at each durable step.
		inspection, err := inspectPublication(ctx, entry)
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		p := entry.Pending
		operation := inspection.state.operation()
		switch inspection.action {
		case discardAllocation:
			entry.Pending = nil
			return save(s, j)
		case discardAbortedStage:
			spec := entry.Spec
			spec.Mode = treeMode
			spec.Target = p.Directory
			if err = removeSnapshot(spec, p.After); err != nil {
				return err
			}
			entry.Pending = nil
			return save(s, j)
		case backupDestination:
			if err = os.Rename(entry.Spec.Target, p.Backup); err != nil {
				return err
			}
			p.setState(operation.backedUp())
		case publishCapturedStage:
			source := p.Directory
			if entry.Spec.Mode == fileKindName {
				source = filepath.Join(source, filepath.Base(entry.Spec.Target))
			}
			if err = os.Rename(source, entry.Spec.Target); err != nil {
				return err
			}
			p.setState(operation.published())
		case recordPublication:
			p.setState(operation.published())
		case retirePublication:
			// This immediate inspection already admitted the whole backup.
			// No checkpoint or mutation separates admission from leaf rehashes.
			backupSpec := entry.Spec
			backupSpec.Target = p.Backup
			if len(inspection.backup) > 0 {
				if err = removeSnapshotLeaves(backupSpec, p.Before); err != nil {
					return err
				}
			}
			if entry.Spec.Mode == fileKindName || operation == removeOutput {
				if err = retireStage(ctx, entry); err != nil {
					return err
				}
			}
			if operation != produceOutput {
				forgetEntry(j, key)
			} else {
				entry.Expected = applied(entry.Expected, p.Before, p.After)
				entry.Pending = nil
			}
			return save(s, j)
		default:
			return errors.New("restoration preparation must finish before publication")
		}
		if err = save(s, j); err != nil {
			return err
		}
	}
}
func recoverPublications(ctx context.Context, s scope, j *journal) error {
	keys := make([]string, 0, len(j.Entries))
	for key, entry := range j.Entries {
		if entry.Pending != nil {
			state, err := entry.Pending.state()
			if err != nil {
				return err
			}
			if state.operation() == produceOutput && state != producerWriting {
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := inspectPublication(ctx, j.Entries[key]); err != nil {
			return err
		}
	}
	for _, key := range keys {
		if err := completePublication(ctx, s, j, key); err != nil {
			return err
		}
	}
	return nil
}

// Abort records the controlled failed producer's exact stage before removing
// only that stage. It never rewinds user source or an in-progress publication.
func (stage *Stage) Abort(ctx context.Context) error {
	if stage == nil {
		return nil
	}
	stage.mu.Lock()
	defer stage.mu.Unlock()
	if stage.closed {
		return nil
	}
	return locked(ctx, stage.s, func(j *journal) error {
		entry := j.Entries[stage.key]
		if err := requireWriting(entry, stage.token); err != nil {
			return err
		}
		if err := checkStage(entry); err != nil {
			return err
		}
		spec := entry.Spec
		spec.Mode = treeMode
		spec.Target = entry.Pending.Directory
		contents, err := snapshotPath(spec, nil)
		if err != nil {
			return err
		}
		// The exact authenticated failed-output snapshot is durable before cleanup.
		entry.Pending.After = contents
		entry.Pending.setState(producerAborting)
		if err = save(stage.s, j); err != nil {
			return err
		}
		if err = removeSnapshot(spec, contents); err != nil {
			return err
		}
		entry.Pending = nil
		stage.closed = true
		return save(stage.s, j)
	})
}

func allocatePublication(s scope, j *journal, entry *outputEntry, sourceHead string, before snapshot, restore bool) error {
	parent := filepath.Dir(entry.Spec.Target)
	parentID, err := directoryIdentity(parent)
	if err != nil {
		return err
	}
	token := uuid.NewString()
	entry.Pending = &publication{Token: token, Directory: filepath.Join(parent, ".omniview-output-"+token), ParentIdentity: parentID, Head: sourceHead, Backup: filepath.Join(backupDirectory(entry.Spec), ".omniview-before-"+token), Before: before}
	entry.Pending.setState(producerAllocating)
	if restore {
		entry.Pending.setState(restoreAllocating)
	}
	if err = save(s, j); err != nil {
		return err
	}
	if err = os.Mkdir(entry.Pending.Directory, 0700); err != nil {
		return err
	}
	entry.Pending.ContainerIdentity, err = directoryIdentity(entry.Pending.Directory)
	if err != nil {
		return err
	}
	entry.Pending.setState(producerWriting)
	if restore {
		entry.Pending.setState(restorePreparing)
	}
	return save(s, j)
}

func forgetEntry(j *journal, key string) {
	entry := j.Entries[key]
	if entry != nil && (entry.Spec.Kind == loaderCache || entry.Spec.Kind == typeCache) {
		parentKey := filepath.Join(entry.Spec.Consumer, "node_modules") + "|" + string(modules)
		if parent := j.Entries[parentKey]; parent != nil {
			relative, _ := filepath.Rel(parent.Spec.Target, entry.Spec.Target)
			kept := parent.Exclude[:0]
			for _, path := range parent.Exclude {
				if path != relative {
					kept = append(kept, path)
				}
			}
			parent.Exclude = kept
		}
	}
	delete(j.Entries, key)
}

func backupDirectory(spec specification) string {
	if spec.Kind == loaderCache || spec.Kind == typeCache {
		return spec.Consumer
	}
	return filepath.Dir(spec.Target)
}

func allocateRemoval(s scope, j *journal, entry *outputEntry, sourceHead string, before snapshot) error {
	parent := filepath.Dir(entry.Spec.Target)
	parentID, err := directoryIdentity(parent)
	if err != nil {
		return err
	}
	token := uuid.NewString()
	entry.Pending = &publication{Token: token, Directory: filepath.Join(parent, ".omniview-output-"+token), ParentIdentity: parentID, Head: sourceHead, Backup: filepath.Join(backupDirectory(entry.Spec), ".omniview-before-"+token), Before: before, After: snapshot{}}
	entry.Pending.setState(removalCaptured)
	return save(s, j)
}

// A tree is its own container. A single-file output is not: the entire
// sibling directory must also be authenticated, including any extra paths.
func captureStage(ctx context.Context, entry *outputEntry, remove bool) error {
	p := entry.Pending
	if remove {
		p.After = snapshot{}
	} else {
		after, err := snapshotPathContext(ctx, stageSpec(entry), nil)
		if err != nil {
			return err
		}
		p.After = after
		if entry.Spec.Mode == treeMode {
			p.Container = after
			return nil
		}
	}
	container := entry.Spec
	container.Mode = treeMode
	container.Target = p.Directory
	all, err := snapshotPathContext(ctx, container, nil)
	if err != nil {
		return err
	}
	p.Container = all
	return nil
}

func validateCapturedStage(ctx context.Context, entry *outputEntry) error {
	if err := checkStage(entry); err != nil {
		return err
	}
	actual, err := snapshotPathContext(ctx, stageSpec(entry), nil)
	if err != nil {
		return err
	}
	if !sameSnapshot(actual, entry.Pending.After) {
		return entryConflict(entry, "publication", actual, errors.New("captured producer stage changed before publication"))
	}
	all := actual
	if entry.Spec.Mode != treeMode {
		container := entry.Spec
		container.Mode = treeMode
		container.Target = entry.Pending.Directory
		all, err = snapshotPathContext(ctx, container, nil)
		if err != nil {
			return err
		}
	}
	if !sameSnapshot(all, entry.Pending.Container) {
		return errors.New("producer stage contains unknown extra paths")
	}
	return nil
}

func validateRetiredStage(ctx context.Context, entry *outputEntry) error {
	p := entry.Pending
	if _, err := os.Lstat(p.Directory); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	state, err := p.state()
	if err != nil {
		return err
	}
	if entry.Spec.Mode == treeMode && state.operation() != removeOutput || p.ContainerIdentity == "" {
		return errors.New("retired producer stage path was replaced by foreign data")
	}
	id, err := directoryIdentity(p.Directory)
	if err != nil {
		return err
	}
	if id != p.ContainerIdentity {
		return errors.New("retired producer stage container was replaced")
	}
	spec := entry.Spec
	spec.Mode = treeMode
	spec.Target = p.Directory
	actual, err := snapshotPathContext(ctx, spec, nil)
	if err != nil {
		return err
	}
	for path, value := range actual {
		if p.Container[path] != value {
			return errors.New("producer stage cleanup contains user changes")
		}
	}
	return nil
}

func retireJournal(s scope, j *journal) error {
	if len(j.Entries) != 0 || j.Restoring {
		return errors.New("repository output journal still owns resources")
	}
	if err := save(s, j); err != nil {
		return err
	}
	expected, err := json.Marshal(j)
	if err != nil {
		return err
	}
	expected = append(expected, '\n')
	before, err := observeSnapshotPath(s.path)
	if err != nil {
		return err
	}
	actual, err := readObservedJournalBytes(s.path, before)
	if err != nil {
		return err
	}
	after, err := observeSnapshotPath(s.path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || !bytes.Equal(actual, expected) {
		return errors.New("completed repository journal changed before retirement")
	}
	return os.Remove(s.path)
}

func retireStage(ctx context.Context, entry *outputEntry) error {
	p := entry.Pending
	if _, err := os.Lstat(p.Directory); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	// Removal revalidates the inspected container snapshot and every leaf,
	// including partial cleanup after interruption.
	container := entry.Spec
	container.Mode = treeMode
	container.Target = p.Directory
	if err := validateRetiredStage(ctx, entry); err != nil {
		return err
	}
	return removeSnapshot(container, p.Container)
}
