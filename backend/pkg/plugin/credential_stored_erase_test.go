package plugin

import (
	"bytes"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The erase that an uninstall makes of a plugin's records (CredentialRecords.OnPluginUninstalled) and the writes of the stored
// credentials that a user can have under way at the time. The erase and the writes take one gate, so that a write is either
// finished before the erase, and erased with the rest, or comes after it and finds the plugin's records gone. The uninstall
// unloads the plugin before it erases, which retires the plugin's bind: the tests do that (storedFixture.unbind) as the uninstall does.

// lateWrite is one of the writes that a user can have under way when the plugin is uninstalled.
type lateWrite struct {
	// name is the method of StoredCredentials, which is what a goroutine that runs it has in its stack.
	name string
	// call is the call of the store that ends the write, which a test holds up.
	call string
	run  func() error
	// after is what the write answers when it comes after the erase: nil is a report that is dropped, which is what a rejection
	// of a lease of a credential that is gone is.
	after error
}

// lateWriteNames are the writes of the stored credentials, by the names of their methods.
func lateWriteNames() []string { return []string{"Create", "Replace", "Rename", "Reject", "Delete"} }

// lateScenario is a plugin with a credential that it holds a lease of, over a store whose calls a test can hold up.
type lateScenario struct {
	t      *testing.T
	f      *storedFixture
	store  *hookedStore
	id     credentialhost.CredentialID
	handle []byte
}

func newLateScenario(t *testing.T) *lateScenario {
	t.Helper()
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle := bytes.Clone(lease.Handle)
	f.stored.Release(lease)
	return &lateScenario{t: t, f: f, store: f.hooked(), id: id, handle: handle}
}

// write is the write of that name, as the user's call of it.
func (s *lateScenario) write(name string) lateWrite {
	ctx := s.t.Context()
	late := NewCredential{Type: tokenOf(storedPluginA), Label: "late", Material: tokenMaterial("secret-late")}
	switch name {
	case "Create":
		return lateWrite{name, "put", func() error { _, err := s.f.stored.Create(ctx, storedPluginA, late); return err }, ErrCredentialPluginNotBound}
	case "Replace":
		return lateWrite{name, "put", func() error {
			_, err := s.f.stored.Replace(ctx, storedPluginA, s.id, late.Material)
			return err
		}, ErrCredentialNotFound}
	case "Rename":
		return lateWrite{name, "put", func() error { return s.f.stored.Rename(ctx, storedPluginA, s.id, late.Label) }, ErrCredentialNotFound}
	case "Reject":
		return lateWrite{name, "put", func() error { return s.f.stored.Reject(ctx, who(storedPluginA), s.id, s.handle, 1) }, nil}
	default:
		return lateWrite{name, "delete", func() error { return s.f.stored.Delete(ctx, storedPluginA, s.id) }, ErrCredentialNotFound}
	}
}

// uninstalling is what an uninstall does before it erases: it unloads the plugin, which retires its bind.
func (s *lateScenario) uninstalling() { s.f.unbind(storedPluginA) }

// erase is the erase of the plugin's records, as the uninstall makes it, on a goroutine of its own.
func (s *lateScenario) erase() <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.f.records.OnPluginUninstalled(s.t.Context(), storedPluginA) }()
	return done
}

