package credentialstore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

func TestOpenOfAnEmptyDirectoryCreatesNothingAskingNothingOfTheCustody(t *testing.T) {
	f := newFixture(t)
	before := snapshot(t, f.dir)

	store := f.reopen()

	assert.Equal(t, Empty, store.State())
	assert.Equal(t, before, snapshot(t, f.dir), "no file was made")
	assert.Empty(t, fileNames(t, f.dir))
	opened, created, deleted := f.custody.counts()
	assert.Zero(t, opened+created+deleted, "the custody was not asked for a key")
}

func TestOpenRefusesArgumentsThatCannotWork(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	for name, args := range map[string]func() (*Store, error){
		"no root":    func() (*Store, error) { return Open(ctx, nil, f.custody, f.clock.Now) },
		"no custody": func() (*Store, error) { return Open(ctx, f.root, nil, f.clock.Now) },
		"no clock":   func() (*Store, error) { return Open(ctx, f.root, f.custody, nil) },
		"a custody whose kind cannot be written": func() (*Store, error) {
			return Open(ctx, f.root, newFakeCustody("Not A Kind!"), f.clock.Now)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := args()
			require.ErrorIs(t, err, ErrInvalid)
			assert.Nil(t, store)
		})
	}
}

func TestTheFirstPutMakesTheKeyThenTheFileAndTheRecordComesBack(t *testing.T) {
	f := newFixture(t)
	want := withMeta(record("db-1", "kubernetes", KindCredential, "s3cret-value"), "account", "ops", "region", "eu")

	require.NoError(t, f.store.Put(context.Background(), want))

	assert.Equal(t, Ready, f.store.State())
	require.Len(t, f.custody.keyIDs(), 1, "one key was made")
	image := f.image()
	assert.Equal(t, keycustody.KindDevelopmentFile, image.header.custody, "the file says which custody keyed it")
	assert.Equal(t, f.custody.keyIDs()[0], image.header.keyID, "and under which key id")
	assert.Equal(t, uint64(1), image.header.generation)
	assert.Equal(t, formatVersion, image.header.version)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(f.storePath())
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	assert.Equal(t, []string{storeName}, fileNames(t, f.dir), "the file is the only thing in the directory")

	got, err := f.store.Get(context.Background(), "db-1")
	require.NoError(t, err)
	requireSameRecord(t, want, got)
	assert.True(t, time.Date(2026, time.December, 1, 9, 0, 1, 0, time.UTC).Equal(got.Updated), "stamped by the store's clock")
}

func TestARecordSurvivesAReopenWhateverItHolds(t *testing.T) {
	f := newFixture(t)
	records := []Record{
		record("a-empty", "alpha", KindCredential, ""),
		withMeta(record("b-meta", "alpha", KindBinding, "bound"), "k", ""),
		worstCaseRecord(),
		record(strings.Repeat("i", MaxIDBytes), "beta", KindCredential, string([]byte{0, 1, 2, 0xff, 0xfe})),
		withMeta(record("e-unicode", "beta", KindBinding, "x"), "label", "résumé \u2603 \U0001F600"),
	}
	f.put(records...)

	store := f.reopen()

	require.Equal(t, Ready, store.State())
	for _, want := range records {
		got, err := store.Get(context.Background(), want.ID)
		require.NoError(t, err, want.ID)
		requireSameRecord(t, want, got)
	}
	summaries, err := store.List(context.Background(), "", "")
	require.NoError(t, err)
	require.Len(t, summaries, len(records))
	ids := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		ids = append(ids, summary.ID)
	}
	assert.IsIncreasing(t, ids, "records come in order of id")
}

func TestGetOfARecordThatIsNotThereIsErrNotFoundOnEveryStoreThatCanAnswer(t *testing.T) {
	f := newFixture(t)
	_, err := f.store.Get(context.Background(), "nothing")
	require.ErrorIs(t, err, ErrNotFound, "an empty store")

	f.put(record("one", "alpha", KindCredential, "x"))
	_, err = f.store.Get(context.Background(), "nothing")
	require.ErrorIs(t, err, ErrNotFound, "a store with other records")
}

