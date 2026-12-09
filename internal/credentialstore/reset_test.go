package credentialstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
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

// Reset erases the store, its leftovers, the files that the host keeps beside it and, where the custody keeps its keys under the state
// root, the key that sealed it, and leaves a first run's store. These tests run it from every directory that a write can leave and
// from every state that the store can be locked in, with a real store over a custody in memory, and check, by what is on the disk and
// in the custody, what it erased and what it left.

const (
	// owedName and owedTempName stand for the host's list of erasures owed and the file it is written to first: files beside the
	// store that Reset erases last.
	owedName     = "credentials.owed"
	owedTempName = "credentials.owed.new"
)

// resetHistory is a store that was written four times, with the bytes of the store file after each write and what the store held:
// generation i is bytes[i-1].
type resetHistory struct {
	f     *fixture
	bytes [][]byte
	held  []map[string]string
	key   keycustody.KeyID
}

func newResetHistory(t *testing.T, mode flushMode) *resetHistory {
	t.Helper()
	if copied := copyOfHistory(t, mode); copied != nil {
		return copied
	}
	f := newFixtureIn(t, mode)
	h := &resetHistory{f: f}
	for _, r := range []Record{
		sentinelRecord("r1", secretOne, metaOne),
		record("r2", ownerMarker, KindBinding, secretTwo),
		record("r3", "bystander", KindCredential, "bystander-secret"),
		record("r4", "other", KindCredential, secretThree),
	} {
		f.put(r)
		h.bytes = append(h.bytes, f.storeBytes())
		h.held = append(h.held, contents(t, f.store))
	}
	h.key = f.image().header.keyID
	rememberHistory(h, mode)
	return h
}

// clone is the history in a directory of its own, with the store file and the keys that the history has now.
func (h *resetHistory) clone(t *testing.T) *resetHistory {
	t.Helper()
	return &resetHistory{f: h.f.clone(t), bytes: h.bytes, held: h.held, key: h.key}
}

// resetShape is a directory that a write, a crash or someone else can leave: for each name the generation that it holds (0 is
// zeros, which is what a wipe leaves), the names whose generation fails its tag, or the junk that a name holds. newest is the
// generation that a store with its key reads as, and 0 when none is whole.
type resetShape struct {
	name    string
	files   map[string]int
	damaged map[string]bool
	junk    map[string]string
	newest  int
}

func resetShapes() []resetShape {
	return []resetShape{
		{name: "a steady store file", files: map[string]int{storeName: 2}, newest: 2},
		{name: "a store file and an old file", files: map[string]int{storeName: 3, oldName: 2}, newest: 3},
		{name: "a temporary file that is newer than the store file", files: map[string]int{tempName: 3, storeName: 2}, newest: 3},
		{name: "a rewrite that stopped between its renames", files: map[string]int{tempName: 3, oldName: 2}, newest: 3},
		{name: "all three names", files: map[string]int{tempName: 4, storeName: 3, oldName: 2}, newest: 4},
		{name: "an old file alone", files: map[string]int{oldName: 3}, newest: 3},
		{name: "a store file of zeros beside a whole temporary file", files: map[string]int{storeName: 0, tempName: 3}, newest: 3},
		{
			name: "junk beside a store file", files: map[string]int{storeName: 2},
			junk: map[string]string{tempName: "a rewrite that never finished", oldName: "and an old file that is not a generation"}, newest: 2,
		},
		{name: "junk and nothing else", junk: map[string]string{storeName: "this is not a credential store"}, newest: 0},
		{name: "nothing", newest: 0},
		{
			name: "a store file that fails its tag beside a whole temporary file that is newer", files: map[string]int{tempName: 4, storeName: 3},
			damaged: map[string]bool{storeName: true}, newest: 4,
		},
	}
}

// place makes the directory the shape says. The files are written by hand, so that nothing settles them: a Store that is opened
// before this is the handle that Reset is called on.
func (h *resetHistory) place(t *testing.T, shape resetShape) {
	t.Helper()
	clearDirectory(t, h.f.dir)
	for name, generation := range shape.files {
		data := make([]byte, 200)
		if generation != 0 {
			data = bytes.Clone(h.bytes[generation-1])
			if shape.damaged[name] {
				data[len(data)-1] ^= 0x01
			}
		}
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, name), data, 0o600))
	}
	for name, text := range shape.junk {
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, name), []byte(text), 0o600))
	}
}

// besideFiles puts the host's list of erasures owed, and the file it is written to first, in the state root.
func besideFiles(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, owedName), []byte("omniview-credentials-owed 1\nflux\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, owedTempName), []byte("a list that was not renamed\n"), 0o600))
}

// requireNothingOfTheStore requires that the directory holds none of the old store: no name of it, no ciphertext of any generation, no
// record id or owner in the clear, and no secret, and a lock file that holds nothing.
func (h *resetHistory) requireNothingOfTheStore(t *testing.T, why string) {
	t.Helper()
	assert.Empty(t, fileNames(t, h.f.dir), "no file is left beside the lock file: "+why)
	assert.Empty(t, recordedKey(t, h.f.dir), "the lock file holds nothing: "+why)
	for _, data := range h.bytes {
		requireNoneContain(t, h.f.dir, "a generation of the store, "+why, data)
	}
	for _, e := range parseOrFail(t, h.bytes[len(h.bytes)-1]).entries {
		requireNoneContain(t, h.f.dir, "a sealed record, "+why, e.payload)
		requireNoneContain(t, h.f.dir, "a wrapped data key, "+why, e.wrapped)
		requireNoneContain(t, h.f.dir, "the id of a record, "+why, []byte(e.id))
	}
	requireNoneContain(t, h.f.dir, "an owner, "+why, []byte(ownerMarker))
	requireNoPlaintext(t, h.f.dir, why)
}

func parseOrFail(t *testing.T, data []byte) *fileImage {
	t.Helper()
	image, err := parseFile(data, maxFileBytes)
	require.NoError(t, err)
	return image
}

// besideObserver notes the bytes of the files beside the store when they are about to be removed, which stands in for a hard link.
type besideObserver struct {
	dir     string
	inside  bool
	removed map[string][]byte
}

func (o *besideObserver) observe(step string) {
	switch step {
	case stepResetBeside:
		o.inside = true
	case stepRemoveOld:
		if !o.inside {
			return
		}
		for _, name := range []string{owedName, owedTempName} {
			if data, err := os.ReadFile(filepath.Join(o.dir, name)); err == nil {
				o.removed[name] = data
			}
		}
	}
}

// wipeLog notes, in order, the bytes of the file at each removal step of a reset, and the length that each regular file had before the
// reset changed anything: the first step that a reset takes is before any change. The old file's name is removed twice when a store
// file is set aside over it, and each removal is checked on its own, and not the last one for both.
type wipeLog struct {
	dir     string
	removed []removedFile
	sizes   map[string]int
}

type removedFile struct {
	name string
	data []byte
}

func (l *wipeLog) observe(step string) {
	if l.sizes == nil && strings.HasPrefix(step, "reset-") {
		l.sizes = map[string]int{}
		for _, name := range []string{oldName, storeName, tempName} {
			if info, err := os.Lstat(filepath.Join(l.dir, name)); err == nil && info.Mode().IsRegular() {
				l.sizes[name] = int(info.Size())
			}
		}
	}
	name := map[string]string{stepRemoveTemp: tempName, stepRemoveStore: storeName, stepRemoveOld: oldName}[step]
	if name == "" {
		return
	}
	if data, err := os.ReadFile(filepath.Join(l.dir, name)); err == nil {
		l.removed = append(l.removed, removedFile{name: name, data: data})
	}
}

