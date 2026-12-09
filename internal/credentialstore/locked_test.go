package credentialstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

const productionKind keycustody.Kind = "macos-keychain"

// populated is a fixture whose store holds two records.
func populated(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.put(record("one", "alpha", KindCredential, "secret-one"), record("two", "beta", KindBinding, "secret-two"))
	return f
}

// lockedOperations is every operation of a store, each on something that exists.
func lockedOperations(store *Store) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"Get":        func() error { _, err := store.Get(ctx, "one"); return err },
		"List":       func() error { _, err := store.List(ctx, "", ""); return err },
		"Put":        func() error { return store.Put(ctx, record("new", "alpha", KindCredential, "new-secret")) },
		"Delete":     func() error { return store.Delete(ctx, "one") },
		"EraseOwner": func() error { return store.EraseOwner(ctx, "alpha") },
		"Reown":      func() error { _, err := store.Reown(ctx); return err },
	}
}

// requireLocked checks what a locked store must be: in the state, answering every operation with
// an error that names the cause, and changing nothing: not one byte of the directory, and not a
// key of the custody.
func requireLocked(t *testing.T, f *fixture, store *Store, want State, cause error) {
	t.Helper()
	require.Equal(t, want, store.State())
	before := snapshot(t, f.dir)
	keysBefore := f.custody.keyIDs()
	opened, created, deleted := f.custody.counts()

	for name, operate := range lockedOperations(store) {
		err := operate()
		require.ErrorIs(t, err, ErrLocked, name)
		require.ErrorIs(t, err, cause, name)
	}

	assert.Equal(t, before, snapshot(t, f.dir), "a locked store changes nothing on disk")
	assert.Equal(t, keysBefore, f.custody.keyIDs(), "and nothing in the custody")
	openedAfter, createdAfter, deletedAfter := f.custody.counts()
	assert.Equal(t, opened, openedAfter, "it does not ask the custody again")
	assert.Equal(t, created, createdAfter, "no key was made")
	assert.Equal(t, deleted, deletedAfter, "and none deleted")
	assert.Equal(t, want, store.State(), "it stays locked")
}

func TestLockedNoCustodyWhenTheCustodyIsUnavailable(t *testing.T) {
	t.Run("the unavailable custody", func(t *testing.T) {
		f := populated(t)
		store, err := Open(context.Background(), f.root, keycustody.Unavailable{}, f.clock.Now)
		require.NoError(t, err)

		requireLocked(t, f, store, LockedNoCustody, ErrNoCustody)
	})
	t.Run("a custody of the file's kind that cannot be reached", func(t *testing.T) {
		f := populated(t)
		f.custody.set(keycustody.ErrUnavailable, nil, nil)

		requireLocked(t, f, f.open(nil), LockedNoCustody, ErrNoCustody)
	})
	t.Run("a custody that fails with an error that is none of its own", func(t *testing.T) {
		f := populated(t)
		f.custody.set(errors.New("something else"), nil, nil)

		requireLocked(t, f, f.open(nil), LockedNoCustody, ErrNoCustody)
	})
}

func TestLockedCustodyLockedStaysLockedUntilOpenedAgainWithTheCauseGone(t *testing.T) {
	f := populated(t)
	f.custody.set(keycustody.ErrLocked, nil, nil)
	locked := f.open(nil)

	requireLocked(t, f, locked, LockedCustodyLocked, ErrCustodyLocked)

	f.custody.set(nil, nil, nil) // The user unlocks the custody.
	requireLocked(t, f, locked, LockedCustodyLocked, ErrCustodyLocked)
	unlocked := f.open(nil)
	assert.Equal(t, Ready, unlocked.State(), "Open again, with the cause gone, unlocks")
	requireSecret(t, unlocked, "one", "secret-one")
}

func TestLockedKeyMissingNeverMakesAReplacementKey(t *testing.T) {
	f := populated(t)
	keyID := f.image().header.keyID
	original := f.custody.material(keyID)
	require.NoError(t, f.custody.Delete(context.Background(), keyID))
	require.Empty(t, f.custody.keyIDs(), "the key is gone")

	locked := f.open(nil)

	requireLocked(t, f, locked, LockedKeyMissing, ErrKeyMissing)
	assert.Empty(t, f.custody.keyIDs(), "no replacement key exists, after every operation was tried")
	_, created, _ := f.custody.counts()
	assert.Equal(t, 1, created, "the only key ever made is the original")

	f.custody.keys[keyID] = original // The key comes back.
	assert.Equal(t, Ready, f.open(nil).State())
}

