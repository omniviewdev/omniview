package plugin

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// A write of a plugin's bindings, a set or a clear, obeys the rule of every write of the plugin's records (credential_uninstall.go) when
// the plugin is uninstalled. Either it is under way when the uninstall erases the records, and is finished first and erased with the
// rest, or it comes after the erase and is refused with a typed error, and writes nothing. Once the erase has answered, no record of a
// binding of the plugin is written until the plugin is installed and bound again, and a plugin installed again lists no binding and is
// started with nothing bound. Over a real store, with the uninstall of the manager and the plugins' processes faked.

// lateBinding is a write of a binding that a user can have under way when the plugin is uninstalled.
type lateBinding struct {
	name string
	run  func() (BindingOutcome, error)
}

// lateBindingNames are the writes of bindings that make a record: a set of a connection that has none, and a clear of one of the two
// slots of a connection, which writes its record again with the slot that is left.
func lateBindingNames() []string { return []string{"Set", "Clear"} }

// erasedBindings is a plugin with a connection bound to two slots and another that is bound to nothing, over a store whose calls a test
// can hold up.
type erasedBindings struct {
	*bindingFixture
	token, login credentialhost.CredentialID
	one, two     string
	store        *hookedStore
}

func newErasedBindings(t *testing.T) *erasedBindings {
	t.Helper()
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	e := &erasedBindings{bindingFixture: f, one: bindingConnection("one"), two: bindingConnection("two")}
	e.token, e.login = f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	f.set(bindingPluginA, e.one, api, e.token)
	f.set(bindingPluginA, e.one, bindingSlotNarrow, e.login)
	e.store = f.hooked()
	return e
}

// write is the write of that name, as the user's call of it, which saves the binding for the next start.
func (e *erasedBindings) write(name string) lateBinding {
	ctx := e.t.Context()
	if name == "Set" {
		return lateBinding{name, func() (BindingOutcome, error) {
			return e.pm.SetCredentialBinding(ctx, bindingPluginA, e.two, api, e.token, BindingApplyAtNextStart)
		}}
	}
	return lateBinding{name, func() (BindingOutcome, error) {
		return e.pm.ClearCredentialBinding(ctx, bindingPluginA, e.one, api, BindingApplyAtNextStart)
	}}
}

// uninstall is the manager's uninstall of the plugin, on a goroutine of its own.
func (e *erasedBindings) uninstall() <-chan writerResult[struct{}] {
	return writer(func() (struct{}, error) {
		_, err := e.pm.UninstallPlugin(bindingPluginA)
		return struct{}{}, err
	})
}

// requireNothingLeft requires that the uninstalled plugin has no record of a binding in the store, that nothing is owed and the table
// holds nothing of it, and that the same plugin installed again lists no binding and is attached nothing for its connections.
func (e *erasedBindings) requireNothingLeft() {
	t := e.t
	t.Helper()
	require.Empty(t, e.summaries(bindingPluginA), "the store holds no record of a binding of the plugin")
	require.Empty(t, owedOnDisk(t, e.cf.svc.Root()), "and nothing is owed")
	require.Nil(t, e.table(bindingPluginA, e.one), "the table holds nothing of its connections")
	require.Nil(t, e.table(bindingPluginA, e.two))

	e.install(bindingPluginA, bindingInventory(bindingPluginA))
	requireStartsWithNothingBound(t, e.pm, e.fakes[bindingPluginA], bindingPluginA, e.one, e.two)
}

