package credentialstore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The repair of a lock name, what a reset leaves of a first write's record, and the end of a context while a file is overwritten.

// answerOf is what a goroutine answered, or a failed test: it does not wait for ever for a reset that should have ended.
func answerOf[T any](t *testing.T, answer <-chan T, what string) T {
	t.Helper()
	select {
	case got := <-answer:
		return got
	case <-time.After(30 * time.Second):
		require.FailNow(t, "nothing came of: "+what)
	}
	var none T
	return none
}

// shortScope says whether the case at index i of a matrix runs. Every case does, except under -short, where only the ones that are
// listed do, each the one case of its rule that the matrix is there to run; the matrix runs whole without -short.
func shortScope(i int, representatives ...int) bool {
	return !testing.Short() || slices.Contains(representatives, i)
}

// shortCases is the cases of a matrix that run: all of them, except under -short, where it is the ones at the indexes that are listed.
func shortCases[T any](cases []T, representatives ...int) []T {
	if !testing.Short() {
		return cases
	}
	picked := make([]T, 0, len(representatives))
	for _, i := range representatives {
		picked = append(picked, cases[i])
	}
	return picked
}

// A history costs four writes that each wait for the disk, and every test of the reset starts from one. Under -short a test is given a
// copy of the history that an earlier test wrote, as clone makes one: the store file of the fourth generation and the keys of the
// custody, in a directory and a custody of its own. Without -short every test writes its own.

// historyCopy is what a copy of a history needs of the history that it is made from: nothing of its directory, which goes with the test
// that wrote it, and none of its custody, which that test may change.
type historyCopy struct {
	bytes [][]byte
	held  []map[string]string
	key   keycustody.KeyID
	keys  map[keycustody.KeyID][]byte
	kind  keycustody.Kind
}

// writtenHistories are the histories that tests wrote under -short, by flush mode.
var writtenHistories = struct { //nolint:gochecknoglobals // the one place that the tests of a run share a history.
	sync.Mutex
	byMode map[string]*historyCopy
}{Mutex: sync.Mutex{}, byMode: map[string]*historyCopy{}}

// rememberHistory keeps what a copy of the history needs, for the tests that follow, under -short. It is called before the test that
// wrote the history has changed anything.
func rememberHistory(h *resetHistory, mode flushMode) {
	if !testing.Short() {
		return
	}
	h.f.custody.mu.Lock()
	keys := make(map[keycustody.KeyID][]byte, len(h.f.custody.keys))
	for scope, material := range h.f.custody.keys {
		keys[scope] = bytes.Clone(material)
	}
	kind := h.f.custody.kind
	h.f.custody.mu.Unlock()
	writtenHistories.Lock()
	defer writtenHistories.Unlock()
	if writtenHistories.byMode[mode.name] == nil {
		writtenHistories.byMode[mode.name] = &historyCopy{bytes: h.bytes, held: h.held, key: h.key, keys: keys, kind: kind}
	}
}

// copyOfHistory is a history made from the one that a test wrote before it under -short, or nil where there is none to copy.
func copyOfHistory(t *testing.T, mode flushMode) *resetHistory {
	t.Helper()
	if !testing.Short() {
		return nil
	}
	writtenHistories.Lock()
	from := writtenHistories.byMode[mode.name]
	writtenHistories.Unlock()
	if from == nil {
		return nil
	}
	f := newFixtureIn(t, mode)
	for scope, material := range from.keys {
		f.custody.keys[scope] = bytes.Clone(material)
	}
	f.custody.kind = from.kind
	require.NoError(t, os.WriteFile(f.storePath(), from.bytes[len(from.bytes)-1], 0o600))
	f.reopen()
	return &resetHistory{f: f, bytes: from.bytes, held: from.held, key: from.key}
}

// resetAnswer is what Reset answered.
type resetAnswer struct {
	result ResetResult
	err    error
}

