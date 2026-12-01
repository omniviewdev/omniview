package credentialstore

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// plugins is a fixture with records of three owners, two of them for the plugin that is uninstalled.
func plugins(t *testing.T) *fixture {
	t.Helper()
	f := newFixtureIn(t, flushModes()[0])
	f.put(
		sentinelRecord("a1", secretOne, metaOne),
		record("a2", ownerMarker, KindBinding, secretTwo),
		record("b1", "bystander", KindCredential, "bystander-secret"),
		record("c1", "other", KindCredential, "other-secret"),
	)
	return f
}

func TestEraseOwnerRemovesExactlyThatOwnersRecordsAndLeavesNothingOfThemOnDisk(t *testing.T) {
	f := plugins(t)
	ctx := context.Background()
	image := f.image()
	erased := [][]byte{image.entries[0].payload, image.entries[0].wrapped, image.entries[1].payload, image.entries[1].wrapped}
	kept := image.entries[2].payload
	generation := image.header.generation

	require.NoError(t, f.store.EraseOwner(ctx, ownerMarker))

	assert.Equal(t, map[string]string{
		"b1": held("bystander", KindCredential, "bystander-secret"),
		"c1": held("other", KindCredential, "other-secret"),
	}, contents(t, f.store), "the other owners' records are as they were")
	for _, ciphertext := range erased {
		requireNoneContain(t, f.dir, "the ciphertext of an erased record", ciphertext)
	}
	assert.Equal(t, []string{storeName}, filesContaining(t, f.dir, kept), "a record of another owner is untouched")
	assert.Empty(t, filesContaining(t, f.dir, []byte(ownerMarker)), "the owner's name is gone from the file as well")
	requireNoPlaintext(t, f.dir, "after the erase")
	assert.Equal(t, generation+1, f.image().header.generation)
	assert.Empty(t, strayNames(t, f.dir))
	assert.Equal(t, contents(t, f.store), contents(t, f.reopen()), "and a restart finds the same")
}

func TestEraseOwnerIsIdempotentAndWritesNothingWhenThereIsNothingToErase(t *testing.T) {
	f := plugins(t)
	ctx := context.Background()
	require.NoError(t, f.store.EraseOwner(ctx, ownerMarker))
	before := snapshot(t, f.dir)

	require.NoError(t, f.store.EraseOwner(ctx, ownerMarker), "again")
	require.NoError(t, f.store.EraseOwner(ctx, "nobody"), "an owner that never had a record")

	assert.Equal(t, before, snapshot(t, f.dir), "the file was not written: the generation is the same")
	assert.Len(t, contents(t, f.store), 2)
}

func TestEraseOwnerSucceedsOnAnEmptyStoreAndMakesNothing(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, Empty, f.store.State())

	require.NoError(t, f.store.EraseOwner(context.Background(), ownerMarker))
	require.NoError(t, f.store.EraseOwner(context.Background(), ownerMarker), "again")

	assert.Empty(t, fileNames(t, f.dir), "no file was made")
	opened, created, deleted := f.custody.counts()
	assert.Zero(t, opened+created+deleted, "and no key was made, or asked for")
	assert.Equal(t, Empty, f.store.State())
}

func TestEraseOwnerOnALockedStoreChangesNothingAndTheRetryOnceTheCauseIsGoneSucceeds(t *testing.T) {
	// It needs the key: the tag over the file cannot be made again without it, and a store that
	// cannot be opened is not rewritten. The uninstall gets the error of the lock and retries.
	ctx := context.Background()
	for name, c := range map[string]struct {
		lock    error
		cause   error
		restore func(f *fixture, keyID keycustody.KeyID, material []byte)
	}{
		"the custody is locked": {
			keycustody.ErrLocked, ErrCustodyLocked,
			func(f *fixture, _ keycustody.KeyID, _ []byte) { f.custody.set(nil, nil, nil) },
		},
		"the custody is unavailable": {
			keycustody.ErrUnavailable, ErrNoCustody,
			func(f *fixture, _ keycustody.KeyID, _ []byte) { f.custody.set(nil, nil, nil) },
		},
		"the key is missing": {
			keycustody.ErrNoKey, ErrKeyMissing,
			func(f *fixture, keyID keycustody.KeyID, material []byte) { f.custody.keys[keyID] = material },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := plugins(t)
			keyID := f.image().header.keyID
			material := f.custody.material(keyID)
			erased := f.image().entries[0].payload
			if errors.Is(c.cause, ErrKeyMissing) {
				require.NoError(t, f.custody.Delete(ctx, keyID))
			} else {
				f.custody.set(c.lock, nil, nil)
			}
			locked := f.reopen()
			before := snapshot(t, f.dir)

			for range 3 {
				err := locked.EraseOwner(ctx, ownerMarker)
				require.ErrorIs(t, err, ErrLocked, "the uninstall is told to retry")
				require.ErrorIs(t, err, c.cause)
			}
			assert.Equal(t, before, snapshot(t, f.dir), "the file is as it was: nothing is rewritten without the key")
			assert.Equal(t, []string{storeName}, filesContaining(t, f.dir, erased), "the records are still there, sealed")

			c.restore(f, keyID, material) // The cause is gone.
			retry := f.reopen()
			require.Equal(t, Ready, retry.State())
			require.NoError(t, retry.EraseOwner(ctx, ownerMarker), "the retry succeeds")

			requireNoneContain(t, f.dir, "the ciphertext of an erased record", erased)
			assert.Len(t, contents(t, retry), 2)
			assert.Empty(t, strayNames(t, f.dir))
		})
	}
}