func TestPutReplacesTheRecordWithTheSameIDAndEveryGenerationIsOneMore(t *testing.T) {
	f := newFixture(t)
	generation := func() uint64 { return f.image().header.generation }

	f.put(record("one", "alpha", KindCredential, "first"))
	assert.Equal(t, uint64(1), generation())
	f.put(record("two", "alpha", KindCredential, "second"))
	assert.Equal(t, uint64(2), generation())
	f.put(record("one", "alpha", KindCredential, "replaced"))
	assert.Equal(t, uint64(3), generation())
	require.NoError(t, f.store.Delete(context.Background(), "two"))
	assert.Equal(t, uint64(4), generation())
	require.NoError(t, f.store.EraseOwner(context.Background(), "alpha"))
	assert.Equal(t, uint64(5), generation())

	assert.Equal(t, map[string]string{}, contents(t, f.store))
	f.reopen()
	assert.Equal(t, uint64(5), f.image().header.generation)
}

func TestChangesThatChangeNothingWriteNothing(t *testing.T) {
	f := newFixture(t)
	f.put(record("one", "alpha", KindCredential, "x"))
	before := snapshot(t, f.dir)
	ctx := context.Background()

	require.NoError(t, f.store.Delete(ctx, "missing"))
	require.NoError(t, f.store.EraseOwner(ctx, "nobody"))

	assert.Equal(t, before, snapshot(t, f.dir), "the file is as it was: same bytes, same generation")
}

func TestPutStampsTheTimeFromTheStoresClockAndIgnoresTheCallers(t *testing.T) {
	f := newFixture(t)
	insisted := record("one", "alpha", KindCredential, "x")
	insisted.Updated = time.Date(1999, time.January, 1, 0, 0, 0, 0, time.UTC)

	f.put(insisted)

	got, err := f.store.Get(context.Background(), "one")
	require.NoError(t, err)
	assert.True(t, got.Updated.Equal(time.Date(2026, time.December, 1, 9, 0, 1, 0, time.UTC)))
	assert.Equal(t, time.UTC, got.Updated.Location())
	f.put(insisted)
	again, err := f.reopen().Get(context.Background(), "one")
	require.NoError(t, err)
	assert.True(t, again.Updated.After(got.Updated), "a later put is stamped later")
}

func TestListFiltersByOwnerAndKindAndNeverReturnsASecret(t *testing.T) {
	f := newFixture(t)
	f.put(
		withMeta(record("a-cred", "alpha", KindCredential, "alpha-secret-1"), "account", "ops"),
		record("a-bind", "alpha", KindBinding, "alpha-secret-2"),
		record("b-cred", "beta", KindCredential, "beta-secret-3"),
		record("b-bind", "beta", KindBinding, "beta-secret-4"),
	)
	ctx := context.Background()
	idsOf := func(owner string, kind Kind) []string {
		summaries, err := f.store.List(ctx, owner, kind)
		require.NoError(t, err)
		ids := []string{}
		for _, summary := range summaries {
			ids = append(ids, summary.ID)
		}
		return ids
	}

	assert.Equal(t, []string{"a-bind", "a-cred", "b-bind", "b-cred"}, idsOf("", ""))
	assert.Equal(t, []string{"a-bind", "a-cred"}, idsOf("alpha", ""))
	assert.Equal(t, []string{"a-bind", "b-bind"}, idsOf("", KindBinding))
	assert.Equal(t, []string{"b-cred"}, idsOf("beta", KindCredential))
	assert.Empty(t, idsOf("gamma", ""))

	summaries, err := f.store.List(ctx, "alpha", KindCredential)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "alpha", summaries[0].Owner)
	assert.Equal(t, map[string]string{"account": "ops"}, summaries[0].Meta, "the metadata comes back: it is not secret")
	assert.False(t, summaries[0].Updated.IsZero())
	for _, summary := range summaries {
		assert.NotContains(t, summary.String(), "secret")
	}

	_, err = f.store.List(ctx, "not valid!", "")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = f.store.List(ctx, "", "unknown")
	require.ErrorIs(t, err, ErrInvalid)
}

func TestListOfAnEmptyStoreIsEmptyAndNotAnError(t *testing.T) {
	f := newFixture(t)

	summaries, err := f.store.List(context.Background(), "alpha", KindCredential)

	require.NoError(t, err)
	assert.NotNil(t, summaries)
	assert.Empty(t, summaries)
}

