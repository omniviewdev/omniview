package credentialstore

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The tests of Reown (reown.go). Where a test needs a store of version 1, which this build never makes, it makes one as the builds before made it
// (putVersion1); the golden store of legacy_test.go is what one of those builds really wrote.

// mixedRecords are records of both kinds under several owners, as a store that was made before the host owned the credentials holds them: meta and
// none, a secret with every byte value in it and an empty one, the most meta that a record may hold, and a credential that is the host's already.
func mixedRecords() []Record {
	everyByte := make([]byte, 4*256)
	for i := range everyByte {
		everyByte[i] = byte(i)
	}
	return []Record{
		withMeta(record("c-alpha", "alpha", KindCredential, "alpha-secret"), "format", "1", "label", "Alpha"),
		record("c-alpha-empty", "alpha", KindCredential, ""),
		Record{ID: "c-beta-full", Owner: "beta", Kind: KindCredential, Meta: fullMeta()}.WithSecret(everyByte),
		withMeta(record("b-alpha", "alpha", KindBinding, "binding-secret"), "format", "1"),
		record("b-beta", "beta", KindBinding, ""),
		withMeta(record("c-host", HostOwner, KindCredential, "host-secret"), "label", "the host's already"),
	}
}

// recordsOf is every record of the store that opens, whole, by id: a record that does not open is not in it.
func recordsOf(t *testing.T, store *Store) map[string]Record {
	t.Helper()
	summaries, err := store.ListWithDamaged(context.Background(), "", "")
	require.NoError(t, err)
	all := make(map[string]Record, len(summaries))
	for _, summary := range summaries {
		if summary.Damaged {
			continue
		}
		rec, getErr := store.Get(context.Background(), summary.ID)
		require.NoError(t, getErr)
		all[summary.ID] = rec
	}
	return all
}

// requireReowned checks that now is what Reown makes of was: the same record, owned by the host if it is a credential and by its owner if not.
func requireReowned(t *testing.T, was, now Record) {
	t.Helper()
	owner := was.Owner
	if was.Kind == KindCredential {
		owner = HostOwner
	}
	require.Equal(t, was.ID, now.ID)
	require.Equal(t, owner, now.Owner, "the owner of %q", was.ID)
	require.Equal(t, was.Kind, now.Kind, "the kind of %q", was.ID)
	require.True(t, was.Updated.Equal(now.Updated), "the time of update of %q is what it was", was.ID)
	require.True(t, maps.Equal(was.Meta, now.Meta), "the meta of %q is what it was", was.ID)
	require.True(t, bytes.Equal(was.Secret(), now.Secret()), "the secret of %q is what it was", was.ID)
}

// damage rewrites the store file of the fixture with one record changed as only the holder of the key can change it, and the tag of the file made
// again: the file is whole, and the record fails authentication. The store is opened again.
func (f *fixture) damage(id string, how func(image *fileImage, index int)) {
	f.t.Helper()
	image := f.image()
	index, found := image.find(id)
	require.True(f.t, found, id)
	how(image, index)
	require.NoError(f.t, os.WriteFile(f.storePath(), signed(f.t, image, f.material()), 0o600))
	f.reopen()
}

func flipPayload(image *fileImage, index int) {
	payload := bytes.Clone(image.entries[index].payload)
	payload[len(payload)/2] ^= 1
	image.entries[index].payload = payload
}

func flipWrapped(image *fileImage, index int) {
	wrapped := bytes.Clone(image.entries[index].wrapped)
	wrapped[0] ^= 1
	image.entries[index].wrapped = wrapped
}

func editOwner(owner string) func(*fileImage, int) {
	return func(image *fileImage, index int) { image.entries[index].owner = owner }
}

func editKind(kind Kind) func(*fileImage, int) {
	return func(image *fileImage, index int) { image.entries[index].kind = kind }
}

