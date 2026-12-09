package credentialstore

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testMaxFile is the bound of the file that these tests give a store: the rules are those of the real bound, and kilobytes
// cross them as well as megabytes do.
const testMaxFile = 8 << 10

func TestTheLimitsOfASecretAndOfTheFileAreTheOnesTheDocumentationStates(t *testing.T) {
	assert.Equal(t, 256<<10, MaxSecretBytes)
	assert.Equal(t, 16<<20, maxFileBytes)
	assert.Equal(t, maxFileBytes, newFixture(t).store.maxFile, "and the store holds to it unless a test says otherwise")
}

// fullStore is a fixture whose file is exactly testMaxFile bytes, the most that its store holds: records of a secret of a
// thousand bytes and one more, "tail", with metadata, of the length that makes the total. The records are copies of one
// sealed record under other ids, which is all that a change that does not open them asks of them. It returns the tail.
func fullStore(t *testing.T) (*fixture, Record) {
	t.Helper()
	f := newFixture(t)
	f.maxFile = testMaxFile
	f.reopen()
	f.put(record("a-000", "alpha", KindCredential, "x"))
	image, material := f.image(), f.material()
	filler := record("f-000", "alpha", KindCredential, "").WithSecret(make([]byte, 1000))
	sealedFiller := sealed(t, material, image, filler)
	for i := 0; image.size()+filler.entrySize() <= testMaxFile; i++ {
		next := sealedFiller
		next.id = fmt.Sprintf("f-%03d", i)
		image.entries = append(image.entries, next)
	}
	tail := withMeta(record("tail", "alpha", KindCredential, ""), "label", "v")
	room := testMaxFile - image.size() - tail.entrySize()
	require.GreaterOrEqual(t, room, 0)
	tail = tail.WithSecret(make([]byte, room))
	image.entries = append(image.entries, sealed(t, material, image, tail))
	data := signed(t, image, material)
	require.Len(t, data, testMaxFile)
	require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
	f.reopen()
	require.Equal(t, Ready, f.store.State(), "a file of exactly the most that the store holds is read")
	return f, tail
}

// The estimate that Put makes of what a record adds to the file is the size of the entry that the encoder makes: with metadata
// and without, and with the most of it.
func TestTheEstimateOfARecordsEntryIsTheSizeOfTheEntryTheStoreSeals(t *testing.T) {
	f := small(t)
	for name, rec := range map[string]Record{
		"no metadata":   record("one", "alpha", KindCredential, "secret"),
		"some metadata": withMeta(record("two", "beta", KindBinding, "s"), "a", "1", "bb", "22"),
		"the most":      worstCaseRecord(),
	} {
		rec.Updated = testTime()
		plain, err := encodeRecord(&rec)
		require.NoError(t, err, name)
		assert.Len(t, plain, rec.plaintextSize(), name)
		made := sealed(t, f.material(), f.image(), rec)
		assert.Equal(t, made.size(), rec.entrySize(), name)
		image := &fileImage{header: f.image().header, entries: []entry{made}}
		assert.Len(t, image.encode(), image.size()-fileTagSize, name)
	}
}

func TestAStoreAtItsTotalRefusesWhatWouldMakeItLargerAndChangesNothing(t *testing.T) {
	f, tail := fullStore(t)
	ctx := context.Background()
	before := snapshot(t, f.dir)
	opened, created, deleted := f.custody.counts()

	longerSecret := withMeta(record("tail", "alpha", KindCredential, "").WithSecret(make([]byte, len(tail.Secret())+1)), "label", "v")
	longerMeta := withMeta(record("tail", "alpha", KindCredential, "").WithSecret(tail.Secret()), "label", "vv")
	for name, rec := range map[string]Record{
		"a new record":           record("z-new", "alpha", KindCredential, "x"),
		"a secret a byte longer": longerSecret,
		"metadata a byte longer": longerMeta,
	} {
		require.ErrorIs(t, f.store.Put(ctx, rec), ErrStoreFull, name)
	}

	assert.Equal(t, before, snapshot(t, f.dir), "nothing was written")
	nowOpened, nowCreated, nowDeleted := f.custody.counts()
	assert.Equal(t, []int{opened, created, deleted}, []int{nowOpened, nowCreated, nowDeleted}, "and no key was asked for")
	assert.Equal(t, Ready, f.store.State(), "a full store is not locked")
}