// requireEach requires that each name was removed as many times as the map says, that the file was zeros each time, and that it was as
// long as the file that was there before the reset: a file that was cut short before its removal was not overwritten whole.
func (l *wipeLog) requireEach(t *testing.T, times map[string]int) {
	t.Helper()
	require.NotNil(t, l.sizes, "the reset took no step")
	lengths := map[string][]int{}
	for _, file := range l.removed {
		lengths[file.name] = append(lengths[file.name], len(file.data))
		assert.NotEmpty(t, file.data, "%s was removed with something in it", file.name)
		assert.True(t, onlyZeros(file.data), "%s was overwritten with zeros before one of its removals", file.name)
	}
	// The store file is set aside as the old file and removed there, after the old file that was there.
	want := map[string][]int{}
	for _, name := range []string{oldName, storeName} {
		if size, ok := l.sizes[name]; ok {
			want[oldName] = append(want[oldName], size)
		}
	}
	if size, ok := l.sizes[tempName]; ok {
		want[tempName] = []int{size}
	}
	for name, n := range times {
		assert.Len(t, lengths[name], n, "%s was removed that many times", name)
	}
	for name, got := range lengths {
		if _, listed := times[name]; !listed {
			assert.Empty(t, got, "%s was not to be removed", name)
		}
		if len(got) == len(want[name]) {
			assert.Equal(t, want[name], got, "each file removed at %s was as long as the file that was there", name)
		}
	}
}

// requireFirstRun requires that the store takes its first write as a store that was never written does: the first generation, under a
// key of its own, and nothing of the records that were erased. A key that was left is not used again.
func requireFirstRun(t *testing.T, h *resetHistory, deleted bool) {
	t.Helper()
	fresh := h.f.reopen()
	require.NoError(t, fresh.Put(context.Background(), record("new", "alpha", KindCredential, "after-the-reset")))
	assert.Equal(t, map[string]string{"new": held("alpha", KindCredential, "after-the-reset")}, contents(t, fresh))
	image := h.f.image()
	assert.EqualValues(t, 1, image.header.generation, "the store starts again at its first generation")
	assert.NotEqual(t, h.key, image.header.keyID, "under a key of its own")
	assert.Contains(t, h.f.custody.keyIDs(), image.header.keyID)
	if deleted {
		assert.NotContains(t, h.f.custody.keyIDs(), h.key, "and the key that was deleted is gone")
	}
}

func TestAResetErasesEveryNameOfTheStoreAndTheKeyWhateverAWriteLeftAndLeavesAFirstRunStore(t *testing.T) {
	n := -1
	for _, mode := range flushModes() {
		for _, shape := range resetShapes() {
			n++
			if !shortScope(n, 4, 8, 10, 15) { // Under -short: all three names, junk alone and a damaged store file beside a newer temporary file, and all three names again with a file system that cannot flush a directory.
				continue
			}
			t.Run(mode.name+"/"+shape.name, func(t *testing.T) {
				h := newResetHistory(t, mode)
				removed := &wipeLog{dir: h.f.dir, removed: nil}
				beside := &besideObserver{dir: h.f.dir, removed: map[string][]byte{}}
				hook := &recorder{hook: func(step string) { removed.observe(step); beside.observe(step) }}
				store := h.f.open(hook.fault)
				h.place(t, shape)
				besideFiles(t, h.f.dir)
				_, created, deletedBefore := h.f.custody.counts()

				result, err := store.Reset(context.Background(), owedName, owedTempName)

				require.NoError(t, err)
				assert.True(t, result.Begun, "the reset began")
				assert.Equal(t, Empty, store.State())
				h.requireNothingOfTheStore(t, "after the reset")
				_, createdAfter, deleted := h.f.custody.counts()
				assert.Equal(t, created, createdAfter, "a reset makes no key")
				if shape.newest > 0 {
					assert.Equal(t, ResetKeyDeleted, result.Key)
					assert.Equal(t, deletedBefore+1, deleted, "the one key that the files name was deleted, once")
					assert.Empty(t, h.f.custody.keyIDs(), "and it is gone from the custody")
				} else {
					assert.Equal(t, ResetKeyNone, result.Key)
					assert.Equal(t, deletedBefore, deleted, "no whole generation names a key, so none was deleted")
				}
				requireZeroedBeforeRemoval(t, removed, beside, shape)
				assert.Equal(t, Empty, h.f.reopen().State(), "a restart finds the same")
				requireFirstRun(t, h, shape.newest > 0)
			})
		}
	}
}

// requireZeroedBeforeRemoval requires that every file that the shape placed was overwritten with zeros before it was removed, each
// removal on its own (the store file is set aside as the old file, which is where it is overwritten, so that the old file's name is
// removed once for the old file and once for the store file), and so were the files beside the store.
func requireZeroedBeforeRemoval(t *testing.T, removed *wipeLog, beside *besideObserver, shape resetShape) {
	t.Helper()
	placed := map[string]bool{}
	for name := range shape.files {
		placed[name] = true
	}
	for name := range shape.junk {
		placed[name] = true
	}
	times := map[string]int{tempName: 0, oldName: 0}
	if placed[tempName] {
		times[tempName] = 1
	}
	if placed[oldName] {
		times[oldName]++
	}
	if placed[storeName] {
		times[oldName]++
	}
	removed.requireEach(t, times)
	for _, name := range []string{owedName, owedTempName} {
		assert.NotEmpty(t, beside.removed[name], name)
		assert.True(t, onlyZeros(beside.removed[name]), "%s was overwritten with zeros before it was removed", name)
	}
}

// stateRow is a way for the store to be locked, and what Reset does about the key in it.
type stateRow struct {
	name string
	want State
	// lock makes the store locked in that state, and returns the handle that Reset is called on.
	lock func(t *testing.T, h *resetHistory) *Store
	// key is what Reset says became of the key.
	key ResetKey
}

func stateRows() []stateRow {
	return []stateRow{
		{"ready", Ready, func(_ *testing.T, h *resetHistory) *Store { return h.f.open(nil) }, ResetKeyDeleted},
		{"the key is missing", LockedKeyMissing, func(_ *testing.T, h *resetHistory) *Store {
			delete(h.f.custody.keys, h.key)
			return h.f.open(nil)
		}, ResetKeyDeleted},
		{"the file was keyed by another kind of custody", LockedKindMismatch, func(t *testing.T, h *resetHistory) *Store {
			foreign := newFakeCustody(productionKind)
			foreign.keys = h.f.custody.keys // It even has the key: the kind alone refuses.
			store, err := Open(context.Background(), h.f.root, foreign, h.f.clock.Now)
			require.NoError(t, err)
			return store
		}, ResetKeyNone},
		{"there is no custody", LockedNoCustody, func(t *testing.T, h *resetHistory) *Store {
			store, err := Open(context.Background(), h.f.root, keycustody.Unavailable{}, h.f.clock.Now)
			require.NoError(t, err)
			return store
		}, ResetKeyNone},
		{"the tag fails", LockedDamaged, func(t *testing.T, h *resetHistory) *Store {
			data := h.f.storeBytes()
			data[len(data)-1] ^= 0x01
			require.NoError(t, os.WriteFile(h.f.storePath(), data, 0o600))
			return h.f.open(nil)
		}, ResetKeyDeleted},
		{"the file is junk", LockedDamaged, func(t *testing.T, h *resetHistory) *Store {
			require.NoError(t, os.WriteFile(h.f.storePath(), []byte("this is not a credential store"), 0o600))
			return h.f.open(nil)
		}, ResetKeyNone},
		{"the format is not known", LockedUnsupportedVersion, func(t *testing.T, h *resetHistory) *Store {
			data := h.f.storeBytes()
			binary.BigEndian.PutUint16(data[len(fileMagic):], laterVersion)
			require.NoError(t, os.WriteFile(h.f.storePath(), data, 0o600))
			return h.f.open(nil)
		}, ResetKeyNone},
		{"the key is damaged", LockedDamaged, func(_ *testing.T, h *resetHistory) *Store {
			h.f.custody.failOpenOf(h.key, keycustody.ErrDamaged)
			return h.f.open(nil)
		}, ResetKeyDeleted},
		{"the keychain is locked", LockedCustodyLocked, func(_ *testing.T, h *resetHistory) *Store {
			h.f.custody.set(keycustody.ErrLocked, nil, keycustody.ErrLocked)
			return h.f.open(nil)
		}, ResetKeyKept},
		{"the keychain does not answer", LockedNoCustody, func(_ *testing.T, h *resetHistory) *Store {
			h.f.custody.set(keycustody.ErrUnavailable, keycustody.ErrUnavailable, keycustody.ErrUnavailable)
			return h.f.open(nil)
		}, ResetKeyKept},
	}
}