func TestReownGivesEveryCredentialToTheHostAndChangesNothingElseOfAnyRecord(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	before := recordsOf(t, f.store)
	was := f.image()
	require.Equal(t, legacyFormatVersion, was.header.version)

	moved, err := f.store.Reown(ctx)

	require.NoError(t, err)
	assert.Equal(t, 3, moved, "the credentials of plugins, and not the one that is the host's already, nor the bindings")
	now := f.image()
	assert.Equal(t, formatVersion, now.header.version, "the store is of the version that this build writes")
	assert.Equal(t, was.header.generation+1, now.header.generation, "in one generation")
	assert.Equal(t, was.header.storeID, now.header.storeID, "of the same store")
	assert.Equal(t, was.header.keyID, now.header.keyID, "under the same key")
	require.Len(t, now.entries, len(was.entries))
	after := recordsOf(t, f.store)
	require.Len(t, after, len(before), "nothing is dropped and nothing is made")
	for id, was := range before {
		requireReowned(t, was, after[id])
	}
	for i := range now.entries {
		assert.Equal(t, was.entries[i].id, now.entries[i].id, "the ids are the same, in the same order")
		assert.NotEqual(t, was.entries[i].payload, now.entries[i].payload, "every record is sealed again, with a new nonce")
		assert.NotEqual(t, was.entries[i].wrapped, now.entries[i].wrapped, "and a new data key")
	}
	requireNothingBesideTheStoreFile(t, f.dir, "the generation of version 1 is not kept")

	for _, list := range []struct {
		owner string
		kind  Kind
		want  []string
	}{
		{HostOwner, KindCredential, []string{"c-alpha", "c-alpha-empty", "c-beta-full", "c-host"}},
		{"alpha", KindCredential, []string{}},
		{"beta", KindCredential, []string{}},
		{"alpha", KindBinding, []string{"b-alpha"}},
		{"beta", KindBinding, []string{"b-beta"}},
	} {
		listed, listErr := f.store.List(ctx, list.owner, list.kind)
		require.NoError(t, listErr)
		ids := []string{}
		for _, summary := range listed {
			ids = append(ids, summary.ID)
		}
		assert.Equal(t, list.want, ids, "the %s records of %q", list.kind, list.owner)
	}

	// No record of the new generation opens under the version of the old one: each was sealed again, and nothing was copied.
	keys, err := newKeySet(f.material(), now.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()
	older := now.header
	older.version = legacyFormatVersion
	for i := range now.entries {
		_, openErr := keys.open(&older, &now.entries[i])
		require.ErrorIs(t, openErr, ErrRecordDamaged, "record %d does not open under version 1", i)
	}
}

func TestAnIdThatReownMovedBelongsToTheHostAndAPluginCannotTakeItBack(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	_, err := f.store.Reown(ctx)
	require.NoError(t, err)

	require.ErrorIs(t, f.store.Put(ctx, record("c-alpha", "alpha", KindCredential, "taken")), ErrConflict, "an id of the host's is held, as any id of another owner is")
	require.NoError(t, f.store.EraseOwner(ctx, "alpha"))
	_, getErr := f.store.Get(ctx, "b-alpha")
	require.ErrorIs(t, getErr, ErrNotFound, "the erase of a plugin's records takes its bindings")
	requireSecret(t, f.store, "c-alpha", "alpha-secret")
	requireSecret(t, f.store, "c-alpha-empty", "")
	assert.Contains(t, contents(t, f.store), "c-beta-full", "and no credential: they are not the plugin's any more")

	require.NoError(t, f.store.Put(ctx, record("c-alpha", HostOwner, KindCredential, "replaced")), "the host replaces its own")
	requireSecret(t, f.store, "c-alpha", "replaced")
	assert.Equal(t, formatVersion, f.image().header.version, "in the version that the store has been since")
	assert.Equal(t, HostOwner, recordsOf(t, f.store)["c-alpha"].Owner)
}

func TestAChangeThatIsNotAReownKeepsTheVersionOfTheFileItRewrites(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(s *Store) error{
		"a put":    func(s *Store) error { return s.Put(ctx, record("c-new", "alpha", KindCredential, "new")) },
		"a delete": func(s *Store) error { return s.Delete(ctx, "c-alpha") },
		"an erase": func(s *Store) error { return s.EraseOwner(ctx, "alpha") },
	} {
		t.Run(name+", in a store of version 1", func(t *testing.T) {
			f := newFixture(t)
			f.putVersion1(mixedRecords()...)

			require.NoError(t, change(f.store))

			assert.Equal(t, legacyFormatVersion, f.image().header.version, "a store of version 1 stays one until it is reowned")
			_, state := frozenStructureOf(f.storeBytes(), maxFileBytes)
			assert.Equal(t, Ready, state, "and the build before this one still reads it")
		})
		t.Run(name+", in a store of version 2", func(t *testing.T) {
			f := newFixture(t)
			f.put(mixedRecords()...)

			require.NoError(t, change(f.store))

			assert.Equal(t, formatVersion, f.image().header.version)
		})
	}
}

func TestReownOfAStoreOfVersion2AlreadyMovesTheCredentialsThatPluginsOwn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.put(mixedRecords()...)
	before := recordsOf(t, f.store)
	generation := f.image().header.generation
	require.Equal(t, formatVersion, f.image().header.version, "a store that this build makes is of version 2, with the credentials of plugins in it until Reown")

	moved, err := f.store.Reown(ctx)

	require.NoError(t, err)
	assert.Equal(t, 3, moved)
	assert.Equal(t, generation+1, f.image().header.generation)
	after := recordsOf(t, f.store)
	require.Len(t, after, len(before))
	for id, was := range before {
		requireReowned(t, was, after[id])
	}
}

