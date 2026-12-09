package credentialstore

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// operation is a change the crash tests make to a store, with what the store holds before it and after it.
type operation struct {
	name     string
	setup    func(f *fixture)
	run      func(store *Store) error
	old, new map[string]string
}

const (
	opFirstPut = iota
	opAddPut
	opReplacePut
	opDelete
	opErase
	opReown
)

func operations() []operation {
	ctx := context.Background()
	two := func(f *fixture) {
		f.put(record("r1", "alpha", KindCredential, "one"), record("r2", "beta", KindBinding, "two"))
	}
	before := map[string]string{"r1": held("alpha", KindCredential, "one"), "r2": held("beta", KindBinding, "two")}
	return []operation{
		opFirstPut: {
			name: "the first put, which makes the key and the file", setup: func(*fixture) {},
			run: func(s *Store) error { return s.Put(ctx, record("r1", "alpha", KindCredential, "one")) },
			old: map[string]string{},
			new: map[string]string{"r1": held("alpha", KindCredential, "one")},
		},
		opAddPut: {
			name: "a put that adds a record", setup: two,
			run: func(s *Store) error { return s.Put(ctx, record("r3", "alpha", KindCredential, "three")) },
			old: before,
			new: map[string]string{
				"r1": held("alpha", KindCredential, "one"), "r2": held("beta", KindBinding, "two"),
				"r3": held("alpha", KindCredential, "three"),
			},
		},
		opReplacePut: {
			name: "a put that replaces a record", setup: two,
			run: func(s *Store) error { return s.Put(ctx, record("r1", "alpha", KindCredential, "replaced")) },
			old: before,
			new: map[string]string{"r1": held("alpha", KindCredential, "replaced"), "r2": held("beta", KindBinding, "two")},
		},
		opDelete: {
			name: "a delete", setup: two,
			run: func(s *Store) error { return s.Delete(ctx, "r1") },
			old: before,
			new: map[string]string{"r2": held("beta", KindBinding, "two")},
		},
		opErase: {
			name: "an erase of an owner", setup: two,
			run: func(s *Store) error { return s.EraseOwner(ctx, "beta") },
			old: before,
			new: map[string]string{"r1": held("alpha", KindCredential, "one")},
		},
		opReown: {
			name: "a reown of a store of version 1, which makes it a store of version 2 in one generation",
			setup: func(f *fixture) {
				f.putVersion1(
					record("r1", "alpha", KindCredential, "one"), record("r2", "beta", KindBinding, "two"),
					record("r3", "beta", KindCredential, "three"),
				)
			},
			run: func(s *Store) error { _, err := s.Reown(ctx); return err },
			old: map[string]string{
				"r1": held("alpha", KindCredential, "one"), "r2": held("beta", KindBinding, "two"), "r3": held("beta", KindCredential, "three"),
			},
			new: map[string]string{
				"r1": held(HostOwner, KindCredential, "one"), "r2": held("beta", KindBinding, "two"),
				"r3": held(HostOwner, KindCredential, "three"),
			},
		},
	}
}

// recorder is a fault hook that notes the steps it sees and fails the ones it is told to.
type recorder struct {
	steps  []string
	failAt int // The 1-based number of the step to fail; 0 fails none by number.
	also   map[string]bool
	hook   func(step string)
}

func (r *recorder) fault(step string) error {
	r.steps = append(r.steps, step)
	if r.hook != nil {
		r.hook(step)
	}
	if len(r.steps) == r.failAt || r.also[step] {
		return errInjected
	}
	return nil
}

// started is a fixture in the state an operation begins from, with a store that has the hook.
func started(t *testing.T, op operation, hook *recorder) *fixture {
	t.Helper()
	return startedIn(t, flushModes()[0], op, hook)
}

// startedIn is started in a fixture whose directory flushes as the mode says.
func startedIn(t *testing.T, mode flushMode, op operation, hook *recorder) *fixture {
	t.Helper()
	f := newFixtureIn(t, mode)
	op.setup(f)
	f.store = f.open(hook.fault)
	return f
}

func TestAFailureAtAnyStepOfAnyWriteWhereTheDirectoryFlushesLeavesTheOldOrTheNewStoreAndTheNextWriteWorks(t *testing.T) {
	requireEveryFailureLeavesAWholeStore(t, flushModes()[0])
}