func TestLockedKindMismatchWhenTheFileWasKeyedByAnotherKindOfCustody(t *testing.T) {
	cases := map[string]struct{ writtenBy, openedBy keycustody.Kind }{
		"a development store, opened by a production custody": {keycustody.KindDevelopmentFile, productionKind},
		"a production store, opened by a development custody": {productionKind, keycustody.KindDevelopmentFile},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.custody.kind = c.writtenBy
			f.reopen()
			f.put(record("one", "alpha", KindCredential, "secret-one"), record("two", "beta", KindBinding, "secret-two"))
			foreign := newFakeCustody(c.openedBy)
			foreign.keys = f.custody.keys // It even has the key: the kind alone refuses.
			store, err := Open(context.Background(), f.root, foreign, f.clock.Now)
			require.NoError(t, err)

			assert.Equal(t, LockedKindMismatch, store.State())
			for operation, operate := range lockedOperations(store) {
				err = operate()
				require.ErrorIs(t, err, ErrKindMismatch, operation)
				require.ErrorIs(t, err, ErrLocked, operation)
			}
			opened, created, deleted := foreign.counts()
			assert.Zero(t, opened+created+deleted, "a custody of another kind is never asked for the key")
		})
	}
}

func TestLockedUnsupportedVersionWhateverFollowsTheVersion(t *testing.T) {
	for _, version := range []uint16{0, laterVersion, laterVersion + 1, 0x0100, 0xffff} {
		f := populated(t)
		data := f.storeBytes()
		binary.BigEndian.PutUint16(data[len(fileMagic):], version)
		require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))

		requireLocked(t, f, f.reopen(), LockedUnsupportedVersion, ErrUnsupportedVersion)
	}
	f := populated(t)
	future := binary.BigEndian.AppendUint16([]byte(fileMagic), laterVersion)
	future = append(future, 'a', 'n', 'y', 't', 'h', 'i', 'n', 'g')
	future = append(future, make([]byte, minFileBytes)...)
	require.NoError(t, os.WriteFile(f.storePath(), future, 0o600))
	requireLocked(t, f, f.reopen(), LockedUnsupportedVersion, ErrUnsupportedVersion)
}

func TestLockedDamagedForAFileThatIsMalformedOrFailsAuthentication(t *testing.T) {
	flip := func(at func(int) int) func([]byte) []byte {
		return func(valid []byte) []byte {
			changed := append([]byte(nil), valid...)
			changed[at(len(valid))] ^= 0x01
			return changed
		}
	}
	cases := map[string]func(valid []byte) []byte{
		"an empty file":              func([]byte) []byte { return []byte{} },
		"garbage":                    func([]byte) []byte { return []byte("this is not a credential store") },
		"the magic only":             func([]byte) []byte { return []byte(fileMagic) },
		"a bit flipped in the magic": flip(func(int) int { return 0 }),
		"a bit flipped in the tag":   flip(func(n int) int { return n - 1 }),
		"a bit flipped in the body":  flip(func(n int) int { return n / 2 }),
		"half the file":              func(valid []byte) []byte { return valid[:len(valid)/2] },
		"the file without its tag":   func(valid []byte) []byte { return valid[:len(valid)-fileTagSize] },
		"a byte too many":            func(valid []byte) []byte { return append(append([]byte(nil), valid...), 0) },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			f := populated(t)
			damaged := damage(f.storeBytes())
			require.NoError(t, os.WriteFile(f.storePath(), damaged, 0o600))

			requireLocked(t, f, f.reopen(), LockedDamaged, ErrDamaged)

			after, err := os.ReadFile(f.storePath())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(damaged, after), "the file is not truncated, repaired or replaced")
			assert.Equal(t, []string{storeName}, fileNames(t, f.dir), "and nothing is made beside it")
		})
	}
}

func TestLockedDamagedForAStoreFileThatIsNotAPrivateRegularFile(t *testing.T) {
	t.Run("a directory", func(t *testing.T) {
		f := newFixture(t)
		require.NoError(t, os.Mkdir(f.storePath(), 0o700))

		requireLocked(t, f, f.reopen(), LockedDamaged, ErrDamaged)

		info, err := os.Stat(f.storePath())
		require.NoError(t, err)
		assert.True(t, info.IsDir(), "it is left as it is")
	})
	t.Run("a file with group and other permissions", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows files have no permission bits")
		}
		f := populated(t)
		require.NoError(t, os.Chmod(f.storePath(), 0o644))

		requireLocked(t, f, f.reopen(), LockedDamaged, ErrDamaged)

		require.NoError(t, os.Chmod(f.storePath(), 0o600))
		assert.Equal(t, Ready, f.reopen().State(), "and it opens once it is private again")
	})
	t.Run("a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creating a symbolic link needs a privilege on Windows")
		}
		f := populated(t)
		original := f.storeBytes()
		require.NoError(t, os.Remove(f.storePath()))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "elsewhere"), original, 0o600))
		require.NoError(t, os.Symlink("elsewhere", f.storePath()))

		requireLocked(t, f, f.reopen(), LockedDamaged, ErrDamaged)
	})
	t.Run("a link that leaves the directory is not followed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creating a symbolic link needs a privilege on Windows")
		}
		f := populated(t)
		original := f.storeBytes()
		outside := filepath.Join(t.TempDir(), "outside")
		require.NoError(t, os.WriteFile(outside, original, 0o600))
		require.NoError(t, os.Remove(f.storePath()))
		require.NoError(t, os.Symlink(outside, f.storePath()))
		before := snapshot(t, f.dir)

		requireLocked(t, f, f.reopen(), LockedDamaged, ErrDamaged)

		assert.Equal(t, before, snapshot(t, f.dir), "nothing changed")
		target, err := os.ReadFile(outside)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(original, target), "and what the link points at is as it was")
	})
}

