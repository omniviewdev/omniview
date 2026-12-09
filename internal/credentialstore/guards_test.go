package credentialstore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// linkOrSkip makes a hard link, or skips the test where the file system has none.
func linkOrSkip(t *testing.T, existing, name string) {
	t.Helper()
	if err := os.Link(existing, name); err != nil {
		t.Skipf("hard links are not available here: %v", err)
	}
}

// twoGenerations is a fixture whose store file is the second generation, with the bytes of the first.
func twoGenerations(t *testing.T) (*fixture, []byte) {
	t.Helper()
	f := newFixtureIn(t, flushModes()[0])
	f.put(record("r1", "alpha", KindCredential, "first"))
	older := f.storeBytes()
	f.put(record("r2", "alpha", KindCredential, "second"))
	return f, older
}

// A name that is another name of a file that matters must never turn a wipe into the loss of that file:
// the overwrite goes through every name. Whoever makes such a name can write the state root, which is the
// same user, who could delete the store anyway; it must still not become data loss.
func TestAWipeNeverOverwritesAFileThatHasAnotherName(t *testing.T) {
	shapes := map[string]func(t *testing.T, f *fixture, older []byte) (other string, want []byte){
		"the old file is the store file under another name": func(t *testing.T, f *fixture, _ []byte) (string, []byte) {
			linkOrSkip(t, f.storePath(), filepath.Join(f.dir, oldName))
			return f.storePath(), f.storeBytes()
		},
		"the temporary file is the store file under another name": func(t *testing.T, f *fixture, _ []byte) (string, []byte) {
			linkOrSkip(t, f.storePath(), filepath.Join(f.dir, tempName))
			return f.storePath(), f.storeBytes()
		},
		"the old file is an older generation that something else keeps": func(t *testing.T, f *fixture, older []byte) (string, []byte) {
			other := filepath.Join(t.TempDir(), "kept")
			require.NoError(t, os.WriteFile(other, older, 0o600))
			linkOrSkip(t, other, filepath.Join(f.dir, oldName))
			return other, older
		},
		"the temporary file is a leftover that something else keeps": func(t *testing.T, f *fixture, _ []byte) (string, []byte) {
			other := filepath.Join(t.TempDir(), "kept")
			leftover := []byte("a leftover that is not a generation")
			require.NoError(t, os.WriteFile(other, leftover, 0o600))
			linkOrSkip(t, other, filepath.Join(f.dir, tempName))
			return other, leftover
		},
	}
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			f, older := twoGenerations(t)
			store := f.storeBytes()
			other, want := shape(t, f, older)

			opened := f.reopen()

			assert.Equal(t, Ready, opened.State())
			assert.Empty(t, strayNames(t, f.dir), "the leftover names are gone")
			assert.True(t, bytes.Equal(store, f.storeBytes()), "the store file is as it was: not a byte of it was overwritten")
			kept, err := os.ReadFile(other)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(want, kept), "and so is the file that the name shared")
			assert.Equal(t, map[string]string{
				"r1": held("alpha", KindCredential, "first"), "r2": held("alpha", KindCredential, "second"),
			}, contents(t, opened))
		})
	}
}

// A copy of the store file that a backup keeps as a hard link is not zeroed by the change that replaces the file.
func TestAHardLinkedBackupOfTheStoreFileSurvivesTheChangeThatReplacesIt(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(record("r1", "alpha", KindCredential, "first"))
	first := f.storeBytes()
	backup := filepath.Join(t.TempDir(), "backup")
	linkOrSkip(t, f.storePath(), backup)

	f.put(record("r2", "alpha", KindCredential, "second"))

	kept, err := os.ReadFile(backup)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(first, kept), "the backup still holds the generation it was made of")
	assert.Empty(t, strayNames(t, f.dir), "and the old name is gone")
}

func TestTheStoreFileIsNeverOverwrittenThroughAnyNameWhateverItsNumberOfNamesSays(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(record("r1", "alpha", KindCredential, "first"))
	store, identity, err := f.root.OpenPrivateFile(storeName, os.O_RDWR)
	require.NoError(t, err)
	defer store.Close()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "other"), []byte("another file"), 0o600))
	other, otherIdentity, err := f.root.OpenPrivateFile("other", os.O_RDWR)
	require.NoError(t, err)
	defer other.Close()

	assert.False(t, f.store.mayOverwrite(store, identity), "the store file has one name here, and is the store file: the file system's count is not all that is asked")
	assert.True(t, f.store.mayOverwrite(other, otherIdentity), "a file that has one name and is not the store file may be")
}

