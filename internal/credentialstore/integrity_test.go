package credentialstore

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// small is a fixture with the smallest store that has a record and some metadata in it.
func small(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.put(withMeta(record("r1", "alpha", KindCredential, "s"), "k", "v"))
	return f
}

// three is a fixture with three records of two owners.
func three(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.put(
		record("r1", "alpha", KindCredential, "secret-1"),
		record("r2", "beta", KindBinding, "secret-2"),
		record("r3", "alpha", KindBinding, "secret-3"),
	)
	return f
}

func evaluate(t *testing.T, f *fixture, data []byte) (State, *fileImage) {
	t.Helper()
	state, image, err := f.store.evaluate(context.Background(), data)
	require.NoError(t, err)
	return state, image
}

func TestEverySingleBitFlipLocksTheStoreAndNeverGivesAPlaintext(t *testing.T) {
	f := small(t)
	data := f.storeBytes()
	custodyKind := f.image().header.custody
	lengthByteAt := len(fileMagic) + 2 + storeIDSize + 8
	keyIDStart := lengthByteAt + 1 + len(custodyKind)
	flips := 0

	for at := range data {
		for bit := range 8 {
			flipped := slices.Clone(data)
			flipped[at] ^= 1 << bit

			state, image := evaluate(t, f, flipped)

			flips++
			require.NotEqual(t, Ready, state, "byte %d, bit %d: a changed file is never ready", at, bit)
			require.Nil(t, image, "byte %d, bit %d: and gives no records", at, bit)
			switch {
			case at < len(fileMagic):
				require.Equal(t, LockedDamaged, state, "magic, byte %d", at)
			case at < len(fileMagic)+2:
				require.Equal(t, LockedUnsupportedVersion, state, "version, byte %d", at)
			case at < lengthByteAt:
				require.Equal(t, LockedDamaged, state, "store id and generation, byte %d", at)
			case at < keyIDStart:
				// The custody kind decides the state before any authentication: a kind that is
				// still a kind is another custody's.
				require.Contains(t, []State{LockedDamaged, LockedKindMismatch}, state, "custody kind, byte %d", at)
			case at < keyIDStart+keycustody.KeyIDLength:
				require.Contains(t, []State{LockedDamaged, LockedKeyMissing}, state, "key id, byte %d", at)
			default:
				require.Equal(t, LockedDamaged, state, "byte %d is covered by the tag", at)
			}
		}
	}
	require.Equal(t, 8*len(data), flips, "every bit position was tried")
}

func TestASingleBitFlipOnDiskIsRefusedByOpenAndLeavesTheFileAlone(t *testing.T) {
	f := small(t)
	data := f.storeBytes()
	for at := 0; at < len(data); at += 7 {
		flipped := slices.Clone(data)
		flipped[at] ^= 0x10
		require.NoError(t, os.WriteFile(f.storePath(), flipped, 0o600))

		store := f.reopen()

		require.NotEqual(t, Ready, store.State(), "byte %d", at)
		_, err := store.Get(context.Background(), "r1")
		require.ErrorIs(t, err, ErrLocked, "byte %d", at)
		after, readErr := os.ReadFile(f.storePath())
		require.NoError(t, readErr)
		require.True(t, slices.Equal(flipped, after), "byte %d: the file is as it was", at)
	}
}

func TestEveryTruncationAndExtensionOfTheFileIsDamaged(t *testing.T) {
	f := small(t)
	data := f.storeBytes()

	for length := range data {
		state, image := evaluate(t, f, data[:length])
		require.Equal(t, LockedDamaged, state, "a file cut to %d of %d bytes", length, len(data))
		require.Nil(t, image)
	}
	for extra := 1; extra <= 40; extra++ {
		state, _ := evaluate(t, f, append(slices.Clone(data), make([]byte, extra)...))
		require.Equal(t, LockedDamaged, state, "%d bytes appended", extra)
	}
	state, image := evaluate(t, f, data)
	assert.Equal(t, Ready, state, "and the whole file is ready")
	assert.NotNil(t, image)
}

// tampered gives the store the state that someone who can write the file but does not have the key
// makes of it: the records are changed and the tag is the old one.
func tampered(t *testing.T, f *fixture, change func(*fileImage)) State {
	t.Helper()
	data := f.storeBytes()
	oldTag := data[len(data)-fileTagSize:]
	image := f.image()
	change(image)
	state, _ := evaluate(t, f, append(image.encode(), oldTag...))
	return state
}

