package credentialstore

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where the directory cannot be flushed, a power loss after a change can undo any of its renames and removals,
// independently, and cannot undo the overwrites that were flushed. These tests build every directory that that
// leaves, from the syscall table of the changes, and check that none of them holds or restores what a change
// removed, and that none has the store's name pointing at a generation older than the newest: every change
// overwrites what it supersedes, an add included, so such a directory reads as the newest generation, or as
// empty.

// The inodes of a change: the store file before it, the new file, the old file that was there before it (the
// generation before the store file's), in a history of two changes the new file of the first change, and the new
// file of a change that failed and was abandoned.
const (
	inodeBefore    = "before"
	inodeMiddle    = "middle"
	inodeNew       = "new"
	inodeFallback  = "fallback"
	inodeAbandoned = "abandoned"
)

// namespaceOp is a change to the names of the three files that the disk may or may not have kept.
type namespaceOp struct {
	what  string
	apply func(names map[string]string)
}

// namespaceOps are the changes to the names of one change, in the order the change makes them, where the directory
// cannot be flushed.
func namespaceOps(fallback bool) []namespaceOp {
	return namespaceOpsOf("", inodeBefore, inodeNew, fallback)
}

// namespaceOpsOf are the changes to the names that a change makes, in order, where the directory cannot be
// flushed: the temporary file is made, the old file that was there is removed, the store file (the inode from) is
// renamed to the old file's name, the temporary file (the inode to) is renamed to the store file's, and the old
// file is removed. Each sets a name to the inode that the change put there, whatever the others did.
func namespaceOpsOf(title, from, to string, fallback bool) []namespaceOp {
	ops := []namespaceOp{{title + "the temporary file is made", func(names map[string]string) { names[tempName] = to }}}
	if fallback {
		ops = append(ops, namespaceOp{title + "the old file that was there is removed", func(names map[string]string) { delete(names, oldName) }})
	}
	return append(ops,
		namespaceOp{title + "the store file is renamed to the old file's name", func(names map[string]string) {
			names[oldName] = from
			delete(names, storeName)
		}},
		namespaceOp{title + "the temporary file is renamed to the store file's name", func(names map[string]string) {
			names[storeName] = to
			delete(names, tempName)
		}},
		namespaceOp{title + "the old file is removed", func(names map[string]string) { delete(names, oldName) }},
	)
}

// stepsOfAChange are the steps of a change where the directory cannot be flushed, whatever it changes: the table
// that namespaceOpsOf is built from. A test fails if the code takes others.
func stepsOfAChange(fallback bool) []string {
	steps := []string{stepTempCreate, stepTempWrite, stepTempSync, stepTempDirSync}
	if fallback {
		steps = append(steps, stepRetireOld, stepRemoveOld)
	}
	return append(steps, stepParkRename, stepParkDirSync, stepInstallRename, stepInstallDirSync, stepVerifyNew, stepWipeOld, stepRemoveOld)
}

// stepsOfAChangeWhereTheDirectoryFlushes are the steps of a change where the directory flush is confirmed, whatever it
// changes: the same as stepsOfAChange without the read back, which only a mode that cannot confirm the flush needs.
func stepsOfAChangeWhereTheDirectoryFlushes(fallback bool) []string {
	steps := []string{stepTempCreate, stepTempWrite, stepTempSync, stepTempDirSync}
	if fallback {
		steps = append(steps, stepRetireOld, stepRemoveOld)
	}
	return append(steps, stepParkRename, stepParkDirSync, stepInstallRename, stepInstallDirSync, stepWipeOld, stepRemoveOld)
}

// addition is a put that adds a record and removes nothing.
func addition(id, secret string) destructiveChange {
	return destructiveChange{
		name: "an add",
		change: func(f *fixture) error {
			return f.store.Put(context.Background(), record(id, "other", KindCredential, secret))
		},
		removed: nil,
		left: map[string]string{
			"a1": held(ownerMarker, KindCredential, secretOne), "a2": held(ownerMarker, KindBinding, secretTwo),
			"b1": held("bystander", KindCredential, "bystander-secret"),
			id:   held("other", KindCredential, secret),
		},
	}
}

