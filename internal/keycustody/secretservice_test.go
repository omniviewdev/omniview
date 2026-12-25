package keycustody

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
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
	// askFirst says that every item is shut until a person allows it, whatever its keyring, as KeePassXC has it with access
	// confirmation on.
	askFirst bool
	// others is the keyrings that there are beside the one that the alias names.
	others []string
	// answer, when it is set, is what a prompt waits for once it is on the screen. asked is told that a call wants one, show is
	// what it waits for before it is on the screen, and shown is told once it is.
	asked, show, shown, answer chan struct{}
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
		answers: false, prompts: 0, askFirst: false, others: nil, asked: nil, show: nil, shown: nil, answer: nil,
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

func (f *fakeSecrets) keyrings(context.Context) ([]string, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.others, secretOK
}

// createKeyring makes the default keyring once the person agrees.
func (f *fakeSecrets) createKeyring(context.Context) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts++
	if !f.answers {
		return secretDismissed
	}
	f.alias = loginKeyring
	return secretOK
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
		case f.askFirst:
			shut = append(shut, path)
		case !f.locked[item.keyring]:
			open = append(open, path)
		case !f.hides:
			shut = append(shut, path)
		}
	}
	return open, shut, secretOK
}

// unlock takes keyrings and items, as the service does.
func (f *fakeSecrets) unlock(ctx context.Context, objects []string, interactive bool) int32 {
	if interactive && f.answer != nil {
		f.asked <- struct{}{}
		<-f.show
		defer asking(ctx)()
		f.shown <- struct{}{}
		<-f.answer
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var shut []string
	for _, object := range objects {
		if _, isItem := f.items[object]; isItem && f.askFirst {
			shut = append(shut, object)
			continue
		}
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

func (f *fakeSecrets) set(_ context.Context, path string, secret []byte) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	item := f.items[path]
	if f.locked[item.keyring] {
		return secretLocked
	}
	item.value = bytes.Clone(secret)
	f.items[path] = item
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
			}, errKeyringOtherLocked,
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

// Another keyring that is locked leaves a key unseen, which the default keyring cannot mend: it has its own words, and it is
// told from the default keyring's lock, so that a first write can go on under another id.
func TestAnotherKeyringThatIsLockedHasWordsOfItsOwn(t *testing.T) {
	custody, fake := newTestSecretCustody(t)
	fake.locked[otherKeyring] = true

	_, err := custody.Open(context.Background(), NewKeyID())

	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, err, ErrNotSeen)
	assert.Equal(t, errKeyringOtherLocked.sentence, Advice(err))
	assert.Zero(t, fake.prompts, "a person is not asked for a keyring that is not the default one")
}

func TestARegistryTokenThatIsNotThereIsRemovedWhateverCannotBeLookedIn(t *testing.T) {
	for name, arrange := range map[string]func(*fakeSecrets){
		"another keyring is locked": func(f *fakeSecrets) { f.locked[otherKeyring] = true },
		"no default keyring":        func(f *fakeSecrets) { f.alias = "" },
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeSecrets()
			arrange(fake)
			store := newRegistryTokens(secretKeystore, fake.service())

			require.NoError(t, store.Delete(context.Background(), "account"))
		})
	}
}

func TestARegistryTokenThatMayBeBehindTheDefaultLockIsNotSaidToBeRemoved(t *testing.T) {
	fake := newFakeSecrets()
	fake.locked[loginKeyring], fake.hides = true, true
	store := newRegistryTokens(secretKeystore, fake.service())

	require.ErrorIs(t, store.Delete(WithoutPrompts(context.Background()), "account"), ErrLocked)
}

// The default keyring may have changed since a token was saved. The new token takes the place of the item that was found, and
// is not put beside it, where a read could still find the old one.
func TestARegistryTokenTakesThePlaceOfTheOneInAnotherKeyring(t *testing.T) {
	fake := newFakeSecrets()
	store := newRegistryTokens(secretKeystore, fake.service())
	ctx := context.Background()
	fake.alias = otherKeyring
	require.NoError(t, store.Set(ctx, "account", "first-token"))
	fake.alias = loginKeyring

	require.NoError(t, store.Set(ctx, "account", "second-token"))

	require.Len(t, fake.items, 1, "one item holds the account's token")
	got, err := store.Get(ctx, "account")
	require.NoError(t, err)
	assert.Equal(t, "second-token", got)
}