func TestARecordCannotBeMovedToAnotherOwnerOrKindByPutting(t *testing.T) {
	f := newFixture(t)
	f.put(record("one", "alpha", KindCredential, "mine"))
	before := snapshot(t, f.dir)

	err := f.store.Put(context.Background(), record("one", "beta", KindCredential, "theirs"))
	require.ErrorIs(t, err, ErrConflict)
	err = f.store.Put(context.Background(), record("one", "alpha", KindBinding, "bound"))
	require.ErrorIs(t, err, ErrConflict)

	assert.Equal(t, before, snapshot(t, f.dir))
	requireSecret(t, f.store, "one", "mine")
}

func TestPutRefusesTheRecordPastTheLimitOfRecordsAndWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.put(record("a-000", "alpha", KindCredential, "x"))
	// The store holds as many records as it can, every one of them sealed, so that each opens.
	image := f.image()
	material := f.material()
	for i := 1; i < MaxRecords; i++ {
		image.entries = append(image.entries, sealed(t, material, image, record(fmt.Sprintf("a-%03d", i), "alpha", KindCredential, "x")))
	}
	require.Len(t, image.entries, MaxRecords)
	require.NoError(t, os.WriteFile(f.storePath(), signed(t, image, material), 0o600))
	f.reopen()
	before := snapshot(t, f.dir)

	err := f.store.Put(context.Background(), record("z-new", "alpha", KindCredential, "x"))

	require.ErrorIs(t, err, ErrStoreFull)
	assert.Equal(t, before, snapshot(t, f.dir), "nothing was written")
	require.NoError(t, f.store.Put(context.Background(), record("a-000", "alpha", KindCredential, "replaced")), "an id that is there can still be replaced")
	requireSecret(t, f.reopen(), "a-300", "x") // A record that the replacement did not touch still opens.
}

func TestLimitsAreEnforcedAtTheirBoundaries(t *testing.T) {
	valid := func() Record { return record("id", "owner", KindCredential, "x") }
	metaOf := func(entries, keyBytes, valueBytes int) map[string]string {
		meta := map[string]string{}
		for i := range entries {
			key := strings.Repeat("k", keyBytes-2) + string(rune('a'+i/10)) + string(rune('a'+i%10))
			meta[key] = strings.Repeat("v", valueBytes)
		}
		return meta
	}
	with := func(change func(*Record)) Record {
		r := valid()
		change(&r)
		return r
	}
	accepted := map[string]Record{
		"the longest id":         with(func(r *Record) { r.ID = strings.Repeat("i", MaxIDBytes) }),
		"the longest owner":      with(func(r *Record) { r.Owner = strings.Repeat("o", MaxOwnerBytes) }),
		"the most meta entries":  with(func(r *Record) { r.Meta = metaOf(MaxMetaEntries, 8, 1) }),
		"the longest meta key":   with(func(r *Record) { r.Meta = metaOf(1, MaxMetaKeyBytes, 1) }),
		"the longest meta value": with(func(r *Record) { r.Meta = metaOf(1, 8, MaxMetaValueBytes) }),
		"the most bytes of meta": with(func(r *Record) { r.Meta = metaOf(4, 8, (MaxMetaBytes-4*8)/4) }),
		"the longest secret":     with(func(r *Record) { *r = r.WithSecret(make([]byte, MaxSecretBytes)) }),
		"no secret":              with(func(r *Record) { *r = r.WithSecret(nil) }),
		"every character of the sets": with(func(r *Record) {
			r.ID = "aZ09._-"
			r.Owner = "Plugin.v2_x-y"
			r.Meta = map[string]string{"A.b_c-9": ""}
		}),
	}
	refused := map[string]struct {
		record Record
		class  error
	}{
		"an empty id":               {with(func(r *Record) { r.ID = "" }), ErrInvalid},
		"an id one byte too long":   {with(func(r *Record) { r.ID = strings.Repeat("i", MaxIDBytes+1) }), ErrInvalid},
		"an id with a separator":    {with(func(r *Record) { r.ID = "a/b" }), ErrInvalid},
		"an id with a space":        {with(func(r *Record) { r.ID = "a b" }), ErrInvalid},
		"an id with a nul":          {with(func(r *Record) { r.ID = "a\x00b" }), ErrInvalid},
		"an id with a non-ASCII":    {with(func(r *Record) { r.ID = "\u00e9" }), ErrInvalid},
		"an empty owner":            {with(func(r *Record) { r.Owner = "" }), ErrInvalid},
		"an owner too long":         {with(func(r *Record) { r.Owner = strings.Repeat("o", MaxOwnerBytes+1) }), ErrInvalid},
		"an owner with a path":      {with(func(r *Record) { r.Owner = "../x" }), ErrInvalid},
		"no kind":                   {with(func(r *Record) { r.Kind = "" }), ErrInvalid},
		"an unknown kind":           {with(func(r *Record) { r.Kind = "token" }), ErrInvalid},
		"too many meta entries":     {with(func(r *Record) { r.Meta = metaOf(MaxMetaEntries+1, 8, 1) }), ErrTooLarge},
		"a meta key too long":       {with(func(r *Record) { r.Meta = metaOf(1, MaxMetaKeyBytes+1, 1) }), ErrInvalid},
		"an empty meta key":         {with(func(r *Record) { r.Meta = map[string]string{"": "v"} }), ErrInvalid},
		"a meta key with a space":   {with(func(r *Record) { r.Meta = map[string]string{"a b": "v"} }), ErrInvalid},
		"a meta value too long":     {with(func(r *Record) { r.Meta = metaOf(1, 8, MaxMetaValueBytes+1) }), ErrTooLarge},
		"a meta value not UTF-8":    {with(func(r *Record) { r.Meta = map[string]string{"k": "\xff\xfe"} }), ErrInvalid},
		"too many bytes of meta":    {with(func(r *Record) { r.Meta = metaOf(5, 8, (MaxMetaBytes-5*8)/5+1) }), ErrTooLarge},
		"a secret one byte too big": {with(func(r *Record) { *r = r.WithSecret(make([]byte, MaxSecretBytes+1)) }), ErrTooLarge},
	}

	for name, rec := range accepted {
		t.Run("accepts "+name, func(t *testing.T) {
			f := newFixture(t)
			require.NoError(t, f.store.Put(context.Background(), rec))
			got, err := f.reopen().Get(context.Background(), rec.ID)
			require.NoError(t, err)
			requireSameRecord(t, rec, got)
		})
	}
	for name, c := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			f := newFixture(t)
			err := f.store.Put(context.Background(), c.record)
			require.ErrorIs(t, err, c.class)
			assert.Empty(t, fileNames(t, f.dir), "nothing was written")
			_, created, _ := f.custody.counts()
			assert.Zero(t, created, "and no key was made for it")
			assert.Equal(t, Empty, f.store.State())
		})
	}
}

