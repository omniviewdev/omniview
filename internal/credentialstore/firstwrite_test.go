package credentialstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The first write makes a key and then a file, and a failure or a crash between the two, and a
// failure of the cleanup that follows, must never leave a store that is stuck or a key that blocks
// the next first write. These tests make every step fail, every cleanup fail, and the retry fail
// too, and check what is left each time.

// recordedKey is what the lock file holds: the id of the key of a first write that has not
// finished, or nothing.
func recordedKey(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, lockName))
	require.NoError(t, err)
	return string(data)
}

// firstPut is the record that every first write in these tests writes.
func firstPut() Record { return record("r1", "alpha", KindCredential, "one") }

func firstContents() map[string]string {
	return map[string]string{"r1": held("alpha", KindCredential, "one")}
}

// custodyCreate is the one fault that is not a step: the custody cannot make the key.
const custodyCreate = "custody-create"

// firstWriteSteps are the steps of a first write that works, and the custody's failure to make the key.
func firstWriteSteps(t *testing.T) []string {
	t.Helper()
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{}
	f.store = f.open(hook.fault)
	require.NoError(t, f.store.Put(context.Background(), firstPut()))
	return append(hook.steps, custodyCreate)
}

// firstWriteFaults is what is broken in a case: the step that fails, and what else is: the delete of
// the key in the custody, and the removal of the temporary file.
type firstWriteFaults struct {
	step         string
	deleteFails  bool
	discardFails bool
}

func (c firstWriteFaults) name(restart bool) string {
	return fmt.Sprintf("%s, delete of the key fails %t, removal of the temporary file fails %t, restart %t",
		c.step, c.deleteFails, c.discardFails, restart)
}

// arm makes the failures of the case.
func (c firstWriteFaults) arm(f *fixture, hook *recorder) {
	hook.also = map[string]bool{}
	var create, remove error
	if c.step == custodyCreate {
		create = errInjected
	} else {
		hook.also[c.step] = true
	}
	if c.deleteFails {
		remove = errInjected
	}
	if c.discardFails {
		hook.also[stepDiscardTemp] = true
	}
	f.custody.set(nil, create, remove)
}

// firstWriteCases are every step that can fail, with and without each of the cleanups failing too.
func firstWriteCases(t *testing.T) []firstWriteFaults {
	t.Helper()
	var cases []firstWriteFaults
	for _, step := range firstWriteSteps(t) {
		for _, deleteFails := range []bool{false, true} {
			for _, discardFails := range []bool{false, true} {
				cases = append(cases, firstWriteFaults{step: step, deleteFails: deleteFails, discardFails: discardFails})
			}
		}
	}
	return cases
}

// requireSound checks what holds after any step of a first write, whatever failed in it: the store is not
// locked, there is at most one key, a file never outlives its key, and a key that no file refers to is
// recorded, so that the next first write can use it.
func requireSound(t *testing.T, f *fixture, when string) {
	t.Helper()
	assert.Contains(t, []State{Empty, Ready}, f.store.State(), "%s: the store is not locked", when)
	keys := f.custody.keyIDs()
	assert.LessOrEqual(t, len(keys), 1, "%s: at most one key", when)
	referred := false
	for name, data := range files(t, f.dir) {
		if name != storeName && name != tempName {
			continue
		}
		image, err := parseFile([]byte(data), maxFileBytes)
		if err != nil {
			continue // Not a generation: it refers to no key.
		}
		referred = true
		assert.Contains(t, keys, image.header.keyID, "%s: %s has its key", when, name)
	}
	if len(keys) == 1 && !referred {
		assert.Equal(t, string(keys[0]), recordedKey(t, f.dir), "%s: a key that no file refers to is recorded", when)
	}
}