func TestReownOfAStoreOfVersion1ThatHoldsNoCredentialMakesItAStoreOfVersion2AndNothingMore(t *testing.T) {
	ctx := context.Background()
	for name, records := range map[string][]Record{
		"only bindings":    {record("b1", "alpha", KindBinding, "one"), record("b2", "beta", KindBinding, "two")},
		"no record at all": nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.putVersion1(records...)
			before := recordsOf(t, f.store)
			generation := f.image().header.generation

			moved, err := f.store.Reown(ctx)

			require.NoError(t, err)
			assert.Zero(t, moved)
			assert.Equal(t, formatVersion, f.image().header.version)
			assert.Equal(t, generation+1, f.image().header.generation)
			after := recordsOf(t, f.store)
			require.Len(t, after, len(before))
			for id, was := range before {
				requireReowned(t, was, after[id])
			}
		})
	}
}

func TestAReownThatHasNothingToMoveWritesNothingAndAsksNoKey(t *testing.T) {
	ctx := context.Background()
	t.Run("a second reown", func(t *testing.T) {
		f := newFixture(t)
		f.putVersion1(mixedRecords()...)
		_, err := f.store.Reown(ctx)
		require.NoError(t, err)
		written := f.storeBytes()
		opened, created, deleted := f.custody.counts()

		moved, err := f.store.Reown(ctx)

		require.NoError(t, err)
		assert.Zero(t, moved)
		assert.True(t, bytes.Equal(written, f.storeBytes()), "nothing was written: not a byte of the file, and not a generation")
		openedAfter, createdAfter, deletedAfter := f.custody.counts()
		assert.Equal(t, []int{opened, created, deleted}, []int{openedAfter, createdAfter, deletedAfter}, "the custody was not asked for the key")
		requireNothingBesideTheStoreFile(t, f.dir, "and nothing was made beside the file")
	})
	t.Run("a store that has no file", func(t *testing.T) {
		f := newFixture(t)

		moved, err := f.store.Reown(ctx)

		require.NoError(t, err)
		assert.Zero(t, moved)
		assert.Empty(t, fileNames(t, f.dir), "no store file was made")
		opened, created, deleted := f.custody.counts()
		assert.Zero(t, opened+created+deleted, "and no key was asked for, made or deleted")
		assert.Equal(t, Empty, f.store.State())
	})
	t.Run("a store of version 2 that holds the host's credentials and bindings", func(t *testing.T) {
		f := newFixture(t)
		f.put(record("c1", HostOwner, KindCredential, "one"), record("b1", "alpha", KindBinding, "two"))
		written := f.storeBytes()
		openedBefore, _, _ := f.custody.counts()

		moved, err := f.store.Reown(ctx)

		require.NoError(t, err)
		assert.Zero(t, moved)
		assert.True(t, bytes.Equal(written, f.storeBytes()))
		openedAfter, _, _ := f.custody.counts()
		assert.Equal(t, openedBefore, openedAfter, "no key was asked for: the clear part of the file says that there is nothing to move")
	})
}