func TestRecordsAddedDroppedReorderedDuplicatedOrChangedWithoutTheKeyAreDetected(t *testing.T) {
	base := three(t)
	for name, change := range map[string]func(*fileImage){
		"two records reordered":   func(i *fileImage) { i.entries[0], i.entries[1] = i.entries[1], i.entries[0] },
		"a record dropped":        func(i *fileImage) { i.entries = slices.Delete(i.entries, 1, 2) },
		"the last record dropped": func(i *fileImage) { i.entries = i.entries[:len(i.entries)-1] },
		"every record dropped":    func(i *fileImage) { i.entries = nil },
		"a record duplicated":     func(i *fileImage) { i.entries = slices.Insert(i.entries, 1, i.entries[0]) },
		"a record copied as new": func(i *fileImage) {
			copied := i.entries[0]
			copied.id = "r1b"
			i.entries = slices.Insert(i.entries, 1, copied)
		},
		"an owner changed": func(i *fileImage) { i.entries[0].owner = "beta" },
		"a kind changed":   func(i *fileImage) { i.entries[0].kind = KindBinding },
		"an id changed":    func(i *fileImage) { i.entries[0].id = "r0" },
		"payloads exchanged": func(i *fileImage) {
			i.entries[0].payload, i.entries[1].payload = i.entries[1].payload, i.entries[0].payload
		},
		"wrapped keys exchanged": func(i *fileImage) {
			i.entries[0].wrapped, i.entries[1].wrapped = i.entries[1].wrapped, i.entries[0].wrapped
		},
		"the generation changed": func(i *fileImage) { i.header.generation++ },
		"the store id changed":   func(i *fileImage) { i.header.storeID[0] ^= 1 },
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, LockedDamaged, tampered(t, base.clone(t), change))
		})
	}
}

