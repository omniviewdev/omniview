package keycustody

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The contract of a custody, as the store relies on it: what Create, Open and Delete do for a scope that has a key and for one that
// has none, which the store reads off the errors. A custody of any kind meets it, and so does every one that is to come.
func testCustodyContract(t *testing.T, newCustody func(t *testing.T) Custody) {
	t.Helper()
	ctx := context.Background()

	t.Run("Create makes a key of the right size that Open returns", func(t *testing.T) {
		custody := newCustody(t)
		scope := NewKeyID()

		created, err := custody.Create(ctx, scope)
		require.NoError(t, err)
		defer created.Destroy()

		opened, err := custody.Open(ctx, scope)
		require.NoError(t, err)
		defer opened.Destroy()
		require.Len(t, copyOf(t, created), KeySize)
		assert.False(t, allZero(copyOf(t, created)), "a key is never zeros")
		assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)), "Open returns the key that Create made")
	})

	t.Run("a scope has a key of its own", func(t *testing.T) {
		custody := newCustody(t)

		a, err := custody.Create(ctx, NewKeyID())
		require.NoError(t, err)
		b, err := custody.Create(ctx, NewKeyID())
		require.NoError(t, err)

		assert.False(t, bytes.Equal(copyOf(t, a), copyOf(t, b)))
	})

	t.Run("Create never overwrites a key", func(t *testing.T) {
		custody := newCustody(t)
		scope := NewKeyID()
		first, err := custody.Create(ctx, scope)
		require.NoError(t, err)

		second, err := custody.Create(ctx, scope)

		require.ErrorIs(t, err, ErrKeyExists)
		require.ErrorIs(t, second.With(func([]byte) error { return nil }), ErrDestroyed, "no key comes back")
		opened, err := custody.Open(ctx, scope)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(copyOf(t, first), copyOf(t, opened)), "the key is the first one")
	})

	t.Run("concurrent Creates of a scope make one key", func(t *testing.T) {
		custody := newCustody(t)
		scope := NewKeyID()
		const callers = 8
		results := make([]error, callers)
		keys := make([]Key, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				keys[i], results[i] = custody.Create(ctx, scope)
			}()
		}
		wg.Wait()

		winners := 0
		var winner Key
		for i, err := range results {
			if err == nil {
				winners++
				winner = keys[i]
				continue
			}
			require.ErrorIs(t, err, ErrKeyExists)
		}
		require.Equal(t, 1, winners)
		opened, err := custody.Open(ctx, scope)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(copyOf(t, winner), copyOf(t, opened)))
	})

	t.Run("Open of a scope with no key is ErrNoKey and gives no key", func(t *testing.T) {
		custody := newCustody(t)

		key, err := custody.Open(ctx, NewKeyID())

		require.ErrorIs(t, err, ErrNoKey)
		require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
	})

	t.Run("Delete forgets the key, is not an error for a scope with none, and frees the scope", func(t *testing.T) {
		custody := newCustody(t)
		scope := NewKeyID()
		require.NoError(t, custody.Delete(ctx, scope), "a scope with no key")
		first, err := custody.Create(ctx, scope)
		require.NoError(t, err)

		require.NoError(t, custody.Delete(ctx, scope))
		require.NoError(t, custody.Delete(ctx, scope), "again")
		_, err = custody.Open(ctx, scope)
		require.ErrorIs(t, err, ErrNoKey)
		second, err := custody.Create(ctx, scope)

		require.NoError(t, err, "the scope is free again")
		assert.False(t, bytes.Equal(copyOf(t, first), copyOf(t, second)), "and gets a new key")
	})

	t.Run("a scope that is not a KeyID and a context that is done are refused", func(t *testing.T) {
		custody := newCustody(t)
		done, cancel := context.WithCancel(ctx)
		cancel()

		_, err := custody.Open(ctx, "not a key id")
		require.ErrorIs(t, err, ErrInvalidKeyID)
		_, err = custody.Create(ctx, "not a key id")
		require.ErrorIs(t, err, ErrInvalidKeyID)
		require.ErrorIs(t, custody.Delete(ctx, "not a key id"), ErrInvalidKeyID)
		_, err = custody.Open(done, NewKeyID())
		require.ErrorIs(t, err, context.Canceled)
		_, err = custody.Create(done, NewKeyID())
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, custody.Delete(done, NewKeyID()), context.Canceled)
	})

	t.Run("an error names neither the scope nor a key", func(t *testing.T) {
		custody := newCustody(t)
		scope := NewKeyID()
		_, err := custody.Open(ctx, scope)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), string(scope))
		_, err = custody.Create(ctx, "not a key id")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "not a key id")
	})
}

func TestTheKeychainCustodyMeetsTheContractOfACustody(t *testing.T) {
	testCustodyContract(t, func(t *testing.T) Custody {
		custody, _ := newTestKeychain(t)
		return custody
	})
}

func TestTheDevelopmentCustodyMeetsTheSameContract(t *testing.T) {
	testCustodyContract(t, func(t *testing.T) Custody { return newDevelopment(t).custody })
}

func TestForProductionIsTheKeystoreOfThePlatformAndNothingElse(t *testing.T) {
	custody := ForProduction(newProductionMarker(t, "stable"))

	assert.Equal(t, platformCustodyKind, custody.Kind())
	assert.Equal(t, KindUnavailable, ForProduction(ProductionMarker{}).Kind(), "the zero marker names no instance: it gets no keystore")
	assert.NotEqual(t, KindDevelopmentFile, custody.Kind(), "and a production instance never gets the development custody")
}
