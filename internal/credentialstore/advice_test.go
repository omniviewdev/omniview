package credentialstore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// advised is a failure of a custody that says what is missing, as those of the Windows and Secret Service keystores do.
type advised struct {
	is       error
	sentence string
}

func (e advised) Error() string  { return e.is.Error() }
func (e advised) Unwrap() error  { return e.is }
func (e advised) Advice() string { return e.sentence }

func TestWhatTheCustodySaysIsMissingStaysWithTheErrorOfTheStore(t *testing.T) {
	ctx := context.Background()
	missing := advised{is: keycustody.ErrUnavailable, sentence: "Start a keyring."}

	t.Run("a first write whose key cannot be made", func(t *testing.T) {
		f := newFixture(t)
		f.custody.set(nil, missing, nil)

		err := f.store.Put(ctx, record("one", "alpha", KindCredential, "x"))

		require.ErrorIs(t, err, ErrNoCustody)
		assert.Equal(t, "Start a keyring.", keycustody.Advice(err))
	})
	t.Run("a store that was opened locked, at each operation", func(t *testing.T) {
		f := populated(t)
		f.custody.set(missing, nil, nil)
		locked := f.reopen()

		for operation, operate := range lockedOperations(locked) {
			err := operate()
			require.ErrorIs(t, err, ErrNoCustody, operation)
			assert.Equal(t, "Start a keyring.", keycustody.Advice(err), operation)
		}
	})
	t.Run("a store whose custody fails later", func(t *testing.T) {
		f := populated(t)
		f.custody.set(missing, nil, nil)

		_, err := f.store.Get(ctx, "one")

		require.ErrorIs(t, err, ErrNoCustody)
		assert.Equal(t, "Start a keyring.", keycustody.Advice(err))
	})
}
