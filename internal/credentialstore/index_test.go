package credentialstore

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The clear index of a store that cannot be opened with its key (UnauthenticatedIndex): what it lists, for each way in which the key is not
// available, the directories in which it lists nothing, and what it never does: ask the custody, write, settle, or return what is sealed.

// unavailableKey is a way for the key of a store to be unavailable, and the state that a store opened so is in.
type unavailableKey struct {
	name  string
	state State
	// custody makes the key unavailable in the fixture, and returns the custody to open the store with.
	custody func(f *fixture) keycustody.Custody
}

func unavailableKeys() []unavailableKey {
	return []unavailableKey{
		{"the custody is locked", LockedCustodyLocked, func(f *fixture) keycustody.Custody {
			f.custody.set(keycustody.ErrLocked, nil, nil)
			return f.custody
		}},
		{"the key is gone", LockedKeyMissing, func(f *fixture) keycustody.Custody {
			require.NoError(f.t, f.custody.Delete(context.Background(), f.image().header.keyID))
			return f.custody
		}},
		{"there is no custody", LockedNoCustody, func(*fixture) keycustody.Custody { return keycustody.Unavailable{} }},
		{"the custody is of another kind", LockedKindMismatch, func(*fixture) keycustody.Custody { return newFakeCustody(productionKind) }},
	}
}

// askedOf is how many times the fake custodies among these were asked to open, make or delete a key.
func askedOf(custodies ...keycustody.Custody) int {
	asked := 0
	for _, custody := range custodies {
		if fake, ok := custody.(*fakeCustody); ok {
			opened, created, deleted := fake.counts()
			asked += opened + created + deleted
		}
	}
	return asked
}

// requireUntouched checks what the index must leave as it was: the directory byte for byte, the custody never asked, the state of the store.
func requireUntouched(t *testing.T, f *fixture, store *Store, state State, custodies []keycustody.Custody, before map[string]string, asked int) {
	t.Helper()
	assert.Equal(t, before, snapshot(t, f.dir), "not a byte of the directory changed")
	assert.Equal(t, asked, askedOf(custodies...), "the custody was not asked for anything")
	assert.Equal(t, state, store.State(), "the store is in the state it was in")
}

// requireIndex checks the index of a store that is not opened with its key: every entry, the filters, nothing that is sealed in what it renders as, and
// that the directory, the custody and the store are as they were.
func requireIndex(t *testing.T, f *fixture, store *Store, custodies []keycustody.Custody, want []IndexEntry) {
	t.Helper()
	ctx := context.Background()
	state := store.State()
	before := snapshot(t, f.dir)
	asked := askedOf(custodies...)

	entries, err := store.UnauthenticatedIndex(ctx, "", "")

	require.NoError(t, err)
	require.Equal(t, want, entries, "every record, in order of id: its id, its owner and its kind")
	rendered := fmt.Sprintf("%v %+v %#v", entries, entries, entries)
	requireNoCanary(t, "the index", rendered)
	for _, entry := range want {
		sameOwner, ownerErr := store.UnauthenticatedIndex(ctx, entry.Owner, "")
		require.NoError(t, ownerErr)
		require.Equal(t, slices.DeleteFunc(slices.Clone(want), func(e IndexEntry) bool { return e.Owner != entry.Owner }), sameOwner, "the records of one owner")
		sameKind, kindErr := store.UnauthenticatedIndex(ctx, "", entry.Kind)
		require.NoError(t, kindErr)
		require.Equal(t, slices.DeleteFunc(slices.Clone(want), func(e IndexEntry) bool { return e.Kind != entry.Kind }), sameKind, "the records of one kind")
	}
	none, noneErr := store.UnauthenticatedIndex(ctx, "an-owner-with-no-record", "")
	require.NoError(t, noneErr)
	require.NotNil(t, none, "no record is an empty list, as List answers it")
	require.Empty(t, none)
	requireUntouched(t, f, store, state, custodies, before, asked)
}