// requireFinished checks that a first write that is made again with nothing failing ends in one key and one
// store, whatever happened before.
func requireFinished(t *testing.T, f *fixture, when string) {
	t.Helper()
	assert.Equal(t, Ready, f.store.State(), when)
	assert.Equal(t, firstContents(), contents(t, f.store), "%s: the record is there", when)
	keys := f.custody.keyIDs()
	require.Len(t, keys, 1, "%s: one key", when)
	assert.Equal(t, keys[0], f.image().header.keyID, "%s: it is the store's", when)
	assert.Empty(t, recordedKey(t, f.dir), "%s: no key is recorded: the first write is over", when)
	assert.Empty(t, strayNames(t, f.dir), "%s: nothing is left beside the store file", when)
	assert.Equal(t, firstContents(), contents(t, f.reopen()), "%s: and a restart finds the same", when)
}

// runFirstWrite makes the first write fail as the case says, optionally restarts, optionally makes it fail
// again at retryStep with the same cleanups failing, and then makes it with nothing failing.
func runFirstWrite(t *testing.T, c firstWriteFaults, restart bool, retryStep string) {
	t.Helper()
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{}
	f.store = f.open(hook.fault)
	c.arm(f, hook)

	err := f.store.Put(ctx, firstPut())

	require.Error(t, err, "the step that was made to fail failed the write")
	require.True(t, errors.Is(err, ErrIO) || errors.Is(err, ErrCommitIncomplete) || errors.Is(err, ErrLocked), "the error says what happened")
	requireSound(t, f, "after the first failure")

	if restart {
		hook.also = nil
		f.store = f.open(hook.fault)
		requireSound(t, f, "after a restart")
	}
	if retryStep != "" {
		c.step = retryStep
		c.arm(f, hook)
		_ = f.store.Put(ctx, firstPut()) // It fails, or it does not reach the step: what matters is what is left.
		requireSound(t, f, "after the retry that failed as well")
	}

	hook.also = nil
	f.custody.set(nil, nil, nil)
	require.NoError(t, f.store.Put(ctx, firstPut()), "a first write made again with nothing failing works")
	requireFinished(t, f, "at the end")
}

func TestAFirstWriteThatFailsAtAnyStepEvenWhenItsCleanupFailsIsMadeAgainWithOneKey(t *testing.T) {
	for _, c := range firstWriteCases(t) {
		for _, restart := range []bool{false, true} {
			t.Run(c.name(restart), func(t *testing.T) { runFirstWrite(t, c, restart, "") })
		}
	}
}

func TestAFirstWriteThatFailsAgainAtTheSameStepIsStillMadeAgainWithOneKey(t *testing.T) {
	requireEveryFirstWriteThatFailsAgainIsMadeAgain(t, false)
}

func TestAFirstWriteThatFailsAgainAtTheSameStepAfterARestartIsStillMadeAgainWithOneKey(t *testing.T) {
	requireEveryFirstWriteThatFailsAgainIsMadeAgain(t, true)
}

func requireEveryFirstWriteThatFailsAgainIsMadeAgain(t *testing.T, restart bool) {
	t.Helper()
	for _, c := range firstWriteCases(t) {
		t.Run(c.name(restart), func(t *testing.T) { runFirstWrite(t, c, restart, c.step) })
	}
}

func TestEveryPairOfFaultsInAFirstWriteEndsInOneKeyAndOneStore(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every step that fails the first time, with every step that fails the second")
	}
	steps := firstWriteSteps(t)
	for _, c := range firstWriteCases(t) {
		for _, restart := range []bool{false, true} {
			for _, retry := range steps {
				t.Run(c.name(restart)+", then "+retry, func(t *testing.T) { runFirstWrite(t, c, restart, retry) })
			}
		}
	}
}

// fixtureFrom is a fixture in a directory of its own that holds the files of dir and the keys of custody:
// what a restart finds after a process died.
func fixtureFrom(t *testing.T, dir string, custody *fakeCustody) *fixture {
	t.Helper()
	f := newFixtureIn(t, flushModes()[0])
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, entry.Name()), data, 0o600))
	}
	f.custody = custody
	f.reopen()
	return f
}

func TestAProcessThatDiesBeforeTheFileIsInPlaceLeavesAStoreThatTheNextOpenAndPutFinish(t *testing.T) {
	requireEveryDeathOfAFirstWriteIsFinished(t, true)
}

