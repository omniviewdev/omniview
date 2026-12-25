package keycustody

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSecrets is a Secret Service in memory with one keyring, the default one, and another beside it. As the real one does, it
// makes a second item of the same attributes without complaint.
type fakeSecrets struct {
	mu    sync.Mutex
	items map[string]fakeSecret
	next  int
	// alias is what the default alias names, and locked the keyrings that are locked.
	alias  string
	locked map[string]bool
	// hides says that the items of a locked keyring are not listed, as KeePassXC does with a database that is locked.
	hides bool
	// answers says that a person who is asked unlocks, where otherwise the person dismisses the prompt.
	answers bool
	prompts int
}

type fakeSecret struct {
	keyring    string
	attributes map[string]string
	value      []byte
}

const loginKeyring, otherKeyring = "/collection/login", "/collection/other"

func newFakeSecrets() *fakeSecrets {
	return &fakeSecrets{
		mu: sync.Mutex{}, items: map[string]fakeSecret{}, next: 0, alias: loginKeyring, locked: map[string]bool{}, hides: false,
		answers: false, prompts: 0,
	}
}

var _ secretSession = (*fakeSecrets)(nil)

func (f *fakeSecrets) service() secretService {
	return secretService{dial: func(context.Context) (secretSession, int32) { return f, secretOK }}
}

func (f *fakeSecrets) close() {}

func (f *fakeSecrets) defaultKeyring(context.Context) (string, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.alias, secretOK
}

func (f *fakeSecrets) lockedKeyrings(context.Context) ([]string, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.locked)), secretOK
}

func (f *fakeSecrets) search(_ context.Context, attributes map[string]string) ([]string, []string, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var open, shut []string
	for path, item := range f.items {
		switch {
		case !maps.Equal(item.attributes, attributes):
		case !f.locked[item.keyring]:
			open = append(open, path)
		case !f.hides:
			shut = append(shut, path)
		}
	}
	return open, shut, secretOK
}

// unlock takes keyrings and items, as the service does.
func (f *fakeSecrets) unlock(_ context.Context, objects []string, interactive bool) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var shut []string
	for _, object := range objects {
		if item, there := f.items[object]; there {
			object = item.keyring
		}
		if f.locked[object] {
			shut = append(shut, object)
		}
	}
	switch {
	case len(shut) == 0:
		return secretOK
	case !interactive:
		return secretLocked
	}
	f.prompts++
	if !f.answers {
		return secretDismissed
	}
	for _, keyring := range shut {
		delete(f.locked, keyring)
	}
	return secretOK
}

func (f *fakeSecrets) secret(_ context.Context, path string) ([]byte, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked[f.items[path].keyring] {
		return nil, secretLocked
	}
	return bytes.Clone(f.items[path].value), secretOK
}

func (f *fakeSecrets) create(
	_ context.Context, keyring, _ string, attributes map[string]string, secret []byte, replace, _ bool,
) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked[keyring] {
		return secretLocked
	}
	if replace {
		maps.DeleteFunc(f.items, func(_ string, item fakeSecret) bool {
			return item.keyring == keyring && maps.Equal(item.attributes, attributes)
		})
	}
	f.next++
	f.items[fmt.Sprintf("%s/%d", keyring, f.next)] = fakeSecret{keyring: keyring, attributes: attributes, value: bytes.Clone(secret)}
	return secretOK
}

func (f *fakeSecrets) delete(_ context.Context, path string, _ bool) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.items, path)
	return secretOK
}