func TestOperationsRefuseAnIDOrOwnerThatCannotBeOne(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	_, err := f.store.Get(ctx, "")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = f.store.Get(ctx, "a/b")
	require.ErrorIs(t, err, ErrInvalid)
	require.ErrorIs(t, f.store.Delete(ctx, ""), ErrInvalid)
	require.ErrorIs(t, f.store.EraseOwner(ctx, ""), ErrInvalid)
	require.ErrorIs(t, f.store.EraseOwner(ctx, "a b"), ErrInvalid)
}

func TestADoneContextStopsEveryOperationBeforeItDoesAnything(t *testing.T) {
	f := newFixture(t)
	f.put(record("one", "alpha", KindCredential, "x"))
	before := snapshot(t, f.dir)
	done, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := f.store.Get(done, "one")
	require.ErrorIs(t, err, context.Canceled)
	_, err = f.store.List(done, "", "")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, f.store.Put(done, record("two", "alpha", KindCredential, "y")), context.Canceled)
	require.ErrorIs(t, f.store.Delete(done, "one"), context.Canceled)
	require.ErrorIs(t, f.store.EraseOwner(done, "alpha"), context.Canceled)

	assert.Equal(t, before, snapshot(t, f.dir))
	assert.Equal(t, Ready, f.store.State(), "a done context is not a lock")
}

func TestAFileThatAppearsAfterOpenIsNotReplacedByTheFirstWrite(t *testing.T) {
	f := newFixture(t) // The store is Empty.
	other := newFixture(t)
	other.put(record("elsewhere", "alpha", KindCredential, "theirs"))
	foreign := other.storeBytes()
	require.NoError(t, os.WriteFile(f.storePath(), foreign, 0o600))

	err := f.store.Put(context.Background(), record("one", "alpha", KindCredential, "mine"))

	require.ErrorIs(t, err, ErrLocked, "the file is not this custody's")
	assert.Equal(t, LockedKeyMissing, f.store.State())
	after, readErr := os.ReadFile(f.storePath())
	require.NoError(t, readErr)
	assert.True(t, bytes.Equal(foreign, after), "the file is as it was")
	_, created, _ := f.custody.counts()
	assert.Zero(t, created, "no key was made for a file that exists")
}
