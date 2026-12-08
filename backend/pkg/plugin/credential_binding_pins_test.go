package plugin

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// Two things that a start of a connection does at its load of the host's bindings (LoadCredentialBindings), pinned where nothing else
// would notice them going: which starts take the turn of the starts to read the credential records, and that a record of bindings that
// cannot be read is refused by the load itself, with its reason said, and not only later by the attach.

// Only a start that must read the credential records takes the turn of the starts to read them (readRecords): a start of a plugin that
// has no bind, or declares no slot, and a start of a connection that is bound to nothing once the plugin's bindings were read, are not
// held up by a reader that is stuck, which the test plays by holding the turn. A start of a connection that is bound does need the
// records, and waits for the turn.
func TestOnlyAStartThatMustReadTheRecordsTakesTheTurnOfTheStarts(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	noSlots := storedInventory(bindingPluginB)
	noSlots.Slots = nil
	f.install(bindingPluginB, noSlots)
	token := f.createToken(bindingPluginA, "secret-a")
	bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
	f.set(bindingPluginA, bound, api, token)
	require.NoError(t, f.attach(bindingPluginA, unbound, 0), "the plugin's bindings are read")

	turn := &f.pm.credentialBinds.reading
	require.NoError(t, turn.enter(t.Context()))
	var let sync.Once
	t.Cleanup(func() { let.Do(turn.leave) })

	for name, row := range map[string]struct{ plugin, connection string }{
		"a plugin that has no bind, as one that declares no credential capability has": {"plain", "conn"},
		"a plugin that declares no slot":                                               {bindingPluginB, "conn"},
		"a connection that is bound to nothing, once the plugin's bindings were read":  {bindingPluginA, unbound},
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- f.pm.LoadCredentialBindings(t.Context(), row.plugin, row.connection) }()

			require.NoError(t, receive(t, done, "the start, which needs no record, to go on while the turn is held"))
		})
	}

	t.Run("a connection that is bound needs the records, and waits for the turn", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		before := waitersIn("(*credentialBinds).readRecords")
		done := make(chan error, 1)
		go func() { done <- f.pm.LoadCredentialBindings(ctx, bindingPluginA, bound) }()
		awaitMoreWaiters(t, before)

		cancel()

		require.ErrorIs(t, receive(t, done, "the start that waited for the turn"), context.Canceled)
	})
}

// A record of bindings that the host cannot read refuses the start of its connection at the load of the bindings, which the controller
// makes before the start is registered, so that nothing is asked of the plugin or stopped for it and the reason is said: a fixed one,
// and nothing of the connection. The attach refuses it too, but later, once a client that the attach would replace is stopped and the
// reason is not said.
func TestAStartOfAConnectionWhoseRecordCannotBeReadIsRefusedByItsLoadAndTheReasonIsSaid(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	readable, foreign := bindingConnection("readable"), bindingConnection("foreign")
	f.set(bindingPluginA, readable, api, token)
	view, err := f.records.OwnerView(t.Context(), bindingPluginA)
	require.NoError(t, err)
	require.NoError(t, view.Put(t.Context(), credentialstore.Record{
		ID: bindingRecordID(bindingPluginA, foreign), Kind: credentialstore.KindBinding, Meta: map[string]string{"format": "3"},
	}.WithSecret(encodeBindingSecret(foreign, map[string]credentialhost.CredentialID{api: token}, nil))))
	f.restart()

	err = f.pm.LoadCredentialBindings(t.Context(), bindingPluginA, foreign)

	require.Equal(t, resource.ErrCredentialRequired, err, "the load refuses the start of the connection whose record cannot be read")
	require.Contains(t, f.said(), string(StoredReasonRecordUnreadable), "and says why")
	require.NotContains(t, f.said(), foreign, "without the connection")
	require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
	require.NoError(t, f.pm.LoadCredentialBindings(t.Context(), bindingPluginA, readable), "and the load of another connection is not refused")
}
