package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// What a start does while the key of the credential store is not available, with a real plugin process and the real resource controller
// (credential_binding_index_test.go has the cases): the plugin of the ambient child, whose client falls back to what it finds itself when
// its slot has no source, with two connections, one bound and one not. The connection that is bound is refused with the class that says the
// credential store cannot be read, and the plugin makes no client for it; the one that is not is started, is attached the empty set and runs
// as it always did; and once the key is available both start normally, and the bound one is served its credential.

// requireTheBoundConnectionIsRefusedAndTheUnboundOneStarts is what the host does with the store locked: conn-1 is bound, and conn-3 is bound to
// nothing.
func requireTheBoundConnectionIsRefusedAndTheUnboundOneStarts(t *testing.T, host *bindingChain) {
	t.Helper()
	requireCode(t, "CREDENTIAL_STORE_UNREADABLE", host.start("conn-1"))
	require.NoError(t, host.start("conn-3"))

	require.Equal(t, "ambient", host.check("conn-3"), "the connection that is bound to nothing runs as it always did")
	require.Equal(t, []string{"conn-3=ambient"}, host.plugin(), "and the plugin made no client for the one that is bound: it was not started on what the plugin finds itself")
	attached := host.observer.attaches()
	require.Len(t, attached, 1, "only the connection that was started was attached a set")
	require.Equal(t, "conn-3", attached[0].connection)
	require.Empty(t, attached[0].slots, "which is the empty one")
	require.False(t, host.pm.credentialBinds.bindingsRead(credentialPluginID), "the plugin's bindings are not marked as read")
}

// requireBothStartWithTheKey is what the host does once the key is available: the bound connection takes its credential, and the other starts
// as it did.
func requireBothStartWithTheKey(t *testing.T, host *bindingChain) {
	t.Helper()
	require.NoError(t, host.start("conn-1"), "the key available, the bound connection is started")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), host.check("conn-1"), "and is served its credential")
	require.NoError(t, host.start("conn-3"))
	require.Equal(t, "ambient", host.check("conn-3"))
	require.Equal(t, []string{"conn-3=ambient", "conn-1=ok"}, host.plugin())
	require.True(t, host.pm.credentialBinds.bindingsRead(credentialPluginID), "the plugin's bindings were read, with the key")
	require.Empty(t, host.pm.credentialBinds.provisional, "and nothing that the index decided is asked any more")
}

func TestWithTheKeyOfTheStoreNotAvailableTheUnboundConnectionOfARealPluginStartsAndTheBoundOneIsRefusedUntilItIs(t *testing.T) {
	for _, row := range unreadableStoreRows() {
		if !keyIsUnavailable(row.want) {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			c := newLoadedBindingChain(t, true)
			c.set("conn-1", c.enter("secret-1"))
			custody, restore := row.damage(t, c.cf)

			host := c.restartWith(custody)
			require.Equal(t, row.want, host.held.State(), "precondition: the store is locked for want of its key")
			requireTheBoundConnectionIsRefusedAndTheUnboundOneStarts(t, host)

			unlocked := restore()
			host.setHeld(host.cf.open(t, unlocked), unlocked)
			requireBothStartWithTheKey(t, host)
		})
	}
	t.Run("the keychain is locked and may not prompt", func(t *testing.T) {
		c := newLoadedBindingChain(t, true)
		c.set("conn-1", c.enter("secret-1"))
		keychain := &keychainCustody{Custody: c.cf.custody}
		keychain.lock()

		host := c.restartWith(keychain)
		keychain.forgetDialogs() // The fixture opens the store as a person's request would, which the host does not.
		require.Equal(t, credentialstore.LockedCustodyLocked, host.held.State())
		requireTheBoundConnectionIsRefusedAndTheUnboundOneStarts(t, host)
		require.Zero(t, keychain.raised(), "nothing asked the keychain to prompt")

		keychain.unlock()
		host.setHeld(host.cf.open(t, keychain), keychain)
		requireBothStartWithTheKey(t, host)
		require.Zero(t, keychain.raised())
	})
	t.Run("the keychain locks after the host started", func(t *testing.T) {
		c := newLoadedBindingChain(t, true)
		c.set("conn-1", c.enter("secret-1"))
		keychain := &keychainCustody{Custody: c.cf.custody}

		host := c.restartWith(keychain)
		keychain.forgetDialogs()
		require.Equal(t, credentialstore.Ready, host.held.State(), "the host started with the keychain unlocked")
		keychain.lock()
		requireTheBoundConnectionIsRefusedAndTheUnboundOneStarts(t, host)
		require.Equal(t, credentialstore.Ready, host.held.State(), "the store is Ready still: it is its key that is gone")
		require.Zero(t, keychain.raised(), "nothing asked the keychain to prompt")

		keychain.unlock()
		requireBothStartWithTheKey(t, host)
	})
}
