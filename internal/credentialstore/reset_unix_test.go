//go:build unix

package credentialstore

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// entryNames is the names of everything in the directory but the lock file: files, links, FIFOs and directories alike, without
// opening any of them.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if entry.Name() != lockName {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names
}

// storeEntries is the names of everything in the state root of a test service that is the store's or its custody's: the service keeps
// directories of its own there.
func storeEntries(t *testing.T, dir string) []string {
	t.Helper()
	return slices.DeleteFunc(entryNames(t, dir), func(name string) bool {
		return !strings.HasPrefix(name, "credentials.") && !strings.HasPrefix(name, "devkey-")
	})
}

// inodes holds a descriptor on every regular file of a directory that its owner can read, so that what the file holds can be read after
// its name is gone: what the file is when a power loss undoes the removal of its name and keeps the writes to it.
type inodes struct {
	files map[string]*os.File
}

func holdInodes(t *testing.T, dir string) *inodes {
	t.Helper()
	held := &inodes{files: map[string]*os.File{}}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.Name() == lockName || !entry.Type().IsRegular() {
			continue
		}
		file, openErr := os.Open(filepath.Join(dir, entry.Name()))
		if openErr != nil {
			continue
		}
		held.files[entry.Name()] = file
		t.Cleanup(func() { _ = file.Close() })
	}
	return held
}

// bytes is what the file that had the name holds now.
func (h *inodes) bytes(t *testing.T, name string) []byte {
	t.Helper()
	info, err := h.files[name].Stat()
	require.NoError(t, err)
	data := make([]byte, info.Size())
	if len(data) > 0 {
		_, err = h.files[name].ReadAt(data, 0)
		require.NoError(t, err)
	}
	return data
}

// requireAllZeros requires that every file that was held holds nothing but zeros now.
func (h *inodes) requireAllZeros(t *testing.T, why string) {
	t.Helper()
	for name := range h.files {
		assert.True(t, onlyZeros(h.bytes(t, name)), "the file that was at %s holds a byte that is not zero: %s", name, why)
	}
}

// comeBack is a copy of the directory as it is now where every name that was held is back, holding what its file holds now: the
// directory that a power loss leaves when it undoes the removal of the names and keeps the writes to the files.
func (h *inodes) comeBack(t *testing.T, dir string) string {
	t.Helper()
	back := copyTree(t, dir)
	for name := range h.files {
		require.NoError(t, os.WriteFile(filepath.Join(back, name), h.bytes(t, name), 0o600))
	}
	return back
}

// resetWithin makes the reset the way a caller does, and fails the test, and does not wait for ever, when it does not end.
func resetWithin(t *testing.T, store *Store) (ResetResult, error) {
	t.Helper()
	type answer struct {
		result ResetResult
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		result, err := store.Reset(context.Background(), owedName, owedTempName)
		done <- answer{result, err}
	}()
	select {
	case got := <-done:
		return got.result, got.err
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the reset did not end: a name that is not a regular file was opened")
		return ResetResult{Begun: false, Key: ""}, nil
	}
}

// blocker is a way for a name to hold what is not a regular file.
type blocker struct {
	name string
	// plant makes it at the path, and returns the file that it points at, which the reset must leave as it is, or "".
	plant func(t *testing.T, path string) string
}

func blockers() []blocker {
	return []blocker{
		{"a FIFO", func(t *testing.T, path string) string {
			plantFIFO(t, path)
			return ""
		}},
		{"an empty directory", func(t *testing.T, path string) string {
			require.NoError(t, os.Mkdir(path, 0o700))
			return ""
		}},
		{"a link to a file outside the root", func(t *testing.T, path string) string {
			outside := filepath.Join(t.TempDir(), "outside")
			require.NoError(t, os.WriteFile(outside, []byte("not a file of the store"), 0o600))
			require.NoError(t, os.Symlink(outside, path))
			return outside
		}},
	}
}

// A name that holds what is not a regular file is never opened, so that it cannot hold the reset, whichever of the names it is at and
// whatever is beside it, and it does not keep what is beside it from being overwritten: every regular file that was there is zeros, in
// either mode, and nothing that the name pointed at is touched.
func TestAnyNameThatIsNotARegularFileLeavesTheResetFreeAndTheFilesBesideItOverwritten(t *testing.T) {
	base := newResetHistory(t, flushModes()[1])
	n := -1
	for _, blocked := range blockers() {
		for _, at := range []string{storeName, oldName, tempName} {
			for _, beside := range []bool{false, true} {
				n++
				if !shortScope(n, 1, 8, 17) { // Under -short: a FIFO at the store file beside whole files, a directory at the old file alone, and a link at the temporary file beside whole files.
					continue
				}
				t.Run(blocked.name+" at "+at+map[bool]string{false: ", alone", true: ", beside whole files"}[beside], func(t *testing.T) {
					requireTheResetIsFreeOf(t, base.clone(t), blocked, at, beside)
				})
			}
		}
	}
}