// everyDirectory calls each with the names that the disk can be left with, from the names that it had, after the
// operations that some subset of ops selects, once for each distinct directory, and with what those operations
// were.
func everyDirectory(ops []namespaceOp, initial map[string]string, each func(names map[string]string, kept []string)) {
	seen := map[string]bool{}
	for mask := range 1 << len(ops) {
		names := maps.Clone(initial)
		var kept []string
		for i, op := range ops {
			if mask&(1<<i) != 0 {
				op.apply(names)
				kept = append(kept, op.what)
			}
		}
		if key := fmt.Sprint(names); !seen[key] {
			seen[key] = true
			each(names, kept)
		}
	}
}

func TestNoChangeLeavesWhatItSupersededInAnyDirectoryThatAPowerLossCanLeave(t *testing.T) {
	for _, c := range append(destructiveChanges(), addition("c1", "added")) {
		for _, fallback := range []bool{true, false} {
			name := c.name + ", with no old file before it"
			if fallback {
				name = c.name + ", with an old file before it that holds the record too"
			}
			t.Run(name, func(t *testing.T) {
				made := makeTheChange(t, c, fallback)
				initial := map[string]string{storeName: inodeBefore}
				if fallback {
					initial[oldName] = inodeFallback
				}
				everyDirectory(namespaceOps(fallback), initial, func(names map[string]string, kept []string) {
					made.requireAfterAPowerLoss(t, names, kept)
				})
			})
		}
	}
}

// A history of two changes, where the directory cannot be flushed: a power loss can undo the renames of both. An
// add and then a change that removes a record leaves the store file at the generation before the add, the old file
// at the generation before that, or a combination, in the directories that a loss may leave; and two adds leave
// the store's name at an older generation. Every generation that a change superseded was overwritten, so none of
// these reads as anything but the newest generation, or empty, and no record that a change removed is in a file.
func TestNoHistoryOfChangesLeavesWhatTheyRemovedInAnyDirectoryThatAPowerLossCanLeave(t *testing.T) {
	var seconds []destructiveChange
	seconds = append(seconds, destructiveChanges()...)
	seconds = append(seconds, addition("d1", "added again"))
	for _, second := range seconds {
		t.Run("an add, then "+second.name, func(t *testing.T) {
			made := makeAHistory(t, addition("c1", "added"), second)
			initial := map[string]string{storeName: inodeBefore}
			ops := slices.Concat(
				namespaceOpsOf("the first change: ", inodeBefore, inodeMiddle, false),
				namespaceOpsOf("the second change: ", inodeMiddle, inodeNew, false),
			)
			count := 0
			everyDirectory(ops, initial, func(names map[string]string, kept []string) {
				count++
				made.requireAfterAPowerLoss(t, names, kept)
			})
			require.Greater(t, count, len(ops), "the directories were enumerated")
		})
	}
}

// theChange is a change, or two, that was made where the directory cannot be flushed, and what a directory that a
// power loss leaves can be held to.
type theChange struct {
	fixture *fixture
	// latest is the inode that holds the newest generation: the one that is the store when it has a name.
	latest string
	// contentOf is what each inode held when the change was done: the files that were overwritten hold zeros.
	contentOf map[string][]byte
	// gone is the sealed bytes of the records that the change removed.
	gone [][]byte
	// removed are the ids of those records, and left is what the store holds when the change is done.
	removed []string
	left    map[string]string
}