// A cleanup that failed part way is done again by the next operation of the handle that saw it fail, though what a
// look at the directory shows is a layout that handle would otherwise accept. A read does not wait for it, because the
// newest generation is in place and authenticated; a change does.
func TestAFailedCleanupIsRetriedByALiveHandleAtItsNextOperation(t *testing.T) {
	ctx := context.Background()
	f, older := twoGenerations(t)
	hook := &recorder{}
	f.store = f.open(hook.fault)
	// Beside the store file: an older generation, which is to be wiped, and a leftover that is not a generation.
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), older, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), []byte("a leftover"), 0o600))
	hook.also = map[string]bool{stepRecoverOld: true}

	got, err := f.store.Get(ctx, "r1")

	require.NoError(t, err, "a leftover that cannot be removed does not fail a read")
	assert.Equal(t, digest("first"), digest(string(got.Secret())))
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "the leftover is gone, and the old generation is there: its wipe failed")
	_, err = f.store.List(ctx, "", "")
	require.NoError(t, err, "nor does it fail the next one")
	require.ErrorIs(t, f.store.Put(ctx, record("r9", "alpha", KindCredential, "nine")), ErrIO, "a change waits for it")
	assert.Equal(t, []string{oldName}, strayNames(t, f.dir))

	hook.also = nil
	requireSecret(t, f.store, "r1", "first")

	assert.Empty(t, strayNames(t, f.dir), "the very next operation on the same handle finished the cleanup")
}

// A handle that holds a generation does not write the next one over a file that is not that generation, whatever
// the start of the file says.
func TestAHandleNeverWritesOverAStoreFileThatChangedUnderIt(t *testing.T) {
	ctx := context.Background()
	tampers := map[string]func(data []byte){
		"its tag":              func(data []byte) { data[len(data)-1] ^= 1 },
		"the body of a record": func(data []byte) { data[len(data)-fileTagSize-1] ^= 1 },
	}
	changes := map[string]func(s *Store) error{
		"a put":    func(s *Store) error { return s.Put(ctx, record("r3", "alpha", KindCredential, "third")) },
		"a delete": func(s *Store) error { return s.Delete(ctx, "r1") },
		"an erase": func(s *Store) error { return s.EraseOwner(ctx, "alpha") },
		"a reown":  func(s *Store) error { _, err := s.Reown(ctx); return err },
	}
	for tamperName, tamper := range tampers {
		for changeName, change := range changes {
			t.Run(tamperName+", "+changeName, func(t *testing.T) {
				f, _ := twoGenerations(t)
				damaged := f.storeBytes()
				tamper(damaged)
				require.NoError(t, os.WriteFile(f.storePath(), damaged, 0o600))

				err := change(f.store)

				require.ErrorIs(t, err, ErrDamaged)
				require.ErrorIs(t, err, ErrLocked)
				assert.Equal(t, LockedDamaged, f.store.State())
				assert.True(t, bytes.Equal(damaged, f.storeBytes()), "the damaged file was not written over: it is there to be looked at")
				assert.Empty(t, strayNames(t, f.dir), "and nothing was made beside it")
			})
		}
	}
}

// A key that the custody made again under the id of the store's key is not the key the file was sealed with.
func TestAKeyThatWasReplacedUnderALiveHandleIsNeverSignedWith(t *testing.T) {
	ctx := context.Background()
	f, _ := twoGenerations(t)
	sealedBefore := f.storeBytes()
	f.custody.replaceKey(f.image().header.keyID)

	err := f.store.Put(ctx, record("r3", "alpha", KindCredential, "third"))

	require.ErrorIs(t, err, ErrDamaged)
	assert.Equal(t, LockedDamaged, f.store.State())
	assert.True(t, bytes.Equal(sealedBefore, f.storeBytes()), "the file was not rewritten under a key that cannot open its records")
}

func TestAPutOnALockedStoreAnswersTheLockWithoutReadingTheClock(t *testing.T) {
	ctx := context.Background()
	f := newFixtureIn(t, flushModes()[0])
	f.put(record("r1", "alpha", KindCredential, "first"))
	f.custody.set(keycustody.ErrLocked, nil, nil)
	reads := 0
	clock := func() time.Time {
		reads++
		return f.clock.Now()
	}
	locked, err := open(ctx, f.root, f.custody, clock, nil, f.options()...)
	require.NoError(t, err)
	require.Equal(t, LockedCustodyLocked, locked.State())

	err = locked.Put(ctx, record("r2", "alpha", KindCredential, "second"))

	require.ErrorIs(t, err, ErrCustodyLocked)
	assert.Zero(t, reads, "a call that is refused does not ask for the time")
}

// Where a rename returns only when it is on the disk (Windows), no flush is needed to know that the new name is
// there, and the old file is wiped; the mode is a parameter here, and the same on every platform.
func TestARenameThatWritesThroughIsKnownToBeOnTheDiskWithoutAFlush(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	hook := &recorder{}

	store, err := open(ctx, f.root, f.custody, f.clock.Now, hook.fault, withFlush(flushUnsupported), withWriteThrough())

	require.NoError(t, err)
	require.NoError(t, store.Put(ctx, record("r1", "alpha", KindCredential, "first")))
	require.NoError(t, store.Put(ctx, record("r2", "alpha", KindCredential, "second")))
	assert.Contains(t, hook.steps, stepWipeOld, "the old file was overwritten: the rename is known to be on the disk")
	assert.Empty(t, strayNames(t, f.dir))
}