func TestAReownOfAStoreThatIsLockedChangesNothingAndTheRetryOnceTheCauseIsGoneMovesThem(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	f.custody.set(keycustody.ErrLocked, nil, nil)
	locked := f.open(nil)
	before := snapshot(t, f.dir)

	moved, err := locked.Reown(ctx)

	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, err, ErrCustodyLocked)
	assert.Zero(t, moved)
	assert.Equal(t, before, snapshot(t, f.dir), "nothing was touched")

	f.custody.set(nil, nil, nil)
	unlocked := f.open(nil)
	moved, err = unlocked.Reown(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, moved)
}

// A record that fails authentication is not the host's to open, and not Reown's to drop: it goes into the new generation as the bytes it was, under the
// owner and the kind that the file says, and the store still lists it as damaged and still removes it.
func TestAReownCopiesWhatCannotBeOpenedAsItIsAndMovesTheRest(t *testing.T) {
	ctx := context.Background()
	records := func() []Record {
		return []Record{
			withMeta(record("c1", "alpha", KindCredential, "one"), "label", "first"),
			record("c2", "beta", KindCredential, "two"),
			withMeta(record("b1", "alpha", KindBinding, "three"), "format", "1"),
			record("c3", "alpha", KindCredential, "four"),
		}
	}
	cases := []struct {
		name  string
		id    string
		how   func(image *fileImage, index int)
		owner string // What the file says of the owner of the record that is damaged,
		kind  Kind   // and of its kind.
		moved int
	}{
		{"a byte of the payload of a credential", "c1", flipPayload, "alpha", KindCredential, 2},
		{"a byte of the wrapped key of a credential", "c2", flipWrapped, "beta", KindCredential, 2},
		{"a byte of the payload of a binding", "b1", flipPayload, "alpha", KindBinding, 3},
		{"an owner that was edited by hand", "c3", editOwner("gamma"), "gamma", KindCredential, 2},
		{"an owner that was edited by hand to the host's", "c1", editOwner(HostOwner), HostOwner, KindCredential, 2},
		{"a kind that was edited by hand", "c1", editKind(KindBinding), "alpha", KindBinding, 2},
		{"the payloads of two records exchanged", "c1", exchangePayloads("c3"), "alpha", KindCredential, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.putVersion1(records()...)
			f.damage(c.id, c.how)
			require.Contains(t, damagedIDs(t, f.store), c.id, "the record fails authentication before Reown")

			moved := reownWhole(t, f)

			assert.Equal(t, c.moved, moved, "the credentials that open, and none that does not")
			summaries, err := f.store.ListWithDamaged(ctx, c.owner, c.kind)
			require.NoError(t, err)
			assert.True(t, slices.ContainsFunc(summaries, func(s Summary) bool { return s.ID == c.id && s.Damaged }),
				"it is still listed as damaged, under the owner and the kind that the file says")

			// A second move writes nothing: what is damaged stays as it is, and is not moved.
			written := f.storeBytes()
			again, err := f.store.Reown(ctx)
			require.NoError(t, err)
			assert.Zero(t, again)
			assert.True(t, bytes.Equal(written, f.storeBytes()), "nothing is written for a record that cannot be moved")

			// And it is removed as it was: by its id, and nothing else goes with it.
			opened := len(recordsOf(t, f.store))
			require.NoError(t, f.store.Delete(ctx, c.id))
			assert.NotContains(t, damagedIDs(t, f.store), c.id)
			assert.Len(t, recordsOf(t, f.store), opened, "the records that open are the ones that did")
		})
	}
}

// exchangePayloads damages two records at once: the record that it is applied to and the record with the id have their payloads exchanged.
func exchangePayloads(id string) func(*fileImage, int) {
	return func(image *fileImage, index int) {
		other, found := image.find(id)
		if !found {
			panic("no record " + id)
		}
		image.entries[index].payload, image.entries[other].payload = image.entries[other].payload, image.entries[index].payload
	}
}