// makeTheChange makes the change where the directory cannot be flushed, on a store that has the old file or not.
func makeTheChange(t *testing.T, c destructiveChange, fallback bool) theChange {
	t.Helper()
	f, older := erasableWithHistory(t, flushModes()[1])
	gone := ciphertextOf(f, c.removed...)
	hook := &recorder{}
	var removed [][]byte
	hook.hook = func(step string) {
		if step != stepRemoveOld {
			return
		}
		data, err := os.ReadFile(filepath.Join(f.dir, oldName))
		require.NoError(t, err)
		removed = append(removed, data)
	}
	f.store = f.open(hook.fault)
	hook.steps, removed = nil, nil
	if fallback {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), older, 0o600), "an older generation that holds the records too")
	}

	require.NoError(t, c.change(f))

	require.Equal(t, stepsOfAChange(fallback), hook.steps, "the syscall table that the directories are built from")
	wiped := 1
	if fallback {
		wiped = 2
	}
	require.Len(t, removed, wiped, "each file that is removed was overwritten first")
	contentOf := map[string][]byte{inodeBefore: removed[len(removed)-1], inodeNew: f.storeBytes()}
	if fallback {
		contentOf[inodeFallback] = removed[0]
	}
	for label, data := range contentOf {
		if label != inodeNew {
			assert.True(t, onlyZeros(data), "the %s file was overwritten with zeros before it was removed", label)
		}
	}
	return theChange{fixture: f, latest: inodeNew, contentOf: contentOf, gone: gone, removed: c.removed, left: c.left}
}

// makeAHistory makes two changes one after the other where the directory cannot be flushed, the first an add of the
// record c1, and returns what each of the three inodes held when both were done.
func makeAHistory(t *testing.T, first, second destructiveChange) theChange {
	t.Helper()
	f := erasable(t, flushModes()[1])
	gone := ciphertextOf(f, second.removed...)
	hook := &recorder{}
	var removed [][]byte
	hook.hook = func(step string) {
		if step != stepRemoveOld {
			return
		}
		data, err := os.ReadFile(filepath.Join(f.dir, oldName))
		require.NoError(t, err)
		removed = append(removed, data)
	}
	f.store = f.open(hook.fault)
	hook.steps, removed = nil, nil

	require.NoError(t, first.change(f))
	require.NoError(t, second.change(f))

	require.Equal(t, slices.Concat(stepsOfAChange(false), stepsOfAChange(false)), hook.steps, "the syscall table that the directories are built from")
	require.Len(t, removed, 2, "each generation that the changes superseded was overwritten before it was removed")
	contentOf := map[string][]byte{inodeBefore: removed[0], inodeMiddle: removed[1], inodeNew: f.storeBytes()}
	for label, data := range contentOf {
		if label != inodeNew {
			assert.True(t, onlyZeros(data), "the %s file was overwritten with zeros before it was removed", label)
		}
	}
	left := maps.Clone(second.left)
	added := "other"
	if second.reowns {
		added = HostOwner
	}
	maps.Copy(left, map[string]string{"c1": held(added, KindCredential, "added")})
	return theChange{fixture: f, latest: inodeNew, contentOf: contentOf, gone: gone, removed: second.removed, left: left}
}

// requireAfterAPowerLoss builds the directory that the names say, from the contents the files were left with, and
// checks that no file of it holds what the change removed, that Open does not bring it back, and that the store is
// the newest generation if its file has a name, and empty if not: never an older generation.
func (c theChange) requireAfterAPowerLoss(t *testing.T, names map[string]string, kept []string) {
	t.Helper()
	crashed := c.fixture.clone(t)
	clearDirectory(t, crashed.dir)
	named := false
	for name, label := range names {
		require.NoError(t, os.WriteFile(filepath.Join(crashed.dir, name), c.contentOf[label], 0o600))
		named = named || label == c.latest
	}
	for _, sealed := range c.gone {
		requireNoneContain(t, crashed.dir, "what the change removed, in a directory that a power loss leaves", sealed)
	}

	store := crashed.reopen()

	if named {
		require.Equal(t, Ready, store.State(), "the new file has a name, and it is the store: %v", kept)
		assert.Equal(t, c.left, contents(t, store), "and it holds what the change left, and no older generation: %v", kept)
	} else {
		require.Contains(t, []State{Empty, LockedDamaged}, store.State(), "the new file has no name: the store is lost, and nothing older is the store: %v", kept)
		assert.Empty(t, contents(t, store), "%v", kept)
	}
	for _, id := range c.removed {
		if _, replaced := c.left[id]; replaced {
			continue // Its new secret is what the store holds: contents compared it.
		}
		_, found := secretOfIfReadable(store, id)
		assert.False(t, found, "the record %q that the change removed is not readable: %v", id, kept)
	}
	for _, sealed := range c.gone {
		requireNoneContain(t, crashed.dir, "what the change removed, after Open", sealed)
	}
}

