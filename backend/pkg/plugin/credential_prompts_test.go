package plugin

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// Only what a person asked of the credentials through the credential service may let the keychain prompt (CredentialRecords). The
// sites that are not such a request are tried here, each at the two places where the answer is seen: the source of the stores that
// the records ask for, and the custody that the store asks for its key. Each of them is handed a context under which a custody may
// prompt, and the site is what takes that away.

// promptNotes notes, for each store that the records were asked for and each key that a custody was asked for, whether the context
// of the ask lets a custody prompt.
type promptNotes struct {
	mu      sync.Mutex
	stores  []bool
	custody []bool
}

func (p *promptNotes) noteStore(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stores = append(p.stores, keycustody.PromptsAllowed(ctx))
}

func (p *promptNotes) noteCustody(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.custody = append(p.custody, keycustody.PromptsAllowed(ctx))
}

// forget drops what was noted, so that what a test does to get ready is not counted.
func (p *promptNotes) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stores, p.custody = nil, nil
}

// watch puts a note in front of the source of the records' stores.
func (p *promptNotes) watch(records *CredentialRecords) {
	inner := records.storeFor
	records.storeFor = func(ctx context.Context) (recordStore, error) {
		p.noteStore(ctx)
		return inner(ctx)
	}
}

// notedCustody is a custody that notes the context of every ask for a key, and answers as the one it wraps does.
type notedCustody struct {
	keycustody.Custody
	notes *promptNotes
}

func (c notedCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.notes.noteCustody(ctx)
	return c.Custody.Open(ctx, scope)
}

func (c notedCustody) Create(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.notes.noteCustody(ctx)
	return c.Custody.Create(ctx, scope)
}

func (c notedCustody) Delete(ctx context.Context, scope keycustody.KeyID) error {
	c.notes.noteCustody(ctx)
	return c.Custody.Delete(ctx, scope)
}

// require says that every ask that was noted lets a custody prompt, or none does, as want says; that the records were asked for a
// store at all; and, when the site must reach the custody, that the custody was asked for a key.
func (p *promptNotes) require(t *testing.T, want, reachesCustody bool) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.NotEmpty(t, p.stores, "the site asked for the store")
	for _, allowed := range slices.Concat(p.stores, p.custody) {
		require.Equal(t, want, allowed, "whether a custody may prompt under the context that the ask was made with")
	}
	if reachesCustody {
		require.NotEmpty(t, p.custody, "the site reached the custody, which is where the keychain would prompt")
	}
}

// requireNone says that nothing asked the records for a store, nor a custody for a key, since the notes were forgotten.
func (p *promptNotes) requireNone(t *testing.T) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.Empty(t, p.stores, "the site asked for no store")
	require.Empty(t, p.custody, "and the custody for no key")
}

func TestWhatRunsWithoutAPersonsRequestNeverLetsTheKeychainPrompt(t *testing.T) {
	ctx := context.Background() // A context under which a custody may prompt: the site is what takes that away.
	for name, site := range map[string]func(*storedFixture){
		"the status of the store":                       func(f *storedFixture) { f.records.status(ctx) },
		"the settle of the erasures owed, at the start": func(f *storedFixture) { _ = f.records.settleOwed(ctx) },
		"the settle of what an install is owed":         func(f *storedFixture) { _ = f.records.settleOwner(ctx, storedPluginA) },
		"the uninstall observer":                        func(f *storedFixture) { _ = f.records.OnPluginUninstalled(ctx, storedPluginA) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newStoredFixture(t, storedPluginA)
			require.NoError(t, f.records.record(storedPluginA), "an erasure is owed, so that a settle has something to ask the store for")
			var notes promptNotes
			notes.watch(f.records)

			site(f)

			notes.require(t, false, false)
		})
	}
}

// promptedFixture is a host that has stored a credential of a plugin, and whose custody notes the context of every ask for a key.
func promptedFixture(t *testing.T) (*storedFixture, credentialhost.CredentialID, *promptNotes) {
	t.Helper()
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "a-secret")
	notes := &promptNotes{}
	f.custody = notedCustody{Custody: f.custody, notes: notes}
	f.start() // The host starts again over the files, with its store keyed through the custody that notes.
	notes.watch(f.records)
	notes.forget()
	return f, id, notes
}