// resetAsync makes the reset of a store in a goroutine of its own.
func resetAsync(ctx context.Context, store *Store) <-chan resetAnswer {
	done := make(chan resetAnswer, 1)
	go func() {
		result, err := store.Reset(ctx)
		done <- resetAnswer{result: result, err: err}
	}()
	return done
}

// blockLockName makes the lock name of a directory hold a directory, which is what a Store that cannot lock leaves for a reset to repair.
func blockLockName(t *testing.T, dir string) string {
	t.Helper()
	lock := filepath.Join(dir, lockName)
	require.NoError(t, os.Remove(lock))
	require.NoError(t, os.Mkdir(lock, 0o700))
	return lock
}

// flushParker is the flush of a directory that stops at the first flush made after it is armed, until it is released: a Store that
// takes it stands between the removal of a name and whatever it does next. It flushes as a directory that can be flushed does.
type flushParker struct {
	armed    atomic.Bool
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	released sync.Once
}

// newFlushParker is released when the test ends if it has not been before, so that a test that fails while it waits does not leave a
// goroutine holding the turn to repair a lock name.
func newFlushParker(t *testing.T) *flushParker {
	t.Helper()
	p := new(flushParker)
	p.entered, p.release = make(chan struct{}), make(chan struct{})
	t.Cleanup(p.unpark)
	return p
}

func (p *flushParker) flush() (bool, error) {
	if p.armed.Load() {
		p.once.Do(func() { close(p.entered) })
		<-p.release
	}
	return true, nil
}

func (p *flushParker) unpark() { p.released.Do(func() { close(p.release) }) }

// A reset that finds its lock name blocked waits for its turn to repair it while another reset repairs one, which may be of another
// directory, and gives up when its context ends: it has changed nothing, and says so.
func TestAResetThatWaitsForItsTurnToRepairALockNameGivesUpWhenItsContextEndsAndChangesNothing(t *testing.T) {
	ctx := context.Background()
	a := newFixtureIn(t, flushModes()[0])
	a.put(firstPut())
	blockLockName(t, a.dir)
	b := newFixtureIn(t, flushModes()[0])
	b.put(firstPut())
	lockOfB := blockLockName(t, b.dir)
	parker := newFlushParker(t)
	repairer, err := open(ctx, a.root, a.custody, a.clock.Now, nil, withFlush(parker.flush))
	require.NoError(t, err)
	waiter, err := open(ctx, b.root, b.custody, b.clock.Now, nil, b.options()...)
	require.NoError(t, err)
	require.Equal(t, LockedDamaged, waiter.State(), "precondition")
	before := snapshot(t, b.dir)
	parker.armed.Store(true)
	repaired := resetAsync(ctx, repairer)
	<-parker.entered // It has removed the blocked name and holds the turn to repair.
	waitingCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	waited := resetAsync(waitingCtx, waiter)
	waitsAtTheRepair(t)

	cancel()

	got := answerOf(t, waited, "the reset whose context ended while it waited for its turn")
	require.ErrorIs(t, got.err, context.Canceled)
	assert.False(t, got.result.Begun, "nothing was changed, and the answer says so")
	info, statErr := os.Lstat(lockOfB)
	require.NoError(t, statErr)
	assert.True(t, info.IsDir(), "the blocked name is as it was")
	assert.Equal(t, before, snapshot(t, b.dir))
	parker.unpark()
	require.NoError(t, answerOf(t, repaired, "the reset that holds the turn").err)
}

// A reset whose context has ended does not repair a lock name, whether it waited for its turn or the turn was free.
func TestAResetWhoseContextEndedBeforeItHadItsTurnToRepairALockNameChangesNothing(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(firstPut())
	lock := blockLockName(t, f.dir)
	store := f.reopen()
	require.Equal(t, LockedDamaged, store.State(), "precondition")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 32 { // A turn that is free and a context that has ended are both ready to be chosen, and either may be.
		unlock, repaired, err := store.lockForReset(ctx)

		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, unlock)
		assert.False(t, repaired, "nothing was changed")
		info, statErr := os.Lstat(lock)
		require.NoError(t, statErr)
		require.True(t, info.IsDir(), "the blocked name is as it was")
	}
}