// requireStartsWithNothingBound requires that the plugin lists no binding, and that a start of each connection is attached the set of
// no source, as a connection that was never bound is.
func requireStartsWithNothingBound(t *testing.T, pm *pluginManager, fake *credentialClientFake, plugin string, connections ...string) {
	t.Helper()
	listed, err := pm.CredentialBindings(t.Context(), plugin, "")
	require.NoError(t, err)
	require.Empty(t, listed, "a plugin installed again lists no binding")
	for _, connection := range connections {
		require.NoError(t, pm.LoadCredentialBindings(t.Context(), plugin, connection))
		require.NoError(t, pm.AttachCredentialSources(t.Context(), plugin, connection, 0))
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Len(t, fake.attached, len(connections), "every connection was attached a set")
	for _, set := range fake.attached {
		require.Empty(t, set.slots, "and none is bound to anything")
	}
}

// A write that is under way when the plugin is uninstalled holds the erase up until its record is written, and what it wrote is erased
// with the rest. It is answered as made, or, when the uninstall ran before it had its table, as refused
// (TestAWriteOfABindingThatAnUninstallOvertakesBeforeItsTableIsRefusedAndNothingIsLeft).
func TestAWriteOfABindingThatIsUnderWayWhenAnUninstallErasesLandsFirstAndIsErasedWithTheRest(t *testing.T) {
	for _, name := range lateBindingNames() {
		t.Run(name, func(t *testing.T) {
			e := newErasedBindings(t)
			write := e.write(name)
			parked := e.store.parkWrite(t, "put")
			written := writer(write.run)
			receive(t, parked.entered, "the write is inside the store's call, and holds the gate")

			uninstalled := e.uninstall()
			waited := waitsAtTheGate(t, "(*CredentialRecords).OnPluginUninstalled", func() bool { return len(uninstalled) > 0 })
			parked.release()

			if err := receive(t, written, "the write").err; err != nil {
				require.ErrorIs(t, err, ErrCredentialPluginNotBound)
			}
			require.NoError(t, receive(t, uninstalled, "the uninstall").err)
			require.True(t, waited, "the erase waited for the write that was under way")
			e.requireNothingLeft()
		})
	}
}

// parkedRegistration is a controller whose first ordering of a change is held before the change is made: the change is in the records
// and not yet in the table. No connection runs.
type parkedRegistration struct {
	parked *parkedCall
	once   sync.Once
}

func (p *parkedRegistration) ChangeConnectionCredentials(
	ctx context.Context, _, _ string, change func(context.Context) error,
) (bool, error) {
	p.once.Do(p.parked.hold)
	return false, change(ctx)
}

func (p *parkedRegistration) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return true, nil
}

func (p *parkedRegistration) ConnectionStarted(string, string) bool { return false }

// An uninstall that comes between a write's record and its table overtakes the write: the change is made again from its start, finds
// the plugin gone and is refused, and nothing of it is left.
func TestAWriteOfABindingThatAnUninstallOvertakesBeforeItsTableIsRefusedAndNothingIsLeft(t *testing.T) {
	for _, name := range lateBindingNames() {
		t.Run(name, func(t *testing.T) {
			e := newErasedBindings(t)
			parked := newParkedCall(t)
			e.pm.credentialBinds.changes = &parkedRegistration{parked: parked, once: sync.Once{}}
			written := writer(e.write(name).run)
			receive(t, parked.entered, "the change is in the records and waits for the registration")

			require.NoError(t, receive(t, e.uninstall(), "the uninstall").err)
			parked.release()

			got := receive(t, written, "the write")
			require.ErrorIs(t, got.err, ErrCredentialPluginNotBound)
			require.Zero(t, got.value, "and nothing was applied")
			e.requireNothingLeft()
		})
	}
}

// A write that comes while the uninstall erases is refused with a typed error and writes nothing: it finds the plugin not bound, which
// the uninstall retired before it erased. A clear has no earlier check than the one under the gate, and waits for it.
func TestAWriteOfABindingThatComesWhileAnUninstallErasesFindsThePluginNotBoundAndWritesNothing(t *testing.T) {
	for _, name := range lateBindingNames() {
		t.Run(name, func(t *testing.T) {
			e := newErasedBindings(t)
			write := e.write(name)
			parked := e.store.parkErase(t)
			uninstalled := e.uninstall()
			receive(t, parked.entered, "the uninstall is inside the store's erase, and holds the gate")

			written := writer(write.run)
			waited := waitsAtTheGate(t, "(*pluginManager).writeBinding", func() bool { return len(written) > 0 })
			parked.release()

			got := receive(t, written, "the write")
			require.ErrorIs(t, got.err, ErrCredentialPluginNotBound, "the write is refused with a typed error")
			require.Zero(t, got.value, "and nothing was applied")
			require.NoError(t, receive(t, uninstalled, "the uninstall").err)
			if name == "Clear" {
				require.True(t, waited, "the write waited for the erase that was under way")
			}
			e.requireNothingLeft()
		})
	}
}