func TestAResetOfEachStateTheStoreCanBeLockedInErasesItAndSaysWhatBecameOfTheKey(t *testing.T) {
	for i, row := range stateRows() {
		if !shortScope(i, 0, 1, 2, 6, 8) { // Under -short: ready, a key that is missing, another kind of custody, a format that is not known, and a keychain that is locked.
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			store := row.lock(t, h)
			require.Equal(t, row.want, store.State(), "precondition")

			result, err := store.Reset(context.Background())

			require.NoError(t, err)
			assert.True(t, result.Begun)
			assert.Equal(t, row.key, result.Key)
			assert.Equal(t, Empty, store.State(), "the store is a first run's")
			h.requireNothingOfTheStore(t, "after the reset of "+row.name)
			if row.key == ResetKeyDeleted {
				assert.NotContains(t, h.f.custody.keyIDs(), h.key)
				return
			}
			assert.Contains(t, h.f.custody.keyIDs(), h.key, "the key was not deleted, and is where it was")
		})
	}
}

func TestAResetNeverAsksAnUnavailableCustodyForAnything(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	opened, created, deleted := h.f.custody.counts()
	store, err := Open(context.Background(), h.f.root, keycustody.Unavailable{}, h.f.clock.Now)
	require.NoError(t, err)
	require.Equal(t, LockedNoCustody, store.State())

	_, err = store.Reset(context.Background())

	require.NoError(t, err)
	openedAfter, createdAfter, deletedAfter := h.f.custody.counts()
	assert.Equal(t, []int{opened, created, deleted}, []int{openedAfter, createdAfter, deletedAfter}, "the custody of the host was not asked")
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs(), "and a key that nobody can reach is left where it is")
}

// askedUnavailable is an unavailable custody that notes the keys that it was asked to delete.
type askedUnavailable struct {
	keycustody.Unavailable
	asked int
}

func (a *askedUnavailable) Delete(ctx context.Context, scope keycustody.KeyID) error {
	a.asked++
	return a.Unavailable.Delete(ctx, scope)
}

func TestAResetOfAFileThatNamesNoCustodyIsNotStuckAskingACustodyThatIsNotThere(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	image := parseOrFail(t, h.bytes[3])
	image.header.custody = keycustody.KindUnavailable
	require.NoError(t, os.WriteFile(h.f.storePath(), append(image.encode(), make([]byte, fileTagSize)...), 0o600))
	custody := &askedUnavailable{Unavailable: keycustody.Unavailable{}, asked: 0}
	store, err := Open(context.Background(), h.f.root, custody, h.f.clock.Now)
	require.NoError(t, err)
	require.Equal(t, LockedNoCustody, store.State())

	result, err := store.Reset(context.Background())

	require.NoError(t, err)
	assert.True(t, result.Begun)
	assert.Equal(t, ResetKeyNone, result.Key)
	assert.Zero(t, custody.asked, "a custody that is not there is not asked to delete a key")
	assert.Empty(t, fileNames(t, h.f.dir))
}

func TestAResetOfAnEmptyStoreMakesNothingAndTheFirstWriteGoesOn(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	before := snapshot(t, f.dir)

	result, err := f.store.Reset(context.Background(), owedName)

	require.NoError(t, err)
	assert.True(t, result.Begun)
	assert.Equal(t, ResetKeyNone, result.Key)
	assert.Equal(t, Empty, f.store.State())
	assert.Equal(t, before, snapshot(t, f.dir), "nothing was made, and nothing was there")
	opened, created, deleted := f.custody.counts()
	assert.Zero(t, opened+created+deleted, "the custody was not asked for anything")
	require.NoError(t, f.store.Put(context.Background(), firstPut()))
}

// The way out does not depend on what is broken: whatever the custody answers, and whether or not the store can be opened, the files
// are erased and the answer is nil, and the key that the custody did not delete is left and said to be.
func TestAResetErasesTheFilesWhateverTheCustodyAnswersAndSaysThatItLeftTheKey(t *testing.T) {
	answers := map[string]error{
		"the keychain is locked":                          keycustody.ErrLocked,
		"the keychain does not answer":                    keycustody.ErrUnavailable,
		"the keychain holds a key that it will not touch": keycustody.ErrDamaged,
		"it fails in a way of its own":                    errors.New("a keychain that fails"),
	}
	for name, answer := range answers {
		for _, everyCall := range []bool{false, true} {
			representative := (name == "the keychain is locked" && everyCall) || (name == "it fails in a way of its own" && !everyCall)
			if testing.Short() && !representative {
				continue // Under -short: a keychain that is locked on every call, and one that fails in a way of its own on the delete.
			}
			t.Run(name+map[bool]string{false: ", on the delete", true: ", on every call"}[everyCall], func(t *testing.T) {
				h := newResetHistory(t, flushModes()[0])
				if everyCall {
					h.f.custody.set(answer, answer, answer)
				}
				store := h.f.open(nil)
				h.f.custody.set(h.f.custody.failOpen, h.f.custody.failCreate, answer)

				result, err := store.Reset(context.Background(), owedName)

				require.NoError(t, err, "a custody that fails does not fail the reset")
				assert.True(t, result.Begun)
				assert.Equal(t, ResetKeyKept, result.Key)
				assert.Equal(t, Empty, store.State())
				h.requireNothingOfTheStore(t, "after the reset")
				assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs(), "the key is left: an orphan, with nothing left for it to open")

				h.f.custody.set(nil, nil, nil)
				again, err := store.Reset(context.Background(), owedName)
				require.NoError(t, err)
				assert.Equal(t, ResetKeyNone, again.Key, "no file names the orphan, so a second reset has nothing to do about it")
				requireFirstRun(t, h, false)
			})
		}
	}
}

func TestAResetWhoseContextEndsAfterTheFilesAreGoneLeavesTheKeyAndAnswersNil(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := h.f.open((&recorder{hook: func(step string) {
		if step == stepResetKey {
			cancel()
		}
	}}).fault)

	result, err := store.Reset(ctx, owedName)

	require.NoError(t, err)
	assert.Equal(t, ResetKeyKept, result.Key)
	h.requireNothingOfTheStore(t, "after the reset")
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs())
}

func TestAResetWhoseContextEndedBeforeItBeganChangesNothing(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	before := snapshot(t, h.f.dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := store.Reset(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, result.Begun)
	assert.Empty(t, result.Key)
	assert.Equal(t, before, snapshot(t, h.f.dir))
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs())
}

func TestAResetTakesNoNameBesideTheStoreThatIsNotAPlainOneOrThatTheStoreUses(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	before := snapshot(t, h.f.dir)
	for _, name := range []string{
		"", ".", "..", "../outside", "a/b", `a\b`, "a\x00b", storeName, tempName, oldName, lockName,
		"CREDENTIALS.STORE", "Credentials.Store.New", "credentials.store.OLD", "CREDENTIALS.STORE.LOCK",
	} {
		result, err := store.Reset(context.Background(), owedName, name)

		require.ErrorIs(t, err, ErrInvalid, "%q", name)
		assert.False(t, result.Begun, "%q", name)
	}
	assert.Equal(t, before, snapshot(t, h.f.dir), "nothing was changed")
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs())
}

func TestAResetNamesNoPathNoKeyAndNoSecretInAnyError(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	secrets := [][]byte{[]byte(h.f.dir), []byte(h.key), h.f.custody.material(h.key), []byte(secretOne)}
	for _, fault := range []string{stepResetOld, stepResetStore, stepResetTemp, stepResetBeside, stepIntentClear} {
		hook := &recorder{also: map[string]bool{fault: true}}
		store := h.f.open(hook.fault)
		h.place(t, resetShapes()[4])
		besideFiles(t, h.f.dir)
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(h.key), 0o600))

		_, err := store.Reset(context.Background(), owedName, owedTempName)

		require.ErrorIs(t, err, ErrIO, fault)
		for _, secret := range secrets {
			assert.NotContains(t, err.Error(), string(secret), fault)
		}
		assert.NotErrorIs(t, err, errInjected, fault)
	}
}

