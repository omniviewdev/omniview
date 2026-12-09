package credentialstore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This store fails towards loss and never towards resurrection. A store file that is there and fails its tag is
// never replaced from an older file, and a change that removes or replaces a record leaves no copy of the
// generation before it under the root, in either mode.

// erasable is a fixture in the mode, with two records of the owner that a test erases, and one of a bystander.
func erasable(t *testing.T, mode flushMode) *fixture {
	t.Helper()
	f, _ := erasableWithHistory(t, mode)
	return f
}

// erasableWithHistory is erasable, and the bytes of the generation before the last: a whole older generation
// that holds the two records of the owner, which a test puts at the old name where it needs a fallback. No
// mutation leaves one, in either mode.
func erasableWithHistory(t *testing.T, mode flushMode) (*fixture, []byte) {
	t.Helper()
	f := newFixtureIn(t, mode)
	f.put(sentinelRecord("a1", secretOne, metaOne), record("a2", ownerMarker, KindBinding, secretTwo))
	older := f.storeBytes()
	f.put(record("b1", "bystander", KindCredential, "bystander-secret"))
	return f, older
}

// destructiveChange is a change that removes or replaces records, with the ids of those it removes or replaces
// and what the store holds after it. A change that reowns gives every credential to the host, and so a credential that an
// earlier change added too.
type destructiveChange struct {
	name    string
	change  func(f *fixture) error
	removed []string
	left    map[string]string
	reowns  bool
}

func destructiveChanges() []destructiveChange {
	ctx := context.Background()
	return []destructiveChange{
		{
			name:    "an erase of an owner",
			change:  func(f *fixture) error { return f.store.EraseOwner(ctx, ownerMarker) },
			removed: []string{"a1", "a2"},
			left:    map[string]string{"b1": held("bystander", KindCredential, "bystander-secret")},
		},
		{
			name:    "a delete",
			change:  func(f *fixture) error { return f.store.Delete(ctx, "a1") },
			removed: []string{"a1"},
			left: map[string]string{
				"a2": held(ownerMarker, KindBinding, secretTwo), "b1": held("bystander", KindCredential, "bystander-secret"),
			},
		},
		{
			name:    "a put that replaces a record",
			change:  func(f *fixture) error { return f.store.Put(ctx, sentinelRecord("a1", secretThree, metaTwo)) },
			removed: []string{"a1"},
			left: map[string]string{
				"a1": held(ownerMarker, KindCredential, secretThree), "a2": held(ownerMarker, KindBinding, secretTwo),
				"b1": held("bystander", KindCredential, "bystander-secret"),
			},
		},
		{
			name:    "a reown, which seals every record again",
			change:  func(f *fixture) error { _, err := f.store.Reown(ctx); return err },
			removed: []string{"a1", "a2", "b1"},
			left: map[string]string{
				"a1": held(HostOwner, KindCredential, secretOne), "a2": held(ownerMarker, KindBinding, secretTwo),
				"b1": held(HostOwner, KindCredential, "bystander-secret"),
			},
			reowns: true,
		},
	}
}

// ciphertextOf returns the sealed bytes of the records with the ids, as the store file holds them now.
func ciphertextOf(f *fixture, ids ...string) [][]byte {
	var sealed [][]byte
	for _, e := range f.image().entries {
		if slices.Contains(ids, e.id) {
			sealed = append(sealed, e.payload, e.wrapped)
		}
	}
	return sealed
}

func TestAfterAChangeThatRemovesOrReplacesARecordNoFileUnderTheRootHoldsIt(t *testing.T) {
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			for _, c := range destructiveChanges() {
				t.Run(c.name, func(t *testing.T) {
					f := erasable(t, mode)
					gone := ciphertextOf(f, c.removed...)
					require.Len(t, gone, 2*len(c.removed))

					require.NoError(t, c.change(f))

					assert.Empty(t, strayNames(t, f.dir), "the generation before the change is not kept")
					for _, sealed := range gone {
						requireNoneContain(t, f.dir, "the ciphertext of a record that was removed or replaced", sealed)
					}
					requireNoPlaintext(t, f.dir, "after the change")
					assert.Equal(t, c.left, contents(t, f.store))
					assert.Equal(t, c.left, contents(t, f.reopen()), "and a restart finds the same")
				})
			}
		})
	}
}