// The steps of a change are the same for every change, an add and an erase alike, and the mode adds one: where the
// directory flush cannot be confirmed the new store file is read back before the old file is overwritten. The two
// tables are spelled out in this file, so that a change of either sequence fails by assertion: the mode that confirms
// the flush taking the read back of the one that cannot, the read back after the overwrite, a step more or fewer.
func TestAnAddAndAnEraseTakeExactlyTheStepsOfTheirModeInOrder(t *testing.T) {
	changes := append(destructiveChanges(), addition("c1", "added"))
	for _, mode := range flushModes() {
		for _, c := range changes {
			for _, fallback := range []bool{false, true} {
				name := mode.name + ", " + c.name
				want := stepsOfAChangeWhereTheDirectoryFlushes(fallback)
				if !mode.strong {
					want = stepsOfAChange(fallback)
				}
				if fallback {
					name += ", with an old file that something left there"
				}
				t.Run(name, func(t *testing.T) {
					f, older := erasableWithHistory(t, mode)
					hook := &recorder{}
					f.store = f.open(hook.fault)
					if fallback {
						require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), older, 0o600), "an older generation")
					}
					hook.steps = nil

					require.NoError(t, c.change(f))

					assert.Equal(t, want, hook.steps)
				})
			}
		}
	}
}

// namespaceOpsOfAFailedChange are the changes to the names that a change makes that fails after it set the store file
// aside, where the directory cannot be flushed: the temporary file is made, the store file is renamed to the old
// file's name, the old file is renamed back to the store file's name, and the temporary file is removed.
func namespaceOpsOfAFailedChange(title string) []namespaceOp {
	return []namespaceOp{
		{title + "the temporary file is made", func(names map[string]string) { names[tempName] = inodeAbandoned }},
		{title + "the store file is renamed to the old file's name", func(names map[string]string) {
			names[oldName] = inodeBefore
			delete(names, storeName)
		}},
		{title + "the old file is renamed back to the store file's name", func(names map[string]string) {
			names[storeName] = inodeBefore
			delete(names, oldName)
		}},
		{title + "the temporary file is removed", func(names map[string]string) { delete(names, tempName) }},
	}
}

// failingChanges are the changes that are made to fail: an add, and a put that replaces a record with a value that
// the store never holds.
func failingChanges() []destructiveChange {
	ctx := context.Background()
	return []destructiveChange{
		{
			name: "an add",
			change: func(f *fixture) error {
				return f.store.Put(ctx, record("c1", "other", KindCredential, "an added value that never was the store's"))
			},
			removed: nil,
			left:    nil,
		},
		{
			name: "a put that replaces a record",
			change: func(f *fixture) error {
				return f.store.Put(ctx, sentinelRecord("a1", "a replacing value that never was the store's", metaOne))
			},
			removed: nil,
			left:    nil,
		},
	}
}

// abandonedSealed is the sealed bytes of what an abandoned generation holds that a test must not find in any file: the
// records that it adds or changes against the store it was made from, and the records with the ids.
func abandonedSealed(abandoned, store *fileImage, ids []string) [][]byte {
	var sealed [][]byte
	for _, e := range abandoned.entries {
		index, there := store.find(e.id)
		if slices.Contains(ids, e.id) || !there || !bytes.Equal(e.payload, store.entries[index].payload) || !bytes.Equal(e.wrapped, store.entries[index].wrapped) {
			sealed = append(sealed, e.payload, e.wrapped)
		}
	}
	return sealed
}

