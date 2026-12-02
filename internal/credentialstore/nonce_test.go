package credentialstore

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unwrap returns the data key of an entry, as the holder of the custody key sees it.
func unwrap(t *testing.T, keys *keySet, h *header, e *entry) []byte {
	t.Helper()
	dataKey, err := keys.wrap.Open(nil, nil, e.wrapped, h.wrapData(e.id))
	require.NoError(t, err)
	return dataKey
}

func TestNoNonceAndNoDataKeyRepeatsAcrossTenThousandSeals(t *testing.T) {
	f := small(t)
	image := f.image()
	keys, err := newKeySet(f.material(), image.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()
	const seals = 10_000
	nonces := make(map[string]struct{}, 2*seals)
	dataKeys := make(map[string]struct{}, seals)
	rec := record("r1", "alpha", KindCredential, "the same record every time")
	rec.Updated = time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)

	for range seals {
		sealedEntry, sealErr := keys.seal(&image.header, &rec)
		require.NoError(t, sealErr)
		for _, nonce := range [][]byte{sealedEntry.wrapped[:nonceSize], sealedEntry.payload[:nonceSize]} {
			_, repeated := nonces[string(nonce)]
			require.False(t, repeated, "a nonce was used twice")
			nonces[string(nonce)] = struct{}{}
		}
		dataKey := unwrap(t, keys, &image.header, &sealedEntry)
		_, repeated := dataKeys[string(dataKey)]
		require.False(t, repeated, "a data key was used twice")
		dataKeys[string(dataKey)] = struct{}{}
		require.Len(t, dataKey, dataKeySize)
	}

	assert.Len(t, nonces, 2*seals, "every wrap and every seal had a nonce of its own")
	assert.Len(t, dataKeys, seals, "and a data key of its own")
}

func TestARewrittenRecordGetsANewDataKeyAndNewNoncesAndAnUntouchedOneKeepsEverything(t *testing.T) {
	f := newFixture(t)
	f.put(record("r1", "alpha", KindCredential, "same"), record("r2", "alpha", KindCredential, "other"))
	first := f.image()
	keys, err := newKeySet(f.material(), first.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()

	f.put(record("r1", "alpha", KindCredential, "same")) // The same record, written again.
	second := f.image()

	require.Equal(t, "r1", first.entries[0].id)
	assert.NotEqual(t, first.entries[0].wrapped[:nonceSize], second.entries[0].wrapped[:nonceSize], "a new nonce for the wrap")
	assert.NotEqual(t, first.entries[0].payload[:nonceSize], second.entries[0].payload[:nonceSize], "and for the seal")
	assert.False(t, bytes.Equal(
		unwrap(t, keys, &first.header, &first.entries[0]), unwrap(t, keys, &second.header, &second.entries[0])),
		"a new data key for a record that is written again")
	assert.NotEqual(t, first.entries[0].payload, second.entries[0].payload)
	assert.Equal(t, first.entries[1], second.entries[1], "a record that is not written is copied byte for byte")
	assert.Equal(t, first.header.storeID, second.header.storeID, "the store id stays")
	assert.Equal(t, first.header.keyID, second.header.keyID, "and so does the key id")
}

func TestTheStoreStopsAtTheWriteLimitOfItsWrappingKey(t *testing.T) {
	f := newFixture(t)
	f.put(record("r1", "alpha", KindCredential, "x"))
	image := f.image()
	image.header.generation = maxGeneration
	require.NoError(t, os.WriteFile(f.storePath(), signed(t, image, f.material()), 0o600))
	f.reopen()
	before := snapshot(t, f.dir)
	ctx := context.Background()

	require.ErrorIs(t, f.store.Put(ctx, record("r2", "alpha", KindCredential, "y")), ErrStoreExhausted)
	require.ErrorIs(t, f.store.Delete(ctx, "r1"), ErrStoreExhausted)
	require.ErrorIs(t, f.store.EraseOwner(ctx, "alpha"), ErrStoreExhausted)

	assert.Equal(t, before, snapshot(t, f.dir), "nothing was written")
	requireSecret(t, f.store, "r1", "x") // What is in the store can still be read.
}

func TestTheWrapKeyIsTheCustodyKeyAndTheFileTagKeyIsAnotherOne(t *testing.T) {
	f := small(t)
	image := f.image()
	keys, err := newKeySet(f.material(), image.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()

	assert.False(t, bytes.Equal(keys.tagKey[:], f.material()), "the tag key is derived, not the custody key itself")
	assert.False(t, bytes.Equal(keys.tagKey[:], make([]byte, len(keys.tagKey))))
	otherStore, err := newKeySet(f.material(), [storeIDSize]byte{1})
	require.NoError(t, err)
	defer otherStore.wipe()
	assert.False(t, bytes.Equal(keys.tagKey[:], otherStore.tagKey[:]), "and it depends on the store id")
}