func TestACustodyThatReportsADamagedKeyLocksTheStoreAsDamaged(t *testing.T) {
	f := populated(t)
	f.custody.set(keycustody.ErrDamaged, nil, nil)

	requireLocked(t, f, f.open(nil), LockedDamaged, ErrDamaged)
}

func TestADamagedStoreIsNeverRepairedOrReplaced(t *testing.T) {
	f := populated(t)
	data := f.storeBytes()
	data[len(data)/2] ^= 0xff
	require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
	keyIDs := f.custody.keyIDs()
	locked := f.reopen()
	require.Equal(t, LockedDamaged, locked.State())

	for range 3 {
		require.ErrorIs(t, locked.Put(context.Background(), record("x", "alpha", KindCredential, "x")), ErrDamaged)
		require.ErrorIs(t, locked.EraseOwner(context.Background(), "alpha"), ErrDamaged)
	}
	reopened := f.reopen()

	assert.Equal(t, LockedDamaged, reopened.State())
	after, err := os.ReadFile(f.storePath())
	require.NoError(t, err)
	assert.Equal(t, data, after, "the damaged file is as it was")
	assert.Equal(t, keyIDs, f.custody.keyIDs(), "and its key was not replaced")
}

func TestAReadyStoreWhoseCustodyFailsLaterAnswersTheFailureAndMakesNoKey(t *testing.T) {
	f := populated(t)
	before := snapshot(t, f.dir)
	_, created, _ := f.custody.counts()

	for name, c := range map[string]struct{ failure, cause error }{
		"locked":      {keycustody.ErrLocked, ErrCustodyLocked},
		"key missing": {keycustody.ErrNoKey, ErrKeyMissing},
		"unavailable": {keycustody.ErrUnavailable, ErrNoCustody},
		"damaged":     {keycustody.ErrDamaged, ErrDamaged},
	} {
		f.custody.set(c.failure, nil, nil)
		for operation, operate := range lockedOperations(f.store) {
			err := operate()
			require.ErrorIs(t, err, c.cause, name+" "+operation)
			require.ErrorIs(t, err, ErrLocked, name+" "+operation)
		}
	}

	assert.Equal(t, before, snapshot(t, f.dir), "nothing changed on disk")
	_, createdAfter, _ := f.custody.counts()
	assert.Equal(t, created, createdAfter, "and no key was made")
	assert.Equal(t, Ready, f.store.State(), "the store is fine: its custody was not")
	f.custody.set(nil, nil, nil)
	// It works again when the custody does, without opening it again.
	requireSecret(t, f.store, "one", "secret-one")
}

func TestEveryLockedStateHasItsOwnCause(t *testing.T) {
	for _, c := range []struct {
		state State
		cause error
	}{
		{LockedNoCustody, ErrNoCustody},
		{LockedCustodyLocked, ErrCustodyLocked},
		{LockedKeyMissing, ErrKeyMissing},
		{LockedKindMismatch, ErrKindMismatch},
		{LockedDamaged, ErrDamaged},
		{LockedUnsupportedVersion, ErrUnsupportedVersion},
	} {
		err := c.state.lockError()
		require.ErrorIs(t, err, ErrLocked, c.state)
		require.ErrorIs(t, err, c.cause, c.state)
		assert.Equal(t, c.cause.Error(), err.Error(), "an error says what its cause says")
		for _, other := range []error{ErrNoCustody, ErrCustodyLocked, ErrKeyMissing, ErrKindMismatch, ErrDamaged, ErrUnsupportedVersion} {
			if !errors.Is(c.cause, other) {
				require.NotErrorIs(t, err, other, "and no other cause")
			}
		}
	}
	require.NoError(t, Empty.lockError())
	require.NoError(t, Ready.lockError())
}