func TestAProcessThatDiesFromTheRenameOnLeavesAStoreThatTheNextOpenAndPutFinish(t *testing.T) {
	requireEveryDeathOfAFirstWriteIsFinished(t, false)
}

// requireEveryDeathOfAFirstWriteIsFinished kills a first write before each of its steps, restarts it, and makes it
// again, with each of the steps failing in turn: the deaths before the rename that puts the file in place, or from it on.
func requireEveryDeathOfAFirstWriteIsFinished(t *testing.T, early bool) {
	t.Helper()
	ctx := context.Background()
	var taken, snapshots []string
	var custodies []*fakeCustody
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{}
	hook.hook = func(step string) {
		taken = append(taken, step)
		snapshots = append(snapshots, copyTree(t, f.dir))
		custodies = append(custodies, f.custody.clone())
	}
	f.store = f.open(hook.fault)
	require.NoError(t, f.store.Put(ctx, firstPut()))
	taken = append(taken, "done")
	snapshots = append(snapshots, copyTree(t, f.dir))
	custodies = append(custodies, f.custody.clone())

	retries := append([]string{""}, firstWriteSteps(t)...)
	split := slices.Index(taken, stepInstallRename)
	for i, crashed := range snapshots {
		if (i < split) != early {
			continue
		}
		for _, retry := range retries {
			t.Run("dies before "+taken[i]+", then "+retry, func(t *testing.T) {
				g := fixtureFrom(t, crashed, custodies[i].clone())
				after := &recorder{}
				g.store = g.open(after.fault)
				requireSound(t, g, "after the restart")
				if retry != "" {
					c := firstWriteFaults{step: retry, deleteFails: false, discardFails: false}
					c.arm(g, after)
					_ = g.store.Put(ctx, firstPut())
					requireSound(t, g, "after the retry that failed")
				}

				after.also = nil
				g.custody.set(nil, nil, nil)
				require.NoError(t, g.store.Put(ctx, firstPut()))
				requireFinished(t, g, "at the end")
			})
		}
	}
}

func TestAFirstWriteWhoseTemporaryFileCannotBeRemovedKeepsItsKeyAndTheFileBecomesTheStore(t *testing.T) {
	ctx := context.Background()
	for name, next := range map[string]func(f *fixture) *Store{
		"the next Open":                   func(f *fixture) *Store { return f.reopen() },
		"the next call on the same store": func(f *fixture) *Store { return f.store },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			hook := &recorder{also: map[string]bool{stepInstallRename: true, stepDiscardTemp: true}}
			f.store = f.open(hook.fault)

			require.ErrorIs(t, f.store.Put(ctx, firstPut()), ErrIO)

			keys := f.custody.keyIDs()
			require.Len(t, keys, 1, "the key stays while a file that names it is there")
			assert.Equal(t, []string{tempName}, strayNames(t, f.dir), "the temporary file is whole, and complete")
			assert.Equal(t, Empty, f.store.State())

			hook.also = nil
			store := next(f)
			requireSecret(t, store, "r1", "one")

			assert.Equal(t, Ready, store.State(), "the file is the store's: it is not locked for a missing key")
			assert.Equal(t, keys, f.custody.keyIDs())
			assert.Equal(t, keys[0], f.image().header.keyID)
			assert.Empty(t, recordedKey(t, f.dir), "and the first write is over")
			assert.Empty(t, strayNames(t, f.dir))
		})
	}
}

func TestAKeyThatCouldNotBeDeletedIsUsedAgainByTheNextFirstWriteAfterARestart(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{also: map[string]bool{stepTempWrite: true}}
	f.store = f.open(hook.fault)
	f.custody.set(nil, nil, errInjected)
	require.ErrorIs(t, f.store.Put(ctx, firstPut()), ErrIO)
	left := f.custody.keyIDs()
	require.Len(t, left, 1)

	hook.also = nil
	f.custody.set(nil, nil, nil)
	f.reopen()
	require.NoError(t, f.store.Put(ctx, firstPut()))

	assert.Equal(t, left, f.custody.keyIDs(), "a restarted process found the key by its record, and made no other")
	assert.Equal(t, left[0], f.image().header.keyID)
}