func TestAStoreAtItsTotalStillTakesWhatDoesNotMakeItLarger(t *testing.T) {
	ctx := context.Background()
	t.Run("a record of the same size in place of another", func(t *testing.T) {
		f, tail := fullStore(t)
		require.NoError(t, f.store.Put(ctx, tail))
		assert.Len(t, f.storeBytes(), testMaxFile, "and the file is the most that the store holds again")
	})
	t.Run("a smaller record in place of another, and then a new one", func(t *testing.T) {
		f, _ := fullStore(t)
		require.NoError(t, f.store.Put(ctx, record("tail", "alpha", KindCredential, "x")))
		require.NoError(t, f.store.Put(ctx, record("z-new", "alpha", KindCredential, "y")))
	})
	t.Run("a delete", func(t *testing.T) {
		f, _ := fullStore(t)
		require.NoError(t, f.store.Delete(ctx, "f-000"))
		_, err := f.store.Get(ctx, "f-000")
		require.ErrorIs(t, err, ErrNotFound)
	})
	t.Run("the erase of an owner", func(t *testing.T) {
		f, _ := fullStore(t)
		require.NoError(t, f.store.EraseOwner(ctx, "alpha"))
		list, err := f.store.List(ctx, "", "")
		require.NoError(t, err)
		assert.Empty(t, list)
		assert.Len(t, f.storeBytes(), minFileBytes+len(f.image().header.custody)-1, "and the file holds none")
	})
}

// admit is an estimate. The file that a change makes is checked itself, before anything is written, so that a store never
// writes a file that its next Open refuses, whatever the estimate said.
func TestAFileThatTheEstimateLetThroughIsRefusedBeforeItIsWritten(t *testing.T) {
	ctx := context.Background()
	t.Run("a change", func(t *testing.T) {
		f, tail := fullStore(t)
		before := snapshot(t, f.dir)
		image := f.store.image
		_, created, deleted := f.custody.counts()
		larger := tail.WithSecret(make([]byte, len(tail.Secret())+1))
		next := image.next()

		err := f.store.finish(ctx, next, func(keys *keySet) error { return next.put(keys, &larger) }, nil)

		require.ErrorIs(t, err, ErrStoreFull)
		assert.Equal(t, before, snapshot(t, f.dir), "nothing was written")
		_, nowCreated, nowDeleted := f.custody.counts()
		assert.Equal(t, []int{created, deleted}, []int{nowCreated, nowDeleted}, "and no key was made or deleted")
		assert.Same(t, image, f.store.image, "the store keeps the generation it holds")
		assert.Equal(t, Ready, f.store.State())
		require.NoError(t, f.store.Put(ctx, tail), "and the next change is made")
	})
	t.Run("the first record", func(t *testing.T) {
		f := newFixture(t)
		f.maxFile = minFileBytes + 250
		f.reopen()
		before := snapshot(t, f.dir)

		err := f.store.Put(ctx, record("one", "alpha", KindCredential, "").WithSecret(make([]byte, 200)))

		require.ErrorIs(t, err, ErrStoreFull)
		assert.Equal(t, before, snapshot(t, f.dir), "nothing was written")
		assert.Empty(t, f.custody.keyIDs(), "and the key that the first write made is gone")
		assert.Equal(t, Empty, f.store.State())
		require.NoError(t, f.store.Put(ctx, record("one", "alpha", KindCredential, "x")), "a record that fits is the first")
	})
}

func TestAFileOneByteLargerThanTheTotalIsDamagedLeftAsItIsAndNoKeyIsAskedFor(t *testing.T) {
	f, _ := fullStore(t)
	larger := append(f.storeBytes(), 0)
	require.NoError(t, os.WriteFile(f.storePath(), larger, 0o600))
	opened, created, deleted := f.custody.counts()

	store := f.reopen()

	assert.Equal(t, LockedDamaged, store.State())
	assert.Equal(t, larger, f.storeBytes(), "and the file is as it was")
	nowOpened, nowCreated, nowDeleted := f.custody.counts()
	assert.Equal(t, []int{opened, created, deleted}, []int{nowOpened, nowCreated, nowDeleted}, "and the file was refused before any key")
}