// Deleting the store file is a reset: it is Empty, and nothing that was removed or replaced comes back.
func TestDeletingTheStoreFileAfterAChangeThatRemovedARecordLeavesAnEmptyStore(t *testing.T) {
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			for _, c := range destructiveChanges() {
				t.Run(c.name, func(t *testing.T) {
					f := erasable(t, mode)
					gone := ciphertextOf(f, c.removed...)
					require.NoError(t, c.change(f))
					require.NoError(t, os.Remove(f.storePath()))

					store := f.reopen()

					assert.Equal(t, Empty, store.State(), "nothing is left to make the store from")
					assert.Empty(t, contents(t, store))
					assert.Empty(t, fileNames(t, f.dir), "and nothing is left")
					for _, sealed := range gone {
						requireNoneContain(t, f.dir, "the ciphertext of a record that was removed or replaced", sealed)
					}
				})
			}
		})
	}
}

// One bit of the store file flips after an erase. The store is damaged and says so; the erased records are not
// readable, and no older file is put in its place.
func TestAnEraseFollowedByAFlippedBitLocksTheStoreAndRevivesNothing(t *testing.T) {
	ctx := context.Background()
	tampers := map[string]func(data []byte){
		"its tag":              func(data []byte) { data[len(data)-1] ^= 1 },
		"the body of a record": func(data []byte) { data[len(data)-fileTagSize-1] ^= 1 },
	}
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			for name, tamper := range tampers {
				t.Run(name, func(t *testing.T) {
					f := erasable(t, mode)
					gone := ciphertextOf(f, "a1", "a2")
					require.NoError(t, f.store.EraseOwner(ctx, ownerMarker))
					damaged := f.storeBytes()
					tamper(damaged)
					require.NoError(t, os.WriteFile(f.storePath(), damaged, 0o600))

					err := f.store.Put(ctx, record("c1", "other", KindCredential, "x"))
					require.ErrorIs(t, err, ErrDamaged, "the live handle finds the file changed")
					before := snapshot(t, f.dir)

					reopened := f.reopen()

					assert.Equal(t, LockedDamaged, reopened.State(), "a store file that fails its tag is damaged, not replaced")
					_, err = reopened.Get(ctx, "a1")
					require.ErrorIs(t, err, ErrLocked, "the erased record is not readable")
					assert.Equal(t, before, snapshot(t, f.dir), "nothing was touched")
					assert.Empty(t, strayNames(t, f.dir), "and there was no old file to put in its place")
					for _, sealed := range gone {
						requireNoneContain(t, f.dir, "the ciphertext of an erased record", sealed)
					}
				})
			}
		})
	}
}

// A store file that fails its tag, or is torn, or empty, is never replaced by another generation that is beside
// it, in either mode, whether the other is the old file or a whole new one: the other is put there by hand where
// the mode would not have kept it.
func TestAStoreFileThatFailsItsTagIsNeverReplacedByAnotherFile(t *testing.T) {
	tampers := map[string]func(data []byte) []byte{
		"its tag":              func(data []byte) []byte { data[len(data)-1] ^= 1; return data },
		"the body of a record": func(data []byte) []byte { data[len(data)-fileTagSize-1] ^= 1; return data },
		"half of it":           func(data []byte) []byte { return data[:len(data)/2] },
		"nothing of it":        func([]byte) []byte { return []byte{} },
	}
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			for _, beside := range []string{oldName, tempName} {
				for name, tamper := range tampers {
					t.Run(name+", beside the "+beside+" file", func(t *testing.T) {
						f, older := twoGenerations(t)
						f.flush = mode.flush
						other := older
						if beside == tempName {
							other = f.storeBytes()
						}
						require.NoError(t, os.WriteFile(filepath.Join(f.dir, beside), other, 0o600))
						damaged := tamper(f.storeBytes())
						require.NoError(t, os.WriteFile(f.storePath(), damaged, 0o600))
						before := snapshot(t, f.dir)

						store := f.reopen()

						assert.Equal(t, LockedDamaged, store.State(), "a store file that is there and is not a generation is damaged")
						assert.Equal(t, before, snapshot(t, f.dir), "and it is not replaced, and nothing is removed")
					})
				}
			}
		})
	}
}