// requireTheResetIsFreeOf plants what blocked makes at the name, with whole generations at the other two names if beside, and requires
// that the reset ends, leaves nothing, overwrites every regular file that was there and leaves what the name pointed at as it was.
func requireTheResetIsFreeOf(t *testing.T, h *resetHistory, blocked blocker, at string, beside bool) {
	t.Helper()
	store := h.f.open(nil)
	files := map[string]int{}
	for name, generation := range map[string]int{storeName: 3, oldName: 2, tempName: 4} {
		if beside && name != at {
			files[name] = generation
		}
	}
	h.place(t, resetShape{files: files})
	besideFiles(t, h.f.dir)
	outside := blocked.plant(t, filepath.Join(h.f.dir, at))
	held := holdInodes(t, h.f.dir)

	result, err := resetWithin(t, store)

	require.NoError(t, err)
	assert.True(t, result.Begun)
	wantKey := ResetKeyNone
	if beside {
		wantKey = ResetKeyDeleted // The whole files beside it name the key.
	}
	assert.Equal(t, wantKey, result.Key)
	assert.Empty(t, entryNames(t, h.f.dir), "nothing is left")
	held.requireAllZeros(t, "nothing that is ours is unlinked and not overwritten")
	if outside != "" {
		kept, readErr := os.ReadFile(outside)
		require.NoError(t, readErr)
		assert.Equal(t, "not a file of the store", string(kept), "what the link pointed at is as it was")
	}
	assert.Equal(t, Empty, store.State())
}

// A name beside the store that holds what is not a regular file is unlinked as well, and so is one that others can read, which is
// overwritten first.
func TestANameBesideTheStoreThatIsNotAPrivateRegularFileIsErasedToo(t *testing.T) {
	for _, blocked := range blockers() {
		t.Run(blocked.name, func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			store := h.f.open(nil)
			clearDirectory(t, h.f.dir)
			outside := blocked.plant(t, filepath.Join(h.f.dir, owedName))

			result, err := resetWithin(t, store)

			require.NoError(t, err)
			assert.True(t, result.Begun)
			assert.Empty(t, entryNames(t, h.f.dir))
			if outside != "" {
				kept, readErr := os.ReadFile(outside)
				require.NoError(t, readErr)
				assert.Equal(t, "not a file of the store", string(kept))
			}
		})
	}
	t.Run("a file that others can read", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		store := h.f.open(nil)
		clearDirectory(t, h.f.dir)
		besideFiles(t, h.f.dir)
		require.NoError(t, os.Chmod(filepath.Join(h.f.dir, owedName), 0o644))
		held := holdInodes(t, h.f.dir)

		_, err := resetWithin(t, store)

		require.NoError(t, err)
		assert.Empty(t, entryNames(t, h.f.dir))
		held.requireAllZeros(t, "a list that others can read is overwritten too")
	})
}

// keyThatCanBeNamedByTheStoreFile is what a reset answers for the key when the store file is the only file that names it: a file that
// its mode keeps its owner from reading names none, and the answer says that a key may have been left, unless the user who runs the
// reset can read it all the same (root), which lets the reset read the key's id from it.
func keyThatCanBeNamedByTheStoreFile(path string, mode fs.FileMode, old bool, key ResetKey) ResetKey {
	if mode&0o400 != 0 || old {
		return key
	}
	file, err := os.Open(path)
	if err != nil {
		return key
	}
	_ = file.Close()
	return ResetKeyDeleted
}