// A plugin asks for its credential when it likes, and the keychain would raise its dialog for the user at that moment, and keep
// every other use of the credential records waiting behind it, for as long as the user takes: so everything that is read or reported
// on behalf of a plugin never lets the keychain prompt, and answers what a custody that is locked is answered.
func TestEveryReadThatIsMadeForAPluginNeverLetsTheKeychainPrompt(t *testing.T) {
	ctx := context.Background() // A context under which a custody may prompt.
	rejected := func(f *storedFixture, id credentialhost.CredentialID, usable bool) {
		lease, err := f.stored.Lease(ctx, who(storedPluginA), id)
		require.NoError(t, err)
		handle, revision := slices.Clone(lease.Handle), lease.Revision
		f.stored.Release(lease)
		if !usable {
			handle = []byte("not the handle of the lease")
		}
		require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, revision))
	}
	for name, site := range map[string]func(*storedFixture, credentialhost.CredentialID){
		"a lease": func(f *storedFixture, id credentialhost.CredentialID) {
			lease, err := f.stored.Lease(ctx, who(storedPluginA), id)
			require.NoError(t, err)
			f.stored.Release(lease)
		},
		"the current lease": func(f *storedFixture, id credentialhost.CredentialID) {
			_, ok := f.stored.Current(ctx, who(storedPluginA), id)
			require.True(t, ok)
		},
		"the snapshot of a subscription": func(f *storedFixture, id credentialhost.CredentialID) {
			_, cancel, err := f.stored.Subscribe(ctx, who(storedPluginA), id, func(credential.Replacement) {})
			require.NoError(t, err)
			cancel()
		},
		"the report of a rejection that is dropped":  func(f *storedFixture, id credentialhost.CredentialID) { rejected(f, id, false) },
		"the report of a rejection that is acted on": func(f *storedFixture, id credentialhost.CredentialID) { rejected(f, id, true) },
	} {
		t.Run(name, func(t *testing.T) {
			f, id, notes := promptedFixture(t)
			notes.forget() // What the fixture did to get ready, and what the site does to get ready for itself, is not the site.

			site(f, id)

			notes.require(t, false, true)
		})
	}
}

// What a person asks of the credentials may prompt: it is how a keychain that is locked is unlocked, and nobody waits at the dialog but
// the person who caused it.
func TestWhatAPersonAsksOfTheCredentialsMayPrompt(t *testing.T) {
	f, id, notes := promptedFixture(t)

	_, err := f.stored.List(context.Background(), storedPluginA)
	require.NoError(t, err)
	_, err = f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("another-secret"))
	require.NoError(t, err)

	notes.require(t, true, true)
}

func TestTheStartOfAConnectionReadsItsBindingsWithoutPrompts(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	f.restart()
	var notes promptNotes
	notes.watch(f.records)

	require.NoError(t, f.pm.LoadCredentialBindings(context.Background(), bindingPluginA, one))

	notes.require(t, false, false)
}

// A connection that is removed is removed by a caller whose context never ends (the controller runs it so, because the removal was
// made whatever the caller does), so that a keychain that prompted would be waited for as long as it took. The removal asks nothing of
// the store, so that no custody is asked for a key and none prompts: it is written down, and the next read of the plugin's bindings
// makes it, which a start does without prompts.
func TestRemovingAConnectionAsksNoStoreAndTheStartThatMakesItNeverLetsTheKeychainPrompt(t *testing.T) {
	cf := newCredentialStoreFixtureFor(t)
	notes := &promptNotes{}
	f := &bindingFixture{t: t, cf: cf, custody: notedCustody{Custody: cf.custody, notes: notes}, fakes: make(map[string]*credentialClientFake)}
	f.wire(cf.pm)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	notes.watch(f.records)
	notes.forget()

	f.pm.ForgetCredentialBindings(context.Background(), bindingPluginA, one)

	notes.requireNone(t)
	require.Equal(t, []string{removalOf(bindingPluginA, one)}, unbindOnDisk(t, cf.svc.Root()), "it is written down")
	require.NoError(t, f.pm.LoadCredentialBindings(context.Background(), bindingPluginA, one), "and the start that follows makes it")
	notes.require(t, false, true)
	require.Empty(t, f.listed(bindingPluginA, one), "the binding of a connection that was removed is removed")

	// A custody that would have prompted answers locked, and the removal is owed all the same: the next read of the plugin's bindings that
	// the store allows makes it.
	two := bindingConnection("two")
	f.set(bindingPluginA, two, api, token)
	cf.custody.fail(keycustody.ErrLocked)
	f.pm.ForgetCredentialBindings(context.Background(), bindingPluginA, two)
	require.Equal(t, []string{removalOf(bindingPluginA, two)}, unbindOnDisk(t, cf.svc.Root()))
	cf.custody.fail(nil)
	require.Empty(t, f.listed(bindingPluginA, two))
	require.Empty(t, unbindOnDisk(t, cf.svc.Root()))
}