func newTestSecretCustody(t *testing.T) (Custody, *fakeSecrets) {
	t.Helper()
	fake := newFakeSecrets()
	custody, err := newKeystoreCustody(secretKeystore, fake.service(), newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	return custody, fake
}

func TestTheSecretServiceClientMeetsTheContractOfACustody(t *testing.T) {
	testCustodyContract(t, func(t *testing.T) Custody {
		custody, _ := newTestSecretCustody(t)
		return custody
	})
}

// A keyring that is locked may hide its items, and a service with no default keyring may not have opened the one that holds them.
// Neither is a key that is gone, which a person could only end by erasing the store.
func TestAKeyThatCannotBeLookedForIsNotAKeyThatIsGone(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(*fakeSecrets)
		want    *cause
	}{
		"a locked keyring that lists its items": {func(f *fakeSecrets) { f.locked[loginKeyring] = true }, errKeyringLocked},
		"a locked keyring that hides them":      {func(f *fakeSecrets) { f.locked[loginKeyring], f.hides = true, true }, errKeyringLocked},
		"the key is in another, locked, keyring": {
			func(f *fakeSecrets) {
				f.alias, f.locked[otherKeyring], f.hides = loginKeyring, true, true
				for path, item := range f.items {
					item.keyring = otherKeyring
					f.items[path] = item
				}
			}, errKeyringLocked,
		},
		"no default keyring": {
			func(f *fakeSecrets) { f.alias = ""; clear(f.items) }, errNoDefaultKeyring,
		},
	} {
		t.Run(name, func(t *testing.T) {
			custody, fake := newTestSecretCustody(t)
			scope := NewKeyID()
			key, err := custody.Create(context.Background(), scope)
			require.NoError(t, err)
			key.Destroy()
			c.arrange(fake)
			held := len(fake.items)
			quiet := WithoutPrompts(context.Background())

			_, openErr := custody.Open(quiet, scope)
			deleteErr := custody.Delete(quiet, scope)

			for _, err := range []error{openErr, deleteErr} {
				require.ErrorIs(t, err, c.want.is)
				require.NotErrorIs(t, err, ErrNoKey)
				assert.Equal(t, c.want.sentence, Advice(err))
			}
			assert.Len(t, fake.items, held, "nothing was removed")
			assert.Zero(t, fake.prompts, "and nobody was asked")
		})
	}
}

func TestAPersonWhoMayBeAskedUnlocksTheKeyringOrDismissesThePrompt(t *testing.T) {
	for _, hides := range []bool{false, true} {
		custody, fake := newTestSecretCustody(t)
		scope := NewKeyID()
		created, err := custody.Create(context.Background(), scope)
		require.NoError(t, err)
		fake.locked[loginKeyring], fake.hides = true, hides

		_, err = custody.Open(context.Background(), scope)

		require.ErrorIs(t, err, ErrLocked, "hides %t", hides)
		assert.Equal(t, errKeyringDismissed.sentence, Advice(err))
		assert.Equal(t, 1, fake.prompts)

		fake.answers = true
		opened, err := custody.Open(context.Background(), scope)

		require.NoError(t, err, "hides %t", hides)
		assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)))
		assert.Equal(t, 2, fake.prompts)
	}
}

func TestEveryFailureOfASecretServiceSaysWhatIsMissing(t *testing.T) {
	for status, want := range map[int32]*cause{
		secretNoBus: errNoSessionBus, secretNoService: errNoSecretService, secretNoKeyring: errNoDefaultKeyring,
		secretLocked: errKeyringLocked, secretDismissed: errKeyringDismissed, secretNoAnswer: errSecretServiceSilent,
		secretFailed: errSecretServiceFailed,
	} {
		custody, err := newKeystoreCustody(secretKeystore, secretService{
			dial: func(context.Context) (secretSession, int32) { return nil, status },
		}, newProductionMarker(t, "stable"), newGate())
		require.NoError(t, err)

		_, openErr := custody.Open(context.Background(), NewKeyID())
		_, createErr := custody.Create(context.Background(), NewKeyID())
		deleteErr := custody.Delete(context.Background(), NewKeyID())

		for _, got := range []error{openErr, createErr, deleteErr} {
			require.ErrorIs(t, got, want.is, want.sentence)
			assert.Equal(t, want.sentence, Advice(got))
		}
	}
}