// A store file that others can read, one that is read-only and one that is over the size bound are overwritten with zeros like any
// other, with a whole old file beside them or without one; and a power loss that undoes the removal of every name, which a file system
// that cannot flush a directory can do, brings back nothing that opens: the files that come back are zeros, and the key, which that
// model keeps, opens nothing.
func TestAStoreFileThatIsNotPrivateOrIsOverTheSizeBoundIsOverwrittenAndNoLostUnlinkBringsItBack(t *testing.T) {
	cases := []struct {
		name     string
		mode     fs.FileMode
		over     bool
		old      bool
		owedMode fs.FileMode
		key      ResetKey
	}{
		{"readable by others", 0o644, false, false, 0o600, ResetKeyDeleted},
		{"readable by others, beside a whole old file", 0o644, false, true, 0o600, ResetKeyDeleted},
		{"writable by others", 0o666, false, false, 0o600, ResetKeyDeleted},
		{"read-only", 0o400, false, false, 0o600, ResetKeyDeleted},
		{"read-only, beside a whole old file", 0o400, false, true, 0o600, ResetKeyDeleted},
		{"with no permission at all, beside a whole old file", 0o000, false, true, 0o600, ResetKeyDeleted},
		{"with no permission at all", 0o000, false, false, 0o600, ResetKeyKept},
		{"over the size bound", 0o600, true, false, 0o600, ResetKeyKept},
		{"over the size bound, beside a whole old file", 0o600, true, true, 0o600, ResetKeyDeleted},
		{"over the size bound and readable by others", 0o644, true, true, 0o600, ResetKeyDeleted},
		{"with the list beside it readable by others", 0o600, false, false, 0o644, ResetKeyDeleted},
	}
	base := newResetHistory(t, flushModes()[1])
	for i, c := range cases {
		if !shortScope(i, 0, 3, 6, 7) { // Under -short: readable by others, read-only, no permission at all, and over the size bound.
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			h := base.clone(t)
			if c.over {
				h.f.maxFile = len(h.bytes[3]) - 1
			}
			removed := &wipeLog{dir: h.f.dir, removed: nil}
			store := h.f.open((&recorder{hook: removed.observe}).fault)
			files := map[string]int{storeName: 4}
			wipedAsTheOldFile := 1 // The store file, set aside as the old file.
			if c.old {
				files[oldName] = 2
				wipedAsTheOldFile++
			}
			h.place(t, resetShape{files: files})
			besideFiles(t, h.f.dir)
			require.NoError(t, os.Chmod(h.f.storePath(), c.mode))
			require.NoError(t, os.Chmod(filepath.Join(h.f.dir, owedName), c.owedMode))
			want := keyThatCanBeNamedByTheStoreFile(h.f.storePath(), c.mode, c.old, c.key)
			if c.over {
				require.Greater(t, len(h.bytes[3]), h.f.maxFile)
			}
			held := holdInodes(t, h.f.dir)
			original := h.f.custody.clone()

			result, err := store.Reset(context.Background(), owedName, owedTempName)

			require.NoError(t, err)
			assert.Equal(t, want, result.Key)
			assert.Empty(t, entryNames(t, h.f.dir))
			removed.requireEach(t, map[string]int{oldName: wipedAsTheOldFile}) // The store file, set aside, and the old file that was there.
			held.requireAllZeros(t, "every file that was there is overwritten, whatever its mode and size")
			back := held.comeBack(t, h.f.dir)
			restarted, _ := openCopy(t, back, original, h.f.options()...)
			assert.NotEqual(t, Ready, restarted.State(), "the files that come back with the key that survives open nothing")
			for _, data := range h.bytes {
				requireNoneContain(t, back, "a generation of the store, in a name that came back", data)
			}
			requireNoPlaintext(t, back, "in a name that came back")
		})
	}
}

// A key file that the keychain of development cannot delete does not keep the store from being reset: the files are gone, the key file
// is an orphan, and the next first write makes a key of its own.
func TestAReadOnlyKeyFileOfTheDevelopmentCustodyDoesNotKeepTheStoreFromBeingReset(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root deletes a key file whatever its mode")
	}
	for _, mode := range []fs.FileMode{0o400, 0o000} {
		t.Run(mode.String(), func(t *testing.T) {
			store, service, custody := developmentStore(t, nil)
			ctx := context.Background()
			require.NoError(t, store.Put(ctx, record("r1", "alpha", KindCredential, secretOne)))
			matches, err := filepath.Glob(filepath.Join(service.Root(), "devkey-*"))
			require.NoError(t, err)
			require.Len(t, matches, 1)
			keyFile := matches[0]
			require.NoError(t, os.Chmod(keyFile, mode))
			t.Cleanup(func() { _ = os.Chmod(keyFile, 0o600) })

			result, err := store.Reset(ctx)

			require.NoError(t, err, "a key file that the custody cannot delete does not fail the reset")
			assert.Equal(t, ResetKeyKept, result.Key)
			assert.Equal(t, Empty, store.State())
			assert.Equal(t, []string{filepath.Base(keyFile)}, storeEntries(t, service.Root()), "the files of the store are gone and the key file is left")
			require.NoError(t, os.Chmod(keyFile, 0o600))
			requireNoPlaintext(t, service.Root(), "after the reset")

			fresh, err := open(ctx, service.RootDir(), custody, newTestClock().Now, nil)
			require.NoError(t, err)
			require.Equal(t, Empty, fresh.State())
			require.NoError(t, fresh.Put(ctx, record("r2", "alpha", KindCredential, "after-the-reset")))
			assert.Equal(t, Ready, fresh.State())
			assert.Len(t, storeEntries(t, service.Root()), 3, "the orphan, the store's key and the store")
		})
	}
}