// A store whose key is not available, for each way that it can be not, lists the id, the owner and the kind of each of its records as the file says
// them, and nothing that the file seals: not a secret, not a piece of metadata, not a key, and no wrapped key or payload. It does not ask the custody,
// changes nothing on the disk, and leaves the store locked as it was: its other operations still answer the lock.
func TestTheIndexOfAStoreWhoseKeyIsNotAvailableListsTheIdOwnerAndKindOfEachRecordAndNothingSealed(t *testing.T) {
	base := newFixture(t)
	base.custody.fixed = []byte(canaryKey)
	base.put(
		canaryRecord(),
		withMeta(record("bind-one", "canary-owner", KindBinding, canarySecret), "format", canaryMeta),
		record("zeta", "other-owner", KindCredential, "other-secret"),
	)
	want := []IndexEntry{
		{ID: "bind-one", Owner: "canary-owner", Kind: KindBinding},
		{ID: "canary-id", Owner: "canary-owner", Kind: KindCredential},
		{ID: "zeta", Owner: "other-owner", Kind: KindCredential},
	}
	for _, key := range unavailableKeys() {
		t.Run(key.name, func(t *testing.T) {
			f := base.clone(t)
			custody := key.custody(f)
			store, err := Open(context.Background(), f.root, custody, f.clock.Now)
			require.NoError(t, err)
			require.Equal(t, key.state, store.State(), "precondition: the store is locked as the key says")

			requireIndex(t, f, store, []keycustody.Custody{f.custody, custody}, want)

			for name, operate := range lockedOperations(store) {
				require.ErrorIs(t, operate(), ErrLocked, "%s: the store is locked still", name)
			}
		})
	}
}

// What the index lists is what the store lists once it is opened with its key: the same records, with the same ids, owners and kinds.
func TestTheIndexIsWhatTheStoreListsOnceItIsOpenedWithItsKey(t *testing.T) {
	f := populated(t)
	f.custody.set(keycustody.ErrLocked, nil, nil)
	locked := f.open(nil)
	require.Equal(t, LockedCustodyLocked, locked.State())
	entries, err := locked.UnauthenticatedIndex(context.Background(), "", "")
	require.NoError(t, err)

	f.custody.set(nil, nil, nil)
	listed, err := f.open(nil).List(context.Background(), "", "")
	require.NoError(t, err)

	require.Len(t, listed, len(entries))
	for i, summary := range listed {
		assert.Equal(t, IndexEntry{ID: summary.ID, Owner: summary.Owner, Kind: summary.Kind}, entries[i])
	}
}

// A store that was opened with its key and whose key is gone later (a keychain that locks) answers its operations with the failure of the custody and stays
// Ready: it lists what it authenticated, which is what the file says while the file is the generation that it holds.
func TestAReadyStoreWhoseKeyIsGoneLaterListsTheIndexToo(t *testing.T) {
	f := populated(t)
	f.custody.set(keycustody.ErrLocked, nil, nil)
	_, err := f.store.List(context.Background(), "", "")
	require.ErrorIs(t, err, ErrCustodyLocked, "precondition: the key is not available now")
	require.Equal(t, Ready, f.store.State(), "and the store is Ready all the same")

	requireIndex(t, f, f.store, []keycustody.Custody{f.custody}, []IndexEntry{
		{ID: "one", Owner: "alpha", Kind: KindCredential},
		{ID: "two", Owner: "beta", Kind: KindBinding},
	})
}

// A Ready store lists what it authenticated, and not what the clear bytes of the file say now: a bit of the id of a record that was flipped on the disk since, which
// leaves a valid id (damage that nobody did, which no check of the framing finds), is not listed, where a store that is opened on that file without its key lists
// the other id. The key vouched for the image and cannot vouch for the file.
func TestAReadyStoreListsWhatItAuthenticatedAndNotWhatTheClearBytesOfTheFileSayNow(t *testing.T) {
	f := populated(t)
	data := f.storeBytes()
	idAt := headerBytes + len(f.image().header.custody) + lenSize8
	require.Equal(t, "one", string(data[idAt:idAt+len("one")]), "precondition: this is where the id of the first record is")
	data[idAt] ^= 0x01 // "one" is "nne" now: a valid id, and it still comes before "two".
	require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
	f.custody.set(keycustody.ErrLocked, nil, nil)
	_, err := f.store.List(context.Background(), "", "")
	require.ErrorIs(t, err, ErrCustodyLocked, "precondition: the key is not available now")
	require.Equal(t, Ready, f.store.State(), "and the store is Ready all the same")
	cold := f.open(nil)
	require.Equal(t, LockedCustodyLocked, cold.State(), "precondition: a store that is opened on the file now has no key")
	said, err := cold.UnauthenticatedIndex(context.Background(), "", "")
	require.NoError(t, err)
	require.Equal(t, []IndexEntry{
		{ID: "nne", Owner: "alpha", Kind: KindCredential},
		{ID: "two", Owner: "beta", Kind: KindBinding},
	}, said, "the file says another id, which its framing allows")

	requireIndex(t, f, f.store, []keycustody.Custody{f.custody}, []IndexEntry{
		{ID: "one", Owner: "alpha", Kind: KindCredential},
		{ID: "two", Owner: "beta", Kind: KindBinding},
	})
}

