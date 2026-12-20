package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The removals that a removed connection leaves owed are skipped only when the host knows that its plugin holds no record of bindings
// (CredentialRecords.knowsNoBindings). These tests are the places where a wrong answer would skip a removal that is owed, each seen through
// what a person sees: a connection that is created under the ID of one that was removed starts with nothing bound to it, and the
// obligation that makes it so is on the disk until it is made.

// requireStartsWithNothingBound requires that a connection created under the ID of one that was removed starts with none of what the
// removed one was bound to, and that the record that held it is gone from the store and the list.
func (r *removalFixture) requireStartsWithNothingBound(plugin, connection string, epoch uint64) {
	r.t.Helper()
	require.NoError(r.t, r.attach(plugin, connection, epoch), "the connection created under the ID is not refused")
	attached := r.attached(plugin)
	require.NotEmpty(r.t, attached)
	require.Empty(r.t, attached[len(attached)-1].slots, "and starts with none of what the removed connection was bound to")
	require.False(r.t, r.holdsBindingOf(plugin, connection), "its record is gone from the store")
	require.Empty(r.t, unbindOnDisk(r.t, r.cf.svc.Root()), "and nothing is owed any more")
}

// plantAtStoreName puts a directory that is not empty at a name of the store's files that its reset erases first: the one failure of the
// file system that a test can plant, which makes the reset fail after it began and before it erased the store file. The function that it
// returns takes the directory away.
func plantAtStoreName(t *testing.T, root string) func() {
	t.Helper()
	blocker := filepath.Join(root, storeOldFileName)
	require.NoError(t, os.RemoveAll(blocker))
	require.NoError(t, os.MkdirAll(filepath.Join(blocker, "inner"), 0o700))
	return func() { require.NoError(t, os.RemoveAll(blocker)) }
}

// The uninstall of a plugin ends that plugin's records and no other's: the removal of a connection of another plugin that holds a record is
// owed all the same, and the connection created under its ID starts with nothing.
func TestAnUninstallOfOnePluginLeavesTheRemovalOfAnotherPluginsConnectionOwed(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	gone, removed := bindingConnection("gone"), bindingConnection("removed")
	f.set(bindingPluginA, gone, api, f.createToken(bindingPluginA, "secret-a"))
	f.set(bindingPluginB, removed, api, f.createToken(bindingPluginB, "secret-b"))
	f.restart()
	r := &removalFixture{bindingFixture: f, keychain: keychain, removed: removed, kept: gone}
	r.pm.settleOwedAtStart(t.Context())
	known, owners := r.knownOwners()
	require.True(t, known, "the host listed the records when it started")
	require.Equal(t, []string{bindingPluginA, bindingPluginB}, owners, "precondition: both plugins hold a record")

	_, err := r.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginB, removed)

	require.Equal(t, []string{removalOf(bindingPluginB, removed)}, unbindOnDisk(t, r.cf.svc.Root()),
		"the other plugin still holds the record, so its removal is written down")
	r.requireStartsWithNothingBound(bindingPluginB, removed, 0)
}

// The owner of a record that fails authentication is one that holds a record: the host learns it from the listing that it makes when it
// starts, which lists the record as damaged, and the removal of the connection that the record belongs to is owed, so that the connection
// created under its ID is not refused as one whose record is damaged, and starts with nothing.
func TestTheOwnerOfADamagedRecordOfBindingsIsOneThatHoldsARecordWhenTheHostStarts(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	damaged := bindingConnection("damaged")
	f.set(bindingPluginA, damaged, api, f.createToken(bindingPluginA, "secret-a"))
	f.restart()
	damagingOver(f).mark(bindingRecordID(bindingPluginA, damaged))
	r := &removalFixture{bindingFixture: f, removed: damaged}
	r.pm.settleOwedAtStart(t.Context())

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, damaged)

	require.Equal(t, []string{removalOf(bindingPluginA, damaged)}, unbindOnDisk(t, r.cf.svc.Root()),
		"the plugin holds a record, the damaged one, so the removal is written down")
	r.requireStartsWithNothingBound(bindingPluginA, damaged, 0)
}

// A reset that began and did not finish leaves records in the store that it did not erase, so that the host no longer knows which owners
// hold one: the removal of a connection is written down, and the connection created under its ID starts with nothing.
func TestAResetThatBeganAndDidNotFinishLeavesTheRemovalOfAConnectionOwed(t *testing.T) {
	r := newRemovalFixture(t, false)
	r.pm.settleOwedAtStart(t.Context())
	known, owners := r.knownOwners()
	require.True(t, known)
	require.Equal(t, []string{bindingPluginA}, owners, "precondition: the plugin holds a record")
	takeAway := plantAtStoreName(t, r.cf.svc.Root())

	reset, err := r.pm.ResetCredentialStore(t.Context())

	require.Error(t, err, "the reset did not finish")
	require.True(t, reset.Began, "and it began")
	takeAway()
	require.True(t, r.holdsBinding(r.removed), "precondition: the store still holds the record that the reset did not erase")

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()),
		"the host does not know that the plugin holds none, so the removal is written down")
	r.requireStartsWithNothingBound(bindingPluginA, r.removed, 0)
}

// A reset that began and did not finish keeps the removals that were owed, on the list: the store's files that it did not erase still
// hold the records that they are owed for, and the connection created under the ID starts with nothing once the next read has made them.
func TestAResetThatBeganAndDidNotFinishKeepsTheRemovalsOwed(t *testing.T) {
	r := newRemovalFixture(t, true)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "precondition: the removal is owed")
	takeAway := plantAtStoreName(t, r.cf.svc.Root())

	reset, err := r.pm.ResetCredentialStore(t.Context())

	require.Error(t, err, "the reset did not finish")
	require.True(t, reset.Began, "and it began")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()),
		"what the reset did not erase is still owed what it was owed")
	takeAway()
	r.keychain.unlock()

	r.requireStartsWithNothingBound(bindingPluginA, r.removed, 0)
	require.NoError(t, r.attach(bindingPluginA, r.kept, 1))
	require.Equal(t, []string{api}, r.attached(bindingPluginA)[1].slots, "while the plugin's other connection is bound as it was")
}

// The writers' lock that a removal takes without waiting is held against whoever comes later: a second removal of the same connection waits
// for it, and gives up with its context, so that it does not take the connection's entry out of the table while the first, which holds the
// lock until the table is made, is still at it.
func TestARemovalOfAConnectionWaitsForTheRemovalOfTheSameConnectionThatHoldsItsLock(t *testing.T) {
	r := newRemovalFixture(t, false)
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the table holds the connection's bindings")
	require.True(t, r.pm.BindsCredentialSources(bindingPluginA, r.kept))
	changes := newParkedChanges(t)
	r.pm.credentialBinds.changes = changes
	first := run(func() struct{} {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept)
		return struct{}{}
	})
	receive(t, changes.entered, "the first removal holds the lock, and waits for the registration of its connection")
	gaveUp, cancel := context.WithCancel(t.Context())
	cancel()

	r.pm.ForgetCredentialBindings(gaveUp, bindingPluginA, r.kept)

	require.True(t, r.pm.BindsCredentialSources(bindingPluginA, r.kept),
		"the second removal waited for the lock and gave up with its context: it did not take the entry out of the table")
	changes.release()
	receive(t, first, "the first removal")
	require.False(t, r.pm.BindsCredentialSources(bindingPluginA, r.kept), "which takes it out once it has the registration")
}