// reownWhole reowns the store of the fixture, a store of version 1 in which some records may fail authentication, and checks what must hold of any
// store: nothing is dropped, the ids are the same in the same order, a record that does not open is the bytes it was, and a record that opens is what
// it was in everything but its owner, which is the host's for a credential. It answers the number of records that Reown said it moved, which is
// also the number of credentials that opened and were not the host's.
func reownWhole(t *testing.T, f *fixture) int {
	t.Helper()
	before := f.image()
	wasDamaged := damagedIDs(t, f.store)
	opened := recordsOf(t, f.store)
	wantMoved := 0
	for _, rec := range opened {
		if rec.Kind == KindCredential && rec.Owner != HostOwner {
			wantMoved++
		}
	}

	moved, err := f.store.Reown(context.Background())

	require.NoError(t, err)
	require.Equal(t, wantMoved, moved)
	after := f.image()
	require.Equal(t, formatVersion, after.header.version)
	require.Len(t, after.entries, len(before.entries), "nothing is dropped")
	for i := range after.entries {
		require.Equal(t, before.entries[i].id, after.entries[i].id)
		if slices.Contains(wasDamaged, after.entries[i].id) {
			require.Equal(t, before.entries[i], after.entries[i], "the record %q that does not open is the bytes it was", after.entries[i].id)
		}
	}
	require.Equal(t, wasDamaged, damagedIDs(t, f.store), "the same records are damaged, and no other")
	now := recordsOf(t, f.store)
	require.Len(t, now, len(opened))
	for id, was := range opened {
		requireReowned(t, was, now[id])
	}
	return moved
}

// damagedIDs are the ids of the records of the store that fail authentication, in order.
func damagedIDs(t *testing.T, store *Store) []string {
	t.Helper()
	summaries, err := store.ListWithDamaged(context.Background(), "", "")
	require.NoError(t, err)
	ids := []string{}
	for _, summary := range summaries {
		if summary.Damaged {
			ids = append(ids, summary.ID)
		}
	}
	return ids
}

// seededRecords are up to 35 records of both kinds, under owners that are plugins and the host, with secrets of every size up to 300 bytes
// and every byte value, and with meta or none, as a seed makes them.
func seededRecords(rng *rand.Rand) []Record {
	owners := []string{"alpha", "beta", "gamma-plugin", "a", HostOwner}
	kinds := []Kind{KindCredential, KindBinding}
	records := make([]Record, rng.IntN(36))
	for i := range records {
		secret := make([]byte, rng.IntN(300))
		for j := range secret {
			secret[j] = byte(rng.IntN(256))
		}
		meta := map[string]string{}
		for range rng.IntN(5) {
			meta["k"+strconv.Itoa(rng.IntN(40))] = "v" + strconv.Itoa(rng.IntN(1000))
		}
		records[i] = Record{
			ID: fmt.Sprintf("id-%03d-%02d", rng.IntN(1000), i), Owner: owners[rng.IntN(len(owners))], Kind: kinds[rng.IntN(len(kinds))],
			Meta: meta,
		}.WithSecret(secret)
	}
	return records
}

// Whatever a store holds, a Reown of it makes it the same store with the credentials owned by the host: the same ids in the same order, every record
// that opens the same in everything but its owner, and every record that does not open the same bytes.
func TestNothingIsDroppedOrChangedWhateverASeededStoreHolds(t *testing.T) {
	for seed := range uint64(12) {
		t.Run("seed "+strconv.FormatUint(seed, 10), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 0x5eed))
			records := seededRecords(rng)
			f := newFixture(t)
			f.putVersion1(records...)
			for _, i := range rng.Perm(len(records))[:min(len(records), rng.IntN(4))] {
				f.damage(records[i].ID, flipPayload)
			}

			reownWhole(t, f)
		})
	}
}

