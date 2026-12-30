package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What ends a pin with the record of the binding that holds it, and what a store that cannot be opened does to the first use that would
// have recorded one.

func TestTheUninstallOfAPluginErasesTheRecordThatHoldsAPinAndAPluginInstalledAgainStartsWithNone(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	ctx := t.Context()
	require.NoError(t, b.admitTarget(ctx, f.use(connection, pinOrigins(t, "https://one.example.test:6443")), id, nil, true))
	require.Equal(t, "2", f.pinFormat())

	_, err := f.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)

	b.mu.Lock()
	_, held := b.pins[bindingPluginA]
	b.mu.Unlock()
	require.False(t, held, "the manager holds no pin of the plugin")
	require.Empty(t, f.summaries(bindingPluginA), "and the store holds no record that held one")

	installPluginFixture(t, f.pm, bindingPluginA, []string{credential.PluginID}, true)
	f.load(bindingPluginA)
	again := f.createToken(bindingPluginA, "token-two")
	f.set(bindingPluginA, connection, pinnedSlot, again)
	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, again)
	require.False(t, pinned, "a plugin installed again binds the same connection with no pin")
	require.NoError(t, b.admitTarget(ctx, f.use(connection, pinOrigins(t, "https://two.example.test:6443")), again, nil, true),
		"and what it reports first is what is pinned")
}

func TestTheResetOfTheCredentialStoreEndsEveryPin(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	require.NoError(t, b.admitTarget(t.Context(), f.use(connection, pinOrigins(t, "https://one.example.test:6443")), id, nil, true))

	reset, err := f.pm.ResetCredentialStore(t.Context())

	require.NoError(t, err)
	require.True(t, reset.Began)
	b.mu.Lock()
	pins := len(b.pins)
	b.mu.Unlock()
	require.Zero(t, pins, "the manager holds no pin")
	require.NoFileExists(t, f.cf.svc.Root()+"/"+storeFileName, "and the records that held them are gone with the store")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned)
}

// A connection that the controller removed while the store could not be opened is owed the removal of its record, which is made when the
// store can be: the pin goes with it, and the connection of the same ID is bound again, if it is, without one.
func TestAnOwedRemovalOfAConnectionsBindingsErasesTheRecordThatHoldsItsPin(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	id := f.createToken(bindingPluginA, "token-one")
	connection := bindingConnection("one")
	f.set(bindingPluginA, connection, pinnedSlot, id)
	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	require.NoError(t, f.pm.credentialBinds.admitTarget(t.Context(), f.use(connection, pinOrigins(t, "https://one.example.test:6443")), id, nil, true))
	require.Equal(t, "2", f.pinFormat())
	keychain.lock()
	f.restart()
	keychain.forgetDialogs()

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, connection)
	require.Len(t, unbindOnDisk(t, f.cf.svc.Root()), 1, "the removal is owed: the store cannot be opened")
	keychain.unlock()
	f.pm.settleOwedAtStart(t.Context())

	require.Empty(t, unbindOnDisk(t, f.cf.svc.Root()), "the removal was made")
	require.Empty(t, f.summaries(bindingPluginA), "and the record that held the pin is gone")
}

// A first use that would record a pin cannot be served while the store cannot be opened: nothing is served for a use whose pin is not
// recorded, as no credential is served for one whose material cannot be read, and the table holds no pin that the record does not.
func TestTheFirstUseOfABindingWhileTheStoreCannotBeOpenedIsRefusedAndPinsNothing(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	custody, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
	defer restore()
	f.custody = custody
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State())

	err := b.admitTarget(t.Context(), f.use(connection, pinOrigins(t, "https://one.example.test:6443")), id, nil, true)

	require.Error(t, err, "the use is not served")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "and the table holds no pin")
	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection), "it is no refusal of a target")
}