// With no store file a whole temporary file is made the store's, and failing that a whole old file alone is:
// the generation before a change that only added a record, which was interrupted. An old file that is not a
// generation, or that is beside a temporary file that is not one, is not what a write leaves.
func TestWithNoStoreFileAWholeOldFileAloneIsTheStoreAndNothingElseIs(t *testing.T) {
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			f, older := twoGenerations(t)
			f.flush = mode.flush
			newer := f.storeBytes()
			shapes := []struct {
				name             string
				store, temp, old []byte
				state            State
			}{
				{"a whole old file alone", nil, nil, older, Ready},
				{"a whole old file and a store file of zeros", make([]byte, len(newer)), nil, older, LockedDamaged},
				{"a whole old file beside a temporary file that is not a generation", nil, []byte("not a generation"), older, LockedDamaged},
				{"a whole old file beside a temporary file of zeros", nil, make([]byte, len(newer)), older, LockedDamaged},
				{"an old file that is not a generation, alone", nil, nil, []byte("not a generation"), LockedDamaged},
			}
			for _, shape := range shapes {
				t.Run(shape.name, func(t *testing.T) {
					clearDirectory(t, f.dir)
					for name, data := range map[string][]byte{storeName: shape.store, tempName: shape.temp, oldName: shape.old} {
						if data != nil {
							require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), data, 0o600))
						}
					}
					before := snapshot(t, f.dir)

					store := f.reopen()

					require.Equal(t, shape.state, store.State())
					if shape.state == LockedDamaged {
						assert.Equal(t, before, snapshot(t, f.dir), "and nothing is touched: to reset by hand, remove every name the store uses")
						return
					}
					assert.Equal(t, map[string]string{"r1": held("alpha", KindCredential, "first")}, contents(t, store))
					assert.Equal(t, []string{storeName}, fileNames(t, f.dir), "the old file is the store file now")
				})
			}
		})
	}
}

// Where the directory cannot be flushed a change that removes records reads the store file back and then
// overwrites and removes the old file. If one of those steps fails the change is committed and incomplete, and
// the next operation of the handle, a read too, or the next Open, finishes it.
func TestAChangeThatCouldNotRemoveTheOldFileIsFinishedByTheNextOperationOrOpen(t *testing.T) {
	ctx := context.Background()
	weak := flushModes()[1]
	table := stepsOfAChange(false)
	steps := map[string]int{
		stepVerifyNew: slices.Index(table, stepVerifyNew) + 1,
		stepWipeOld:   slices.Index(table, stepWipeOld) + 1,
		stepRemoveOld: len(table), // The last step: the old file has been overwritten, and is not yet removed.
	}
	for step, failAt := range steps {
		for name, next := range map[string]func(f *fixture){
			"a read": func(f *fixture) { requireSecret(t, f.store, "b1", "bystander-secret") },
			"Open":   func(f *fixture) { f.reopen() },
		} {
			t.Run(step+", then "+name, func(t *testing.T) {
				f := erasable(t, weak)
				gone := ciphertextOf(f, "a1", "a2")
				hook := &recorder{}
				f.store = f.open(hook.fault)
				hook.steps, hook.failAt = nil, failAt // Open settles the directory with a step of its own.

				err := f.store.EraseOwner(ctx, ownerMarker)

				require.ErrorIs(t, err, ErrCommitIncomplete)
				assert.Equal(t, step, hook.steps[len(hook.steps)-1], "the step that failed")
				assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "the old file is there until the next operation")

				hook.failAt = 0
				next(f)

				assert.Empty(t, strayNames(t, f.dir), "and then it is not")
				for _, sealed := range gone {
					requireNoneContain(t, f.dir, "the ciphertext of an erased record", sealed)
				}
				assert.Equal(t, map[string]string{"b1": held("bystander", KindCredential, "bystander-secret")}, contents(t, f.reopen()))
			})
		}
	}
}