func TestWithTheKeyTheTagIsRemadeAndThePerRecordSealsStillRefuseWhatDoesNotBelong(t *testing.T) {
	// The tag is made again, as the holder of the key could. What each record is sealed to still
	// holds: no plaintext comes of a record that is where it does not belong.
	original := record("r1", "alpha", KindCredential, "secret-1")
	base := three(t)
	cases := map[string]struct {
		change func(t *testing.T, f *fixture, image *fileImage)
		// state is the state of the file: the structure alone can refuse it.
		state State
		// id is the record to get, and want what it must answer.
		id   string
		want error
	}{
		"payloads exchanged": {func(_ *testing.T, _ *fixture, i *fileImage) {
			i.entries[0].payload, i.entries[1].payload = i.entries[1].payload, i.entries[0].payload
		}, Ready, "r1", ErrRecordDamaged},
		"wrapped keys exchanged": {func(_ *testing.T, _ *fixture, i *fileImage) {
			i.entries[0].wrapped, i.entries[1].wrapped = i.entries[1].wrapped, i.entries[0].wrapped
		}, Ready, "r2", ErrRecordDamaged},
		"whole records exchanged under each other's ids": {func(_ *testing.T, _ *fixture, i *fileImage) {
			i.entries[0].payload, i.entries[1].payload = i.entries[1].payload, i.entries[0].payload
			i.entries[0].wrapped, i.entries[1].wrapped = i.entries[1].wrapped, i.entries[0].wrapped
		}, Ready, "r1", ErrRecordDamaged},
		"a clear owner changed": {func(_ *testing.T, _ *fixture, i *fileImage) { i.entries[0].owner = "beta" }, Ready, "r1", ErrRecordDamaged},
		"a clear kind changed":  {func(_ *testing.T, _ *fixture, i *fileImage) { i.entries[0].kind = KindBinding }, Ready, "r1", ErrRecordDamaged},
		"a clear id changed":    {func(_ *testing.T, _ *fixture, i *fileImage) { i.entries[0].id = "r0" }, Ready, "r0", ErrRecordDamaged},
		"records reordered": {func(_ *testing.T, _ *fixture, i *fileImage) {
			i.entries[0], i.entries[1] = i.entries[1], i.entries[0]
		}, LockedDamaged, "", nil},
		"a record duplicated": {func(_ *testing.T, _ *fixture, i *fileImage) {
			i.entries = slices.Insert(i.entries, 1, i.entries[0])
		}, LockedDamaged, "", nil},
		"a record sealed to another format version": {func(t *testing.T, f *fixture, i *fileImage) {
			other := *i
			other.header.version++
			i.entries[0] = sealed(t, f.material(), &other, original)
		}, Ready, "r1", ErrRecordDamaged},
		"a record sealed to another store id": {func(t *testing.T, f *fixture, i *fileImage) {
			other := *i
			other.header.storeID[0] ^= 1
			i.entries[0] = sealed(t, f.material(), &other, original)
		}, Ready, "r1", ErrRecordDamaged},
		"a record sealed to another key id": {func(t *testing.T, f *fixture, i *fileImage) {
			other := *i
			other.header.keyID = keycustody.NewKeyID()
			i.entries[0] = sealed(t, f.material(), &other, original)
		}, Ready, "r1", ErrRecordDamaged},
		"a record sealed to another id": {func(t *testing.T, f *fixture, i *fileImage) {
			i.entries[0] = sealed(t, f.material(), i, original)
			i.entries[0].id = "r0"
		}, Ready, "r0", ErrRecordDamaged},
		"a record sealed to another owner": {func(t *testing.T, f *fixture, i *fileImage) {
			i.entries[0] = sealed(t, f.material(), i, record("r1", "beta", KindCredential, "secret-1"))
			i.entries[0].owner = "alpha"
		}, Ready, "r1", ErrRecordDamaged},
		"a record sealed to another kind": {func(t *testing.T, f *fixture, i *fileImage) {
			i.entries[0] = sealed(t, f.material(), i, record("r1", "alpha", KindBinding, "secret-1"))
			i.entries[0].kind = KindCredential
		}, Ready, "r1", ErrRecordDamaged},
		"a record replaced by the holder of the key, which they may": {func(t *testing.T, f *fixture, i *fileImage) {
			i.entries[0] = sealed(t, f.material(), i, record("r1", "alpha", KindCredential, "replaced-by-the-key-holder"))
		}, Ready, "r1", nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := base.clone(t)
			image := f.image()
			c.change(t, f, image)
			require.NoError(t, os.WriteFile(f.storePath(), signed(t, image, f.material()), 0o600))

			store := f.reopen()

			require.Equal(t, c.state, store.State())
			if c.state != Ready {
				return
			}
			got, err := store.Get(context.Background(), c.id)
			if c.want == nil {
				require.NoError(t, err)
				assert.Equal(t, digest("replaced-by-the-key-holder"), digest(string(got.Secret())))
				return
			}
			require.ErrorIs(t, err, c.want)
			assert.Equal(t, Record{}, got, "no plaintext, and nothing of the record, comes with the error")
			_, listErr := store.List(context.Background(), "", "")
			require.ErrorIs(t, listErr, ErrRecordDamaged, "a list does not skip what it cannot authenticate")
			assert.Equal(t, Ready, store.State(), "the store is otherwise intact")
		})
	}
}

func TestARecordMovedFromAnotherStoreWithTheSameKeyDoesNotOpen(t *testing.T) {
	// Two stores under one custody key: the key does not tell them apart, the store id does.
	shared := make([]byte, keycustody.KeySize)
	for i := range shared {
		shared[i] = byte(i + 1)
	}
	a, b := newFixture(t), newFixture(t)
	a.custody.fixed, b.custody.fixed = shared, shared
	a.put(record("r1", "alpha", KindCredential, "a-secret"))
	b.put(record("r1", "alpha", KindCredential, "b-secret"))
	imageA, imageB := a.image(), b.image()
	require.NotEqual(t, imageA.header.storeID, imageB.header.storeID)
	imageA.entries[0] = imageB.entries[0]
	require.NoError(t, os.WriteFile(a.storePath(), signed(t, imageA, shared), 0o600))

	store := a.reopen()

	require.Equal(t, Ready, store.State(), "the file is well formed and carries a good tag")
	_, err := store.Get(context.Background(), "r1")
	require.ErrorIs(t, err, ErrRecordDamaged, "the record belongs to the other store")
}