// A reset that waits for the lock of its own directory, which another Store holds for as long as an operation of its own takes, does not
// hold the turn to repair a lock name meanwhile: a reset of another directory repairs its own, and is not kept waiting for that.
func TestAResetThatWaitsForTheLockOfItsOwnDirectoryDoesNotKeepAResetOfAnotherDirectoryFromRepairingItsLockName(t *testing.T) {
	ctx := context.Background()
	a := newFixtureIn(t, flushModes()[0])
	a.put(firstPut())
	blockLockName(t, a.dir)
	b := newFixtureIn(t, flushModes()[0])
	b.put(firstPut())
	lockOfB := blockLockName(t, b.dir)
	parker := newFlushParker(t)
	repairer, err := open(ctx, a.root, a.custody, a.clock.Now, nil, withFlush(parker.flush))
	require.NoError(t, err)
	holder, err := open(ctx, a.root, a.custody, a.clock.Now, nil, a.options()...)
	require.NoError(t, err)
	other, err := open(ctx, b.root, b.custody, b.clock.Now, nil, b.options()...)
	require.NoError(t, err)
	parker.armed.Store(true)
	repaired := resetAsync(ctx, repairer)
	<-parker.entered // It has removed the blocked name and holds the turn to repair.
	unlock, err := holder.lockDirectory(ctx)
	require.NoError(t, err, "another Store of the directory makes the new lock file, and holds its lock")
	t.Cleanup(unlock)
	parker.unpark()
	waitsInTheStore(t, "Reset") // The reset that repaired finds the lock taken and waits for it.

	got := answerOf(t, resetAsync(ctx, other), "a reset of another directory, while a reset waits for the lock of its own")

	require.NoError(t, got.err)
	assert.True(t, got.result.Begun)
	info, statErr := os.Lstat(lockOfB)
	require.NoError(t, statErr)
	assert.True(t, info.Mode().IsRegular(), "the other directory's lock name was repaired")
	assert.Empty(t, fileNames(t, b.dir))
	select {
	case answered := <-repaired:
		require.FailNow(t, "the reset of the first directory ended while another Store held its lock", "%v", answered.err)
	default:
	}
	unlock()
	require.NoError(t, answerOf(t, repaired, "the reset that waited for the lock").err)
	assert.Empty(t, fileNames(t, a.dir))
}