// The application that runs may not be the one that the key was saved with, so a key that is not there is never only "missing".
func TestAKeyThatThisKeyringApplicationHasNotSaysToStartTheEarlierOne(t *testing.T) {
	custody, _ := newTestSecretCustody(t)

	_, err := custody.Open(context.Background(), NewKeyID())

	require.ErrorIs(t, err, ErrNoKey)
	assert.Equal(t, errKeyNotHere.sentence, Advice(err))
}

// LockDefaultAndAnother locks the default keyring and the one beside it.
func (f *fakeSecrets) LockDefaultAndAnother() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked[loginKeyring], f.locked[otherKeyring] = true, true
}

// UnlockWhenAsked makes a person who is asked unlock the keyring.
func (f *fakeSecrets) UnlockWhenAsked() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = true
}

// waitingContext says when its holder begins to wait on it.
type waitingContext struct {
	context.Context
	once  sync.Once
	waits chan struct{}
}

func (c *waitingContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waits) })
	return c.Context.Done()
}

// A frozen service costs one wait for a reply, and not one for each call that was queued behind it. The next attempt asks again.
func TestCallsThatWaitedBehindOneThatGotNoAnswerFailAtOnce(t *testing.T) {
	var dials atomic.Int32
	entered, release := make(chan struct{}, 8), make(chan struct{})
	custody, err := newKeystoreCustody(secretKeystore, secretService{dial: func(context.Context) (secretSession, int32) {
		dials.Add(1)
		entered <- struct{}{}
		<-release
		return nil, secretNoAnswer
	}}, newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	answers := make(chan error, 2)
	open := func(ctx context.Context) {
		_, openErr := custody.Open(ctx, NewKeyID())
		answers <- openErr
	}
	go open(context.Background())
	<-entered
	queued := &waitingContext{Context: context.Background(), waits: make(chan struct{})}
	go open(queued)
	<-queued.waits

	close(release)

	for range 2 {
		answer := <-answers
		require.ErrorIs(t, answer, ErrUnavailable)
		assert.Equal(t, errSecretServiceSilent.sentence, Advice(answer))
	}
	assert.EqualValues(t, 1, dials.Load(), "the call that waited did not ask the service")
	open(context.Background())
	assert.EqualValues(t, 2, dials.Load(), "a later attempt does")
}

// KeePassXC says that an item is locked until it has allowed the connection that asks, with its database unlocked: the
// keyring is not locked, and is not said to be.
func TestAnItemThatTheKeyringApplicationHasNotAllowedIsNotSaidToBeALockedKeyring(t *testing.T) {
	fake := newFakeSecrets()
	store := newRegistryTokens(secretKeystore, fake.service())
	require.NoError(t, store.Set(context.Background(), "account", "a-token"))
	fake.askFirst = true

	_, err := store.Get(WithoutPrompts(context.Background()), "account")

	require.ErrorIs(t, err, ErrLocked)
	assert.NotEqual(t, errKeyringLocked.sentence, Advice(err))
	assert.Contains(t, Advice(err), "has not allowed")
}

// lockedTokens is a registry token store over a Secret Service whose keyring is locked and holds a token.
func lockedTokens(t *testing.T) (secretRegistryTokens, *fakeSecrets) {
	t.Helper()
	fake := newFakeSecrets()
	store := secretRegistryTokens{newRegistryTokens(secretKeystore, fake.service())}
	require.NoError(t, store.Set(context.Background(), "account", "a-token"))
	fake.locked[loginKeyring] = true
	return store, fake
}

// read is a read of the token as the registry client makes it.
func read(ctx context.Context, store RegistryTokenStore) (string, error) {
	return store.Get(RegistryReadContext(ctx, store), "account")
}

func TestAReadThatNoPersonStartedNeverRaisesTheKeyringsPrompt(t *testing.T) {
	store, fake := lockedTokens(t)
	fake.answers = true

	_, err := read(context.Background(), store)

	require.ErrorIs(t, err, ErrLocked)
	assert.Zero(t, fake.prompts)
}

func TestAPersonsReadRaisesOnePrompt(t *testing.T) {
	store, fake := lockedTokens(t)
	fake.answers = true
	ctx := ByAPerson().Context(context.Background())

	token, err := read(ctx, store)
	require.NoError(t, err)
	again, err := read(ctx, store)

	require.NoError(t, err)
	assert.Equal(t, "a-token", token)
	assert.Equal(t, "a-token", again)
	assert.Equal(t, 1, fake.prompts)
}

// One action reads the token once for each request that it sends, and more than one can be under way: a person who dismisses
// the prompt is not asked again by any of them, and is by the next thing they do.
func TestADismissedPromptIsNotRaisedAgainUntilThePersonActsAgain(t *testing.T) {
	store, fake := lockedTokens(t)
	first := ByAPerson().Context(context.Background())
	beside := ByAPerson().Context(context.Background())

	_, err := read(first, store)
	require.ErrorIs(t, err, ErrLocked)
	_, err = read(first, store)
	require.ErrorIs(t, err, ErrLocked)
	_, err = read(beside, store)
	require.ErrorIs(t, err, ErrLocked)
	require.Equal(t, 1, fake.prompts, "asked once")

	_, err = read(ByAPerson().Context(context.Background()), store)

	require.ErrorIs(t, err, ErrLocked)
	assert.Equal(t, 2, fake.prompts, "the person acted again")
}

// replacingKeychain is the keychain in memory as a registry token store takes it.
type replacingKeychain struct{ *fakeKeychain }

func (replacingKeychain) replace(context.Context, keychainItem, []byte, bool) int32 {
	return errSecSuccess
}

// The keychain of macOS and Credential Manager are read as they were: without a prompt, whoever started the read.
func TestTheKeychainAndCredentialManagerAreNeverAskedForARead(t *testing.T) {
	ctx := ByAPerson().Context(context.Background())
	for name, store := range map[string]RegistryTokenStore{
		"macOS":   newRegistryTokens(macKeystore, replacingKeychain{newFakeKeychain()}),
		"Windows": newRegistryTokens(windowsKeystore, credentialManager{api: newFakeCredentials()}),
	} {
		assert.False(t, PromptsAllowed(RegistryReadContext(ctx, store)), name)
	}
}

// A new user has no default keyring: a person's save makes it, with the service's own prompt, and nothing else does.
func TestAPersonsSaveMakesTheDefaultKeyringThatIsNotThere(t *testing.T) {
	custody, fake := newTestSecretCustody(t)
	fake.alias = ""
	scope := NewKeyID()

	_, err := custody.Create(WithoutPrompts(context.Background()), scope)
	require.ErrorIs(t, err, ErrUnavailable)
	assert.Empty(t, fake.alias, "nothing is made for a call that may not ask")
	_, err = custody.Create(context.Background(), scope)
	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errNoDefaultKeyring.sentence, Advice(err), "the person dismissed the prompt that makes it")
	require.ErrorIs(t, err, ErrNotSeen, "so that a later first write goes on under another id")

	fake.answers = true
	key, err := custody.Create(context.Background(), scope)

	require.NoError(t, err)
	key.Destroy()
	assert.Equal(t, loginKeyring, fake.alias)
}

