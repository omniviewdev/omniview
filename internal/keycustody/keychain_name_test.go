package keycustody

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where the files of an instance are is not part of the name of its keys: a state root that is moved, restored to another path,
// reached through a link or spelled in other letters is the same instance, and a name that depended on it would read the key of its
// store as gone.
func TestTheNameOfAnItemDoesNotDependOnWhereTheStateRootIs(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	first, err := ProductionFrom(productionDescriptor(root, "stable"))
	require.NoError(t, err)

	for name, spelled := range map[string]string{
		"another directory":         t.TempDir(),
		"a link to the root":        link,
		"the root in other letters": strings.ToUpper(root),
		"a root that is not there":  filepath.Join(root, "restored", "elsewhere"),
	} {
		marker, markerErr := ProductionFrom(productionDescriptor(spelled, "stable"))
		require.NoError(t, markerErr, name)
		assert.Equal(t, first, marker, name)
		assert.Equal(t, first.service(), marker.service(), name)
	}
}

// The channels of one product share one keychain and one team, so the name alone sets them apart: a channel never opens, makes over
// or deletes the key of another, even for an account that both have.
func TestChannelsNeverSeeEachOthersItems(t *testing.T) {
	fake := newFakeKeychain()
	channel := func(name string) *keychain {
		custody, err := newKeychain(fake, ProductionMarker{channel: name}, newGate())
		require.NoError(t, err)
		return custody
	}
	stable, nightly, feature := channel("stable"), channel("nightly"), channel("feature-abc")
	ctx := context.Background()
	scope := NewKeyID()

	_, err := stable.Create(ctx, scope)
	require.NoError(t, err)

	_, err = nightly.Open(ctx, scope)
	require.ErrorIs(t, err, ErrNoKey, "a channel finds nothing under the account of another's key")
	require.NoError(t, feature.Delete(ctx, scope), "and deleting there is no error")
	assert.Equal(t, 1, fake.Items(), "and it leaves the key of the channel that has it")

	_, err = nightly.Create(ctx, scope)
	require.NoError(t, err, "a channel makes its own key under an account that another has: it does not meet the other's item")
	assert.Equal(t, 2, fake.Items())

	require.NoError(t, nightly.Delete(ctx, scope))
	assert.Equal(t, 1, fake.Items())
	_, err = stable.Open(ctx, scope)
	require.NoError(t, err, "and the key of the first channel is still there")
}