// A Ready store whose file is another generation than the one that it holds, because another Store wrote a newer one, cannot vouch for it: the error is that of
// LockedDamaged, the store is Ready as it was, and nothing was changed.
func TestAReadyStoreWhoseFileIsAnotherGenerationThanItHoldsRefusesTheIndex(t *testing.T) {
	ctx := context.Background()
	f := populated(t)
	other := f.open(nil)
	require.NoError(t, other.Put(ctx, record("three", "alpha", KindCredential, "secret-three")))
	f.custody.set(keycustody.ErrLocked, nil, nil)
	before, asked := snapshot(t, f.dir), askedOf(f.custody)

	entries, err := f.store.UnauthenticatedIndex(ctx, "", "")

	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, err, ErrDamaged)
	assert.Nil(t, entries)
	requireUntouched(t, f, f.store, Ready, []keycustody.Custody{f.custody}, before, asked)
}

// A store that is not locked for want of its key has no index to list. One that failed authentication or that is of another version is locked for
// that, and an index that its framing allows is not what it lists: it was found to be damaged. An Empty store has no file. A name that is not valid, a
// context that has ended: the call that the store refuses for those refuses this.
func TestTheIndexOfAStoreThatIsLockedForAnotherReasonOrIsEmptyIsRefusedAndWhatIsWrongWithItsArgumentsIsToo(t *testing.T) {
	ctx := context.Background()
	t.Run("a file that failed authentication, whose framing is whole", func(t *testing.T) {
		f := populated(t)
		data := f.storeBytes()
		data[len(data)-1] ^= 0x01
		require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
		_, parseErr := parseFile(data, maxFileBytes)
		require.NoError(t, parseErr, "precondition: what the file says in the clear can be read")
		store := f.reopen()
		require.Equal(t, LockedDamaged, store.State())
		before, asked := snapshot(t, f.dir), askedOf(f.custody)

		entries, err := store.UnauthenticatedIndex(ctx, "", "")

		require.ErrorIs(t, err, ErrLocked)
		require.ErrorIs(t, err, ErrDamaged)
		assert.Nil(t, entries)
		requireUntouched(t, f, store, LockedDamaged, []keycustody.Custody{f.custody}, before, asked)
	})
	t.Run("a file of another version", func(t *testing.T) {
		f := populated(t)
		data := f.storeBytes()
		binary.BigEndian.PutUint16(data[len(fileMagic):], laterVersion)
		require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
		store := f.reopen()
		require.Equal(t, LockedUnsupportedVersion, store.State())

		entries, err := store.UnauthenticatedIndex(ctx, "", "")

		require.ErrorIs(t, err, ErrLocked)
		require.ErrorIs(t, err, ErrUnsupportedVersion)
		assert.Nil(t, entries)
	})
	t.Run("a store that is empty", func(t *testing.T) {
		f := newFixture(t)
		require.Equal(t, Empty, f.store.State())

		entries, err := f.store.UnauthenticatedIndex(ctx, "", "")

		require.ErrorIs(t, err, ErrInvalid)
		assert.Nil(t, entries)
		assert.Empty(t, fileNames(t, f.dir), "and nothing was made")
	})
	t.Run("an owner or a kind that is not valid, and a context that has ended", func(t *testing.T) {
		f := populated(t)
		ended, cancel := context.WithCancel(ctx)
		cancel()

		_, err := f.store.UnauthenticatedIndex(ctx, "not a valid owner!", "")
		require.ErrorIs(t, err, ErrInvalid)
		_, err = f.store.UnauthenticatedIndex(ctx, "", Kind("neither"))
		require.ErrorIs(t, err, ErrInvalid)
		_, err = f.store.UnauthenticatedIndex(ended, "", "")
		require.ErrorIs(t, err, context.Canceled)
	})
}