// The development custody's key file is removed by a reset of a Ready store, with the file that it sealed: the root is a first run's.
func TestAResetOfAReadyStoreOfTheDevelopmentCustodyRemovesItsKeyFile(t *testing.T) {
	store, service, _ := developmentStore(t, nil)
	ctx := context.Background()
	require.NoError(t, store.Put(ctx, record("r1", "alpha", KindCredential, secretOne)))
	require.NotNil(t, canonicalKey(t, service.Root()))

	result, err := store.Reset(ctx)

	require.NoError(t, err)
	assert.Equal(t, ResetKeyDeleted, result.Key)
	assert.Empty(t, storeEntries(t, service.Root()), "no store file and no key file")
	assert.Nil(t, canonicalKey(t, service.Root()))
}

func TestALockNameThatHoldsWhatIsNotARegularFileIsUnlinkedAndTheLockIsTakenInAFileOfItsOwn(t *testing.T) {
	for _, blocked := range blockers() {
		t.Run(blocked.name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			f.put(firstPut())
			require.NoError(t, os.Remove(filepath.Join(f.dir, lockName)))
			blocked.plant(t, filepath.Join(f.dir, lockName))
			store, err := open(context.Background(), f.root, f.custody, f.clock.Now, nil, f.options()...)
			require.NoError(t, err)
			require.Equal(t, LockedDamaged, store.State(), "precondition: a lock name that is not a file locks the store as damaged")

			result, err := store.Reset(context.Background())

			require.NoError(t, err)
			assert.True(t, result.Begun)
			assert.Equal(t, Empty, store.State())
			info, statErr := os.Lstat(filepath.Join(f.dir, lockName))
			require.NoError(t, statErr)
			assert.True(t, info.Mode().IsRegular(), "the lock is a regular file again")
			assert.Equal(t, Empty, f.reopen().State())
			assert.Empty(t, f.custody.keyIDs(), "the key that the store file named is gone")
			require.NoError(t, f.store.Put(context.Background(), firstPut()))
		})
	}
}

// A file that has another name and that its mode keeps its owner from writing, read-only or not to be opened at all, is not made
// writable to be overwritten: its mode is the other name's as well, and so are its bytes. The name in the state root is unlinked, and
// the other name is as it was.
func TestAFileThatHasAnotherNameAndCannotBeWrittenIsUnlinkedAndNeitherItsModeNorItsBytesAreChanged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file for writing whatever its mode: there is no mode here for the reset to change")
	}
	for _, mode := range []fs.FileMode{0o400, 0o000} {
		t.Run(mode.String(), func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			store := h.f.open(nil)
			h.place(t, resetShape{files: map[string]int{storeName: 4}})
			elsewhere := filepath.Join(t.TempDir(), "another-name")
			linkOrSkip(t, h.f.storePath(), elsewhere)
			before, err := os.ReadFile(elsewhere)
			require.NoError(t, err)
			require.NoError(t, os.Chmod(h.f.storePath(), mode))
			t.Cleanup(func() { _ = os.Chmod(elsewhere, 0o600) })

			_, err = store.Reset(context.Background())

			require.NoError(t, err)
			assert.Empty(t, entryNames(t, h.f.dir))
			info, err := os.Stat(elsewhere)
			require.NoError(t, err)
			assert.Equal(t, mode, info.Mode().Perm(), "the mode of the file is the same at its other name")
			require.NoError(t, os.Chmod(elsewhere, 0o600))
			after, err := os.ReadFile(elsewhere)
			require.NoError(t, err)
			assert.Equal(t, before, after, "the bytes at the other name are not written through")
		})
	}
}

// armedCustody asks a function what to do when the store asks which kind of custody it is, which Reset does as its first act once it
// holds the directory's lock.
type armedCustody struct {
	keycustody.Custody
	onKind func()
}

func (c *armedCustody) Kind() keycustody.Kind {
	if c.onKind != nil {
		c.onKind()
	}
	return c.Custody.Kind()
}