// The old file is overwritten only if the store file, read back from the disk, is the file that was written.
func TestTheOldFileIsKeptWhenTheStoreFileReadBackIsNotWhatWasWritten(t *testing.T) {
	ctx := context.Background()
	weak := flushModes()[1]
	f := erasable(t, weak)
	var tampered []byte
	hook := &recorder{}
	hook.hook = func(step string) {
		if step != stepVerifyNew {
			return
		}
		data, err := os.ReadFile(f.storePath())
		require.NoError(t, err)
		data[len(data)-1] ^= 1
		tampered = data
		require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
	}
	f.store = f.open(hook.fault)

	err := f.store.EraseOwner(ctx, ownerMarker)

	require.ErrorIs(t, err, ErrCommitIncomplete, "what is on the disk is not what was written: the change is not finished")
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "and the old file is kept")
	kept, err := parseFile([]byte(files(t, f.dir)[oldName]), maxFileBytes)
	require.NoError(t, err, "whole, as it was")
	assert.NotZero(t, kept.header.generation)
	got, err := os.ReadFile(f.storePath())
	require.NoError(t, err)
	assert.True(t, bytes.Equal(tampered, got), "the store file is as it was found")
	_, err = f.store.Get(ctx, "b1")
	require.ErrorIs(t, err, ErrDamaged, "the next operation finds a store file that fails its tag, and locks")
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "and removes nothing")
}

// A generation that the store supersedes is overwritten and removed by Open, whether or not it holds a record that the
// store lacks, where the directory cannot be flushed too: no generation older than the store's is kept.
func TestOpenWipesASupersededGeneration(t *testing.T) {
	weak := flushModes()[1]
	t.Run("it holds a record that was erased", func(t *testing.T) {
		f := erasable(t, weak)
		before := f.storeBytes()
		require.NoError(t, f.store.EraseOwner(context.Background(), ownerMarker))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), before, 0o600), "an old file the change did not remove")
		wiped := newRemovals(f.dir)
		hook := &recorder{hook: wiped.observe}

		store := f.open(hook.fault)

		assert.Equal(t, Ready, store.State())
		assert.Empty(t, strayNames(t, f.dir), "it is removed")
		assert.True(t, wiped.zeroed(oldName), "after being overwritten with zeros")
	})
	t.Run("it holds nothing the store lacks", func(t *testing.T) {
		f := erasable(t, weak)
		before := f.storeBytes()
		f.put(record("c1", "other", KindCredential, "added"))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), before, 0o600))
		wiped := newRemovals(f.dir)
		hook := &recorder{hook: wiped.observe}

		store := f.open(hook.fault)

		assert.Equal(t, Ready, store.State())
		assert.Empty(t, strayNames(t, f.dir), "it is removed too")
		assert.True(t, wiped.zeroed(oldName), "after being overwritten with zeros")
	})
}