func TestARecordedKeyThatTheCustodyDoesNotHaveIsMadeAgainUnderTheSameId(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	id := keycustody.NewKeyID()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, lockName), []byte(id), 0o600))

	require.NoError(t, f.store.Put(ctx, firstPut()))

	assert.Equal(t, id, f.image().header.keyID, "the id that was recorded is the key's")
	assert.Equal(t, []keycustody.KeyID{id}, f.custody.keyIDs())
	assert.Empty(t, recordedKey(t, f.dir))
}

func TestARecordThatIsNotAKeyIdIsIgnoredAndOverwritten(t *testing.T) {
	ctx := context.Background()
	valid := string(keycustody.NewKeyID())
	for name, content := range map[string]string{
		"not hexadecimal":       "this is not the id of a key, but it is not short",
		"too short":             valid[:len(valid)-1],
		"followed by more":      valid + "0",
		"in capitals":           "ABCDEF0123456789ABCDEF0123456789",
		"a path out of the dir": "../../../../../../../../../../etc",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, lockName), []byte(content), 0o600))

			require.NoError(t, f.store.Put(ctx, firstPut()))

			requireFinished(t, f, name)
			assert.NotEqual(t, content, string(f.image().header.keyID))
		})
	}
}

func TestARecordedKeyThatIsDamagedIsLeftWhereItIsAndTheWriteGoesOnUnderANewId(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	damaged := keycustody.NewKeyID()
	_, err := f.custody.Create(ctx, damaged)
	require.NoError(t, err)
	f.custody.failOpenOf(damaged, keycustody.ErrDamaged)
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, lockName), []byte(damaged), 0o600))

	require.NoError(t, f.store.Put(ctx, firstPut()))

	assert.NotEqual(t, damaged, f.image().header.keyID, "the store is under a key of its own")
	assert.Contains(t, f.custody.keyIDs(), damaged, "the damaged one is left where it is: nothing deletes a key that it did not make")
	assert.Len(t, f.custody.keyIDs(), 2)
	assert.Empty(t, recordedKey(t, f.dir))
	assert.Equal(t, firstContents(), contents(t, f.reopen()))
}

func TestARecordedKeyWhoseCustodyIsLockedIsKeptUntilItIsNot(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{also: map[string]bool{stepTempWrite: true}}
	f.store = f.open(hook.fault)
	f.custody.set(nil, nil, errInjected)
	require.ErrorIs(t, f.store.Put(ctx, firstPut()), ErrIO)
	left := f.custody.keyIDs()
	hook.also = nil

	f.custody.set(keycustody.ErrLocked, nil, nil)
	err := f.store.Put(ctx, firstPut())
	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, err, ErrCustodyLocked)
	assert.Equal(t, string(left[0]), recordedKey(t, f.dir), "the record is kept")
	assert.Equal(t, left, f.custody.keyIDs(), "and so is the key")

	f.custody.set(nil, nil, nil)
	require.NoError(t, f.store.Put(ctx, firstPut()))
	assert.Equal(t, left[0], f.image().header.keyID, "the same key, once the custody is open")
}

func TestARecordThatCouldNotBeRemovedIsRemovedByTheNextOperationOfTheSameStore(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	hook := &recorder{also: map[string]bool{stepIntentClear: true}}
	f.store = f.open(hook.fault)

	require.ErrorIs(t, f.store.Put(ctx, firstPut()), ErrCommitIncomplete, "the file is in place; the record of its key is not yet gone")
	assert.Equal(t, Ready, f.store.State())
	assert.NotEmpty(t, recordedKey(t, f.dir))

	hook.also = nil
	requireSecret(t, f.store, "r1", "one")

	assert.Empty(t, recordedKey(t, f.dir), "the next operation, a read, removed it")
}