// The check that comes before the commit: a generation that is not the store it replaces, by whatever fault in making it, is refused with nothing
// written. The faults are put in the records that Reown has made, and the check, which is not told of them, has to find each.
func TestAReownWhoseNewGenerationIsNotTheStoreItReplacesIsRefusedAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	// The records in the order of their ids: b1, c1, c2, c3 (which fails authentication).
	records := []Record{
		withMeta(record("c1", "alpha", KindCredential, "one"), "label", "first"),
		record("c2", "beta", KindCredential, "two"),
		withMeta(record("b1", "alpha", KindBinding, "three"), "format", "1"),
		record("c3", "alpha", KindCredential, "four"),
	}
	resealed := func(t *testing.T, keys *keySet, from, next *fileImage, index int, change func(*Record)) {
		t.Helper()
		rec, err := keys.open(&from.header, &from.entries[index])
		require.NoError(t, err)
		defer rec.Wipe()
		if rec.Kind == KindCredential {
			rec.Owner = HostOwner
		}
		change(&rec)
		made, err := keys.seal(&next.header, &rec)
		require.NoError(t, err)
		next.entries[index] = made
	}
	faults := map[string]func(t *testing.T, keys *keySet, from, next *fileImage){
		"a record dropped": func(_ *testing.T, _ *keySet, _, next *fileImage) { next.entries = slices.Delete(next.entries, 1, 2) },
		"a record added": func(_ *testing.T, _ *keySet, _, next *fileImage) {
			next.entries = append(next.entries, next.entries[len(next.entries)-1])
			next.entries[len(next.entries)-1].id = "zz"
		},
		"a secret changed": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 1, func(r *Record) { *r = r.WithSecret([]byte("other")) })
		},
		"a secret made one byte longer": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 2, func(r *Record) { *r = r.WithSecret(append(bytes.Clone(r.Secret()), 0)) })
		},
		"meta changed": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 1, func(r *Record) { r.Meta = map[string]string{"label": "changed"} })
		},
		"meta dropped": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 1, func(r *Record) { r.Meta = nil })
		},
		"the time of update changed": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 2, func(r *Record) { r.Updated = r.Updated.Add(time.Second) })
		},
		"a credential left with its plugin": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 1, func(r *Record) { r.Owner = "alpha" })
		},
		"a credential given to the owner of another": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 1, func(r *Record) { r.Owner = "beta" })
		},
		"a binding given to the host": func(t *testing.T, keys *keySet, from, next *fileImage) {
			resealed(t, keys, from, next, 0, func(r *Record) { r.Owner = HostOwner })
		},
		"a record left sealed to version 1": func(_ *testing.T, _ *keySet, from, next *fileImage) {
			next.entries[1] = from.entries[1]
		},
		"the ciphertexts of two records exchanged": func(_ *testing.T, _ *keySet, _, next *fileImage) {
			next.entries[1].payload, next.entries[2].payload = next.entries[2].payload, next.entries[1].payload
			next.entries[1].wrapped, next.entries[2].wrapped = next.entries[2].wrapped, next.entries[1].wrapped
		},
		"the id of a record changed": func(_ *testing.T, _ *keySet, _, next *fileImage) { next.entries[2].id = "c2x" },
		"a record duplicated in the place of another": func(_ *testing.T, _ *keySet, _, next *fileImage) {
			next.entries[2] = next.entries[1]
		},
		"a record that did not open, changed": func(_ *testing.T, _ *keySet, _, next *fileImage) {
			next.entries[3].payload = bytes.Clone(next.entries[3].payload)
			next.entries[3].payload[0] ^= 1
		},
		"a record that did not open, given another owner": func(_ *testing.T, _ *keySet, _, next *fileImage) {
			next.entries[3].owner = HostOwner
		},
		"the version left at 1": func(_ *testing.T, _ *keySet, _, next *fileImage) { next.header.version = legacyFormatVersion },
		"the generation not advanced": func(_ *testing.T, _ *keySet, from, next *fileImage) {
			next.header.generation = from.header.generation
		},
		"the store id changed": func(_ *testing.T, _ *keySet, _, next *fileImage) { next.header.storeID[0] ^= 1 },
	}
	for name, fault := range faults {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.putVersion1(records...)
			f.damage("c3", flipPayload)
			before := snapshot(t, f.dir)
			wasContents := recordsOf(t, f.store)
			hook := &recorder{}
			f.store = f.open(hook.fault)

			moved, err := f.store.reown(ctx, func(keys *keySet, from, next *fileImage) (int, error) {
				count, remakeErr := reownRecords(keys, from, next)
				fault(t, keys, from, next)
				return count, remakeErr
			})

			require.ErrorIs(t, err, ErrNotVerified)
			assert.Zero(t, moved)
			assert.Equal(t, before, snapshot(t, f.dir), "the file that was there is the store, and nothing is beside it")
			assert.Empty(t, hook.steps, "no file was made, written or renamed: the check comes before the first step")
			assert.Equal(t, Ready, f.store.State())
			assert.Equal(t, legacyFormatVersion, f.image().header.version)
			after := recordsOf(t, f.store)
			require.Len(t, after, len(wasContents))
			for id, was := range wasContents {
				require.True(t, sameRecord(was, after[id]), "the record %q is as it was", id)
			}

			moved, err = f.store.Reown(ctx)
			require.NoError(t, err, "the store is as it was, and a Reown that is right goes through")
			assert.Equal(t, 2, moved)
		})
	}
}

