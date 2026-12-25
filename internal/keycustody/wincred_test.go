package keycustody

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCredentials is Credential Manager in memory, which answers as the Win32 calls do: a read or a delete of a target that is not
// there is ERROR_NOT_FOUND, and a write takes the place of what is there.
type fakeCredentials struct {
	mu    sync.Mutex
	items map[string][]byte
	// failRead is the status of every read, when it is not 0.
	failRead int32
	writes   int
}

func newFakeCredentials() *fakeCredentials {
	return &fakeCredentials{mu: sync.Mutex{}, items: map[string][]byte{}, failRead: winSuccess, writes: 0}
}

var _ credentialAPI = (*fakeCredentials)(nil)

func (f *fakeCredentials) readCredential(target string, buffer []byte) (int, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failRead != winSuccess {
		return 0, f.failRead
	}
	blob, there := f.items[target]
	if !there {
		return 0, winNotFound
	}
	copy(buffer, blob)
	return len(blob), winSuccess
}

func (f *fakeCredentials) writeCredential(target, _ string, blob []byte) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	f.items[target] = bytes.Clone(blob)
	return winSuccess
}

func (f *fakeCredentials) deleteCredential(target string) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, there := f.items[target]; !there {
		return winNotFound
	}
	delete(f.items, target)
	return winSuccess
}

func newTestCredentialCustody(t *testing.T) (Custody, *fakeCredentials) {
	t.Helper()
	fake := newFakeCredentials()
	custody, err := newKeystoreCustody(windowsKeystore, credentialManager{api: fake}, newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	return custody, fake
}

func TestTheCredentialManagerCustodyMeetsTheContractOfACustody(t *testing.T) {
	testCustodyContract(t, func(t *testing.T) Custody {
		custody, _ := newTestCredentialCustody(t)
		return custody
	})
}

// A name is a promise to every key that was made under it.
func TestTheTargetOfAKeyIsTheServiceOfTheChannelAndTheKeyID(t *testing.T) {
	custody, fake := newTestCredentialCustody(t)
	scope := NewKeyID()

	key, err := custody.Create(context.Background(), scope)

	require.NoError(t, err)
	key.Destroy()
	assert.Equal(t, KindWindowsCredentialManager, custody.Kind())
	assert.Contains(t, fake.items, "dev.omniview.credential-key.v1.stable/"+string(scope))
}

func TestAValueLongerThanCredentialManagerHoldsIsRefusedBeforeAnythingIsChanged(t *testing.T) {
	fake := newFakeCredentials()
	store := newRegistryTokens(windowsKeystore, credentialManager{api: fake})
	ctx := context.Background()
	longest := strings.Repeat("a", maxCredentialBlobSize)
	require.NoError(t, store.Set(ctx, "account", longest), "2,560 bytes fit")

	err := store.Set(ctx, "account", longest+"z")

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errCredentialTooLarge.sentence, Advice(err))
	assert.NotContains(t, err.Error(), "aaaa", "no error holds the value")
	assert.Equal(t, 1, fake.writes, "nothing was written")
	assert.Equal(t, longest, string(fake.items["dev.omniview.registry-token.v1/account"]), "and nothing was cut")
}

// Create reads before it writes, because CredWriteW takes the place of what is there: a read that fails for another reason than
// "not found" says nothing about the target, so nothing is written over it.
func TestNothingIsWrittenWhenCredentialManagerCannotSayWhatIsThere(t *testing.T) {
	for name, c := range map[string]struct {
		status int32
		want   *cause
	}{
		"no logon session": {winNoSuchLogonSession, errCredentialManagerSession},
		"access denied":    {winAccessDenied, errCredentialManagerDenied},
		"another failure":  {1717, errCredentialManagerFailed},
	} {
		t.Run(name, func(t *testing.T) {
			custody, fake := newTestCredentialCustody(t)
			fake.failRead = c.status
			scope := NewKeyID()

			_, createErr := custody.Create(context.Background(), scope)
			_, openErr := custody.Open(context.Background(), scope)

			for _, err := range []error{createErr, openErr} {
				require.ErrorIs(t, err, c.want.is)
				require.NotErrorIs(t, err, ErrNoKey)
				assert.Equal(t, c.want.sentence, Advice(err))
			}
			assert.Zero(t, fake.writes)
		})
	}
}
