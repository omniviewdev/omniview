//go:build unix

package credentialstore

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// requireUnreadable takes every permission from the file, and skips the test where this process reads it all the same.
func requireUnreadable(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.Chmod(path, 0o000))
	if opened, err := os.Open(path); err == nil {
		_ = opened.Close()
		t.Skip("this process reads a file whatever its mode: root, or a user with the capability to bypass it")
	}
}

// A store file that its owner cannot read may have named a key that the reset did not look for, and that key may be left in the
// custody: the answer is never that no key was left. Where the custody keeps its keys elsewhere it says that none was deleted, as it
// does for any file; where there is no custody there is nothing to leave a key in.
func TestAResetOfAStoreFileThatItsOwnerCannotReadNeverAnswersThatNoKeyWasLeft(t *testing.T) {
	t.Run("a custody that keeps its keys under the root", func(t *testing.T) {
		h := newResetHistory(t, flushModes()[0])
		store := h.f.open(nil)
		h.place(t, resetShape{files: map[string]int{storeName: 4}})
		requireUnreadable(t, h.f.storePath())

		result, err := store.Reset(context.Background(), owedName)

		require.NoError(t, err)
		assert.Equal(t, ResetKeyKept, result.Key)
		assert.Contains(t, h.f.custody.keyIDs(), h.key, "the key is where it was, and the answer says that it may be")
		assert.Empty(t, fileNames(t, h.f.dir))
		requireFirstRun(t, h, false)
	})
	t.Run("a custody that keeps its keys elsewhere", func(t *testing.T) {
		roots := newSharedRoots(t)
		store := roots.a.open(nil)
		requireUnreadable(t, roots.a.storePath())

		result, err := store.Reset(context.Background())

		require.NoError(t, err)
		assert.Equal(t, ResetKeyShared, result.Key)
		_, _, deleted := roots.custody.counts()
		assert.Zero(t, deleted, "the custody was not asked to delete a key")
		assert.Empty(t, fileNames(t, roots.a.dir))
		roots.requireTheOtherStoreStillOpens(t, "after the reset of the first")
	})
	t.Run("no custody at all", func(t *testing.T) {
		if testing.Short() {
			t.Skip("the answer when there is no custody is the one that a readable file gets: the other two cases are the ones under -short")
		}
		h := newResetHistory(t, flushModes()[0])
		h.place(t, resetShape{files: map[string]int{storeName: 4}})
		requireUnreadable(t, h.f.storePath())
		store, err := Open(context.Background(), h.f.root, keycustody.Unavailable{}, h.f.clock.Now)
		require.NoError(t, err)

		result, err := store.Reset(context.Background())

		require.NoError(t, err)
		assert.Equal(t, ResetKeyNone, result.Key, "there is no custody to leave a key in")
		assert.Empty(t, fileNames(t, h.f.dir))
	})
}