// indexOf is the entries that a variant of the store file lists: the records of the older generation, or of the newer one, which the forged file has too.
func (g generations) indexOf(v variant) []IndexEntry {
	entries := []IndexEntry{{ID: "r1", Owner: "alpha", Kind: KindCredential}}
	if v != vGenN {
		entries = append(entries, IndexEntry{ID: "r2", Owner: "alpha", Kind: KindCredential})
	}
	return entries
}

// answersWithoutTheKey is the rule of which directories the index lists, stated from the outside and without the store's code: the store file has the structure
// of a generation, whether or not its tag verifies, and neither of the other two names holds anything that has it. What the others hold otherwise (nothing,
// zeros, a torn file, bytes that were never a generation) is what a settlement removes, and does not change which file is the store's.
func answersWithoutTheKey(inOrder [slots]variant) bool {
	return hasStructure(inOrder[slotStore]) && !hasStructure(inOrder[slotNew]) && !hasStructure(inOrder[slotOld])
}

// runIndexMatrix builds each directory of three files from the variants, with the store locked for want of its key, and checks what the index makes of it: it
// lists the store file's index in the directories of answersWithoutTheKey and is refused as damaged in the others; it never changes a byte, and never asks the
// custody; and where it lists, the key would have chosen the store file's generation, or found it damaged, and never another generation or none: what the
// index says is what the store says, once it can be told with the key.
func runIndexMatrix(t *testing.T, variants []variant) {
	t.Helper()
	ctx := context.Background()
	f, g := newGenerations(t)
	withKey := f.custody.clone()
	f.custody.set(keycustody.ErrLocked, nil, nil)
	locked := f.open(nil)
	require.Equal(t, LockedCustodyLocked, locked.State(), "precondition: the key is not available")
	for _, s := range variants {
		for _, n := range variants {
			for _, o := range variants {
				name := fmt.Sprintf("store %s, new %s, old %s", variantName(s), variantName(n), variantName(o))
				t.Run(name, func(t *testing.T) {
					var inOrder [slots]variant
					inOrder[slotNew], inOrder[slotStore], inOrder[slotOld] = n, s, o
					buildDirectory(t, f.dir, g, inOrder)
					before := snapshot(t, f.dir)
					asked := askedOf(f.custody)

					entries, err := locked.UnauthenticatedIndex(ctx, "", "")

					requireUntouched(t, f, locked, LockedCustodyLocked, []keycustody.Custody{f.custody}, before, asked)
					if !answersWithoutTheKey(inOrder) {
						require.ErrorIs(t, err, ErrLocked)
						require.ErrorIs(t, err, ErrDamaged)
						require.Nil(t, entries)
						return
					}
					require.NoError(t, err)
					require.Equal(t, g.indexOf(s), entries)
					want := g.expect(inOrder)
					require.True(t, (want.state == Ready && want.winner == slotStore) || want.state == LockedDamaged,
						"the key makes of this directory %s with the generation of slot %d: not the store file's, and not damaged", want.state, want.winner)
					opened, _ := openCopy(t, f.dir, withKey)
					require.Equal(t, want.state, opened.State())
					if want.state == Ready {
						require.Equal(t, want.records, contents(t, opened))
						require.Equal(t, slices.Sorted(maps.Keys(want.records)), idsOf(entries), "and what the index lists is what the store holds")
					}
				})
			}
		}
	}
}

func idsOf(entries []IndexEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

func TestTheIndexIsListedForTheDirectoriesTheRulesLeaveNoChoiceAboutAndRefusedForEveryOther(t *testing.T) {
	runIndexMatrix(t, compactVariants())
}

func TestTheIndexIsListedForTheDirectoriesTheRulesLeaveNoChoiceAboutAndRefusedForEveryOtherExhaustively(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every one of the 343 directories")
	}
	runIndexMatrix(t, everyVariant())
}