// makeAFailedChange makes a change that fails at the step where the directory cannot be flushed, and then, if there
// is one, a second change that answers nil. It returns what each inode held when they were done: the generation that
// the failed change abandoned, which is whatever the code left in its file, is read at the last step that touches it.
func makeAFailedChange(t *testing.T, failing string, first destructiveChange, second *destructiveChange) theChange {
	t.Helper()
	f := erasable(t, flushModes()[1])
	at := slices.Index(stepsOfAChange(false), failing)
	require.GreaterOrEqual(t, at, 0, "the change takes the step that is made to fail")
	store := f.image()
	var removedIDs []string
	if second != nil {
		removedIDs = second.removed
	}
	gone := ciphertextOf(f, removedIDs...)
	hook := &recorder{failAt: at + 1}
	var removed [][]byte
	var abandoned []byte
	hook.hook = func(step string) {
		switch step {
		case stepDiscardTemp, stepRemoveTemp:
			data, err := os.ReadFile(filepath.Join(f.dir, tempName))
			require.NoError(t, err)
			abandoned = data
			if image, parseErr := parseFile(data, maxFileBytes); parseErr == nil {
				gone = append(gone, abandonedSealed(image, store, removedIDs)...)
			}
		case stepRemoveOld:
			data, err := os.ReadFile(filepath.Join(f.dir, oldName))
			require.NoError(t, err)
			removed = append(removed, data)
		}
	}
	f.store = f.open(hook.fault)
	hook.steps, removed = nil, nil
	before := f.storeBytes()

	require.ErrorIs(t, first.change(f), ErrIO, "the change fails")
	require.Greater(t, len(hook.steps), at)
	require.Equal(t, failing, hook.steps[at], "at the step that was made to fail")
	require.NotNil(t, abandoned, "and its temporary file was abandoned")
	require.Equal(t, before, f.storeBytes(), "the store file is as it was")

	if second == nil {
		return theChange{
			fixture: f, latest: inodeBefore, gone: gone, removed: nil, left: contents(t, f.store),
			contentOf: map[string][]byte{inodeBefore: before, inodeAbandoned: abandoned},
		}
	}
	require.NoError(t, second.change(f))
	require.Len(t, removed, 1, "the store file that the second change set aside was overwritten before it was removed")
	return theChange{
		fixture: f, latest: inodeNew, gone: gone, removed: second.removed, left: second.left,
		contentOf: map[string][]byte{inodeBefore: removed[0], inodeAbandoned: abandoned, inodeNew: f.storeBytes()},
	}
}

// requireTheStoreSurvives builds the directory that the names say, from the contents the files were left with, after a
// change that failed and nothing else, and checks that the store is not lost: it opens as the store it was, byte for
// byte, or, where its name is absent beside an old file and a temporary file that was overwritten, it is locked as
// damaged with nothing touched and the whole store is in the old file. Nothing of what the failed change held is in any
// file, and the store never opens as the change that failed.
func (c theChange) requireTheStoreSurvives(t *testing.T, names map[string]string, kept []string) {
	t.Helper()
	crashed := c.fixture.clone(t)
	clearDirectory(t, crashed.dir)
	for name, label := range names {
		require.NoError(t, os.WriteFile(filepath.Join(crashed.dir, name), c.contentOf[label], 0o600))
	}
	for _, sealed := range c.gone {
		requireNoneContain(t, crashed.dir, "what the failed change held, in a directory that a power loss leaves", sealed)
	}
	untouched := snapshot(t, crashed.dir)

	store := crashed.reopen()

	state := store.State()
	require.Contains(t, []State{Ready, LockedDamaged}, state, "the store is lost although its generation is whole under a name: %v", kept)
	if state == Ready {
		assert.Equal(t, c.left, contents(t, store), "the store is the store as it was, and not the change that failed: %v", kept)
		assert.True(t, bytes.Equal(c.contentOf[inodeBefore], crashed.storeBytes()), "the store file is the store as it was, byte for byte: %v", kept)
	} else {
		assert.Equal(t, untouched, snapshot(t, crashed.dir), "a locked directory is not touched: %v", kept)
		assert.Equal(t, string(c.contentOf[inodeBefore]), files(t, crashed.dir)[oldName], "and the whole store is in the old file: %v", kept)
	}
	for _, sealed := range c.gone {
		requireNoneContain(t, crashed.dir, "what the failed change held, after Open", sealed)
	}
}