// A change that is interrupted after it made its new file, and before the old file that was there was
// removed, is completed by Open: the old file it finds holds what the change removes, and a rename over its
// name would only unname it, so it is overwritten first.
func TestOpenOverwritesTheOldFileThatAnInterruptedEraseHadNotRemovedYet(t *testing.T) {
	weak := flushModes()[1]
	f, older := erasableWithHistory(t, weak)
	gone := ciphertextOf(f, "a1", "a2")
	var crashed string
	hook := &recorder{}
	hook.hook = func(step string) {
		if step == stepRetireOld && crashed == "" {
			crashed = copyTree(t, f.dir)
		}
	}
	f.store = f.open(hook.fault)
	hook.steps = nil
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), older, 0o600), "an older generation that holds the records too")
	require.NoError(t, f.store.EraseOwner(context.Background(), ownerMarker))
	require.NotEmpty(t, crashed)
	require.Equal(t, []string{storeName, tempName, oldName}, fileNames(t, crashed), "the change had made its file and not touched the others")
	clearDirectory(t, f.dir)
	for name, data := range files(t, crashed) {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), []byte(data), 0o600))
	}
	var seen [][]byte
	opening := &recorder{}
	opening.hook = func(step string) {
		if step != stepRemoveOld {
			return
		}
		data, err := os.ReadFile(filepath.Join(f.dir, oldName))
		require.NoError(t, err)
		seen = append(seen, data)
	}

	store := f.open(opening.fault)

	require.Equal(t, Ready, store.State())
	assert.Equal(t, map[string]string{"b1": held("bystander", KindCredential, "bystander-secret")}, contents(t, store))
	require.Len(t, seen, 2, "the old file that was there was overwritten, and so was the store file that was set aside")
	for _, data := range seen {
		assert.True(t, onlyZeros(data), "each was zeros when it was removed")
	}
	assert.Empty(t, strayNames(t, f.dir))
	for _, sealed := range gone {
		requireNoneContain(t, f.dir, "the ciphertext of an erased record", sealed)
	}
}

// A rewrite that fails after the old file was set aside puts the old file back, and overwrites and removes the
// temporary file, in either mode: it is a whole generation that was never installed, and its name must not outlive the
// change as something that a power loss can bring back. The overwrite comes after the directory flush that follows the
// rename back, and where that flush cannot confirm the rename it comes anyway. The one directory that a power loss can
// leave there and that is not the store as it was has the store file absent, the temporary file zeros and the whole
// store in the old file: it is locked as damaged with nothing touched, and nothing whole has been destroyed.
func TestAFailedRewriteOverwritesAndRemovesItsTemporaryFileInEitherMode(t *testing.T) {
	ctx := context.Background()
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			f, _ := twoGenerations(t)
			before := f.storeBytes()
			olderRecords := map[string]string{
				"r1": held("alpha", KindCredential, "first"), "r2": held("alpha", KindCredential, "second"),
			}
			var events []string
			f.flush = func() (bool, error) {
				events = append(events, "flush")
				return mode.flush()
			}
			var lastSeen []byte
			hook := &recorder{also: map[string]bool{stepInstallRename: true}}
			hook.hook = func(step string) {
				events = append(events, step)
				if step == stepDiscardTemp || step == stepRemoveTemp {
					data, err := os.ReadFile(filepath.Join(f.dir, tempName))
					require.NoError(t, err)
					lastSeen = data
				}
			}
			f.store = f.open(hook.fault)
			events = nil

			err := f.store.Put(ctx, record("r9", "alpha", KindCredential, "nine"))

			require.ErrorIs(t, err, ErrIO)
			assert.Empty(t, strayNames(t, f.dir), "the old file is back and the temporary file is gone")
			assert.Equal(t, before, f.storeBytes(), "the store file is as it was")
			assert.True(t, onlyZeros(lastSeen), "the temporary file was overwritten with zeros before it was removed")
			back := slices.Index(events, stepRestoreRename)
			require.GreaterOrEqual(t, back, 0)
			assert.Equal(t, []string{stepRestoreRename, "flush", stepDiscardTemp, stepRemoveTemp}, events[back:back+4],
				"the rename back, the flush that follows it, and then the overwrite and the removal, in either mode")
			if mode.strong {
				return // The rename back is on the disk before the overwrite: no power loss can undo it.
			}

			// The directories that a power loss leaves if it undoes the rename back, and keeps the overwrite: the old
			// file under its name, and the temporary file as it was left, or removed.
			f.flush = mode.flush
			locked := f.clone(t)
			clearDirectory(t, locked.dir)
			require.NoError(t, os.WriteFile(filepath.Join(locked.dir, oldName), before, 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(locked.dir, tempName), lastSeen, 0o600))
			untouched := snapshot(t, locked.dir)

			assert.Equal(t, LockedDamaged, locked.reopen().State(), "the store file is absent, the temporary file is zeros: a locked store")
			assert.Equal(t, untouched, snapshot(t, locked.dir), "and nothing is touched")
			assert.Equal(t, string(before), files(t, locked.dir)[oldName], "the whole store is in the old file, as it was")
			assert.True(t, onlyZeros([]byte(files(t, locked.dir)[tempName])), "and the temporary file is zeros")

			removed := f.clone(t)
			clearDirectory(t, removed.dir)
			require.NoError(t, os.WriteFile(filepath.Join(removed.dir, oldName), before, 0o600))

			store := removed.reopen()

			require.Equal(t, Ready, store.State(), "with the removal kept the old file alone is the store: the generation before the change")
			assert.Equal(t, olderRecords, contents(t, store))
		})
	}
}