// A name that holds something that is not a private regular file, or a file of another version, in the place of any of the three, is not read and not
// followed, and the index is refused: as damaged, or as of another version, which is what the store makes of them with the key.
func TestTheIndexIsRefusedForANameThatIsNotAPrivateRegularFileOrIsOfAnotherVersionWhicheverNameHoldsIt(t *testing.T) {
	ctx := context.Background()
	for _, name := range slotNames() {
		shapes := map[string]struct {
			cause error
			place func(t *testing.T, f *fixture, path string)
		}{
			"a directory": {ErrDamaged, func(t *testing.T, _ *fixture, path string) {
				require.NoError(t, os.RemoveAll(path))
				require.NoError(t, os.Mkdir(path, 0o700))
			}},
			"a link to a file that is a generation": {ErrDamaged, func(t *testing.T, f *fixture, path string) {
				if runtime.GOOS == "windows" {
					t.Skip("creating a symbolic link needs a privilege on Windows")
				}
				elsewhere := filepath.Join(f.dir, "elsewhere")
				require.NoError(t, os.WriteFile(elsewhere, f.storeBytes(), 0o600))
				require.NoError(t, os.RemoveAll(path))
				require.NoError(t, os.Symlink("elsewhere", path))
			}},
			"a file with group and other permissions": {ErrDamaged, func(t *testing.T, f *fixture, path string) {
				if runtime.GOOS == "windows" {
					t.Skip("Windows files have no permission bits")
				}
				require.NoError(t, os.WriteFile(path, f.storeBytes(), 0o644))
				require.NoError(t, os.Chmod(path, 0o644))
			}},
			"a generation of another version": {ErrUnsupportedVersion, func(t *testing.T, f *fixture, path string) {
				data := f.storeBytes()
				binary.BigEndian.PutUint16(data[len(fileMagic):], laterVersion)
				require.NoError(t, os.WriteFile(path, data, 0o600))
			}},
		}
		for shape, c := range shapes {
			t.Run(name+" is "+shape, func(t *testing.T) {
				f := populated(t)
				f.custody.set(keycustody.ErrLocked, nil, nil)
				locked := f.open(nil)
				require.Equal(t, LockedCustodyLocked, locked.State())
				if name != storeName {
					// A whole store file beside the name: the name is the one that stands in the way.
					_, err := locked.UnauthenticatedIndex(ctx, "", "")
					require.NoError(t, err, "precondition: the store file alone is listed")
				}
				c.place(t, f, filepath.Join(f.dir, name))
				before := snapshot(t, f.dir)

				entries, err := locked.UnauthenticatedIndex(ctx, "", "")

				require.ErrorIs(t, err, ErrLocked)
				require.ErrorIs(t, err, c.cause)
				assert.Nil(t, entries)
				assert.Equal(t, before, snapshot(t, f.dir), "nothing was touched")
				assert.Equal(t, LockedCustodyLocked, locked.State())
			})
		}
	}
}

// The lock name of the directory that is not a regular file refuses this operation with the error of the lock of the directory, as it does every operation, and
// answers no index; but it changes nothing of the Store, which is in the state that it was in and holds the image that it held (an operation that changes a store
// does make a store that finds that name blocked one that is locked as damaged). Once the name is a file again the index is listed again.
func TestTheIndexOfAStoreWhoseLockFileIsNotAFileIsRefusedAndLeavesTheStoreAsItWas(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		ready bool
		state State
	}{
		{"a store whose key is not available", false, LockedCustodyLocked},
		{"a store that is Ready", true, Ready},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := populated(t)
			f.custody.set(keycustody.ErrLocked, nil, nil)
			store := f.store
			if !c.ready {
				store = f.open(nil)
			}
			require.Equal(t, c.state, store.State())
			want, err := store.UnauthenticatedIndex(ctx, "", "")
			require.NoError(t, err, "precondition: the index is listed")
			lock := filepath.Join(f.dir, lockName)
			require.NoError(t, os.Remove(lock))
			require.NoError(t, os.Mkdir(lock, 0o700))

			entries, err := store.UnauthenticatedIndex(ctx, "", "")

			require.ErrorIs(t, err, ErrLocked)
			require.ErrorIs(t, err, ErrDamaged)
			assert.Nil(t, entries)
			assert.Equal(t, c.state, store.State(), "the store is in the state that it was in")
			require.NoError(t, os.Remove(lock))
			again, err := store.UnauthenticatedIndex(ctx, "", "")
			require.NoError(t, err, "and the index is listed again once the name is a file again")
			assert.Equal(t, want, again)
		})
	}
}

