package keycustody_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

func keychainDescriptor(channel, root string) devcontract.InstanceDescriptor {
	return devcontract.InstanceDescriptor{InstanceID: channel, Kind: "production", Channel: channel, StateRoot: root}
}

// A store whose key was made under one root opens when the root is found again somewhere else: moved, reached through a link, or
// spelled in other letters. The name of the key is the channel's, so the custody that the host makes for the instance there finds
// the key, and the store is never a store whose key is gone, which no retry mends.
func TestAStoreOpensWhereverItsStateRootIsFoundAgain(t *testing.T) {
	ctx := context.Background()
	k := newKeychainStore(t)
	require.NoError(t, k.put(k.open(ctx, k.custody), "flux-record", "the secret"))

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(k.state.Root(), link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	for name, spelled := range map[string]string{
		"a root that was moved":            filepath.Join(t.TempDir(), "moved", "state"),
		"a root that is reached by a link": link,
		"a root spelled in other letters":  strings.ToUpper(k.state.Root()),
	} {
		marker, err := keycustody.ProductionFrom(keychainDescriptor("stable", spelled))
		require.NoError(t, err, name)

		reopened := k.open(ctx, keycustody.NewKeychainOver(t, marker, k.fake))

		assert.Equal(t, credentialstore.Ready, reopened.State(), name)
		got, err := k.read(reopened, "flux-record")
		require.NoError(t, err, name)
		assert.Equal(t, "the secret", got, name)
	}
	assert.Equal(t, 1, k.fake.Items(), "and no second key was made for the store")
}

// Two state roots of one channel share the service, and each store has a key of its own: the account is the store's own random id,
// so that neither finds the key of the other, and the add of the second never meets the item of the first.
func TestTwoStateRootsOfOneChannelShareTheServiceAndNeverAKey(t *testing.T) {
	ctx := context.Background()
	first, second := newKeychainStore(t), newKeychainStore(t)
	require.Equal(t, first.marker, second.marker, "the roots differ and the markers do not: the name is the channel's")
	second.fake = first.fake
	second.custody = keycustody.NewKeychainOver(t, second.marker, first.fake)

	require.NoError(t, first.put(first.open(ctx, first.custody), "flux-record", "the secret of the first"))
	require.NoError(t, second.put(second.open(ctx, second.custody), "flux-record", "the secret of the second"))

	assert.Equal(t, 2, first.fake.Items(), "each store made a key of its own")
	got, err := first.read(first.open(ctx, first.custody), "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret of the first", got)
	got, err = second.read(second.open(ctx, second.custody), "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret of the second", got)
}

// The channels of one product do not see each other's items: the store of one channel, opened by the custody of another, is a store
// whose key is not there, and nothing is made or deleted for it.
func TestTheStoreOfOneChannelHasNoKeyForAnotherChannelAndLosesNothing(t *testing.T) {
	ctx := context.Background()
	k := newKeychainStore(t)
	require.NoError(t, k.put(k.open(ctx, k.custody), "flux-record", "the secret"))
	nightly, err := keycustody.ProductionFrom(keychainDescriptor("nightly", k.state.Root()))
	require.NoError(t, err)

	other := k.open(ctx, keycustody.NewKeychainOver(t, nightly, k.fake))

	assert.Equal(t, credentialstore.LockedKeyMissing, other.State())
	assert.Equal(t, 1, k.fake.Items(), "nothing was made or deleted")
	got, err := k.read(k.open(ctx, k.custody), "flux-record")
	require.NoError(t, err, "and the channel that has the key still opens its store")
	assert.Equal(t, "the secret", got)
}