// A change that fails at the rename that installs the new file, or at the flush after the rename that sets the store
// file aside, puts the store file back and abandons its temporary file, which is a whole generation. Where the
// directory cannot be flushed a power loss can undo the rename back and the removal in every combination, and cannot
// undo the overwrite: in every directory that leaves, the store is whole under the store's name or under the old
// file, and the change that failed is not the store, and none of what it held is in a file.
func TestAChangeThatFailsAfterTheStoreFileWasSetAsideLeavesTheStoreIntactInEveryDirectoryThatAPowerLossCanLeave(t *testing.T) {
	for _, failing := range []string{stepInstallRename, stepParkDirSync} {
		for _, first := range failingChanges() {
			t.Run(first.name+" fails at "+failing, func(t *testing.T) {
				made := makeAFailedChange(t, failing, first, nil)
				count := 0
				everyDirectory(namespaceOpsOfAFailedChange(""), map[string]string{storeName: inodeBefore}, func(names map[string]string, kept []string) {
					count++
					made.requireTheStoreSurvives(t, names, kept)
				})
				require.Equal(t, 4, count, "the four directories that a power loss can leave: the store file, with and without the temporary file, and the old file, with and without it")
			})
		}
	}
}

// A change that failed after it set the store file aside, and then a change that removes a record: a power loss can
// undo the removal of the abandoned temporary file together with the renames of the later change and keep the
// overwrite of the store file that it superseded. If that file were still whole it would be rolled forward over the
// zeros, and what the later change removed, and the change that failed, would be readable. It is overwritten when it
// is abandoned, so every directory of the history reads as the newest generation or as empty, and no removed record,
// and none of the failed change's, is readable or in a file.
func TestNoRemovedRecordIsReadableInAnyDirectoryThatAPowerLossLeavesAfterAChangeThatFailedAtTheInstallingRenameAndARemoval(t *testing.T) {
	requireNoRemovedRecordAfterAFailedChange(t, stepInstallRename)
}

// The same where the change failed at the flush of the directory after the rename that set the store file aside.
func TestNoRemovedRecordIsReadableInAnyDirectoryThatAPowerLossLeavesAfterAChangeThatFailedAtTheFlushAfterTheParkAndARemoval(t *testing.T) {
	requireNoRemovedRecordAfterAFailedChange(t, stepParkDirSync)
}

func requireNoRemovedRecordAfterAFailedChange(t *testing.T, failing string) {
	t.Helper()
	for _, first := range failingChanges() {
		for _, second := range destructiveChanges() {
			t.Run(first.name+", then "+second.name, func(t *testing.T) {
				made := makeAFailedChange(t, failing, first, &second)
				ops := slices.Concat(
					namespaceOpsOfAFailedChange("the failed change: "),
					namespaceOpsOf("the second change: ", inodeBefore, inodeNew, false),
				)
				count := 0
				everyDirectory(ops, map[string]string{storeName: inodeBefore}, func(names map[string]string, kept []string) {
					count++
					made.requireAfterAPowerLoss(t, names, kept)
				})
				require.Greater(t, count, len(ops), "the directories were enumerated")
			})
		}
	}
}

// secretOfIfReadable reads a record, and says whether the store had it to give.
func secretOfIfReadable(store *Store, id string) (string, bool) {
	got, err := store.Get(context.Background(), id)
	if err != nil {
		return "", false
	}
	secret := string(got.Secret())
	got.Wipe()
	return secret, true
}