// holdAfterTheRecordsErase is an uninstall observer that the manager calls after the credential records: it holds the uninstall once
// the records are erased, before the uninstall's own drop of what the manager holds of the plugin's bindings.
type holdAfterTheRecordsErase struct {
	reached chan struct{}
	release chan struct{}
	once    sync.Once
	freed   sync.Once
}

func newHoldAfterTheRecordsErase() *holdAfterTheRecordsErase {
	return &holdAfterTheRecordsErase{reached: make(chan struct{}), release: make(chan struct{})}
}

func (h *holdAfterTheRecordsErase) OnPluginUninstalled(context.Context, string) error {
	h.once.Do(func() { close(h.reached) })
	<-h.release
	return nil
}

func (h *holdAfterTheRecordsErase) let() { h.freed.Do(func() { close(h.release) }) }

// A write that is made after the records of the plugin were erased and before the uninstall has dropped the table that described them
// writes nothing: a clear of one slot of a connection that was bound to two read the table that was not dropped yet, and wrote the
// connection's record again with the slot that was left, which a plugin installed again under the ID listed as its own.
func TestAWriteOfABindingBetweenTheEraseOfAnUninstallAndItsDropOfTheTableWritesNothing(t *testing.T) {
	for _, name := range lateBindingNames() {
		t.Run(name, func(t *testing.T) {
			e := newErasedBindings(t)
			hold := newHoldAfterTheRecordsErase()
			t.Cleanup(hold.let)
			e.pm.AddUninstallObserver(hold)
			uninstalled := e.uninstall()
			receive(t, hold.reached, "the uninstall to have erased the plugin's records and not yet dropped its table")
			require.Empty(t, e.summaries(bindingPluginA), "the records of the plugin are erased")

			_, err := e.write(name).run()

			require.ErrorIs(t, err, ErrCredentialPluginNotBound, "a write in that window is refused with a typed error")
			require.Empty(t, e.summaries(bindingPluginA), "and writes no record after the erase")
			hold.let()
			require.NoError(t, receive(t, uninstalled, "the uninstall").err)
			e.requireNothingLeft()
		})
	}
}

// The erase of a plugin's records and the drop of the table that described them are one step to a writer, which takes the gate before it
// reads the table: a clear that waited for the erase finds the table gone and has nothing to clear, whatever it finds of the plugin's
// bind, and whatever the erase answered. The plugin is not unloaded here, as an uninstall unloads it, so that the bind check cannot stand
// in for the drop.
func TestAWriterThatWaitsForTheEraseOfAPluginsRecordsFindsTheTableThatDescribedThemDropped(t *testing.T) {
	for _, row := range []struct {
		name  string
		fails bool
	}{{"the erase is made", false}, {"the erase fails", true}} {
		t.Run(row.name, func(t *testing.T) {
			e := newErasedBindings(t)
			var parked *parkedCall
			if row.fails {
				parked = newParkedCall(t)
				e.store.hookErase(func(string, func() error) error { parked.hold(); return credentialstore.ErrIO })
			} else {
				parked = e.store.parkErase(t)
			}
			erased := writer(func() (struct{}, error) {
				return struct{}{}, e.records.OnPluginUninstalled(t.Context(), bindingPluginA)
			})
			receive(t, parked.entered, "the erase is inside the store's call, and holds the gate")

			written := writer(e.write("Clear").run)
			waited := waitsAtTheGate(t, "(*pluginManager).writeBinding", func() bool { return len(written) > 0 })
			parked.release()

			got := receive(t, written, "the clear")
			require.NoError(t, got.err)
			require.Equal(t, BindingUnchanged, got.value.Applied, "there is nothing left of the table to clear")
			answer := receive(t, erased, "the erase").err
			if row.fails {
				require.ErrorIs(t, answer, credentialstore.ErrIO)
			} else {
				require.NoError(t, answer)
			}
			require.True(t, waited, "the clear waited for the erase that was under way")
			if row.fails {
				require.Len(t, e.summaries(bindingPluginA), 1, "the record that the erase could not erase is as it was, and nothing was written over it")
			} else {
				require.Empty(t, e.summaries(bindingPluginA), "and no record was written over the erase")
			}
			require.Nil(t, e.table(bindingPluginA, e.one))
		})
	}
}