// A store whose file is at the size that the store allows does not take a rewrite that makes it larger: the owner HostOwner is longer than the
// owner of a plugin that has a name of a letter. It is refused with nothing written, as any change that would make the file too large is.
func TestAReownThatWouldMakeTheFileLargerThanTheStoreAllowsIsRefusedAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.putVersion1(record("r1", "a", KindCredential, "one"))
	size := len(f.storeBytes())
	f.maxFile = size
	f.reopen()
	before := snapshot(t, f.dir)

	moved, err := f.store.Reown(ctx)

	require.ErrorIs(t, err, ErrStoreFull)
	assert.Zero(t, moved)
	assert.Equal(t, before, snapshot(t, f.dir))

	f.maxFile = size + (len(HostOwner)-len("a"))*2 // The owner is in the clear and in the sealed record.
	f.reopen()
	moved, err = f.store.Reown(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, moved)
	assert.Len(t, f.storeBytes(), f.maxFile, "the largest file that the store allows is the one that it wrote")
}

func TestNoPlaintextIsOnDiskAtAnyStepOfAReownAndNoCiphertextOfTheOldGenerationIsLeft(t *testing.T) {
	f := newFixture(t)
	f.putVersion1(
		sentinelRecord("r1", secretOne, metaOne), record("r2", ownerMarker, KindBinding, secretTwo),
		record("r3", "bystander", KindCredential, secretThree),
	)
	old := f.image().entries
	scans := 0
	seen := map[string]bool{}
	hook := &recorder{hook: func(step string) {
		scans++
		requireNoPlaintext(t, f.dir, "before the step "+step)
		for _, name := range fileNames(t, f.dir) {
			seen[name] = true
		}
	}}
	f.store = f.open(hook.fault)

	moved, err := f.store.Reown(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 2, moved)
	assert.Greater(t, scans, 8, "every step was scanned")
	assert.True(t, seen[tempName] && seen[oldName], "and the scans met the temporary file and the old file")
	requireNoPlaintext(t, f.dir, "after it")
	for _, e := range old {
		requireNoneContain(t, f.dir, "the ciphertext of a record of the generation before", e.payload)
		requireNoneContain(t, f.dir, "the wrapped key of a record of the generation before", e.wrapped)
	}
	requireNothingBesideTheStoreFile(t, f.dir, "no generation is kept")
}

func TestTwoStoresThatReownTheSameRootTogetherMoveEveryCredentialOnce(t *testing.T) {
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	stores := []*Store{f.store, f.open(nil)}
	generation := f.image().header.generation
	moved := make([]int, len(stores))
	failed := make([]error, len(stores))
	var wg sync.WaitGroup

	for i, store := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			moved[i], failed[i] = store.Reown(context.Background())
		}()
	}
	wg.Wait()

	for _, err := range failed {
		require.NoError(t, err)
	}
	assert.Equal(t, 3, moved[0]+moved[1], "each credential was moved once, by one of them")
	assert.Equal(t, generation+1, f.image().header.generation, "in one generation, and not one for each")
	for id, rec := range recordsOf(t, f.store) {
		if rec.Kind == KindCredential {
			assert.Equal(t, HostOwner, rec.Owner, id)
		}
	}
	requireNothingBesideTheStoreFile(t, f.dir, "the generation of version 1 is gone")
}

