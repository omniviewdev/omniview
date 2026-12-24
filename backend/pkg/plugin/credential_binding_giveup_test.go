package plugin

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// A change whose caller gives up while it waits for the registration of its connection, over a real credential store, with the
// registration played by a fake: what the goroutine that finishes the change holds until the table is made, and what the removal of a
// connection does when the connection cannot be reached.

// givingUpConnection is a controller whose registration is held by a start. The first change that asks for it waits until its own
// context ends, which is a caller that gives up. The second, whose context does not end, is the goroutine that finishes that change: it
// waits until the test frees the registration. Every other change is made at once.
type givingUpConnection struct {
	calls   atomic.Int32
	asked   chan struct{}
	freed   chan struct{}
	freedBy sync.Once
}

func newGivingUpConnection() *givingUpConnection {
	return &givingUpConnection{asked: make(chan struct{}), freed: make(chan struct{})}
}

// free is the start that held the registration letting go.
func (g *givingUpConnection) free() { g.freedBy.Do(func() { close(g.freed) }) }

func (g *givingUpConnection) ChangeConnectionCredentials(
	ctx context.Context, _, _ string, change func(context.Context) error,
) (bool, error) {
	switch g.calls.Add(1) {
	case 1:
		close(g.asked)
		<-ctx.Done()
		return false, ctx.Err()
	case 2:
		<-g.freed
	}
	return false, change(ctx)
}

func (*givingUpConnection) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return false, nil
}

func (*givingUpConnection) ConnectionStarted(string, string) bool { return false }

// users is how many changes hold the writers' lock of the plugin's connection or wait for it.
func (l *bindingLocks) users(pluginID, connectionID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.held[pluginID+"\x00"+connectionID]; entry != nil {
		return entry.users
	}
	return 0
}

// The goroutine that finishes a change for a caller that gave up has the turn of the change at the writers' lock of its connection
// until the table is made: a second change of the connection waits for it, reads the table with the first in it, and so the records
// and the table hold both. A second change that read the table before the first was in it would write the connection's record
// without the slot of the first, and the first would be lost from the records.
func TestAChangeThatTheCallerGaveUpOnKeepsTheTurnOfItsConnectionUntilItsTableIsMade(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	one := bindingConnection("one")
	registration := newGivingUpConnection()
	t.Cleanup(registration.free)
	f.pm.credentialBinds.changes = registration
	ctx, giveUp := context.WithCancel(t.Context())
	first := make(chan changeAnswer, 1)
	go func() {
		outcome, err := f.pm.SetCredentialBinding(ctx, bindingPluginA, one, bindingSlotNarrow, login, BindingApplyAtNextStart)
		first <- changeAnswer{outcome, err}
	}()
	receive(t, registration.asked, "the first change to be in the records and wait for the registration")

	giveUp()

	got := receive(t, first, "the first change, whose caller gave up")
	require.ErrorIs(t, got.err, context.Canceled)
	require.Equal(t, BindingSavedForNextStart, got.outcome.Applied)
	second := make(chan error, 1)
	go func() {
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyAtNextStart)
		second <- err
	}()
	require.Eventually(t, func() bool { return f.pm.credentialBinds.writers.users(bindingPluginA, one) == 2 }, 30*time.Second, time.Millisecond,
		"the second change to wait for the turn of the connection, which the first holds")
	require.Len(t, f.listed(bindingPluginA, one), 1, "it has written nothing: the records hold the first change alone")
	require.Nil(t, f.table(bindingPluginA, one), "and the table does not have the first change while the registration is held")

	registration.free()

	require.NoError(t, receive(t, second, "the second change"))
	require.Equal(t, []CredentialBinding{
		{Plugin: bindingPluginA, Connection: one, Slot: api, Credential: token},
		{Plugin: bindingPluginA, Connection: one, Slot: bindingSlotNarrow, Credential: login},
	}, f.listed(bindingPluginA, one), "the records hold both slots")
	require.Equal(t, map[string]credentialhost.CredentialID{api: token, bindingSlotNarrow: login}, f.table(bindingPluginA, one), "and so does the table")
}

// The removal of a connection that cannot be reached takes the connection's entry out of the table all the same: a connection that is
// created again under the ID would be attached what the removed one was bound to.
func TestTheRemovalOfAConnectionThatCannotBeReachedTakesItsEntryOutOfTheTable(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	f.pm.credentialBinds.changes = &unreachableConnection{err: context.Canceled}

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, one)

	require.Empty(t, f.listed(bindingPluginA, one), "the record is removed")
	require.Nil(t, f.table(bindingPluginA, one), "and so is the entry of the table")
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, one))
	require.Empty(t, f.said(), "and nothing is said of a removal that was made")
}