// The bound of a file is the bound of what is read before it is parsed: a store file of exactly that many bytes is listed, and one of a byte more is not,
// and is the damage that the store makes of a file that is too large.
func TestTheIndexReadsAFileAtTheBoundOfAFileAndNotOneByteBeyondIt(t *testing.T) {
	ctx := context.Background()
	bounded := newFixture(t)
	bounded.put(record("r1", "alpha", KindCredential, "first"))
	size := len(bounded.storeBytes())
	larger := bounded.clone(t)
	larger.put(record("r2", "alpha", KindCredential, "second"))

	bounded.custody.set(keycustody.ErrLocked, nil, nil)
	locked, err := open(ctx, bounded.root, bounded.custody, bounded.clock.Now, nil, withMaxFile(size))
	require.NoError(t, err)
	require.Equal(t, LockedCustodyLocked, locked.State(), "a file of the bound is a file")
	entries, err := locked.UnauthenticatedIndex(ctx, "", "")
	require.NoError(t, err)
	require.Equal(t, []IndexEntry{{ID: "r1", Owner: "alpha", Kind: KindCredential}}, entries)

	require.NoError(t, os.WriteFile(bounded.storePath(), larger.storeBytes(), 0o600))
	require.Greater(t, len(larger.storeBytes()), size)
	entries, err = locked.UnauthenticatedIndex(ctx, "", "")

	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, err, ErrDamaged)
	assert.Nil(t, entries)
}

// awaitWaitForTheLock waits until a goroutine is inside the wait for the lock of the directory, on behalf of UnauthenticatedIndex.
func awaitWaitForTheLock(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		stacks := make([]byte, 1<<20)
		stacks = stacks[:runtime.Stack(stacks, true)]
		for _, block := range strings.Split(string(stacks), "\n\n") {
			if strings.Contains(block, ").UnauthenticatedIndex(") && strings.Contains(block, ".waitForLock(") {
				return true
			}
		}
		return false
	}, 30*time.Second, time.Millisecond, "the read of the index to wait for the lock of the directory")
}

// The index takes the lock of the directory as every reader does: it waits for the Store that holds it, which may be in the middle of a replacement, and reads
// when that is let go, and a caller that gives up while it waits is told so and has read nothing.
func TestTheIndexWaitsForTheLockOfTheDirectoryThatAnotherStoreHolds(t *testing.T) {
	type answer struct {
		entries []IndexEntry
		err     error
	}
	ask := func(ctx context.Context, store *Store) <-chan answer {
		answered := make(chan answer, 1)
		go func() {
			entries, err := store.UnauthenticatedIndex(ctx, "", "")
			answered <- answer{entries, err}
		}()
		return answered
	}
	answerOf := func(t *testing.T, answered <-chan answer) answer {
		t.Helper()
		select {
		case got := <-answered:
			return got
		case <-time.After(30 * time.Second):
			require.FailNow(t, "the read of the index did not end")
			return answer{}
		}
	}
	// held is a store that is locked for want of its key, with the lock of its directory held by another store until the function that it returns lets it go.
	held := func(t *testing.T) (*Store, func()) {
		t.Helper()
		f := populated(t)
		f.custody.set(keycustody.ErrLocked, nil, nil)
		store := f.open(nil)
		require.Equal(t, LockedCustodyLocked, store.State())
		release, err := f.open(nil).lockDirectory(t.Context())
		require.NoError(t, err)
		var once sync.Once
		let := func() { once.Do(release) }
		t.Cleanup(let)
		return store, let
	}
	t.Run("it reads when the lock is let go", func(t *testing.T) {
		store, let := held(t)
		answered := ask(t.Context(), store)
		awaitWaitForTheLock(t)

		select {
		case <-answered:
			require.FailNow(t, "the index was read while another store held the lock of the directory")
		default:
		}
		let()
		got := answerOf(t, answered)

		require.NoError(t, got.err)
		require.Len(t, got.entries, 2)
	})
	t.Run("it is told that the caller gave up", func(t *testing.T) {
		store, _ := held(t)
		ctx, giveUp := context.WithCancel(t.Context())
		answered := ask(ctx, store)
		awaitWaitForTheLock(t)

		giveUp()
		got := answerOf(t, answered)

		require.ErrorIs(t, got.err, context.Canceled)
		assert.Nil(t, got.entries)
	})
}
