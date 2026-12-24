package plugin

import (
	"bytes"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// secretsOfAStore notes the secrets that a store hands out and is given, as the bytes themselves, which a wipe zeroes, and as
// they were when the store handed them out.
type secretsOfAStore struct {
	mu    sync.Mutex
	held  [][]byte
	plain [][]byte
}

func (n *secretsOfAStore) note(secret []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.held = append(n.held, secret)
	n.plain = append(n.plain, bytes.Clone(secret))
}

// requireWiped requires that the store handed out or was given a secret, and that every secret noted so far is zero now.
func (n *secretsOfAStore) requireWiped(t *testing.T, after string) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	require.NotEmpty(t, n.held, "%s: the store handed out or was given a secret", after)
	for i, secret := range n.held {
		require.True(t, allZero(secret), "%s: a secret that the store handed out or was given (%d) is left in memory", after, i)
	}
}

func TestNothingOfASecretTheStoreHandedOutOrWasGivenIsLeftInMemoryOnceTheCallThatHadItIsDone(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := t.Context()
	material := "secret-" + storedSentinel
	id := f.createToken(storedPluginA, material)
	store := f.hooked()
	secrets := &secretsOfAStore{}
	store.hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		record, err := next()
		if err == nil {
			secrets.note(record.Secret())
		}
		return record, err
	}, func(record credentialstore.Record, next func() error) error {
		secrets.note(record.Secret())
		return next()
	})

	lease, err := f.stored.Lease(ctx, who(storedPluginA), id)
	require.NoError(t, err)
	require.Equal(t, material, string(lease.Material["token"]), "the lease has the material, which is its own copy")
	handle := bytes.Clone(lease.Handle)
	secrets.requireWiped(t, "Lease")
	require.True(t, bytes.Contains(secrets.plain[0], []byte(material)), "a control: what the store handed out had the material in it")
	f.stored.Release(lease)

	_, ok := f.stored.Current(ctx, who(storedPluginA), id)
	require.True(t, ok)
	secrets.requireWiped(t, "Current")
	_, cancel, err := f.stored.Subscribe(ctx, who(storedPluginA), id, func(credential.Replacement) {})
	require.NoError(t, err)
	cancel()
	secrets.requireWiped(t, "Subscribe")
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, 7))
	secrets.requireWiped(t, "Reject of a lease that is not the current one")
	require.NoError(t, f.stored.Rename(ctx, id, "renamed"))
	secrets.requireWiped(t, "Rename")
	_, err = f.stored.Replace(ctx, id, tokenMaterial("secret-two-"+storedSentinel))
	require.NoError(t, err)
	secrets.requireWiped(t, "Replace")
	lease, err = f.stored.Lease(ctx, who(storedPluginA), id)
	require.NoError(t, err)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, lease.Handle, lease.Revision))
	f.stored.Release(lease)
	secrets.requireWiped(t, "Reject of the current lease")
	require.NoError(t, f.stored.Delete(ctx, id))
	secrets.requireWiped(t, "Delete")
	_, err = f.stored.Create(ctx, NewCredential{Type: tokenOf(storedPluginA), Label: "new", Material: tokenMaterial("secret-three-" + storedSentinel)})
	require.NoError(t, err)
	secrets.requireWiped(t, "Create")
}