func TestAFailureAtAnyStepOfAnyWriteWhereTheDirectoryCannotBeFlushedLeavesTheOldOrTheNewStoreAndTheNextWriteWorks(t *testing.T) {
	requireEveryFailureLeavesAWholeStore(t, flushModes()[1])
}

// requireEveryFailureLeavesAWholeStore fails every step of every operation, one at a time, in the mode.
func requireEveryFailureLeavesAWholeStore(t *testing.T, mode flushMode) {
	t.Helper()
	for index, op := range operations() {
		t.Run(op.name, func(t *testing.T) {
			base := newFixtureIn(t, mode)
			op.setup(base)
			for number, step := range stepsOf(t, mode, base, op) {
				t.Run(step, func(t *testing.T) {
					requireWholeAfterFailure(t, base, op, index == opFirstPut, number, step)
				})
			}
		})
	}
}

// stepsOf runs the operation, with no failure, on a copy of the fixture and returns the steps it took.
func stepsOf(t *testing.T, mode flushMode, base *fixture, op operation) []string {
	t.Helper()
	discovery := &recorder{}
	f := base.clone(t)
	f.store = f.open(discovery.fault)
	require.NoError(t, op.run(f.store))
	require.NotEmpty(t, discovery.steps)
	assert.Equal(t, op.new, contents(t, f.store))
	requireNothingBesideTheStoreFile(t, f.dir, "a write that works leaves nothing beside the file")
	if !mode.strong && len(op.old) > 0 {
		require.Contains(t, discovery.steps, stepVerifyNew, "where the directory cannot be flushed a change reads the store file back")
		require.Contains(t, discovery.steps, stepWipeOld, "and then overwrites the old file, an add included: no generation older than the store's is kept")
		assert.Less(t, slices.Index(discovery.steps, stepVerifyNew), slices.Index(discovery.steps, stepWipeOld), "in that order")
	}
	return discovery.steps
}

// requireWholeAfterFailure fails the step of the operation with the number (from 0) on a copy of the
// fixture, and checks what is left: the old store or the new one, whole, in memory and on disk.
func requireWholeAfterFailure(t *testing.T, base *fixture, op operation, first bool, number int, step string) {
	t.Helper()
	hook := &recorder{failAt: number + 1}
	f := base.clone(t)
	f.store = f.open(hook.fault)
	_, createdBefore, _ := f.custody.counts()

	err := op.run(f.store)

	require.Error(t, err)
	committed := errors.Is(err, ErrCommitIncomplete)
	require.True(t, committed || errors.Is(err, ErrIO), "the error says what happened: %v", err)
	require.NotErrorIs(t, err, errInjected, "and not what failed: the text of a cause is not passed on")
	expected := op.old
	if committed {
		expected = op.new
		assert.Equal(t, Ready, f.store.State())
	}
	assert.Equal(t, expected, contents(t, f.store), "what the store answers after a failure is whole")

	// What a restart finds is the same, and clean.
	reopened := f.reopen()
	assert.Equal(t, expected, contents(t, reopened), "the file is the old store or the new, never a mix")
	requireNothingBesideTheStoreFile(t, f.dir, "and nothing is left beside it")
	if first {
		requireFirstWriteKeys(t, f, reopened, committed, createdBefore, step)
	}

	// And the same call, made again, works.
	require.NoError(t, op.run(reopened))
	assert.Equal(t, op.new, contents(t, reopened))
	requireNothingBesideTheStoreFile(t, f.dir, "and again nothing is left")
	assert.Equal(t, op.new, contents(t, f.reopen()))
}

// requireFirstWriteKeys checks the key of a first write that failed at the step: it is deleted again unless the
// file is in place, and none is made at all if the record of it could not be written first. No record of a key
// outlives the first write once the store has been opened again.
func requireFirstWriteKeys(t *testing.T, f *fixture, reopened *Store, committed bool, createdBefore int, step string) {
	t.Helper()
	assert.Equal(t, committed, reopened.State() == Ready, "the first file exists exactly when it was committed")
	_, created, _ := f.custody.counts()
	if step == stepIntentWrite {
		assert.Equal(t, createdBefore, created, "no key was made before its id was recorded")
	} else {
		assert.Equal(t, createdBefore+1, created, "one key was made")
	}
	if !committed {
		assert.Empty(t, f.custody.keyIDs(), "and the key of a file that is not there was deleted again")
	}
	assert.Empty(t, recordedKey(t, f.dir), "and the record of the key is gone")
}