// The record of a first write names the key that sealed the files at the store's names, whatever is wrong with them: a file that is cut
// short after its header, or is over the size bound, was sealed by it all the same, and the next store must not be. A record that no
// file holds stays, whatever the files are.
func TestTheRecordOfAFirstWriteIsTakenAwayWhenTheHeaderOfAFileThatIsNotWholeNamesItsKey(t *testing.T) {
	cases := []struct {
		name  string
		place func(t *testing.T, h *resetHistory)
	}{
		{"a store file cut short", func(t *testing.T, h *resetHistory) {
			require.NoError(t, os.WriteFile(h.f.storePath(), h.bytes[3][:len(h.bytes[3])/2], 0o600))
		}},
		{"a store file cut right after the key id of its header", func(t *testing.T, h *resetHistory) {
			cut := bytes.Index(h.bytes[3], []byte(h.key)) + len(h.key)
			require.Less(t, cut, minFileBytes, "the cut is inside the header: the count of records is missing")
			require.NoError(t, os.WriteFile(h.f.storePath(), h.bytes[3][:cut], 0o600))
		}},
		{"an old file that is all but its last byte", func(t *testing.T, h *resetHistory) {
			require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, oldName), h.bytes[3][:len(h.bytes[3])-1], 0o600))
		}},
		{"a store file over the size bound", func(t *testing.T, h *resetHistory) {
			h.f.maxFile = len(h.bytes[3]) - 1
			require.NoError(t, os.WriteFile(h.f.storePath(), h.bytes[3], 0o600))
		}},
	}
	for i, c := range cases {
		if !shortScope(i, 0, 1) { // Under -short: a store file cut short, and one cut right after the key id; the others differ in how the file is not whole.
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			clearDirectory(t, h.f.dir)
			c.place(t, h)
			store := h.f.open(nil)
			require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(h.key), 0o600))

			requireErased(t, store, h.f.dir, "a record beside a file that is not whole")

			assert.Empty(t, recordedKey(t, h.f.dir), "the key that sealed the erased file is not the next store's")
			requireFirstRun(t, h, false)
		})
	}
	t.Run("a file that holds no key of the record", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		clearDirectory(t, h.f.dir)
		require.NoError(t, os.WriteFile(h.f.storePath(), []byte("this is not a credential store"), 0o600))
		store := h.f.open(nil)
		other := keycustody.NewKeyID()
		_, err := h.f.custody.Create(context.Background(), other)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(h.f.dir, lockName), []byte(other), 0o600))

		requireErased(t, store, h.f.dir, "a record that no file holds")

		assert.Equal(t, string(other), recordedKey(t, h.f.dir), "it is a first write in progress, and its key is the next first write's")
		assert.Contains(t, h.f.custody.keyIDs(), other)
	})
}

// endsAfter is a context whose Err answers nil to the first checks that are made of it, and that it has ended after them: it ends at a
// point of the code that is asked about, with no clock.
type endsAfter struct {
	context.Context
	checks int
}

func (c *endsAfter) Err() error {
	if c.checks == 0 {
		return context.Canceled
	}
	c.checks--
	return nil
}

// A context that ends while a file is being overwritten stops the overwrite between two chunks: what was written stays written, and
// nothing after it is touched.
func TestTheOverwriteOfAFileStopsBetweenTwoChunksWhenTheContextEnds(t *testing.T) {
	data := bytes.Repeat([]byte{0xab}, 3*zeroChunkBytes+7)
	for checks := range 5 {
		file, err := os.Create(filepath.Join(t.TempDir(), "overwritten"))
		require.NoError(t, err)
		_, err = file.Write(data)
		require.NoError(t, err)

		err = zeroAll(&endsAfter{Context: context.Background(), checks: checks}, file)

		got, readErr := os.ReadFile(file.Name())
		require.NoError(t, readErr)
		require.NoError(t, file.Close())
		require.Len(t, got, len(data), "the file keeps its length")
		if checks == 4 { // One check for each of the four chunks: the context lasts as long as the overwrite.
			require.NoError(t, err)
			assert.True(t, onlyZeros(got), "all of the file was overwritten")
			continue
		}
		require.ErrorIs(t, err, context.Canceled, "%d chunks", checks)
		written := checks * zeroChunkBytes
		assert.True(t, onlyZeros(got[:written]), "the chunks that were written stay written: %d", checks)
		assert.Equal(t, data[written:], got[written:], "nothing after them was touched: %d", checks)
	}
}

// A reset whose context ends as the overwrite of a file begins writes nothing of it, answers the context's error, and the same call
// made again finishes.
func TestAResetWhoseContextEndsAsAnOverwriteBeginsWritesNothingAndTheRepeatFinishes(t *testing.T) {
	h := newResetHistory(t, flushModes()[0])
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := h.f.open((&recorder{hook: func(step string) {
		if step == stepResetOld {
			cancel()
		}
	}}).fault)
	long := strings.Repeat("\xab", 3*zeroChunkBytes+1)
	h.place(t, resetShape{junk: map[string]string{oldName: long}})

	result, err := store.Reset(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, result.Begun, "the reset had begun: a name may have changed")
	left, readErr := os.ReadFile(filepath.Join(h.f.dir, oldName))
	require.NoError(t, readErr, "the file was not removed")
	assert.Equal(t, long, string(left), "and not a byte of it was overwritten once the context had ended")
	requireErased(t, store, h.f.dir, "the repeat")
}