// A key is deleted only by the call that made it. The lock file is a plain file that anyone who can write the
// state root can write, so a record may name a key that another store needs; the first write that fails must
// not take that key away.
func TestAFailedFirstWriteNeverDeletesAKeyThatARecordNamesAndAnotherStoreNeeds(t *testing.T) {
	ctx := context.Background()
	for _, step := range firstWriteSteps(t) {
		if step == custodyCreate || step == stepIntentWrite {
			continue // Neither is reached: the key that the record names exists, and is not recorded again.
		}
		t.Run("fails at "+step, func(t *testing.T) {
			a := newFixtureIn(t, flushModes()[0])
			a.put(record("a1", "alpha", KindCredential, "a-secret"))
			aKey := a.image().header.keyID

			b := newFixtureIn(t, flushModes()[0])
			b.custody = a.custody // One custody holds both keys.
			require.NoError(t, os.WriteFile(filepath.Join(b.dir, lockName), []byte(aKey), 0o600))
			hook := &recorder{also: map[string]bool{step: true}}
			b.store = b.open(hook.fault)

			require.Error(t, b.store.Put(ctx, firstPut()))

			assert.Contains(t, a.custody.keyIDs(), aKey, "the key of the other store is still in the custody")
			reopened := a.reopen()
			assert.Equal(t, Ready, reopened.State(), "and the other store still opens")
			requireSecret(t, reopened, "a1", "a-secret")
		})
	}
}

func TestAFailedFirstWriteNeverDeletesAKeyThatARecordNamesAndTheCustodyCallsDamaged(t *testing.T) {
	ctx := context.Background()
	a := newFixtureIn(t, flushModes()[0])
	a.put(record("a1", "alpha", KindCredential, "a-secret"))
	aKey := a.image().header.keyID
	b := newFixtureIn(t, flushModes()[0])
	b.custody = a.custody
	require.NoError(t, os.WriteFile(filepath.Join(b.dir, lockName), []byte(aKey), 0o600))
	a.custody.failOpenOf(aKey, keycustody.ErrDamaged) // Once, for the first write that looks at it.
	hook := &recorder{also: map[string]bool{stepTempCreate: true}}
	b.store = b.open(hook.fault)

	require.Error(t, b.store.Put(ctx, firstPut()))

	a.custody.failOpenOf(aKey, nil)
	assert.Contains(t, a.custody.keyIDs(), aKey, "a key that is called damaged is not deleted for it")
	assert.Equal(t, Ready, a.reopen().State())
}

// What a planted record can do, and what it is documented to be able to do: this store is made under the key of
// another, which is used and never deleted. It needs a writer with the user's own rights.
func TestAPlantedRecordCanCauseTheReuseOfAnExistingKeyAndNothingMore(t *testing.T) {
	ctx := context.Background()
	a := newFixtureIn(t, flushModes()[0])
	a.put(record("a1", "alpha", KindCredential, "a-secret"))
	aKey := a.image().header.keyID
	b := newFixtureIn(t, flushModes()[0])
	b.custody = a.custody
	b.reopen()
	require.NoError(t, os.WriteFile(filepath.Join(b.dir, lockName), []byte(aKey), 0o600))

	require.NoError(t, b.store.Put(ctx, firstPut()))

	assert.Equal(t, aKey, b.image().header.keyID, "the record named an existing key and the new store uses it")
	assert.Equal(t, []keycustody.KeyID{aKey}, a.custody.keyIDs(), "no key was made or deleted")
	assert.Equal(t, Ready, a.reopen().State(), "the other store still opens")
	assert.Empty(t, recordedKey(t, b.dir))
}