// A file that has another name is only unlinked, never overwritten: the erase does not hold against whoever
// made the link. Where the directory cannot be flushed that is true of the old file that was there, and of the
// store file that is set aside.
func TestAFileThatHasAnotherNameIsOnlyUnlinkedByAChangeThatRemovesARecord(t *testing.T) {
	weak := flushModes()[1]
	for _, name := range []string{oldName, storeName} {
		t.Run("the "+name+" file has another name", func(t *testing.T) {
			f, older := erasableWithHistory(t, weak)
			if name == oldName {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), older, 0o600), "an older generation that holds the records too")
			}
			original, err := os.ReadFile(filepath.Join(f.dir, name))
			require.NoError(t, err)
			elsewhere := filepath.Join(t.TempDir(), "link")
			linkOrSkip(t, filepath.Join(f.dir, name), elsewhere)

			require.NoError(t, f.store.EraseOwner(context.Background(), ownerMarker))

			left, err := os.ReadFile(elsewhere)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(original, left), "the other name still holds the file as it was: nothing was overwritten through it")
			assert.Empty(t, strayNames(t, f.dir), "and the names in the root are gone")
			assert.Equal(t, map[string]string{"b1": held("bystander", KindCredential, "bystander-secret")}, contents(t, f.reopen()))
		})
	}
}