// A prompt can be on the screen for as long as a person takes. What may not ask them waits for none of it: it is told that the
// keyring is locked, whether it comes while the prompt is up or was waiting already.
func TestACallThatMayNotPromptIsAnsweredAtOnceWhileAPromptIsUp(t *testing.T) {
	for name, queuedFirst := range map[string]bool{"a call that comes while it is up": false, "a call that waited already": true} {
		t.Run(name, func(t *testing.T) {
			store, fake := lockedTokens(t)
			fake.answers = true
			fake.asked, fake.show = make(chan struct{}, 1), make(chan struct{})
			fake.shown, fake.answer = make(chan struct{}), make(chan struct{})
			person := make(chan error, 1)
			go func() {
				_, err := read(ByAPerson().Context(context.Background()), store)
				person <- err
			}()
			<-fake.asked // The person's call has its turn.
			quiet := &waitingContext{Context: context.Background(), waits: make(chan struct{})}
			answered := make(chan error, 1)
			ask := func() {
				_, err := store.Get(WithoutPrompts(quiet), "account")
				answered <- err
			}
			if queuedFirst {
				go ask()
				<-quiet.waits
				close(fake.show)
				<-fake.shown
			} else {
				close(fake.show)
				<-fake.shown
				go ask()
			}

			err := <-answered

			require.ErrorIs(t, err, ErrLocked)
			assert.Contains(t, Advice(err), "prompt")
			close(fake.answer)
			require.NoError(t, <-person)
		})
	}
}

// A keyring that is not the default one may be the person's own: no second one is made beside it.
func TestNoKeyringIsMadeWhereThereIsOne(t *testing.T) {
	custody, fake := newTestSecretCustody(t)
	fake.alias, fake.others, fake.answers = "", []string{otherKeyring}, true

	_, err := custody.Create(context.Background(), NewKeyID())

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errNoDefaultKeyring.sentence, Advice(err))
	assert.Zero(t, fake.prompts)
}