// A write checks the plugin's bind when it holds the gate, whatever it checked before it waited for it: a set that passed the check
// of a plugin that was bound and waited behind an uninstall is refused, as a clear is.
func TestAWriteOfABindingChecksThePluginsBindUnderTheGate(t *testing.T) {
	for _, name := range lateBindingNames() {
		t.Run(name, func(t *testing.T) {
			e := newErasedBindings(t)
			require.NoError(t, e.pm.UnloadPlugin(bindingPluginA))
			slot, id, connection := api, e.token, e.two
			if name == "Clear" {
				connection, id = e.one, ""
			}

			_, err := e.pm.writeBinding(t.Context(), e.pm.credentialBinds.stored, bindingPluginA, connection, slot, id)

			require.ErrorIs(t, err, ErrCredentialPluginNotBound)
			require.Len(t, e.summaries(bindingPluginA), 1, "and nothing was written: the record of the connection that was bound is as it was")
		})
	}
}

// A change whose caller gave up, and whose table is made by a goroutine of its own, leaves nothing of the plugin whichever of that
// goroutine and the uninstall comes first, and the change that its caller makes again is refused.
func TestAnAbandonedChangeLeavesNothingOfTheUninstalledPluginWhicheverOfItsTableAndTheUninstallComesFirst(t *testing.T) {
	for _, order := range []string{"the table is made before the uninstall", "the table is made after the uninstall"} {
		t.Run(order, func(t *testing.T) {
			e := newErasedBindings(t)
			registration := newGivingUpConnection()
			t.Cleanup(registration.free)
			e.pm.credentialBinds.changes = registration
			ctx, giveUp := context.WithCancel(t.Context())
			abandoned := make(chan changeAnswer, 1)
			go func() {
				outcome, err := e.pm.SetCredentialBinding(ctx, bindingPluginA, e.two, api, e.token, BindingApplyAtNextStart)
				abandoned <- changeAnswer{outcome, err}
			}()
			receive(t, registration.asked, "the change to be in the records and wait for the registration")
			giveUp()
			got := receive(t, abandoned, "the change, whose caller gave up")
			require.ErrorIs(t, got.err, context.Canceled)
			require.Equal(t, BindingSavedForNextStart, got.outcome.Applied)
			require.Len(t, e.summaries(bindingPluginA), 2, "the change is in the records")

			if order == "the table is made before the uninstall" {
				registration.free()
				awaitLanding(t, &e.pm.credentialBinds)
				require.Equal(t, map[string]credentialhost.CredentialID{api: e.token}, e.table(bindingPluginA, e.two), "the table has it")
			}
			_, err := e.pm.UninstallPlugin(bindingPluginA)
			require.NoError(t, err)
			registration.free()
			awaitLanding(t, &e.pm.credentialBinds)

			_, err = e.write("Set").run()
			require.ErrorIs(t, err, ErrCredentialPluginNotBound, "the change that its caller makes again is refused")
			e.requireNothingLeft()
		})
	}
}

// An uninstall that cannot erase for want of a store that this installation can open owes the erasure and completes: a write of a
// binding that comes after it is refused with a typed error, and the erasure that is owed is the one the store state requires and no
// other. The plugin installed again once the store can be read lists no binding, and is started with nothing bound.
func TestAWriteOfABindingAfterAnUninstallThatOwesItsErasureIsRefusedAndNothingIsOwedBeyondWhatTheStoreRequires(t *testing.T) {
	e := newErasedBindings(t)
	custody, restore := unreadableStoreRows()[1].damage(t, e.cf) // The key is missing.
	e.custody, e.held = custody, e.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, e.held.State(), "precondition: the host's store is locked")

	_, err := e.pm.UninstallPlugin(bindingPluginA)

	require.NoError(t, err, "the uninstall completes, with the erasure owed")
	require.Equal(t, []string{bindingPluginA}, owedOnDisk(t, e.cf.svc.Root()), "and that is what is owed")
	_, err = e.write("Set").run()
	require.ErrorIs(t, err, ErrCredentialPluginNotBound, "a set is refused: the plugin is not bound")
	_, err = e.write("Clear").run()
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err), "and a clear is refused until the erasure is settled")
	require.Equal(t, []string{bindingPluginA}, owedOnDisk(t, e.cf.svc.Root()), "neither of them owes more")
	require.Nil(t, e.table(bindingPluginA, e.one), "the table holds nothing of the plugin")

	e.custody = restore()
	e.held = e.open(t.Context())

	e.requireNothingLeft()
}