// A panic while the turn to repair a lock name is held gives the turn back: a turn that stayed taken would keep every later repair of the
// process waiting for ever.
func TestAPanicWhileTheTurnToRepairALockNameIsHeldGivesTheTurnBack(t *testing.T) {
	f := newFixtureIn(t, flushModes()[0])
	f.put(firstPut())
	blockLockName(t, f.dir)
	store, err := open(context.Background(), f.root, f.custody, f.clock.Now, func(step string) error {
		if step == stepResetUnlink {
			panic("a fault that panics inside the turn")
		}
		return nil
	}, f.options()...)
	require.NoError(t, err)

	require.Panics(t, func() { _, _ = store.Reset(context.Background()) })

	select {
	case repairing <- struct{}{}:
		giveRepairTurn()
	default:
		require.FailNow(t, "the turn to repair a lock name is still taken after the panic")
	}
}

// A store file that is not whole (cut short, over the size bound) and whose header names a key of the custody's kind was sealed by that
// key all the same: the key is not deleted, because nothing authenticates the id, and the answer says that it may be left, as it does for
// a file that its owner cannot read. A header that is cut before the id is whole names no key.
func TestAStoreFileThatIsNotWholeButWhoseHeaderNamesAKeyAnswersThatAKeyMayBeLeft(t *testing.T) {
	cutAfterTheID := func(h *resetHistory) int { return bytes.Index(h.bytes[3], []byte(h.key)) + len(h.key) }
	cases := []struct {
		name string
		make func(h *resetHistory) []byte
		over bool
		want ResetKey
	}{
		{"cut right after the key id", func(h *resetHistory) []byte { return h.bytes[3][:cutAfterTheID(h)] }, false, ResetKeyKept},
		{"cut half way through its records", func(h *resetHistory) []byte { return h.bytes[3][:len(h.bytes[3])/2] }, false, ResetKeyKept},
		{"over the size bound", func(h *resetHistory) []byte { return h.bytes[3] }, true, ResetKeyKept},
		{"cut before the key id is whole", func(h *resetHistory) []byte { return h.bytes[3][:cutAfterTheID(h)-1] }, false, ResetKeyNone},
		{"a header that is not one", func(*resetHistory) []byte { return []byte("this is not a credential store, and holds no key") }, false, ResetKeyNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newResetHistory(t, flushModes()[0])
			if c.over {
				h.f.maxFile = len(h.bytes[3]) - 1
			}
			store := h.f.open(nil)
			clearDirectory(t, h.f.dir)
			require.NoError(t, os.WriteFile(h.f.storePath(), c.make(h), 0o600))

			result, err := store.Reset(context.Background())

			require.NoError(t, err)
			assert.Equal(t, c.want, result.Key)
			assert.Contains(t, h.f.custody.keyIDs(), h.key, "a key that no whole file names is not deleted")
			assert.Empty(t, fileNames(t, h.f.dir))
		})
	}
	t.Run("a custody that keeps its keys elsewhere", func(t *testing.T) {
		roots := newSharedRoots(t)
		store := roots.a.open(nil)
		data := roots.a.storeBytes()
		key := roots.a.image().header.keyID
		require.NoError(t, os.WriteFile(roots.a.storePath(), data[:bytes.Index(data, []byte(key))+len(key)], 0o600))

		result, err := store.Reset(context.Background())

		require.NoError(t, err)
		assert.Equal(t, ResetKeyShared, result.Key)
		_, _, deleted := roots.custody.counts()
		assert.Zero(t, deleted, "the custody was not asked to delete a key")
		roots.requireTheOtherStoreStillOpens(t, "after the reset of the first")
	})
}