func TestAPutThatRacesAReownIsNeverLostAndTheNextReownMovesWhatItLeftBehind(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	writer := f.open(nil)
	const writers = 6
	failed := make(chan error, writers+1)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := f.store.Reown(ctx)
		failed <- err
	}()
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			failed <- writer.Put(ctx, record("late-"+strconv.Itoa(i), "alpha", KindCredential, "late-secret-"+strconv.Itoa(i)))
		}()
	}
	wg.Wait()
	close(failed)

	for err := range failed {
		require.NoError(t, err)
	}
	reader := f.open(nil)
	for i := range writers {
		requireSecret(t, reader, "late-"+strconv.Itoa(i), "late-secret-"+strconv.Itoa(i))
	}
	for id, was := range map[string]string{"c-alpha": "alpha-secret", "c-host": "host-secret", "b-alpha": "binding-secret"} {
		requireSecret(t, reader, id, was)
	}
	_, err := reader.Reown(ctx)
	require.NoError(t, err, "what was put after the first Reown is a credential of a plugin, and the next moves it")
	for id, rec := range recordsOf(t, reader) {
		if rec.Kind == KindCredential {
			assert.Equal(t, HostOwner, rec.Owner, id)
		}
	}
	assert.Len(t, recordsOf(t, reader), len(mixedRecords())+writers, "every record is there")
}

func TestAFailedOrRefusedReownNamesNoSecretAndNoPath(t *testing.T) {
	ctx := context.Background()
	var collected []error
	for _, step := range []string{stepTempCreate, stepParkRename, stepInstallDirSync, stepWipeOld} {
		f := newFixture(t)
		f.custody.fixed = []byte(canaryKey)
		f.putVersion1(canaryRecord())
		hook := &recorder{also: map[string]bool{step: true}}
		f.store = f.open(hook.fault)
		_, err := f.store.Reown(ctx)
		require.Error(t, err, step)
		assert.NotContains(t, err.Error(), f.dir, "an error does not name a path")
		collected = append(collected, err)
	}
	f := newFixture(t)
	f.custody.fixed = []byte(canaryKey)
	f.putVersion1(canaryRecord())
	_, err := f.store.reown(ctx, func(keys *keySet, from, next *fileImage) (int, error) {
		count, remakeErr := reownRecords(keys, from, next)
		next.entries[0].payload = next.entries[0].payload[1:]
		return count, remakeErr
	})
	require.ErrorIs(t, err, ErrNotVerified)
	collected = append(collected, err)
	f.custody.set(keycustody.ErrLocked, nil, nil)
	_, err = f.open(nil).Reown(ctx)
	require.ErrorIs(t, err, ErrLocked)
	collected = append(collected, err)

	for _, collectedErr := range collected {
		requireNoCanary(t, "an error of Reown", collectedErr.Error())
	}
}

// What Reown answers for the number of records that it moved follows what the store answers for any change: a change that did not commit moved nothing,
// and one that committed and whose last steps did not finish (ErrCommitIncomplete) did move them, and the store shows it.
func TestAReownAnswersTheNumberItMovedOnlyForAChangeThatCommitted(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name      string
		step      string
		wantErr   error
		wantMoved int
		wantOwner string
	}{
		{"a failure before the new file is in place", stepInstallRename, ErrIO, 0, "alpha"},
		{"a failure after the new file is in place", stepInstallDirSync, ErrCommitIncomplete, 3, HostOwner},
		{"a failure of the overwrite of the old generation", stepWipeOld, ErrCommitIncomplete, 3, HostOwner},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.putVersion1(mixedRecords()...)
			f.store = f.open((&recorder{also: map[string]bool{c.step: true}}).fault)

			moved, err := f.store.Reown(ctx)

			require.ErrorIs(t, err, c.wantErr)
			assert.Equal(t, c.wantMoved, moved)
			assert.Equal(t, c.wantOwner, recordsOf(t, f.store)["c-alpha"].Owner)
		})
	}
}

func TestAReownWhoseContextIsDoneChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.putVersion1(mixedRecords()...)
	before := snapshot(t, f.dir)
	opened, _, _ := f.custody.counts()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	moved, err := f.store.Reown(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, moved)
	assert.Equal(t, before, snapshot(t, f.dir))
	openedAfter, _, _ := f.custody.counts()
	assert.Equal(t, opened, openedAfter, "the custody was not asked for the key")
}