func TestACrashAtAnyStepWhereTheDirectoryFlushesLeavesTheOldOrTheNewStoreAndTheNextOpenAndWriteWork(t *testing.T) {
	requireEveryCrashLeavesAWholeStore(t, flushModes()[0])
}

func TestACrashAtAnyStepWhereTheDirectoryCannotBeFlushedLeavesTheOldOrTheNewStoreAndTheNextOpenAndWriteWork(t *testing.T) {
	requireEveryCrashLeavesAWholeStore(t, flushModes()[1])
}

// requireEveryCrashLeavesAWholeStore crashes every operation before each of its steps, in the mode, and opens what
// the crash left.
func requireEveryCrashLeavesAWholeStore(t *testing.T, mode flushMode) {
	t.Helper()
	for _, op := range operations() {
		t.Run(op.name, func(t *testing.T) {
			custody, taken, snapshots := crashSnapshots(t, mode, op)
			rerun := map[string]bool{} // The shapes of directory (which of the three files) the write was made again on.
			for i, crashed := range snapshots {
				t.Run(taken[i], func(t *testing.T) {
					requireRecovered(t, mode, taken[i], crashed, op, custody, false, rerun)
					requireRecovered(t, mode, taken[i], crashed, op, custody, true, rerun)
				})
			}
		})
	}
}

// crashSnapshots runs the operation and copies the directory before each of its steps and at the end:
// the directories a crash at each step would leave. It returns the custody, whose keys a crash does
// not touch, the step each copy was taken before ("done" for the last) and the copies.
func crashSnapshots(t *testing.T, mode flushMode, op operation) (*fakeCustody, []string, []string) {
	t.Helper()
	var taken, snapshots []string
	recording := &recorder{}
	f := startedIn(t, mode, op, recording)
	recording.hook = func(step string) {
		taken = append(taken, step)
		snapshots = append(snapshots, copyTreeHolding(t, f.dir, f.store.lockFile))
	}
	require.NoError(t, op.run(f.store))
	return f.custody, append(taken, "done"), append(snapshots, copyTree(t, f.dir))
}

// requireRecovered opens a copy of a crashed directory and checks that it is the old store or the new one,
// and clean. With torn, the temporary file, if there is one, is cut in half first, but only at the steps
// before it is known to be on the disk: a file that was flushed is not torn by a crash. The change is made
// again once for each shape of directory, which is which of the three files are there.
func requireRecovered(t *testing.T, mode flushMode, step, crashed string, op operation, custody *fakeCustody, torn bool, rerun map[string]bool) {
	t.Helper()
	dir := copyTree(t, crashed)
	if torn {
		if step != stepTempWrite && step != stepTempSync {
			return // The temporary file is whole and on the disk by now, or not there yet.
		}
		temp := filepath.Join(dir, tempName)
		data, err := os.ReadFile(temp)
		if errors.Is(err, os.ErrNotExist) {
			return // No temporary file at this step.
		}
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(temp, data[:len(data)/2], 0o600))
	}

	store, opened := openCopy(t, dir, custody, mode.options()...)

	require.Contains(t, []State{Ready, Empty}, store.State())
	now := contents(t, store)
	assert.True(t, maps.Equal(now, op.old) || maps.Equal(now, op.new), "the store is the old one or the new one")
	requireNothingBesideTheStoreFile(t, opened, "no temporary or old file outlives the next Open")
	shape := strings.Join(fileNames(t, crashed), ",")
	if torn || rerun[shape] {
		return
	}
	rerun[shape] = true
	require.NoError(t, op.run(store), "the same change can be made again")
	assert.Equal(t, op.new, contents(t, store))
	requireNothingBesideTheStoreFile(t, opened, "and nothing is left beside the file")
}