// requireErased requires that Reset erases what the directory holds and leaves a first run's store, from the handle that is given.
func requireErased(t *testing.T, store *Store, dir string, why string) {
	t.Helper()
	result, err := store.Reset(context.Background(), owedName, owedTempName)
	require.NoError(t, err, why)
	assert.True(t, result.Begun, why)
	assert.Equal(t, Empty, store.State(), why)
	assert.Empty(t, fileNames(t, dir), why)
}

// wholeGenerations is how many of the three names hold a file that has the structure of a generation.
func wholeGenerations(t *testing.T, dir string) int {
	t.Helper()
	whole := 0
	for _, name := range []string{tempName, storeName, oldName} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if _, parseErr := parseFile(data, maxFileBytes); parseErr == nil {
			whole++
		}
	}
	return whole
}

// crashCase is a directory that a reset starts from, with a custody that deletes keys or one that refuses to. A custody that keeps the
// key is the case where the order of the erase alone stops an older generation from reading.
type crashCase struct {
	mode     flushMode
	shape    resetShape
	keyStays bool
}

func (c crashCase) name() string {
	name := c.mode.name + "/" + c.shape.name
	if c.keyStays {
		name += "/the custody keeps the key"
	}
	return name
}

// compactCrashCases is the two directories that a store is most often left in: a steady one, and the one that a rewrite leaves in all
// three names.
func compactCrashCases() []crashCase {
	shapes := resetShapes()
	var cases []crashCase
	for _, shape := range []resetShape{shapes[0], shapes[4]} {
		for _, keyStays := range []bool{false, true} {
			cases = append(cases, crashCase{mode: flushModes()[0], shape: shape, keyStays: keyStays})
		}
	}
	return cases
}

func everyCrashCase() []crashCase {
	var cases []crashCase
	for _, mode := range flushModes() {
		for _, shape := range resetShapes() {
			for _, keyStays := range []bool{false, true} {
				cases = append(cases, crashCase{mode: mode, shape: shape, keyStays: keyStays})
			}
		}
	}
	return cases
}

// start is a history in a directory of its own, with the shape placed in it and the host's files beside it, and the handle that a
// reset is called on, which takes the fault.
func (c crashCase) start(t *testing.T, base *resetHistory, fault func(step string) error) (*resetHistory, *Store) {
	t.Helper()
	h := base.clone(t)
	store := h.f.open(fault)
	h.place(t, c.shape)
	besideFiles(t, h.f.dir)
	if c.keyStays {
		h.f.custody.set(nil, nil, keycustody.ErrDamaged)
	}
	return h, store
}

// requireSafe requires of a directory that a crash of a reset left, opened as a restart opens it with the keys that the custody has
// by then, that it reads as the newest generation of the shape (which needs its key), as locked, or as empty with no whole generation
// on the disk, and never as an older generation or as empty beside one; that the key is gone only once no generation that it opens is
// left; and that the reset, made again, erases it.
func (c crashCase) requireSafe(t *testing.T, h *resetHistory, dir string, custody *fakeCustody, label string) {
	t.Helper()
	whole := wholeGenerations(t, dir)
	store, opened := openCopy(t, dir, custody, c.mode.options()...)
	switch store.State() {
	case Ready:
		require.Positive(t, c.shape.newest, label)
		assert.Equal(t, h.held[c.shape.newest-1], contents(t, store), label+": a store that reads reads as the newest generation, never an older")
	case Empty:
		assert.Zero(t, whole, label+": a store that reads empty has no whole generation on the disk")
	case LockedNoCustody, LockedCustodyLocked, LockedKeyMissing, LockedKindMismatch, LockedDamaged, LockedUnsupportedVersion:
		// A locked store reads nothing: what it must not do is read an older generation, and that is the case above.
	}
	if len(custody.keyIDs()) == 0 {
		assert.Zero(t, whole, label+": the key is deleted only once no generation that it opens is left on the disk")
	}
	if whole > 0 {
		_, statErr := os.Lstat(filepath.Join(dir, owedName))
		require.NoError(t, statErr, label+": the list of erasures owed is kept while a whole generation remains, so that no obligation is lost")
	}
	besideFiles(t, opened)
	_, err := store.Reset(context.Background(), owedName, owedTempName)
	require.NoError(t, err, label)
	assert.Empty(t, fileNames(t, opened), label+": the reset made again erased it")
}

// crash is the directory and the keys at the moment before a step, which is what a process that died there leaves.
type crash struct {
	step    string
	dir     string
	custody *fakeCustody
}

func runCrashes(t *testing.T, cases []crashCase) {
	t.Helper()
	bases := map[string]*resetHistory{}
	for _, c := range cases {
		if bases[c.mode.name] == nil {
			bases[c.mode.name] = newResetHistory(t, c.mode)
		}
		t.Run(c.name(), func(t *testing.T) {
			var crashes []crash
			var h *resetHistory
			var store *Store
			h, store = c.start(t, bases[c.mode.name], func(step string) error {
				crashes = append(crashes, crash{step: step, dir: copyTreeHolding(t, h.f.dir, store.lockFile), custody: h.f.custody.clone()})
				return nil
			})

			result, err := store.Reset(context.Background(), owedName, owedTempName)

			require.NoError(t, err)
			assert.True(t, result.Begun)
			assert.NotEmpty(t, crashes, "the reset took steps")
			for _, cr := range crashes {
				c.requireSafe(t, h, cr.dir, cr.custody, "a crash before the step "+cr.step)
			}
		})
	}
}

// requireTheSameHandleReadsAsAFreshOpen requires that the handle that a failed reset was made on reads, at its next operation, what a
// store that is opened on the directory as it is now reads.
func requireTheSameHandleReadsAsAFreshOpen(t *testing.T, c crashCase, store *Store, h *resetHistory, label string) {
	t.Helper()
	fresh, _ := openCopy(t, h.f.dir, h.f.custody, c.mode.options()...)
	listed, err := store.List(context.Background(), "", "")
	assert.Equal(t, fresh.State(), store.State(), label+": the handle reads the state that a fresh open reads")
	if fresh.State() == Ready {
		require.NoError(t, err, label)
		assert.Len(t, listed, len(h.held[c.shape.newest-1]), label+": and the records")
	}
}

func runFailures(t *testing.T, cases []crashCase) {
	t.Helper()
	bases := map[string]*resetHistory{}
	for _, c := range cases {
		if bases[c.mode.name] == nil {
			bases[c.mode.name] = newResetHistory(t, c.mode)
		}
		t.Run(c.name(), func(t *testing.T) {
			discovery := &recorder{}
			_, probe := c.start(t, bases[c.mode.name], discovery.fault)
			_, err := probe.Reset(context.Background(), owedName, owedTempName)
			require.NoError(t, err)

			for number, step := range discovery.steps {
				h, store := c.start(t, bases[c.mode.name], (&recorder{failAt: number + 1}).fault)

				result, resetErr := store.Reset(context.Background(), owedName, owedTempName)

				if step == stepResetKey {
					require.NoError(t, resetErr, "the key is the last step, and a failure of it does not fail the reset")
					assert.Equal(t, ResetKeyKept, result.Key)
					assert.Empty(t, fileNames(t, h.f.dir))
					continue
				}
				require.ErrorIs(t, resetErr, ErrIO, "a failure at the step %s is the store's own error: %v", step, resetErr)
				require.NotErrorIs(t, resetErr, errInjected, "and not what failed")
				assert.True(t, result.Begun, "a failure after the first look may have changed something: %s", step)
				assert.Empty(t, result.Key, "the key step did not run: %s", step)
				c.requireSafe(t, h, h.f.dir, h.f.custody.clone(), "the directory after a failure at the step "+step)
				requireTheSameHandleReadsAsAFreshOpen(t, c, store, h, "after a failure at the step "+step)

				result, resetErr = store.Reset(context.Background(), owedName, owedTempName)

				require.NoError(t, resetErr, "the same call, made again on the same handle, finishes, after %s", step)
				assert.True(t, result.Begun)
				assert.Equal(t, Empty, store.State())
				assert.Empty(t, fileNames(t, h.f.dir))
			}
		})
	}
}

func TestACrashAtAnyStepOfAResetOfASteadyStoreOrOfAllThreeNamesLeavesTheNewestGenerationLockedOrNothing(t *testing.T) {
	runCrashes(t, shortCases(compactCrashCases(), 3)) // Under -short: all three names, with a custody that keeps the key.
}