// A directory that cannot be looked at once the lock is held is a reset that changed nothing, and it says so: the files are where they
// were, and a repeat, once the directory can be looked at, erases them.
func TestAResetThatCannotLookAtTheDirectoryAfterTakingItsLockSaysThatItDidNotBegin(t *testing.T) {
	probe := t.TempDir()
	require.NoError(t, os.Chmod(probe, 0o000))
	opened, probeErr := os.Open(probe)
	require.NoError(t, os.Chmod(probe, 0o700))
	if probeErr == nil {
		_ = opened.Close()
		t.Skip("this process opens a directory whatever its mode: root, or a user with the capability to bypass it")
	}
	f := newFixtureIn(t, flushModes()[0])
	f.put(firstPut())
	custody := &armedCustody{Custody: f.custody, onKind: nil}
	ctx := context.Background()
	store, err := open(ctx, f.root, custody, f.clock.Now, nil, f.options()...)
	require.NoError(t, err)
	require.Equal(t, Ready, store.State(), "precondition")
	custody.onKind = func() { require.NoError(t, os.Chmod(f.dir, 0o000)) }
	t.Cleanup(func() { _ = os.Chmod(f.dir, 0o700) })

	result, err := store.Reset(ctx)

	require.ErrorIs(t, err, ErrIO)
	assert.False(t, result.Begun)
	custody.onKind = nil
	require.NoError(t, os.Chmod(f.dir, 0o700))
	assert.Equal(t, []string{storeName}, fileNames(t, f.dir), "the store file is where it was")
	assert.Equal(t, []keycustody.KeyID{f.custody.keyIDs()[0]}, f.custody.keyIDs(), "the key is where it was")

	repeated, err := store.Reset(ctx)

	require.NoError(t, err)
	assert.True(t, repeated.Begun)
	assert.Equal(t, ResetKeyDeleted, repeated.Key)
	assert.Empty(t, fileNames(t, f.dir))
}

// A power loss that undoes the removal of every name, on a file system that cannot flush a directory, brings a file that has another
// name back as it was, and the other name holds those bytes in any case. It does not bring back a store that reads: the newer
// generation comes back as the zeros that it was overwritten with, and a whole old file beside a store file of zeros locks the store as
// damaged. The store never reads the generation that the reset was to remove, and the same call erases what came back.
func TestAnOldFileWithAnotherNameThatComesBackBesideTheOverwrittenStoreFileDoesNotMakeTheStoreRead(t *testing.T) {
	h := newResetHistory(t, flushModes()[1])
	store := h.f.open(nil)
	h.place(t, resetShape{files: map[string]int{storeName: 4, oldName: 2}})
	elsewhere := filepath.Join(t.TempDir(), "another-name")
	linkOrSkip(t, filepath.Join(h.f.dir, oldName), elsewhere)
	older, err := os.ReadFile(elsewhere)
	require.NoError(t, err)
	held := holdInodes(t, h.f.dir)
	original := h.f.custody.clone()

	_, err = store.Reset(context.Background())

	require.NoError(t, err)
	assert.Equal(t, older, held.bytes(t, oldName), "the file that has another name keeps its bytes, which its other name holds in any case")
	assert.True(t, onlyZeros(held.bytes(t, storeName)), "the newer generation was overwritten before it was removed")
	back := held.comeBack(t, h.f.dir)
	restarted, _ := openCopy(t, back, original, h.f.options()...)
	assert.Equal(t, LockedDamaged, restarted.State(), "the store does not read the older generation that came back")
	result, err := restarted.Reset(context.Background(), owedName, owedTempName)
	require.NoError(t, err)
	assert.True(t, result.Begun)
	assert.Equal(t, Empty, restarted.State())
}

// The record of a first write is taken away when a file that its owner cannot read is erased, whatever the record names: the key that it
// names may be the one that sealed that file, and a key that sealed an erased file must not seal the next store.
func TestTheRecordOfAFirstWriteIsTakenAwayWhenAFileThatItMayNameCannotBeRead(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	store := h.f.open(nil)
	require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(h.key), 0o600))
	require.NoError(t, os.Chmod(h.f.storePath(), 0o000))
	if opened, err := os.Open(h.f.storePath()); err == nil {
		_ = opened.Close()
		t.Skip("this process reads a file whatever its mode: root, or a user with the capability to bypass it")
	}

	requireErased(t, store, h.f.dir, "a record beside a store file that cannot be read")

	assert.Empty(t, recordedKey(t, h.f.dir), "the key that may have sealed the erased file is not the next store's")
	requireFirstRun(t, h, false)
}