// leftoverCase is a directory that an interrupted write can leave, or that is not what a write leaves, and what
// Open makes of it.
type leftoverCase struct {
	name             string
	store, temp, old []byte
	state            State
	want             map[string]string
	// wipes are the names that Open overwrites with zeros and removes.
	wipes []string
	// untouched says that Open locks the store and changes nothing in the directory.
	untouched bool
}

func leftoverCases(older, newer []byte) []leftoverCase {
	garbage := []byte("a temporary file that was never finished")
	zeros := make([]byte, len(newer))
	half := bytes.Clone(newer)
	clear(half[len(half)/2:])
	flipped := bytes.Clone(newer)
	flipped[len(flipped)-1] ^= 1
	oldContents := map[string]string{"r1": held("alpha", KindCredential, "first")}
	newContents := map[string]string{
		"r1": held("alpha", KindCredential, "first"), "r2": held("alpha", KindCredential, "second"),
	}
	nothing := map[string]string{}
	return []leftoverCase{
		{name: "nothing at all", state: Empty, want: nothing},
		{name: "a file", store: newer, state: Ready, want: newContents},
		{
			name:  "a file and a temporary file that is not a generation: the write stopped while the file was written",
			store: newer, temp: garbage, state: Ready, want: newContents, wipes: []string{tempName},
		},
		{
			name:  "a file and a whole newer temporary file: the write stopped before the renames",
			store: older, temp: newer, state: Ready, want: newContents, wipes: []string{oldName},
		},
		{
			name: "the old file set aside and the new file whole: between the two renames",
			temp: newer, old: older, state: Ready, want: newContents, wipes: []string{oldName},
		},
		{
			name: "a whole temporary file only: a first write that stopped before its rename",
			temp: older, state: Ready, want: oldContents,
		},
		{
			name: "a temporary file that is not a generation, only: a first write that did not finish",
			temp: garbage, state: Empty, want: nothing, wipes: []string{tempName},
		},
		{
			name:  "a file and the old one: the new file is in place",
			store: newer, old: older, state: Ready, want: newContents, wipes: []string{oldName},
		},
		{
			name:  "a file, a temporary file and an old one",
			store: newer, temp: garbage, old: older, state: Ready, want: newContents, wipes: []string{tempName, oldName},
		},
		{
			name: "the old file only: the generation before a change that was interrupted, made the store",
			old:  older, state: Ready, want: oldContents,
		},
		{
			name: "the old file beside a temporary file that is not a generation: not what a write leaves",
			temp: garbage, old: older, state: LockedDamaged, untouched: true,
		},
		{
			name: "an old file that is not a generation, only: not what a write leaves",
			old:  garbage, state: LockedDamaged, untouched: true,
		},
		{
			name: "an old file that is zeros, only: the wipe of this package, and nothing is left",
			old:  zeros, state: Empty, want: nothing, wipes: []string{oldName},
		},
		{
			name:  "a store file that is zeros, beside a whole temporary file: the renames of a change were undone and the overwrite was not; rolled forward",
			store: zeros, temp: newer, state: Ready, want: newContents,
		},
		{
			name:  "a store file that is zeros and a whole temporary file and an old file that is zeros",
			store: zeros, temp: newer, old: zeros, state: Ready, want: newContents, wipes: []string{oldName},
		},
		{
			name:  "a store file that is zeros, with the old file whole and no temporary file: not what a write leaves",
			store: zeros, old: older, state: LockedDamaged, untouched: true,
		},
		{
			name:  "a store file that is zeros, only: the store is empty",
			store: zeros, state: Empty, want: nothing, wipes: []string{storeName},
		},
		{
			name:  "a store file that is zeros and a temporary file that is not a generation: the store is empty",
			store: zeros, temp: garbage, state: Empty, want: nothing, wipes: []string{storeName, tempName},
		},
		{
			name:  "a store file that is zeros and a temporary file that is zeros, with a whole old file: not what a write leaves",
			store: zeros, temp: zeros, old: older, state: LockedDamaged, untouched: true,
		},
		{
			name:  "a store file that is half zeros, beside a whole temporary file: never repaired from it",
			store: half, temp: newer, state: LockedDamaged, untouched: true,
		},
		{
			name:  "a store file with a bit flipped, beside a whole temporary file: never repaired from it",
			store: flipped, temp: newer, state: LockedDamaged, untouched: true,
		},
		{
			name:  "a store file with a bit flipped, beside the old one: never replaced by it",
			store: flipped, old: older, state: LockedDamaged, untouched: true,
		},
		{
			name:  "a store file that is not a generation, beside the old one: never replaced by it",
			store: garbage, old: older, state: LockedDamaged, untouched: true,
		},
		{
			name:  "an empty store file: it is not the wipe of this package",
			store: []byte{}, old: older, state: LockedDamaged, untouched: true,
		},
	}
}