func TestACrashAtAnyStepOfAResetOfAnyDirectoryAWriteLeavesTheNewestGenerationLockedOrNothingExhaustively(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every directory a write leaves, at every step of the reset, in both flush modes, with a custody that deletes the key and one that keeps it")
	}
	runCrashes(t, everyCrashCase())
}

func TestAFailureAtAnyStepOfAResetOfASteadyStoreOrOfAllThreeNamesIsATypedErrorAndTheSameCallMadeAgainFinishes(t *testing.T) {
	runFailures(t, shortCases(compactCrashCases(), 0)) // Under -short: a steady store, with a custody that deletes the key.
}

func TestAFailureAtAnyStepOfAResetOfAnyDirectoryAWriteLeavesIsATypedErrorAndTheSameCallMadeAgainFinishesExhaustively(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every directory a write leaves, with every step of the reset failing in turn, in both flush modes, with a custody that deletes the key and one that keeps it")
	}
	runFailures(t, everyCrashCase())
}

func TestAStoreThatACrashZeroedPartWayIsNotReadableAndTheResetErasesIt(t *testing.T) {
	n := -1
	for _, name := range []string{storeName, oldName, tempName} {
		for _, cut := range []string{"the first byte", "half of it", "all but the last byte"} {
			n++
			if !shortScope(n, 1, 3, 8) { // Under -short: the store file zeroed for half of it, the old file for its first byte, and the temporary file for all but its last byte.
				continue
			}
			t.Run(name+"/"+cut, func(t *testing.T) {
				h := newResetHistory(t, flushModes()[0])
				data := bytes.Clone(h.bytes[3])
				clear(data[:map[string]int{"the first byte": 1, "half of it": len(data) / 2, "all but the last byte": len(data) - 1}[cut]])
				clearDirectory(t, h.f.dir)
				require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, name), data, 0o600))

				store := h.f.open(nil)

				assert.NotEqual(t, Ready, store.State(), "a file that is partly zeros is not a store that reads")
				requireErased(t, store, h.f.dir, "a store that a crash left part way through its erase")
			})
		}
	}
}

func TestAFileThatHasAnotherNameIsOnlyUnlinkedAndWhatTheOtherNameHoldsSurvives(t *testing.T) {
	for _, name := range []string{storeName, oldName, tempName} {
		t.Run(name, func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			store := h.f.open(nil)
			h.place(t, resetShape{files: map[string]int{name: 3}})
			other := filepath.Join(t.TempDir(), "kept")
			linkOrSkip(t, filepath.Join(h.f.dir, name), other)

			requireErased(t, store, h.f.dir, "a file with another name")

			kept, err := os.ReadFile(other)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(h.bytes[2], kept), "the other name still holds the file as it was: the zeros did not reach it")
		})
	}
}

func TestADirectoryThatIsNotEmptyIsNeverRemovedAndTheResetAnswersIOUntilAPersonHasEmptiedIt(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	clearDirectory(t, h.f.dir)
	directory := filepath.Join(h.f.dir, storeName)
	require.NoError(t, os.Mkdir(directory, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "mine"), []byte("a person's file"), 0o600))

	result, err := store.Reset(context.Background())

	require.ErrorIs(t, err, ErrIO)
	assert.True(t, result.Begun)
	kept, readErr := os.ReadFile(filepath.Join(directory, "mine"))
	require.NoError(t, readErr)
	assert.Equal(t, "a person's file", string(kept), "what was in the directory is as it was")

	require.NoError(t, os.Remove(filepath.Join(directory, "mine")))
	requireErased(t, store, h.f.dir, "once the directory is empty")
}

func TestTheRecordOfAFirstWriteThatNamesAKeyThatAFileNamesIsTakenAwayAndOneThatNoFileNamesStays(t *testing.T) {
	t.Run("the key that the file names, which the custody deletes", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		store := h.f.open(nil)
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(h.key), 0o600))

		requireErased(t, store, h.f.dir, "a record that names the key of the file")

		assert.Empty(t, recordedKey(t, h.f.dir))
	})
	t.Run("the key that the file names, which the custody leaves", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		store := h.f.open(nil)
		h.f.custody.set(nil, nil, keycustody.ErrLocked)
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(h.key), 0o600))

		requireErased(t, store, h.f.dir, "a record that names the key of the file")

		assert.Empty(t, recordedKey(t, h.f.dir), "the key that sealed the erased files is not the next store's")
		assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs())
		requireFirstRun(t, h, false)
	})
	t.Run("a key that no file names", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		store := h.f.open(nil)
		other := keycustody.NewKeyID()
		_, err := h.f.custody.Create(context.Background(), other)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(other), 0o600))

		_, err = store.Reset(context.Background())

		require.NoError(t, err)
		assert.Equal(t, string(other), recordedKey(t, h.f.dir), "a key that a record names and no file does is never deleted, and its record stays")
		assert.Contains(t, h.f.custody.keyIDs(), other)
	})
}

func TestAResetIsOnlyEverAskedOfTheCustodyForTheKeysTheFilesNameAndOnceEach(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	h.place(t, resetShapes()[4])
	h.f.custody.mu.Lock()
	h.f.custody.deleted = nil
	h.f.custody.mu.Unlock()

	_, err := store.Reset(context.Background())

	require.NoError(t, err)
	h.f.custody.mu.Lock()
	defer h.f.custody.mu.Unlock()
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.deleted, "the one key that the three generations name, once")
}

// A name that holds a directory is never opened, and what is beside it is overwritten all the same: the old file and the temporary
// file are zeros when they are removed, whichever of the three names the directory is at.
func TestADirectoryAtOneNameDoesNotKeepTheFilesBesideItFromBeingOverwritten(t *testing.T) {
	base := newResetHistory(t, flushModes()[0])
	for _, blocked := range []string{storeName, oldName, tempName} {
		t.Run(blocked, func(t *testing.T) {
			h := base.clone(t)
			removed := &wipeLog{dir: h.f.dir, removed: nil}
			store := h.f.open((&recorder{hook: removed.observe}).fault)
			h.place(t, resetShape{files: map[string]int{storeName: 3, oldName: 2, tempName: 4}})
			require.NoError(t, os.Remove(filepath.Join(h.f.dir, blocked)))
			require.NoError(t, os.Mkdir(filepath.Join(h.f.dir, blocked), 0o700))

			result, err := store.Reset(context.Background())

			require.NoError(t, err)
			assert.Equal(t, ResetKeyDeleted, result.Key, "the two files beside it name the key")
			assert.Empty(t, fileNames(t, h.f.dir))
			times := map[string]int{tempName: 0, oldName: 0}
			if blocked != tempName {
				times[tempName] = 1
			}
			if blocked != oldName {
				times[oldName]++
			}
			if blocked != storeName {
				times[oldName]++ // The store file, set aside as the old file.
			}
			removed.requireEach(t, times)
		})
	}
}

// A file over the size bound of the format is not a generation, and it is overwritten with zeros all the same: the bound limits what a
// reset reads, and not what it wipes. The old file beside it is a whole generation, and names the key.
func TestAFileOverTheSizeBoundIsOverwrittenWithZerosBeforeItIsRemoved(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	h.f.maxFile = len(h.bytes[3]) - 1
	var seenOld [][]byte
	store := h.f.open((&recorder{hook: func(step string) {
		if step != stepRemoveOld {
			return
		}
		if data, err := os.ReadFile(filepath.Join(h.f.dir, oldName)); err == nil {
			seenOld = append(seenOld, data)
		}
	}}).fault)
	h.place(t, resetShape{files: map[string]int{storeName: 4, oldName: 2}})
	require.Greater(t, len(h.bytes[3]), h.f.maxFile, "the store file is over the bound")
	require.LessOrEqual(t, len(h.bytes[1]), h.f.maxFile, "and the old file is not")

	result, err := store.Reset(context.Background())

	require.NoError(t, err)
	assert.Equal(t, ResetKeyDeleted, result.Key, "the old file is a whole generation of the store, and names its key")
	h.requireNothingOfTheStore(t, "after the reset")
	require.Len(t, seenOld, 2, "the old file and the store file, which is set aside as the old file")
	for _, data := range seenOld {
		assert.NotEmpty(t, data, "whatever its size")
		assert.True(t, onlyZeros(data), "it was zeros when it was removed")
	}
}

