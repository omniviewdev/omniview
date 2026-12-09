//go:build unix

package credentialstore

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// plantFIFO makes a FIFO at the path, and, when the test ends, opens it for writing so that an open that is
// stuck waiting for a writer is let go.
func plantFIFO(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	t.Cleanup(func() {
		if release, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			_ = release.Close()
		}
	})
}

func TestAFIFOWhereTheStoreKeepsAFileIsNeverOpenedAndLocksTheStoreAsDamaged(t *testing.T) {
	for _, name := range []string{storeName, lockName, tempName, oldName} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := filepath.Join(f.dir, name)
			plantFIFO(t, path)

			type opened struct {
				store *Store
				err   error
			}
			got := within(t, "Open with a FIFO at "+name, func() opened {
				s, err := open(context.Background(), f.root, f.custody, f.clock.Now, nil)
				return opened{store: s, err: err}
			})
			require.NoError(t, got.err)
			store := got.store

			assert.Equal(t, LockedDamaged, store.State())
			info, err := os.Lstat(path)
			require.NoError(t, err)
			assert.NotZero(t, info.Mode()&os.ModeNamedPipe, "it is left as it is")
			err = within(t, "a call on the locked store", func() error {
				return store.Put(context.Background(), record("r1", "alpha", KindCredential, "x"))
			})
			require.ErrorIs(t, err, ErrLocked)
		})
	}
}

func TestAFIFOThatTakesThePlaceOfAFileOfAStoreThatIsOpenLocksItWithoutWaiting(t *testing.T) {
	for _, name := range []string{storeName, lockName} {
		t.Run(name, func(t *testing.T) {
			f := populated(t)
			plantFIFO(t, filepath.Join(f.dir, name))

			err := within(t, "an operation with a FIFO at "+name, func() error {
				_, getErr := f.store.Get(context.Background(), "one")
				return getErr
			})
			require.ErrorIs(t, err, ErrLocked)
			assert.Equal(t, LockedDamaged, f.store.State())
		})
	}
}

func blocksOf(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	stat, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	return stat.Blocks
}

// A leftover is overwritten with zeros before it is removed, and the work of that is bounded by what the format
// allows: a file larger than any the format makes is removed without being written. A file of another version is
// not a leftover to be removed, whatever its size.
func TestALeftoverLargerThanAnyFileTheFormatAllowsIsRemovedWithoutBeingOverwritten(t *testing.T) {
	for _, name := range []string{tempName, oldName} {
		t.Run(name, func(t *testing.T) {
			f := populated(t)
			path := filepath.Join(f.dir, name)
			file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
			require.NoError(t, err)
			require.NoError(t, file.Truncate(int64(maxFileBytes)+1))
			require.NoError(t, file.Close())
			if blocksOf(t, path) != 0 {
				t.Skip("this file system does not make sparse files")
			}
			blocksAtRemoval := int64(-1)
			hook := &recorder{hook: func(step string) {
				if step == stepRemoveTemp || step == stepRemoveOld {
					blocksAtRemoval = blocksOf(t, path)
				}
			}}

			f.store = f.open(hook.fault)

			assert.Equal(t, Ready, f.store.State())
			_, err = os.Stat(path)
			require.ErrorIs(t, err, os.ErrNotExist, "it is removed")
			assert.Zero(t, blocksAtRemoval, "and no block of it was written before it was")
		})
	}
	t.Run("a file of another version is not removed", func(t *testing.T) {
		f := populated(t)
		path := filepath.Join(f.dir, oldName)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = file.WriteAt(binary.BigEndian.AppendUint16([]byte(fileMagic), laterVersion), 0)
		require.NoError(t, err)
		require.NoError(t, file.Truncate(int64(maxFileBytes)+1))
		require.NoError(t, file.Close())

		store := f.reopen()

		assert.Equal(t, LockedUnsupportedVersion, store.State(), "a build that does not know a format does not judge it")
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, int64(maxFileBytes)+1, info.Size(), "and does not remove it")
	})
}

// allocatedBy is the bytes that the process allocated while fn ran. The tests that use it read a file that is far larger than
// the bound of the store, so that a read that is not capped allocates what the file is, and a capped one allocates kilobytes.
func allocatedBy(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A file is read for as many bytes as the bound of the store allows, and one byte more, before it is authenticated: a file
// that is much larger is not read to its end, at Open or when a change checks the file that is in place.
func TestAFileMuchLargerThanTheBoundIsNeverReadToItsEnd(t *testing.T) {
	const huge, allowed = 8 << 20, 1 << 20
	sparse := func(t *testing.T, path string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		require.NoError(t, file.Truncate(huge))
		require.NoError(t, file.Close())
		if blocksOf(t, path) > 64 { // 512-byte blocks: the few of the file that was there, and not the 16384 of a file that is written
			t.Skip("this file system does not make sparse files")
		}
	}
	t.Run("at Open", func(t *testing.T) {
		f := newFixture(t)
		f.maxFile = testMaxFile
		sparse(t, f.storePath())

		var store *Store
		bytes := allocatedBy(func() { store = f.reopen() })

		assert.Equal(t, LockedDamaged, store.State())
		assert.Less(t, bytes, uint64(allowed), "the file was not read to its end")
		opened, created, deleted := f.custody.counts()
		assert.Zero(t, opened+created+deleted, "and no key was asked for")
	})
	t.Run("before a change is written over it", func(t *testing.T) {
		f, tail := fullStore(t)
		sparse(t, f.storePath())
		_, created, deleted := f.custody.counts()

		var err error
		bytes := allocatedBy(func() { err = f.store.Put(context.Background(), tail) })

		require.ErrorIs(t, err, ErrLocked)
		assert.Less(t, bytes, uint64(allowed), "the file was not read to its end")
		_, nowCreated, nowDeleted := f.custody.counts()
		assert.Equal(t, []int{created, deleted}, []int{nowCreated, nowDeleted})
	})
}