func TestEveryLeftoverStateIsSettledByOpen(t *testing.T) {
	base := newFixtureIn(t, flushModes()[0])
	base.put(record("r1", "alpha", KindCredential, "first"))
	older := base.storeBytes()
	base.put(record("r2", "alpha", KindCredential, "second"))
	newer := base.storeBytes()
	for _, c := range leftoverCases(older, newer) {
		t.Run(c.name, func(t *testing.T) { requireSettled(t, base, c) })
	}
}

// requireSettled puts the files of a case in a copy of the fixture, opens it, and checks the result. The
// files that Open removes are seen at the step that removes them, and must hold zeros then.
func requireSettled(t *testing.T, base *fixture, c leftoverCase) {
	t.Helper()
	f := base.clone(t)
	require.NoError(t, os.Remove(f.storePath()))
	for name, data := range map[string][]byte{storeName: c.store, tempName: c.temp, oldName: c.old} {
		if data != nil {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), data, 0o600))
		}
	}
	wiped := newRemovals(f.dir)
	hook := &recorder{hook: wiped.observe}

	var before map[string]string
	if c.untouched {
		before = snapshot(t, f.dir)
	}
	names := fileNames(t, f.dir)
	f.store = f.open(hook.fault)
	store := f.store

	assert.Equal(t, c.state, store.State())
	if c.untouched {
		assert.Equal(t, before, snapshot(t, f.dir), "a store that is locked leaves the directory as it was")
		assert.Empty(t, wiped.seen, "and removes nothing")
		return
	}
	assert.Equal(t, c.want, contents(t, store))
	assert.Empty(t, strayNames(t, f.dir), "no temporary or old file outlives Open")
	for _, name := range fileNames(t, f.dir) {
		assert.True(t, name == storeName || slices.Contains(names, name), "Open made %s: it creates nothing", name)
	}
	for _, name := range []string{tempName, storeName, oldName} {
		if slices.Contains(c.wipes, name) {
			assert.True(t, wiped.zeroed(name), "%s was overwritten with zeros before it was removed", name)
		} else {
			assert.NotContains(t, wiped.seen, name, "%s was not removed: it was the store, or it was not there", name)
		}
	}
}

func TestARestoreThatFailsLocksTheStoreAndTheNextOpenCompletesTheChange(t *testing.T) {
	op := operations()[opReplacePut]
	hook := &recorder{also: map[string]bool{stepInstallRename: true, stepRestoreRename: true}}
	f := started(t, op, hook)

	err := op.run(f.store)

	require.ErrorIs(t, err, ErrIO)
	assert.Equal(t, LockedDamaged, f.store.State(), "the store could not say which file is the store's: it is locked")
	require.ErrorIs(t, f.store.Delete(context.Background(), "r1"), ErrDamaged)
	require.ErrorIs(t, f.store.Put(context.Background(), record("r9", "alpha", KindCredential, "x")), ErrLocked)
	assert.NotContains(t, fileNames(t, f.dir), storeName, "the store's name is empty: the files are under the others")
	assert.Equal(t, []string{tempName, oldName}, strayNames(t, f.dir))

	reopened := f.reopen()

	assert.Equal(t, Ready, reopened.State())
	assert.Equal(t, op.new, contents(t, reopened),
		"both files are whole generations, and the newest is the store's: the change whose file could not be put in place is completed")
	assert.Empty(t, strayNames(t, f.dir))
}

