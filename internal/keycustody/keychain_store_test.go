package keycustody_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The credential store over the keychain custody, with a keychain in memory that answers as the operating system's does: what the
// store does with the answers of the custody, which the custody tests cannot say, and what the custody's answers cannot make the
// store do.

const storeFile = "credentials.store"

type keychainStore struct {
	t       *testing.T
	state   *appstate.Service
	marker  keycustody.ProductionMarker
	custody keycustody.Custody
	fake    *keycustody.KeychainFake
}

func newKeychainStore(t *testing.T) *keychainStore {
	t.Helper()
	state := appstate.NewTestService(t)
	marker, err := keycustody.ProductionFrom(devcontract.InstanceDescriptor{
		InstanceID: "stable", Kind: "production", Channel: "stable", StateRoot: state.Root(),
	})
	require.NoError(t, err)
	custody, fake := keycustody.NewKeychainOverFake(t, marker)
	return &keychainStore{t: t, state: state, marker: marker, custody: custody, fake: fake}
}

// open is the host's open of the store, with the custody and the context.
func (k *keychainStore) open(ctx context.Context, custody keycustody.Custody) *credentialstore.Store {
	k.t.Helper()
	store, err := credentialstore.Open(ctx, k.state.RootDir(), custody, time.Now)
	require.NoError(k.t, err)
	return store
}

func (k *keychainStore) put(store *credentialstore.Store, id, secret string) error {
	k.t.Helper()
	record := credentialstore.Record{ID: id, Owner: "flux", Kind: credentialstore.KindCredential}.WithSecret([]byte(secret))
	return store.Put(context.Background(), record)
}

func (k *keychainStore) read(store *credentialstore.Store, id string) (string, error) {
	k.t.Helper()
	record, err := store.Get(context.Background(), id)
	if err != nil {
		return "", err
	}
	defer record.Wipe()
	return string(record.Secret()), nil
}

func (k *keychainStore) file() []byte {
	k.t.Helper()
	data, err := k.state.RootDir().ReadFile(storeFile)
	require.NoError(k.t, err)
	return data
}

func TestTheFirstWriteMakesTheKeyInTheKeychainAndALaterStartReadsItBack(t *testing.T) {
	k := newKeychainStore(t)
	store := k.open(context.Background(), k.custody)
	require.Equal(t, credentialstore.Empty, store.State())
	require.Zero(t, k.fake.Items(), "opening makes no key")

	require.NoError(t, k.put(store, "flux-record", "the secret"))

	assert.Equal(t, 1, k.fake.Items(), "the first write made the key, in the keychain")
	assert.Equal(t, 1, k.fake.Calls("add"))
	assert.Contains(t, string(k.file()), string(keycustody.KindMacOSKeychain), "and the file says which kind of custody keyed it")
	restarted := k.open(keycustody.WithoutPrompts(context.Background()), keycustody.NewKeychainOver(t, k.marker, k.fake))
	require.Equal(t, credentialstore.Ready, restarted.State())
	secret, err := k.read(restarted, "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret", secret)
	assert.Equal(t, 1, k.fake.Items(), "the host that came after made no other key")
}

// The start looks without prompts and finds the keychain locked: the store is locked, nothing is lost, and the host runs. A
// person's own attempt may prompt, and when the person unlocks the keychain the same attempt opens the store.
func TestALockedKeychainLocksTheStoreAtTheStartAndAPersonsAttemptUnlocksIt(t *testing.T) {
	k := newKeychainStore(t)
	require.NoError(t, k.put(k.open(context.Background(), k.custody), "flux-record", "the secret"))
	written := k.file()
	k.fake.Lock()

	atStart := k.open(keycustody.WithoutPrompts(context.Background()), k.custody)

	require.Equal(t, credentialstore.LockedCustodyLocked, atStart.State())
	_, err := k.read(atStart, "flux-record")
	require.ErrorIs(t, err, credentialstore.ErrCustodyLocked)
	require.ErrorIs(t, err, credentialstore.ErrLocked)
	assert.Equal(t, written, k.file(), "the file is as it was")
	assert.Equal(t, 1, k.fake.Items(), "and no key was made")
	assert.Equal(t, []bool{false}, k.fake.Interactive("read"), "the start asked not to be prompted")

	k.fake.UnlockWhenAsked()
	attempt := k.open(context.Background(), k.custody)

	require.Equal(t, credentialstore.Ready, attempt.State(), "the next attempt may prompt, and the person unlocked the keychain")
	secret, err := k.read(attempt, "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret", secret)
}