// The key of a file that is over the bound is not named by it: the file does not parse. It is left, and what it opened is zeros.
func TestAFileOverTheSizeBoundAloneNamesNoKeyAndIsOverwrittenAllTheSame(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	h.f.maxFile = len(h.bytes[3]) - 1
	removed := &wipeLog{dir: h.f.dir, removed: nil}
	store := h.f.open((&recorder{hook: removed.observe}).fault)
	h.place(t, resetShape{files: map[string]int{storeName: 4}})
	require.Greater(t, len(h.bytes[3]), h.f.maxFile, "the store file is over the bound")

	result, err := store.Reset(context.Background())

	require.NoError(t, err)
	assert.Equal(t, ResetKeyKept, result.Key, "its header names a key, which may be left")
	removed.requireEach(t, map[string]int{oldName: 1}) // The store file, set aside, and nothing else.
	assert.Contains(t, h.f.custody.keyIDs(), h.key, "the key that its header names is left, and the answer says that it may be")
	h.requireNothingOfTheStore(t, "after the reset")
}

// sharedRoots is two state roots with a store each, over one custody that keeps its keys outside the roots, as the keychain of a user
// does: every state root of the user, and every copy of one, is served by the same keys.
type sharedRoots struct {
	custody *fakeCustody
	a, b    *fixture
	before  map[string]string
}

func newSharedRoots(t *testing.T) *sharedRoots {
	t.Helper()
	custody := newFakeCustody(productionKind)
	roots := &sharedRoots{custody: custody, a: newFixture(t), b: newFixture(t), before: nil}
	for owner, f := range map[string]*fixture{"alpha": roots.a, "beta": roots.b} {
		f.custody = custody
		f.reopen()
		f.put(record("r-"+owner, owner, KindCredential, "secret-of-"+owner))
	}
	roots.before = contents(t, roots.b.store)
	return roots
}

// requireTheOtherStoreStillOpens requires that the second root's store reads what it held, with the key that it has.
func (r *sharedRoots) requireTheOtherStoreStillOpens(t *testing.T, why string) {
	t.Helper()
	other := r.b.reopen()
	require.Equal(t, Ready, other.State(), why)
	assert.Equal(t, r.before, contents(t, other), why)
}

// A key id that a file names is not authenticated, and where one custody serves two stores a reset of one must not delete the key of the
// other, whatever the file says: a copy of the other store's file, a header written by hand and a file beside the store's own.
func TestAResetOfAStoreInACustodyThatIsSharedDeletesNoKeyAndTheOtherStoreStillOpens(t *testing.T) {
	cases := map[string]func(t *testing.T, r *sharedRoots){
		"the store's own file alone": func(*testing.T, *sharedRoots) {},
		"a copy of the other store's file in the store's name": func(t *testing.T, r *sharedRoots) {
			require.NoError(t, os.WriteFile(r.a.storePath(), r.b.storeBytes(), 0o600))
		},
		"a header that names the other store's key and a tag that is zeros": func(t *testing.T, r *sharedRoots) {
			forged := bytes.Clone(r.b.storeBytes())
			clear(forged[len(forged)-fileTagSize:])
			require.NoError(t, os.WriteFile(r.a.storePath(), forged, 0o600))
		},
		"a copy of the other store's file beside the store's own": func(t *testing.T, r *sharedRoots) {
			require.NoError(t, os.WriteFile(filepath.Join(r.a.dir, tempName), r.b.storeBytes(), 0o600))
		},
	}
	for name, plant := range cases {
		if testing.Short() && name != "a copy of the other store's file in the store's name" {
			continue // Under -short: a copy of the other store's file, which names a key that is not this store's.
		}
		t.Run(name, func(t *testing.T) {
			roots := newSharedRoots(t)
			store := roots.a.open(nil)
			plant(t, roots)
			keys := roots.custody.keyIDs()

			result, err := store.Reset(context.Background())

			require.NoError(t, err)
			assert.Equal(t, ResetKeyShared, result.Key)
			_, _, deleted := roots.custody.counts()
			assert.Zero(t, deleted, "the custody was not asked to delete a key")
			assert.Equal(t, keys, roots.custody.keyIDs(), "every key is where it was")
			assert.Equal(t, Empty, store.State())
			assert.Empty(t, fileNames(t, roots.a.dir))
			roots.requireTheOtherStoreStillOpens(t, "after the reset of the first")
		})
	}
}

// Where the custody keeps its keys under the state root, the keys there are the root's own: the key that the files name is deleted, and
// a key that a file of another root names is a name in a custody that has no such key, and deletes nothing of the other root's.
func TestAResetOfAStoreWhoseCustodyKeepsItsKeysUnderTheRootDeletesItsKeyAndNoOtherRootsKey(t *testing.T) {
	storeA, serviceA, _ := developmentStore(t, nil)
	storeB, serviceB, custodyB := developmentStore(t, nil)
	ctx := context.Background()
	require.NoError(t, storeA.Put(ctx, record("a1", "alpha", KindCredential, "secret-of-alpha")))
	require.NoError(t, storeB.Put(ctx, record("b1", "beta", KindCredential, "secret-of-beta")))
	otherKey := canonicalKey(t, serviceB.Root())
	require.NotNil(t, otherKey)
	copied, err := os.ReadFile(filepath.Join(serviceB.Root(), storeName))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(serviceA.Root(), tempName), copied, 0o600))
	require.NotNil(t, canonicalKey(t, serviceA.Root()))

	result, err := storeA.Reset(ctx)

	require.NoError(t, err)
	assert.Equal(t, ResetKeyDeleted, result.Key)
	assert.Nil(t, canonicalKey(t, serviceA.Root()), "the key file of the root that was reset is gone")
	assert.Equal(t, otherKey, canonicalKey(t, serviceB.Root()), "and the other root's key file is as it was")
	other, err := open(ctx, serviceB.RootDir(), custodyB, newTestClock().Now, nil)
	require.NoError(t, err)
	assert.Equal(t, Ready, other.State())
	secret, found := secretOf(t, other, "b1")
	require.True(t, found)
	assert.Equal(t, "secret-of-beta", secret)
}

// directoryLog is what a fault hook and a directory flush see, in the order in which they happen: at each of them, the names that the
// directory holds.
type directoryLog struct {
	dir    string
	events []directoryEvent
}

type directoryEvent struct {
	flush bool
	step  string
	names map[string]bool
}

func (l *directoryLog) names() map[string]bool {
	names := map[string]bool{}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return names
	}
	for _, entry := range entries {
		if entry.Name() != lockName {
			names[entry.Name()] = true
		}
	}
	return names
}

func (l *directoryLog) onStep(step string) error {
	l.events = append(l.events, directoryEvent{flush: false, step: step, names: l.names()})
	return nil
}

func (l *directoryLog) onFlush() (bool, error) {
	l.events = append(l.events, directoryEvent{flush: true, step: "", names: l.names()})
	return true, nil
}

// requireEveryRemovalFlushed requires that a name that is gone between two steps was flushed away before the second: a flush came after
// it, and saw the directory without it.
func (l *directoryLog) requireEveryRemovalFlushed(t *testing.T) {
	t.Helper()
	var previous *directoryEvent
	var flushed []map[string]bool
	for _, event := range l.events {
		if event.flush {
			flushed = append(flushed, event.names)
			continue
		}
		if event.step == stepParkDirSync {
			// The step that is named between a rename and the flush that follows it, by design.
			continue
		}
		if previous != nil {
			for name := range previous.names {
				if event.names[name] {
					continue
				}
				seenGone := slices.ContainsFunc(flushed, func(names map[string]bool) bool { return !names[name] })
				assert.True(t, seenGone, "%s was removed between the step %s and the step %s, and no flush of the directory came after", name, previous.step, event.step)
			}
		}
		previous, flushed = &event, nil
	}
}

