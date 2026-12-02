package credentialstore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// within runs fn on another goroutine and fails the test if it does not return in time: a handle that was
// left locked, or an open that waits for a writer, would never return. The time is a limit on a hang, not a
// measure of speed. Only the test's own goroutine may stop the test, so fn returns what it found and the
// caller asserts on it.
func within[T any](t *testing.T, what string, fn func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- fn() }()
	select {
	case result := <-done:
		return result
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
		var none T
		return none
	}
}

// getResult is what a Get found, for a goroutine that must not stop the test.
type getResult struct {
	secret string
	err    error
}

// panickingCustody is a custody whose Open panics once, when it is told to.
type panickingCustody struct {
	*fakeCustody
	panicNext atomic.Bool
}

func (p *panickingCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	if p.panicNext.CompareAndSwap(true, false) {
		panic("the custody panicked")
	}
	return p.fakeCustody.Open(ctx, scope)
}

func TestAPanicInTheCustodyLeavesNeitherTheHandleNorTheDirectoryLocked(t *testing.T) {
	f := populated(t)
	custody := &panickingCustody{fakeCustody: f.custody, panicNext: atomic.Bool{}}
	ctx := context.Background()
	store, err := Open(ctx, f.root, custody, f.clock.Now)
	require.NoError(t, err)
	// A file beside the store file makes the next operation settle before it does anything, which asks the custody.
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), []byte("a leftover"), 0o600))
	custody.panicNext.Store(true)

	require.Panics(t, func() { _, _ = store.Get(ctx, "one") })

	_ = within(t, "State of the handle that saw the panic", store.State)
	lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	other, err := Open(lockCtx, f.root, f.custody, f.clock.Now)
	require.NoError(t, err, "the lock of the directory was released: another handle can take it")
	assert.Equal(t, Ready, other.State())
	// The other handle settled the leftover that was there. A new one, which only the handle that saw the panic
	// will look at, shows that it settles too.
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, tempName), []byte("a fresh leftover"), 0o600))
	got := within(t, "a call on the handle that saw the panic", func() getResult {
		found, getErr := store.Get(ctx, "one")
		result := getResult{secret: digest(string(found.Secret())), err: getErr}
		found.Wipe()
		return result
	})
	require.NoError(t, got.err)
	assert.Equal(t, digest("secret-one"), got.secret)
	assert.Empty(t, strayNames(t, f.dir), "and the call settled what was left")
}

func TestALockFileThatIsALinkIsNotFollowedAndLocksTheStoreAsDamaged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symbolic link needs a privilege on Windows")
	}
	for name, target := range map[string]func(t *testing.T, dir string) string{
		"out of the directory": func(t *testing.T, _ string) string { return filepath.Join(t.TempDir(), "elsewhere") },
		"to a file in it":      func(_ *testing.T, dir string) string { return filepath.Join(dir, "somewhere") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			aimed := target(t, f.dir)
			lock := filepath.Join(f.dir, lockName)
			require.NoError(t, os.Remove(lock))
			require.NoError(t, os.Symlink(aimed, lock))

			store := f.reopen()

			assert.Equal(t, LockedDamaged, store.State(), "a link where the lock file is is not a lock file")
			_, err := os.Lstat(aimed)
			require.ErrorIs(t, err, os.ErrNotExist, "and nothing was made where it points")
			require.ErrorIs(t, store.Put(context.Background(), record("r1", "alpha", KindCredential, "x")), ErrLocked)
			_, err = os.Lstat(filepath.Join(f.dir, storeName))
			assert.ErrorIs(t, err, os.ErrNotExist, "no store file was made")
		})
	}
}

func TestAFlushThatFailedIsRetriedBeforeAnythingElseAndOnlyUntilItWorks(t *testing.T) {
	var flushes int
	failing := false
	f := newFixture(t)
	f.flush = func() (bool, error) {
		flushes++
		if failing {
			return false, errInjected
		}
		return true, nil
	}
	hook := &recorder{also: map[string]bool{stepInstallDirSync: true}}
	f.store = f.open(hook.fault)
	ctx := context.Background()

	require.ErrorIs(t, f.store.Put(ctx, record("r1", "alpha", KindCredential, "x")), ErrCommitIncomplete,
		"the file is in place, and the flush that makes its name durable failed")
	hook.also = nil

	failing, flushes = true, 0
	_, err := f.store.Get(ctx, "r1")
	require.ErrorIs(t, err, ErrIO, "the next operation flushes first, and when that fails it does nothing else")
	assert.Equal(t, 1, flushes)

	failing, flushes = false, 0
	requireSecret(t, f.store, "r1", "x")
	assert.Equal(t, 1, flushes, "it is tried again by the next, and works")

	requireSecret(t, f.store, "r1", "x")
	assert.Equal(t, 1, flushes, "and is not tried again once it has")
}

// A handle that is open when something else puts a file beside the store file notices at its next operation:
// the files that are not generations are removed, and a generation that cannot have been made by a write locks
// the store.
func TestALiveHandleSettlesWhatAppearsBesideTheStoreFile(t *testing.T) {
	ctx := context.Background()
	t.Run("junk in the old file's place", func(t *testing.T) {
		f := populated(t)
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), []byte("junk that was never a generation"), 0o600))

		requireSecret(t, f.store, "one", "secret-one")

		assert.Empty(t, strayNames(t, f.dir), "it is removed by the next operation, though the store file did not change")
	})
	t.Run("an old file that is newer than the store file", func(t *testing.T) {
		f := populated(t)
		older := f.storeBytes()
		f.put(record("three", "alpha", KindCredential, "secret-three"))
		require.NoError(t, os.Rename(f.storePath(), filepath.Join(f.dir, oldName)))
		require.NoError(t, os.WriteFile(f.storePath(), older, 0o600))
		before := snapshot(t, f.dir)

		_, err := f.store.Get(ctx, "one")

		require.ErrorIs(t, err, ErrLocked, "the generations are not in the order a write makes them")
		assert.Equal(t, LockedDamaged, f.store.State())
		assert.Equal(t, before, snapshot(t, f.dir), "and nothing was touched")
	})
}

// A context that is done ends the wait for the lock, though the lock is free: the retry timer and the context can
// expire together, and a wait that took the lock then would hand it to a caller that was told to stop.
func TestAWaitForTheLockWhoseContextIsDoneEndsWithTheContextEvenIfTheLockIsFree(t *testing.T) {
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "lock"), os.O_RDWR|os.O_CREATE, privateFileMode)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	done, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(t, waitForLock(done, file), context.Canceled)
	require.NoError(t, waitForLock(context.Background(), file), "and a wait whose context is not done takes it")
}