// A temporary file that recovery makes the store's is synced, and read back against the bytes that were
// authenticated, before anything is renamed or removed on its strength: a file whose content is not yet known to
// be durable destroys nothing.
func TestRecoveryMakesARecoveredTemporaryFileDurableBeforeItRenamesItOrWipesAnythingElse(t *testing.T) {
	ctx := context.Background()
	olderRecords := map[string]string{"r1": held("alpha", KindCredential, "first")}
	newerRecords := map[string]string{"r1": held("alpha", KindCredential, "first"), "r2": held("alpha", KindCredential, "second")}
	for _, mode := range flushModes() {
		recovering := func(t *testing.T) (*fixture, map[string]string) {
			t.Helper()
			f, older := twoGenerations(t)
			f.flush = mode.flush
			newer := f.storeBytes()
			clearDirectory(t, f.dir)
			require.NoError(t, os.WriteFile(f.storePath(), older, 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), newer, 0o600))
			return f, snapshot(t, f.dir)
		}
		t.Run(mode.name+", the sync comes first", func(t *testing.T) {
			f, _ := recovering(t)
			hook := &recorder{}

			store := f.open(hook.fault)

			require.Equal(t, Ready, store.State())
			synced := slices.Index(hook.steps, stepRecoverFsync)
			require.GreaterOrEqual(t, synced, 0, "the recovered file is synced")
			for _, later := range []string{stepRecoverPark, stepRecoverRestore, stepRecoverOld} {
				if at := slices.Index(hook.steps, later); at >= 0 {
					assert.Less(t, synced, at, "before %s", later)
				}
			}
		})
		t.Run(mode.name+", a sync that fails destroys nothing", func(t *testing.T) {
			f, before := recovering(t)
			hook := &recorder{also: map[string]bool{stepRecoverFsync: true}}

			_, err := open(ctx, f.root, f.custody, f.clock.Now, hook.fault, withFlush(mode.flush))

			require.ErrorIs(t, err, ErrIO)
			assert.Equal(t, before, snapshot(t, f.dir), "nothing was renamed or removed")
			assert.Equal(t, newerRecords, contents(t, f.reopen()), "and the next Open completes it")
		})
		t.Run(mode.name+", a file that is not the one that was authenticated is not installed", func(t *testing.T) {
			f, _ := recovering(t)
			hook := &recorder{}
			hook.hook = func(step string) {
				if step != stepRecoverFsync {
					return
				}
				data, err := os.ReadFile(filepath.Join(f.dir, tempName))
				require.NoError(t, err)
				data[len(data)-1] ^= 1
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), data, 0o600))
			}

			_, err := open(ctx, f.root, f.custody, f.clock.Now, hook.fault, withFlush(mode.flush))

			require.ErrorIs(t, err, ErrIO)
			store := f.reopen()
			assert.Equal(t, Ready, store.State())
			assert.Equal(t, olderRecords, contents(t, store), "the store file was not replaced, and the file that changed was removed")
			assert.Empty(t, strayNames(t, f.dir))
		})
	}
}

// A change that removes or replaces a record never answers nil while the generation that held the record still
// exists under the root. Where the overwrite fails the answer says so, and so does a retry whose look at the
// directory fails and a retry whose settlement cannot remove it; the retry that answers nil has finished the erase.
func TestADestructiveChangeNeverAnswersNilWhileTheErasedGenerationIsStillUnderTheRoot(t *testing.T) {
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			for _, c := range destructiveChanges() {
				t.Run(c.name, func(t *testing.T) {
					f := erasable(t, mode)
					gone := ciphertextOf(f, c.removed...)
					hook := &recorder{}
					f.store = f.open(hook.fault)
					stillThere := func(when string) {
						t.Helper()
						assert.NotEmpty(t, filesContaining(t, f.dir, gone[0]), "the erased generation is still under the root %s", when)
					}

					hook.also = map[string]bool{stepWipeOld: true}
					require.ErrorIs(t, c.change(f), ErrCommitIncomplete, "the overwrite failed: the answer says so")
					stillThere("after the overwrite failed")

					hook.also = map[string]bool{stepLook: true}
					require.ErrorIs(t, c.change(f), ErrIO, "a retry whose look at the directory fails says so")
					stillThere("after the look failed")

					hook.also = map[string]bool{stepRecoverOld: true}
					require.ErrorIs(t, c.change(f), ErrIO, "a retry whose settlement cannot remove it says so")
					stillThere("after the settlement failed")

					hook.also = nil
					require.NoError(t, c.change(f), "the retry that can finish the erase finishes it")
					for _, sealed := range gone {
						requireNoneContain(t, f.dir, "the ciphertext of an erased record, after the call answered nil", sealed)
					}
					assert.Empty(t, strayNames(t, f.dir))
					assert.Equal(t, c.left, contents(t, f.reopen()))
				})
			}
		})
	}
}