// A key that is gone is the one thing that no retry mends, and the store never makes another for the file it keys: the
// custody is asked for a key that was made, and never for a new one.
func TestAKeyThatIsGoneLocksTheStoreAsKeyMissingAndIsNeverMadeAgain(t *testing.T) {
	k := newKeychainStore(t)
	store := k.open(context.Background(), k.custody)
	require.NoError(t, k.put(store, "flux-record", "the secret"))
	written := k.file()
	k.fake.Forget()

	reopened := k.open(context.Background(), k.custody)

	require.Equal(t, credentialstore.LockedKeyMissing, reopened.State())
	err := k.put(reopened, "another", "secret")
	require.ErrorIs(t, err, credentialstore.ErrKeyMissing)
	require.ErrorIs(t, store.Put(context.Background(), credentialstore.Record{ID: "x", Owner: "flux", Kind: credentialstore.KindCredential}.WithSecret([]byte("s"))),
		credentialstore.ErrKeyMissing, "the store that was holding it finds the key gone as well")
	assert.Equal(t, 1, k.fake.Calls("add"), "no key was made after the first: the file that it keyed is never keyed again")
	assert.Zero(t, k.fake.Items())
	assert.Equal(t, written, k.file(), "and the file is as it was")
}

// What the keychain answers that the custody does not know is never a key that is gone: it is a custody that did not answer, and
// the store is told to try again.
func TestWhatTheKeychainAnswersThatIsNotKnownLocksTheStoreAsNoCustodyAndNeverAsKeyMissing(t *testing.T) {
	k := newKeychainStore(t)
	require.NoError(t, k.put(k.open(context.Background(), k.custody), "flux-record", "the secret"))
	written := k.file()
	for _, status := range []int32{-25291, -25294, -34018, -26275, 12345} {
		k.fake.Answer("read", status)

		store := k.open(context.Background(), k.custody)

		require.Equal(t, credentialstore.LockedNoCustody, store.State(), "status %d", status)
		require.NotEqual(t, credentialstore.LockedKeyMissing, store.State())
		require.ErrorIs(t, k.put(store, "another", "secret"), credentialstore.ErrNoCustody, "status %d", status)
		assert.Equal(t, written, k.file())
	}
	k.fake.Stop()

	store := k.open(context.Background(), k.custody)

	require.Equal(t, credentialstore.Ready, store.State(), "when the keychain answers, nothing was lost")
	secret, err := k.read(store, "flux-record")
	require.NoError(t, err)
	assert.Equal(t, "the secret", secret)
}

func TestAStoreKeyedByAnotherKindOfCustodyIsNeverOpenedByTheKeychainAndTheReverse(t *testing.T) {
	t.Run("a store that the development custody keyed", func(t *testing.T) {
		k := newKeychainStore(t)
		workspace := "9d799eef-e491-493f-942a-54ac906ca34e"
		marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
			WorkspaceID: workspace, InstanceID: workspace, Kind: "development", Channel: "local", StateRoot: k.state.Root(),
		})
		require.NoError(t, err)
		development, err := keycustody.NewDevelopmentFile(k.state.RootDir(), marker)
		require.NoError(t, err)
		require.NoError(t, k.put(k.open(context.Background(), development), "flux-record", "the secret"))
		written := k.file()

		store := k.open(context.Background(), k.custody)

		assert.Equal(t, credentialstore.LockedKindMismatch, store.State())
		assert.Zero(t, k.fake.Calls("read"), "the keychain was not asked for a key that is another custody's")
		assert.Equal(t, written, k.file())
	})
	t.Run("a store that the keychain keyed", func(t *testing.T) {
		k := newKeychainStore(t)
		require.NoError(t, k.put(k.open(context.Background(), k.custody), "flux-record", "the secret"))
		workspace := "9d799eef-e491-493f-942a-54ac906ca34e"
		marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
			WorkspaceID: workspace, InstanceID: workspace, Kind: "development", Channel: "local", StateRoot: k.state.Root(),
		})
		require.NoError(t, err)
		development, err := keycustody.NewDevelopmentFile(k.state.RootDir(), marker)
		require.NoError(t, err)
		written := k.file()

		store := k.open(context.Background(), development)

		assert.Equal(t, credentialstore.LockedKindMismatch, store.State())
		assert.Equal(t, written, k.file())
		assert.Equal(t, credentialstore.LockedNoCustody, k.open(context.Background(), keycustody.Unavailable{}).State(),
			"and a build that has no keystore finds a store that this one keyed locked, and does not touch it")
	})
}

// The start has a time to open the store in, and a keychain that does not answer must not hold it past that: the open gives the
// context's error as soon as the context is done, and the host runs.
func TestTheStartDoesNotWaitForAKeychainThatDoesNotAnswer(t *testing.T) {
	k := newKeychainStore(t)
	require.NoError(t, k.put(k.open(context.Background(), k.custody), "flux-record", "the secret"))
	release, entered := k.fake.HoldCalls()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	opened := make(chan error, 1)
	go func() {
		_, err := credentialstore.Open(ctx, k.state.RootDir(), k.custody, time.Now)
		opened <- err
	}()
	<-entered // The keychain has the call, and does not answer.

	cancel()

	require.ErrorIs(t, <-opened, context.Canceled)
	release()
	attempt := k.open(context.Background(), k.custody)
	assert.Equal(t, credentialstore.Ready, attempt.State(), "the next attempt finds the keychain as it was")
}
