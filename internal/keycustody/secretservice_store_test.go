package keycustody_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// A person has a keyring beside the default one that stays locked, dismisses the prompt of the first save, and saves again. The
// first try recorded the id of a key that it did not make: the second does not stay on it, which no file needs.
func TestAFirstSaveGoesOnWhileAnotherKeyringStaysLocked(t *testing.T) {
	ctx := context.Background()
	k := newKeychainStore(t)
	custody, secrets := keycustody.NewSecretServiceOverFake(t, k.marker)
	secrets.LockDefaultAndAnother()
	require.Error(t, k.put(k.open(ctx, custody), "flux-record", "the secret"), "the prompt was dismissed")
	secrets.UnlockWhenAsked()

	store := k.open(ctx, custody)
	require.NoError(t, k.put(store, "flux-record", "the secret"))

	assert.Equal(t, credentialstore.Ready, store.State())
	got, err := k.read(k.open(ctx, custody), "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret", got)
}
