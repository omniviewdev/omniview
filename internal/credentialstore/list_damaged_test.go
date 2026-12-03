package credentialstore

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// damagedOne is a store whose record r1 of alpha fails authentication while the file is intact: the tag is made again, as the holder of
// the key could, and only the seal of that record is the seal of another store.
func damagedOne(t *testing.T) *Store {
	t.Helper()
	f := three(t).clone(t)
	image := f.image()
	other := *image
	other.header.storeID[0] ^= 1
	image.entries[0] = sealed(t, f.material(), &other, record("r1", "alpha", KindCredential, "secret-1"))
	require.NoError(t, os.WriteFile(f.storePath(), signed(t, image, f.material()), 0o600))
	store := f.reopen()
	require.Equal(t, Ready, store.State(), "the file is intact")
	return store
}

// A record that fails authentication does not take the list of the others with it for a caller that asks for the damaged: it is listed
// by what the store keeps in the clear, and nothing else of it, and the others are listed as List lists them. List still refuses.
func TestAListThatAsksForTheDamagedNamesWhatItCannotAuthenticateAndKeepsTheRest(t *testing.T) {
	store := damagedOne(t)
	ctx := context.Background()

	_, err := store.List(ctx, "alpha", "")
	require.ErrorIs(t, err, ErrRecordDamaged, "a list does not skip what it cannot authenticate")

	listed, err := store.ListWithDamaged(ctx, "alpha", "")
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, Summary{ID: "r1", Owner: "alpha", Kind: KindCredential, Damaged: true}, listed[0],
		"the damaged record is its id, owner and kind and nothing else")
	assert.Equal(t, "r3", listed[1].ID)
	assert.False(t, listed[1].Damaged)
	assert.Equal(t, KindBinding, listed[1].Kind)

	onlyBindings, err := store.ListWithDamaged(ctx, "alpha", KindBinding)
	require.NoError(t, err)
	require.Len(t, onlyBindings, 1, "a kind that the damaged record is not of does not list it")
	assert.False(t, onlyBindings[0].Damaged)

	others, err := store.ListWithDamaged(ctx, "beta", "")
	require.NoError(t, err)
	require.Len(t, others, 1, "and another owner's records are not told of it")
	assert.Equal(t, "r2", others[0].ID)
	assert.False(t, others[0].Damaged)

	everyone, err := store.ListWithDamaged(ctx, "", "")
	require.NoError(t, err)
	assert.Len(t, everyone, 3)
}

// What is damaged can be removed: Delete does not open the record, and the list of the owner is whole again.
func TestADamagedRecordIsRemovedByItsIdAndThePlainListWorksAgain(t *testing.T) {
	store := damagedOne(t)
	ctx := context.Background()

	_, err := store.Get(ctx, "r1")
	require.ErrorIs(t, err, ErrRecordDamaged)
	require.NoError(t, store.Delete(ctx, "r1"))

	listed, err := store.List(ctx, "alpha", "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "r3", listed[0].ID)
	damaged, err := store.ListWithDamaged(ctx, "alpha", "")
	require.NoError(t, err)
	assert.Equal(t, listed, damaged, "nothing is damaged any more")
}

// A failure that is not a record's is still the call's, damaged records or not.
func TestAListThatAsksForTheDamagedStillFailsForWhatIsNotARecordsFailure(t *testing.T) {
	store := damagedOne(t)
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := store.ListWithDamaged(ended, "alpha", "")
	require.ErrorIs(t, err, context.Canceled)
	_, err = store.ListWithDamaged(context.Background(), "not a valid owner!", "")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = store.ListWithDamaged(context.Background(), "alpha", Kind("neither"))
	require.ErrorIs(t, err, ErrInvalid)
}