func TestAFailureThatLeavesTheNewFileInPlaceKeepsTheOldOneUntilTheNextMutation(t *testing.T) {
	op := operations()[opReplacePut]
	hook := &recorder{also: map[string]bool{stepInstallDirSync: true}}
	f := started(t, op, hook)

	err := op.run(f.store)

	require.ErrorIs(t, err, ErrCommitIncomplete)
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "the replaced file is not wiped before the rename is known to be on the disk")

	hook.also = nil
	require.NoError(t, f.store.Delete(context.Background(), "missing"), "any mutation, even one that changes nothing, finishes the steps")
	assert.Empty(t, strayNames(t, f.dir), "and it is that mutation, not a read, that wiped the old file")
	assert.Equal(t, op.new, contents(t, f.store), "the change is visible")
	assert.Equal(t, op.new, contents(t, f.reopen()))
}

// A leftover that a settlement cannot remove does not fail Open: the newest generation is in place and
// authenticated, so Open returns the store in the state its content dictates and the settlement stays owed. A read
// goes on, a change answers ErrIO until the leftover is gone, and the next operation finishes the settlement.
func TestALeftoverThatCannotBeRemovedDoesNotFailOpenAndALaterOperationFinishes(t *testing.T) {
	ctx := context.Background()
	op := operations()[opReplacePut]
	hook := &recorder{also: map[string]bool{stepWipeOld: true}}
	f := started(t, op, hook)
	require.ErrorIs(t, op.run(f.store), ErrCommitIncomplete)
	require.Equal(t, []string{oldName}, strayNames(t, f.dir))

	failing := &recorder{also: map[string]bool{stepRecoverOld: true}}
	store, err := open(ctx, f.root, f.custody, f.clock.Now, failing.fault, withFlush(flushPretended))
	require.NoError(t, err, "Open does not fail for a leftover that it could not remove")
	assert.Equal(t, Ready, store.State(), "the store file authenticates: it is the store")
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "and the leftover is still there")
	assert.Equal(t, op.new, contents(t, store), "a read goes on")
	require.ErrorIs(t, store.Delete(ctx, "missing"), ErrIO, "and a change waits for the leftover to be gone")

	failing.also = nil
	assert.Equal(t, op.new, contents(t, store), "the next operation finishes the settlement")
	assert.Empty(t, strayNames(t, f.dir))
}

// The same where nothing is a generation: the store is empty, and a leftover that cannot be removed does not make
// Open fail.
func TestAnEmptyStoreWhoseLeftoverCannotBeRemovedIsStillReturnedByOpen(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), []byte("a first write that never finished"), 0o600))
	failing := &recorder{also: map[string]bool{stepRecoverTemp: true}}

	store, err := open(ctx, f.root, f.custody, f.clock.Now, failing.fault, withFlush(flushPretended))

	require.NoError(t, err)
	assert.Equal(t, Empty, store.State())
	assert.Empty(t, contents(t, store), "a read goes on")
	require.ErrorIs(t, store.Put(ctx, firstPut()), ErrIO, "and a change waits for the leftover to be gone")
	failing.also = nil
	require.NoError(t, store.Put(ctx, firstPut()), "and then goes on")
	assert.Empty(t, strayNames(t, f.dir))
}

func TestAFailedFirstWriteLeavesNoKeyAndAKeyThatCouldNotBeDeletedIsUsedAgainByTheNextPut(t *testing.T) {
	op := operations()[opFirstPut]
	hook := &recorder{also: map[string]bool{stepInstallRename: true}}
	f := started(t, op, hook)
	f.custody.set(nil, nil, errInjected) // Even the cleanup of the key fails.

	require.ErrorIs(t, op.run(f.store), ErrIO)

	left := f.custody.keyIDs()
	require.Len(t, left, 1, "a key that could not be deleted stays")
	assert.Empty(t, fileNames(t, f.dir), "and no file refers to it")
	assert.Equal(t, Empty, f.store.State())
	assert.Equal(t, string(left[0]), recordedKey(t, f.dir), "its id is recorded in the lock file, so that it can be found again")

	hook.also = nil
	f.custody.set(nil, nil, nil)
	require.NoError(t, op.run(f.store), "the next put is not stuck")

	assert.Equal(t, Ready, f.store.State())
	assert.Equal(t, left[0], f.image().header.keyID, "it used the key that was left")
	assert.Equal(t, left, f.custody.keyIDs(), "and made no other")
	assert.Empty(t, recordedKey(t, f.dir), "the record is gone once the file is in place")
	assert.Equal(t, op.new, contents(t, f.reopen()))
}