// Every removal that a reset makes is flushed before the next step, the removal of a name that is only unlinked included: a power loss
// could otherwise bring the name back after the reset answered.
func TestEveryRemovalOfAResetIsFlushedToTheDirectoryBeforeTheNextStep(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	log := &directoryLog{dir: h.f.dir, events: nil}
	h.f.flush = log.onFlush
	store := h.f.open(log.onStep)
	h.place(t, resetShape{files: map[string]int{storeName: 3, oldName: 2}})
	require.NoError(t, os.Mkdir(filepath.Join(h.f.dir, tempName), 0o700))
	besideFiles(t, h.f.dir)

	_, err := store.Reset(context.Background(), owedName, owedTempName)
	log.events = append(log.events, directoryEvent{flush: false, step: "the end", names: log.names()})

	require.NoError(t, err)
	log.requireEveryRemovalFlushed(t)
	unlinked := slices.ContainsFunc(log.events, func(event directoryEvent) bool { return event.step == stepResetUnlink })
	assert.True(t, unlinked, "the directory at the temporary file's name was only unlinked")
}

// The look at the names that ends the erase finds what is there at the end: a name that came back while the reset went on is an error
// and not a nil.
func TestAResetThatFindsANameThatCameBackBeforeItEndedAnswersIOAndTheRepeatErasesIt(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	planted := false
	store := h.f.open((&recorder{hook: func(step string) {
		if step == stepResetBeside && !planted {
			planted = true
			assert.NoError(t, os.WriteFile(filepath.Join(h.f.dir, tempName), []byte("a write that came after the erase of the name"), 0o600))
		}
	}}).fault)
	besideFiles(t, h.f.dir)

	result, err := store.Reset(context.Background(), owedName, owedTempName)

	require.ErrorIs(t, err, ErrIO)
	assert.True(t, result.Begun)
	assert.Contains(t, fileNames(t, h.f.dir), tempName, "what came back is still there, and is not taken for nothing")

	requireErased(t, store, h.f.dir, "the repeat")
}

// stackBlocks is the stack of each goroutine of the process, as runtime.Stack writes them, one string for each.
func stackBlocks() []string {
	for size := 1 << 16; ; size *= 2 {
		buffer := make([]byte, size)
		written := runtime.Stack(buffer, true)
		if written < size {
			return strings.Split(string(buffer[:written]), "\n\n")
		}
	}
}

// parkedIn says that the goroutine of a stack block is blocked in one of the states that runtime.Stack names in the first line of the
// block ("goroutine 7 [select]:", and "[select, 2 minutes]:" for one that has waited long): a goroutine that is running, or runnable,
// or is only passing through a function, is in none of them.
func parkedIn(block string, states ...string) bool {
	header, _, _ := strings.Cut(block, "\n")
	return slices.ContainsFunc(states, func(state string) bool {
		return strings.Contains(header, "["+state+"]") || strings.Contains(header, "["+state+",")
	})
}

// waitsInTheStore waits until a goroutine of the test is parked in the wait for the directory's lock inside the method of a Store that
// is named, which is what tells an operation that waits for another's lock from one that holds it, or that only passed through the
// wait on its way to a lock that nobody held: the goroutine is in the select of the poll that follows a lock found taken.
func waitsInTheStore(t *testing.T, method string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(stackBlocks(), func(block string) bool {
			return strings.Contains(block, "credentialstore.waitForLock") && strings.Contains(block, "(*Store)."+method) && parkedIn(block, "select")
		})
	}, 30*time.Second, time.Millisecond, "a goroutine waits for the directory's lock inside %s", method)
}

// waitsAtTheRepair waits until a goroutine of the test is parked in the wait for the turn to repair a lock name that holds what is not a
// regular file, which a reset that found the name blocked does while another reset repairs it.
func waitsAtTheRepair(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(stackBlocks(), func(block string) bool {
			return strings.Contains(block, "(*Store).lockForReset") && strings.Contains(block, "takeRepairTurn") && parkedIn(block, "select")
		})
	}, 30*time.Second, time.Millisecond, "a goroutine waits for its turn to repair the lock name")
}

// parked is a handle whose operation stops at a step until it is released, and says what it saw of the directory when it did.
type parked struct {
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	released sync.Once
	at       string
	seen     map[string]string
	dir      string
}

// newParked is a handle that parks at the step, and is released when the test ends if it has not been before, so that a test that fails
// while it waits does not leave a goroutine holding the directory's lock.
func newParked(t *testing.T, dir, step string) *parked {
	t.Helper()
	p := &parked{entered: make(chan struct{}), release: make(chan struct{}), at: step, dir: dir}
	t.Cleanup(p.unpark)
	return p
}

// unpark lets the parked operation go on. It may be called more than once.
func (p *parked) unpark() { p.released.Do(func() { close(p.release) }) }

func (p *parked) fault(step string) error {
	if step != p.at {
		return nil
	}
	p.once.Do(func() {
		p.seen = files2(p.dir)
		close(p.entered)
	})
	<-p.release
	return nil
}

// files2 is the regular files of a directory by name with their bytes, for a hook that may not fail a test.
func files2(dir string) map[string]string {
	found := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return found
	}
	for _, entry := range entries {
		if entry.Name() == lockName || !entry.Type().IsRegular() {
			continue
		}
		if data, readErr := os.ReadFile(filepath.Join(dir, entry.Name())); readErr == nil {
			found[entry.Name()] = string(data)
		}
	}
	return found
}

func TestAResetWaitsForAWriteThatHoldsTheDirectorysLockAndErasesWhatTheWriteMade(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	write := newParked(t, h.f.dir, stepTempWrite)
	var resetSaw map[string]string
	resetting := h.f.open((&recorder{hook: func(step string) {
		if strings.HasPrefix(step, "reset-") && resetSaw == nil {
			resetSaw = files2(h.f.dir)
		}
	}}).fault)
	writing := h.f.open(write.fault)

	written := make(chan error, 1)
	go func() {
		written <- writing.Put(context.Background(), record("late", "alpha", KindCredential, "late-secret"))
	}()
	<-write.entered
	reset := make(chan error, 1)
	go func() { _, err := resetting.Reset(context.Background()); reset <- err }()
	waitsInTheStore(t, "Reset")
	write.unpark()

	require.NoError(t, <-written, "the write that was under way is finished, and not refused")
	require.NoError(t, <-reset)
	var late bool
	for _, data := range resetSaw {
		late = late || strings.Contains(data, "late")
	}
	assert.True(t, late, "the write had landed when the reset began, so that the reset erased what it made")
	h.requireNothingOfTheStore(t, "after the reset that waited")
	requireNoneContain(t, h.f.dir, "the record that the write made", []byte("late"))
	assert.Equal(t, Empty, h.f.reopen().State())
}

func TestAWriteThatComesWhileAResetIsUnderWayWaitsForItAndIsTheFirstWriteOfAFirstRunsStore(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	reset := newParked(t, h.f.dir, stepResetStore)
	var writeSaw map[string]string
	resetting := h.f.open(reset.fault)
	writing := h.f.open((&recorder{hook: func(step string) {
		if step == stepIntentWrite {
			writeSaw = files2(h.f.dir)
		}
	}}).fault)

	done := make(chan error, 1)
	go func() { _, err := resetting.Reset(context.Background()); done <- err }()
	<-reset.entered
	written := make(chan error, 1)
	go func() {
		written <- writing.Put(context.Background(), record("after", "alpha", KindCredential, "after-secret"))
	}()
	waitsInTheStore(t, "Put")
	reset.unpark()

	require.NoError(t, <-done)
	require.NoError(t, <-written)
	assert.Empty(t, writeSaw, "when the write began there was no file of the store: the reset was done")
	assert.Equal(t, map[string]string{"after": held("alpha", KindCredential, "after-secret")}, contents(t, h.f.reopen()),
		"the store holds the write that came after the reset, and nothing of what was erased")
	assert.NotContains(t, h.f.custody.keyIDs(), h.key, "under a key of its own")
}

func TestAReadThatComesWhileAResetIsUnderWayWaitsForItAndFindsAFirstRunsStore(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	reset := newParked(t, h.f.dir, stepResetStore)
	resetting := h.f.open(reset.fault)
	reading := h.f.open(nil)
	h.place(t, resetShapes()[1])

	done := make(chan error, 1)
	go func() { _, err := resetting.Reset(context.Background()); done <- err }()
	<-reset.entered
	type answer struct {
		listed []Summary
		err    error
	}
	read := make(chan answer, 1)
	go func() {
		listed, err := reading.List(context.Background(), "", "")
		read <- answer{listed, err}
	}()
	waitsInTheStore(t, "List")
	reset.unpark()

	require.NoError(t, <-done)
	got := <-read
	require.NoError(t, got.err)
	assert.Empty(t, got.listed, "the read finds nothing: it never sees a part of what was erased")
}