func TestARecordMovedFromAnotherStoreWithoutTheKeyIsAFileThatFailsItsTag(t *testing.T) {
	a, b := newFixture(t), newFixture(t)
	a.put(record("r1", "alpha", KindCredential, "a-secret"))
	b.put(record("r1", "alpha", KindCredential, "b-secret"))
	data := a.storeBytes()
	imageA := a.image()
	imageA.entries[0] = b.image().entries[0]

	state, _ := evaluate(t, a, append(imageA.encode(), data[len(data)-fileTagSize:]...))

	assert.Equal(t, LockedDamaged, state)
}

func TestRollbackToAnOlderValidGenerationIsAcceptedAndOutOfScope(t *testing.T) {
	// Someone who can write the file can put back a file that was valid: the tag does not say which
	// generation the reader should have seen. The store accepts it, and this test is the record that
	// it does: rollback is not defended against.
	f := newFixture(t)
	f.put(record("r1", "alpha", KindCredential, "first"))
	older := f.storeBytes()
	f.put(record("r2", "alpha", KindCredential, "second"))
	require.Equal(t, uint64(2), f.image().header.generation)
	require.NoError(t, os.WriteFile(f.storePath(), older, 0o600))

	store := f.reopen()

	assert.Equal(t, Ready, store.State())
	assert.Equal(t, uint64(1), f.image().header.generation)
	assert.Equal(t, map[string]string{"r1": held("alpha", KindCredential, "first")}, contents(t, store))
}

func TestDeletionOfTheFileIsAcceptedAndOutOfScope(t *testing.T) {
	// The same writer can delete the file: the store is then empty, and its key is left in the custody
	// with nothing that refers to it. The next first write makes a new key.
	f := populated(t)
	oldKey := f.image().header.keyID
	require.NoError(t, os.Remove(f.storePath()))

	store := f.reopen()
	require.Equal(t, Empty, store.State())
	f.put(record("fresh", "alpha", KindCredential, "x"))

	assert.Equal(t, Ready, store.State())
	assert.NotEqual(t, oldKey, f.image().header.keyID, "a new key and a new id, never the old one")
	assert.Contains(t, f.custody.keyIDs(), oldKey, "the old key is an orphan: nothing deletes what it does not know of")
}

func TestTheParserNeverTakesMoreThanTheLimitsAllow(t *testing.T) {
	f := small(t)
	valid := f.storeBytes()
	generationAt := len(fileMagic) + 2 + storeIDSize
	countAt := generationAt + 8 + 1 + len(f.image().header.custody) + keycustody.KeyIDLength
	// refuse parses an image written with a change, behind a tag that nothing checks here.
	refuse := func(t *testing.T, change func(*fileImage)) {
		t.Helper()
		image := f.image()
		change(image)
		_, err := parseFile(append(image.encode(), make([]byte, fileTagSize)...), maxFileBytes)
		require.ErrorIs(t, err, errMalformed)
	}

	t.Run("a count beyond the most records", func(t *testing.T) {
		data := slices.Clone(valid)
		data[countAt+2], data[countAt+3] = byte((MaxRecords+1)>>8), byte((MaxRecords+1)&0xff)
		_, err := parseFile(data, maxFileBytes)
		require.ErrorIs(t, err, errMalformed)
	})
	t.Run("a count that promises records the file does not have", func(t *testing.T) {
		data := slices.Clone(valid)
		data[countAt+3] = 2
		_, err := parseFile(data, maxFileBytes)
		require.ErrorIs(t, err, errMalformed)
	})
	t.Run("a generation of zero", func(t *testing.T) {
		data := slices.Clone(valid)
		clear(data[generationAt : generationAt+8])
		_, err := parseFile(data, maxFileBytes)
		require.ErrorIs(t, err, errMalformed)
	})
	t.Run("a payload longer than a record can be", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.entries[0].payload = make([]byte, maxPayloadBytes+1) })
	})
	t.Run("a payload shorter than a nonce and a tag", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.entries[0].payload = make([]byte, minPayloadBytes-1) })
	})
	t.Run("an id outside the charset", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.entries[0].id = "r 1" })
	})
	t.Run("an empty id", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.entries[0].id = "" })
	})
	t.Run("an unknown record kind", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.entries[0].kind = "token" })
	})
	t.Run("a custody kind that is not one", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.header.custody = "Development File" })
	})
	t.Run("a key id that is not one", func(t *testing.T) {
		refuse(t, func(i *fileImage) { i.header.keyID = keycustody.KeyID(strings.Repeat("Z", keycustody.KeyIDLength)) })
	})
}