// requireNothingLeft requires that the uninstalled plugin has no record in the store, that nothing is owed, and that the same
// plugin installed and bound again under the same ID is served nothing of what it had.
func (s *lateScenario) requireNothingLeft() {
	t := s.t
	t.Helper()
	left, err := s.f.store.List(t.Context(), storedPluginA, "")
	require.NoError(t, err)
	require.Empty(t, left, "the store holds no record of the uninstalled plugin")
	require.Empty(t, owedOnDisk(t, s.f.svc.Root()), "and no erasure is owed")

	s.f.bind(storedPluginA)
	_, err = s.f.lease(storedPluginA, s.id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the plugin installed again is served nothing of the credential")
	infos, err := s.f.stored.List(t.Context(), storedPluginA)
	require.NoError(t, err)
	require.Empty(t, infos, "and has no credential")
}

func TestAnEraseWaitsForAWriteThatIsUnderWayAndErasesWhatTheWriteMade(t *testing.T) {
	for _, name := range lateWriteNames() {
		t.Run(name, func(t *testing.T) {
			s := newLateScenario(t)
			write := s.write(name)
			parked := s.store.parkWrite(t, write.call)
			written := writer(func() (struct{}, error) { return struct{}{}, write.run() })
			receive(t, parked.entered, "the write is inside the store's call, and holds the gate")
			s.uninstalling()

			erased := s.erase()
			waited := waitsAtTheGate(t, "(*CredentialRecords).OnPluginUninstalled", func() bool { return len(erased) > 0 })
			parked.release()

			require.NoError(t, receive(t, written, "the write").err, "the write that was under way is finished, and not refused")
			require.NoError(t, receive(t, erased, "the erase"))
			s.requireNothingLeft()
			require.True(t, waited, "the erase waited for the write that was under way")
		})
	}
}

func TestAWriteThatComesWhileAnEraseIsUnderWayWaitsForItAndFindsThePluginsRecordsGone(t *testing.T) {
	for _, name := range lateWriteNames() {
		t.Run(name, func(t *testing.T) {
			s := newLateScenario(t)
			write := s.write(name)
			parked := s.store.parkErase(t)
			s.uninstalling()
			erased := s.erase()
			receive(t, parked.entered, "the erase is inside the store's erase, and holds the gate")

			written := writer(func() (struct{}, error) { return struct{}{}, write.run() })
			waited := waitsAtTheGate(t, "(*StoredCredentials)."+name, func() bool { return len(written) > 0 })
			parked.release()

			answer := receive(t, written, "the write").err
			require.NoError(t, receive(t, erased, "the erase"))
			if write.after == nil {
				require.NoError(t, answer)
			} else {
				require.ErrorIs(t, answer, write.after, "the write is refused with a typed error, and writes nothing")
			}
			s.requireNothingLeft()
			require.True(t, waited, "the write waited for the erase that was under way")
		})
	}
}

func TestWhileAnEraseHoldsTheGateNoReadOfAnyPluginWaitsForIt(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	idA := f.createToken(storedPluginA, "secret-of-a")
	idB := f.createToken(storedPluginB, "secret-of-b")
	store := f.hooked()
	parked := store.parkErase(t)
	f.unbind(storedPluginA)
	erased := make(chan error, 1)
	go func() { erased <- f.records.OnPluginUninstalled(t.Context(), storedPluginA) }()
	receive(t, parked.entered, "the erase is inside the store's erase, and holds the gate")

	completes(t, "the reads are answered while the erase holds the gate", func() {
		text := func(plugin string, id credentialhost.CredentialID) string {
			lease, err := f.lease(plugin, id)
			if err != nil {
				t.Error("the lease was refused:", err)
				return ""
			}
			defer f.stored.Release(lease)
			return string(lease.Material["token"])
		}
		assert.Equal(t, "secret-of-b", text(storedPluginB, idB), "the lease of another plugin's credential")
		_, ok := f.stored.Current(t.Context(), who(storedPluginB), idB)
		assert.True(t, ok, "its current lease")
		snapshot, cancel, err := f.stored.Subscribe(t.Context(), who(storedPluginB), idB, func(credential.Replacement) {})
		if err != nil {
			t.Error("the subscription was refused:", err)
		} else {
			defer cancel()
			assert.EqualValues(t, 1, snapshot.Revision, "a subscription to it")
		}
		infos, err := f.stored.List(t.Context(), storedPluginB)
		if err != nil {
			t.Error("the list was refused:", err)
		}
		assert.Len(t, infos, 1, "and its list")
		assert.Equal(t, "secret-of-a", text(storedPluginA, idA), "and the plugin whose records are being erased reads what the store still has")
	})

	parked.release()
	require.NoError(t, receive(t, erased, "the erase"))
}

func TestAnUninstallOfThePluginWaitsForAWriteThatIsUnderWayAndErasesAllOfItsCredentials(t *testing.T) {
	cf := newCredentialStoreFixtureFor(t, uninstalledPlugin)
	f := storedOver(t, cf, uninstalledPlugin)
	id := f.createToken(uninstalledPlugin, "secret-of-flux")
	store := f.hooked()
	cf.pm.AddUninstallObserver(f.records)
	parked := store.parkWrite(t, "put")
	replaced := writer(func() (uint64, error) {
		return f.stored.Replace(t.Context(), uninstalledPlugin, id, tokenMaterial("secret-late-of-flux"))
	})
	receive(t, parked.entered, "the replacement is inside the store's write, and holds the gate")

	uninstalled := make(chan error, 1)
	go func() {
		_, err := cf.pm.UninstallPlugin(uninstalledPlugin)
		uninstalled <- err
	}()
	waited := waitsAtTheGate(t, "(*CredentialRecords).OnPluginUninstalled", func() bool { return len(uninstalled) > 0 })
	parked.release()

	require.NoError(t, receive(t, replaced, "the replacement").err)
	require.NoError(t, receive(t, uninstalled, "the uninstall"))
	left, err := f.store.List(t.Context(), uninstalledPlugin, "")
	require.NoError(t, err)
	require.Empty(t, left, "no record of the uninstalled plugin is left")
	require.Empty(t, owedOnDisk(t, f.svc.Root()))
	require.Empty(t, filesHolding(t, f.svc.Root(), "secret-late-of-flux"))
	require.True(t, waited, "the uninstall waited for the write that was under way")
}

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
	require.NoError(t, f.stored.Rename(ctx, storedPluginA, id, "renamed"))
	secrets.requireWiped(t, "Rename")
	_, err = f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two-"+storedSentinel))
	require.NoError(t, err)
	secrets.requireWiped(t, "Replace")
	lease, err = f.stored.Lease(ctx, who(storedPluginA), id)
	require.NoError(t, err)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, lease.Handle, lease.Revision))
	f.stored.Release(lease)
	secrets.requireWiped(t, "Reject of the current lease")
	require.NoError(t, f.stored.Delete(ctx, storedPluginA, id))
	secrets.requireWiped(t, "Delete")
	_, err = f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "new", Material: tokenMaterial("secret-three-" + storedSentinel)})
	require.NoError(t, err)
	secrets.requireWiped(t, "Create")
}