func TestAResetThatCannotTakeTheDirectorysLockBeforeItsContextEndsChangesNothing(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	write := newParked(t, h.f.dir, stepTempWrite)
	holder := h.f.open(write.fault)
	resetting := h.f.open(nil)
	held := make(chan error, 1)
	go func() {
		held <- holder.Put(context.Background(), record("late", "alpha", KindCredential, "late-secret"))
	}()
	<-write.entered
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	var begun bool
	go func() {
		answered, err := resetting.Reset(ctx)
		begun = answered.Begun
		result <- err
	}()
	waitsInTheStore(t, "Reset")
	cancel()

	require.ErrorIs(t, <-result, context.Canceled)
	assert.False(t, begun)
	write.unpark()
	require.NoError(t, <-held)
	assert.Equal(t, []keycustody.KeyID{h.key}, h.f.custody.keyIDs(), "the key is where it was")
}

// A name that differs from one of the store's by its case is the same name on a file system that ignores the case, and is refused; a
// name that only looks like one of them is not.
func TestAResetAcceptsANameBesideTheStoreThatOnlyLooksLikeOneOfItsOwn(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, "credentials.store.bak"), []byte("a copy that a person made"), 0o600))

	result, err := store.Reset(context.Background(), owedName, "credentials.store.bak")

	require.NoError(t, err)
	assert.True(t, result.Begun)
	assert.Empty(t, fileNames(t, h.f.dir), "the file beside the store went with it")
}

// The repair of a lock name that holds what is not a regular file changes the directory, and a reset that fails after it says that it
// began; one that fails before it changed nothing, and says so.
func TestAResetThatRepairedABlockedLockNameBeforeItFailedSaysThatItBegan(t *testing.T) {
	for name, repaired := range map[string]bool{"the flush after the removal fails": true, "the step before the removal fails": false} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			f.put(firstPut())
			lock := filepath.Join(f.dir, lockName)
			require.NoError(t, os.Remove(lock))
			require.NoError(t, os.Mkdir(lock, 0o700))
			var fault func(string) error
			if repaired {
				f.flush = func() (bool, error) { return false, errInjected }
			} else {
				fault = (&recorder{also: map[string]bool{stepResetUnlink: true}}).fault
			}
			store, err := open(context.Background(), f.root, f.custody, f.clock.Now, fault, f.options()...)
			require.NoError(t, err)
			require.Equal(t, LockedDamaged, store.State(), "precondition")

			result, err := store.Reset(context.Background())

			require.ErrorIs(t, err, ErrIO)
			assert.Equal(t, repaired, result.Begun)
			_, statErr := os.Lstat(lock)
			assert.Equal(t, repaired, errors.Is(statErr, os.ErrNotExist), "the blocked name is gone exactly when the reset says that it began")
		})
	}
}

// Two resets that both found the lock name blocked, before either repaired it, take turns: the second waits for the first to repair the
// name, finds a regular file where it saw the blocked name, and waits for the lock that the first holds. It does not remove the first's
// lock file and lock another, which would let both run at once.
func TestTwoResetsThatBothFindTheLockNameBlockedRepairItOnceAndTakeTurns(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(firstPut())
	lock := filepath.Join(f.dir, lockName)
	require.NoError(t, os.Remove(lock))
	require.NoError(t, os.Mkdir(lock, 0o700))
	beforeTheRepair := newParked(t, f.dir, stepResetUnlink)
	holdingTheLock := newParked(t, f.dir, stepResetStore)
	ctx := context.Background()
	first, err := open(ctx, f.root, f.custody, f.clock.Now, func(step string) error {
		_ = beforeTheRepair.fault(step)
		return holdingTheLock.fault(step)
	}, f.options()...)
	require.NoError(t, err)
	second, err := open(ctx, f.root, f.custody, f.clock.Now, nil, f.options()...)
	require.NoError(t, err)
	require.Equal(t, LockedDamaged, first.State(), "precondition")
	require.Equal(t, LockedDamaged, second.State(), "precondition")

	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { _, resetErr := first.Reset(ctx); firstDone <- resetErr }()
	<-beforeTheRepair.entered
	go func() { _, resetErr := second.Reset(ctx); secondDone <- resetErr }()
	waitsAtTheRepair(t)
	beforeTheRepair.unpark()
	<-holdingTheLock.entered
	waitsInTheStore(t, "Reset")
	select {
	case resetErr := <-secondDone:
		require.FailNow(t, "the second reset did not wait for the lock that the first holds", "%v", resetErr)
	default:
	}
	holdingTheLock.unpark()

	require.NoError(t, <-firstDone)
	require.NoError(t, <-secondDone)
	info, statErr := os.Lstat(lock)
	require.NoError(t, statErr)
	assert.True(t, info.Mode().IsRegular(), "the lock name holds a regular file, made once")
	assert.Empty(t, fileNames(t, f.dir))
}

// A removal whose flush failed is not on the disk, and a repeat of the reset finds the name absent: it flushes the directory before it
// answers nil all the same.
func TestAResetMadeAgainAfterAFailedFlushFlushesTheDirectoryBeforeItAnswersNil(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	failing, flushes := true, 0
	h.f.flush = func() (bool, error) {
		flushes++
		if failing {
			return false, errInjected
		}
		return true, nil
	}
	store := h.f.open(nil)
	h.place(t, resetShape{files: map[string]int{tempName: 4}})

	_, err := store.Reset(context.Background())

	require.ErrorIs(t, err, ErrIO)
	assert.Empty(t, fileNames(t, h.f.dir), "the name is gone from the directory, and not known to be on the disk")
	failing = false
	before := flushes

	result, err := store.Reset(context.Background())

	require.NoError(t, err)
	assert.Greater(t, flushes, before, "the repeat found nothing to remove, and flushed the directory all the same")
	assert.Equal(t, ResetKeyDeleted, result.Key, "the repeat deletes the key that the first read from the file that it erased")
	assert.Empty(t, h.f.custody.keyIDs())
}

// A second reset that waited for the repair of a lock name, and finds the name gone because the first removed it and could not flush
// the directory, takes the lock as every operation does and removes nothing: another Store may have made the lock file and may hold it
// by then, and removing the name would let both hold the directory's lock.
func TestAResetThatWaitedForARepairThatCouldNotFlushTakesTheLockAndRemovesNothing(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(firstPut())
	lock := filepath.Join(f.dir, lockName)
	require.NoError(t, os.Remove(lock))
	require.NoError(t, os.Mkdir(lock, 0o700))
	beforeTheRepair := newParked(t, f.dir, stepResetUnlink)
	ctx := context.Background()
	f.flush = func() (bool, error) { return false, errInjected }
	first, err := open(ctx, f.root, f.custody, f.clock.Now, beforeTheRepair.fault, f.options()...)
	require.NoError(t, err)
	f.flush = flushModes()[0].flush
	var steps []string
	second, err := open(ctx, f.root, f.custody, f.clock.Now, (&recorder{hook: func(step string) { steps = append(steps, step) }}).fault, f.options()...)
	require.NoError(t, err)
	require.Equal(t, LockedDamaged, first.State(), "precondition")
	require.Equal(t, LockedDamaged, second.State(), "precondition")

	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { _, resetErr := first.Reset(ctx); firstDone <- resetErr }()
	<-beforeTheRepair.entered
	go func() { _, resetErr := second.Reset(ctx); secondDone <- resetErr }()
	waitsAtTheRepair(t)
	beforeTheRepair.unpark()

	require.ErrorIs(t, <-firstDone, ErrIO, "the first removed the name and could not flush the directory")
	require.NoError(t, <-secondDone)
	assert.NotContains(t, steps, stepResetUnlink, "the second took the lock in a file of its own and unlinked nothing")
	assert.Empty(t, fileNames(t, f.dir))
}