func TestAnEraseThatFailsPartWayIsRetriedAndFinishesTheWipe(t *testing.T) {
	ctx := context.Background()
	base := plugins(t)
	erased := base.image().entries[0].payload
	discovery := &recorder{}
	probe := base.clone(t)
	probe.store = probe.open(discovery.fault)
	require.NoError(t, probe.store.EraseOwner(ctx, ownerMarker))
	require.NotEmpty(t, discovery.steps)

	for number, step := range discovery.steps {
		t.Run(step, func(t *testing.T) {
			hook := &recorder{failAt: number + 1}
			f := base.clone(t)
			f.store = f.open(hook.fault)

			err := f.store.EraseOwner(ctx, ownerMarker)

			require.Error(t, err)
			require.True(t, errors.Is(err, ErrIO) || errors.Is(err, ErrCommitIncomplete), "the error tells the uninstall to retry: %v", err)
			if errors.Is(err, ErrCommitIncomplete) {
				// The records are erased from the store, and the file they were in is not yet removed: it is
				// there until the next operation, with their ciphertext unless the step that failed came after
				// the overwrite. Nothing has called the store yet: the files are looked at as they are.
				assert.Equal(t, []string{oldName}, strayNames(t, f.dir), "until the next operation, the old file is still there")
				if step != stepRemoveOld {
					assert.NotEmpty(t, filesContaining(t, f.dir, erased), "and holds their ciphertext")
				}
			}

			require.NoError(t, f.store.EraseOwner(ctx, ownerMarker), "the retry, on the same store, is the first call after the failure")

			requireNoneContain(t, f.dir, "the ciphertext of an erased record, after the retry", erased)
			assert.Empty(t, strayNames(t, f.dir))
			assert.Len(t, contents(t, f.store), 2, "the erase is visible")
			assert.Len(t, contents(t, f.reopen()), 2)
		})
	}
}

func TestEraseOwnerRefusesAnOwnerThatCannotBeOne(t *testing.T) {
	f := plugins(t)
	before := snapshot(t, f.dir)

	for _, owner := range []string{"", "a b", "../up", "x/y", "é"} {
		require.ErrorIs(t, f.store.EraseOwner(context.Background(), owner), ErrInvalid, owner)
	}

	assert.Equal(t, before, snapshot(t, f.dir))
}

func TestWhatDoesNotNeedAKeyDoesNotAskTheCustodyForOne(t *testing.T) {
	f := plugins(t)
	ctx := context.Background()
	f.custody.set(keycustody.ErrLocked, nil, nil) // The user's keychain is locked.
	opened, _, _ := f.custody.counts()
	before := snapshot(t, f.dir)

	require.NoError(t, f.store.EraseOwner(ctx, "an-owner-with-no-records"), "an uninstall of a plugin that stored nothing is not held up")
	require.NoError(t, f.store.Delete(ctx, "no-such-record"))
	require.ErrorIs(t, f.store.Put(ctx, record("a1", "bystander", KindCredential, "x")), ErrConflict, "a conflict is found without a key")

	openedAfter, _, _ := f.custody.counts()
	assert.Equal(t, opened, openedAfter, "the custody was not asked")
	assert.Equal(t, before, snapshot(t, f.dir))
	err := f.store.EraseOwner(ctx, ownerMarker)
	require.ErrorIs(t, err, ErrCustodyLocked, "an owner that has records needs the key to have them removed")
}