// A lock file that has another name is shared: the record is neither written to it nor trusted from it.
func TestALockFileThatHasAnotherNameIsNeitherWrittenToNorTrusted(t *testing.T) {
	ctx := context.Background()
	for name, planted := range map[string]func(t *testing.T, f *fixture) []byte{
		"it holds something else": func(*testing.T, *fixture) []byte {
			return []byte("a file that something else keeps, and that is not a lock")
		},
		"it holds the id of a key that exists": func(t *testing.T, f *fixture) []byte {
			id := keycustody.NewKeyID()
			_, err := f.custody.Create(ctx, id)
			require.NoError(t, err)
			return []byte(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			content := planted(t, f)
			kept := filepath.Join(t.TempDir(), "kept")
			require.NoError(t, os.WriteFile(kept, content, 0o600))
			lock := filepath.Join(f.dir, lockName)
			require.NoError(t, os.Remove(lock))
			linkOrSkip(t, kept, lock)
			before := f.custody.keyIDs()

			store := f.reopen()
			require.Equal(t, Empty, store.State())
			require.NoError(t, store.Put(ctx, firstPut()))

			left, err := os.ReadFile(kept)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(content, left), "the file that the lock file shares is as it was: nothing was written to it")
			assert.NotContains(t, before, f.image().header.keyID, "and what it holds is not a record: the store is under a key of its own")
			assert.Equal(t, firstContents(), contents(t, f.reopen()))
		})
	}
}

// A record that cannot be read is no record.
func TestARecordThatCannotBeReadIsNoRecord(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	id := keycustody.NewKeyID()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, lockName), []byte(id), 0o600))
	unlock, err := f.store.lockDirectory(context.Background())
	require.NoError(t, err)
	defer unlock()
	found, recorded := f.store.pendingKey()
	require.True(t, recorded)
	require.Equal(t, id, found)

	require.NoError(t, f.store.lockFile.Close(), "the descriptor can no longer be read")

	_, recorded = f.store.pendingKey()
	assert.False(t, recorded, "a read that fails is no record")
}

// With no custody nothing is recorded: the first write is refused before it writes anywhere.
func TestAPutWithNoCustodyLeavesNoRecord(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	store, err := open(context.Background(), f.root, keycustody.Unavailable{}, f.clock.Now, nil, f.options()...)
	require.NoError(t, err)

	err = store.Put(context.Background(), firstPut())

	require.ErrorIs(t, err, ErrNoCustody)
	require.ErrorIs(t, err, ErrLocked)
	assert.Empty(t, recordedKey(t, f.dir), "no id of a key that does not exist is left in the lock file")
	assert.Empty(t, f.custody.keyIDs())
}

// A file that something else put at the temporary name after the settlement is not this write's: the exclusive
// create refuses it, and the write does not overwrite or remove it.
func TestAFileThatAppearsAtTheTemporaryNameIsNotRemovedByTheWriteThatCouldNotMakeIt(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(record("r1", "alpha", KindCredential, "one"))
	foreign := []byte("a file that something else put here after the settlement")
	hook := &recorder{}
	hook.hook = func(step string) {
		if step == stepTempCreate {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), foreign, 0o600))
		}
	}
	f.store = f.open(hook.fault)
	hook.steps = nil

	err := f.store.Put(context.Background(), record("r2", "alpha", KindCredential, "two"))

	require.ErrorIs(t, err, ErrIO)
	left, readErr := os.ReadFile(filepath.Join(f.dir, tempName))
	require.NoError(t, readErr, "the file is still there")
	assert.True(t, bytes.Equal(foreign, left), "and as it was")
	assert.NotContains(t, hook.steps, stepDiscardTemp, "the write did not make it, so it did not try to remove it")
}

// The id of a first write's key is on the disk, with the name of the lock file that holds it, before the key is made.
func TestTheRecordOfAFirstWritesKeyIsFlushedWithItsDirectoryBeforeTheKeyIsMade(t *testing.T) {
	var events []string
	f := newFixtureIn(t, flushModes()[0])
	f.flush = func() (bool, error) {
		events = append(events, "flush")
		return true, nil
	}
	hook := &recorder{hook: func(step string) { events = append(events, step) }}
	f.store = f.open(hook.fault)
	events = nil

	require.NoError(t, f.store.Put(context.Background(), firstPut()))

	written, created := slices.Index(events, stepIntentWrite), slices.Index(events, stepTempCreate)
	require.True(t, written >= 0 && created > written, "the record is written, and then the file is made")
	assert.Contains(t, events[written:created], "flush", "the directory is flushed after the record is written, and before the file, whose key is made in between")
}