func TestAKeyThatNothingRecordedNeverBlocksTheNextPut(t *testing.T) {
	f := newFixture(t)
	orphan := keycustody.NewKeyID()
	_, err := f.custody.Create(context.Background(), orphan)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), []byte("half"), 0o600))

	store := f.reopen()
	require.Equal(t, Empty, store.State())
	assert.Empty(t, strayNames(t, f.dir))
	f.put(record("r1", "alpha", KindCredential, "one"))

	assert.Equal(t, Ready, store.State())
	assert.NotEqual(t, orphan, f.image().header.keyID)
	assert.Contains(t, f.custody.keyIDs(), orphan, "the orphan key is left: it protects nothing, nothing refers to it, and nothing recorded it")
}

func TestAContextThatIsDoneAfterTheKeyWasMadeStillDeletesTheKeyOfAFileThatFailed(t *testing.T) {
	op := operations()[opFirstPut]
	ctx, cancel := context.WithCancel(context.Background())
	hook := &recorder{also: map[string]bool{stepTempWrite: true}, hook: func(step string) {
		if step == stepTempCreate {
			cancel()
		}
	}}
	f := started(t, op, hook)

	err := f.store.Put(ctx, record("r1", "alpha", KindCredential, "one"))

	require.ErrorIs(t, err, ErrIO)
	assert.Empty(t, f.custody.keyIDs(), "the key is deleted though the context is done")
}

func TestTheOldGenerationIsNeverWipedBeforeTheNewFilesNameIsOnTheDisk(t *testing.T) {
	ctx := context.Background()
	op := operations()[opReplacePut]
	hook := &recorder{also: map[string]bool{stepInstallDirSync: true}}
	f := started(t, op, hook)
	require.ErrorIs(t, op.run(f.store), ErrCommitIncomplete, "the new file is in place, and the flush that makes its name durable failed")
	oldBytes, err := os.ReadFile(filepath.Join(f.dir, oldName))
	require.NoError(t, err)

	// A power loss now may lose the rename whose flush failed: the directory then holds the new
	// file under its temporary name and the old one under its own, and no store file. The next
	// Open finds two whole generations, makes the newer the store's, and only then removes the
	// older: there is never a moment with neither.
	lost := copyTree(t, f.dir)
	require.NoError(t, os.Rename(filepath.Join(lost, storeName), filepath.Join(lost, tempName)))
	restored, restoredDir := openCopy(t, lost, f.custody, withFlush(flushPretended))
	assert.Equal(t, Ready, restored.State())
	assert.Equal(t, op.new, contents(t, restored), "the newest whole generation is the store's")
	assert.Empty(t, strayNames(t, restoredDir))

	// A recovery whose own flush fails does not wipe the old generation, and does not fail Open.
	flushFails := &recorder{also: map[string]bool{stepRecoverSync: true}}
	flushed, err := open(ctx, f.root, f.custody, f.clock.Now, flushFails.fault, withFlush(flushPretended))
	require.NoError(t, err)
	assert.Equal(t, Ready, flushed.State())
	left, err := os.ReadFile(filepath.Join(f.dir, oldName))
	require.NoError(t, err, "the old generation is still there")
	assert.Equal(t, digest(string(oldBytes)), digest(string(left)), "and whole: it was not wiped before the flush")

	// A recovery whose flush succeeds flushes first and wipes after.
	order := &recorder{}
	reopened, err := open(ctx, f.root, f.custody, f.clock.Now, order.fault, withFlush(flushPretended))
	require.NoError(t, err)
	assert.Equal(t, op.new, contents(t, reopened))
	assert.Empty(t, strayNames(t, f.dir))
	require.Contains(t, order.steps, stepRecoverSync)
	require.Contains(t, order.steps, stepRecoverOld)
	assert.Less(t, slices.Index(order.steps, stepRecoverSync), slices.Index(order.steps, stepRecoverOld), "the flush comes before the wipe")
}
