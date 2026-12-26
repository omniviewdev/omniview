package plugin

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// A write of a plugin's bindings obeys the rule of every write of its records when a first installation rolls back, as it does when
// the plugin is uninstalled (credential_binding_erase_test.go): it is under way when the rollback erases and is erased with the rest, or
// it comes after the erase and is refused with a typed error and writes nothing. Over the real archive install, a real store, and a
// plugin process that is faked, held in its load once it is bound.

// rolledBackBindings is a first installation of a plugin that declares slots, held in its load once it is bound, with a credential of
// each type entered and a connection bound to both of them. The load fails when the stage is let go (the plugin refuses to start), or
// succeeds and has the write of the inventory fail, which has the rollback stop a plugin that runs and is bound.
type rolledBackBindings struct {
	h            *rollbackHost
	stage        *loadStage
	installed    <-chan error
	archive      string
	commitFails  bool
	token, login credentialhost.CredentialID
	// last is the client of the SDK that the last load of the plugin made.
	last *atomic.Pointer[credentialClientFake]
}

func (h *rollbackHost) loadWithBindings(commitFails bool) *rolledBackBindings {
	t := h.t
	t.Helper()
	r := &rolledBackBindings{h: h, commitFails: commitFails, last: new(atomic.Pointer[credentialClientFake])}
	h.useFake(func(client *credentialClientFake) {
		client.inventory = bindingInventory(credentialPluginID)
		r.last.Store(client)
	})
	r.archive = h.archive("1.0.0")
	if commitFails {
		h.failCommit()
		r.stage = h.holdLoad("start", nil)
	} else {
		r.stage = h.holdLoad("start", errors.New("the plugin refuses to start"))
	}
	r.installed = h.installing(r.archive)
	receive(t, r.stage.entered, "the plugin is loading, with its bind in place")
	r.token = h.mustEnter("secret-" + rollbackSentinel)
	login, err := h.pm.StoredCredentials().Create(t.Context(), NewCredential{
		Type: loginOf(credentialPluginID), Label: "a login",
		Material: material(map[string]string{"user": "ada", "secret": "login-" + rollbackSentinel}),
	})
	require.NoError(t, err)
	r.login = login
	for slot, id := range map[string]credentialhost.CredentialID{api: r.token, bindingSlotNarrow: r.login} {
		_, err = h.pm.SetCredentialBinding(t.Context(), credentialPluginID, "one", slot, id, BindingApplyAtNextStart)
		require.NoError(t, err, "a plugin that is bound can have a binding made while it loads")
	}
	return r
}

// write is the write of that name, as the user's call of it: a set that makes the record of a second connection, and a clear of one of
// the two slots of the first, which writes its record again with the slot that is left.
func (r *rolledBackBindings) write(name string) lateBinding {
	ctx := r.h.t.Context()
	if name == "Set" {
		return lateBinding{name, func() (BindingOutcome, error) {
			return r.h.pm.SetCredentialBinding(ctx, credentialPluginID, "two", api, r.token, BindingApplyAtNextStart)
		}}
	}
	return lateBinding{name, func() (BindingOutcome, error) {
		return r.h.pm.ClearCredentialBinding(ctx, credentialPluginID, "one", api, BindingApplyAtNextStart)
	}}
}

// requireNothingOfTheBindings requires that the store holds no record of the plugin and that no file holds the id of the record of
// either connection that was bound; the credentials that were entered are the host's, and stay.
func (r *rolledBackBindings) requireNothingOfTheBindings() {
	r.h.t.Helper()
	for _, connection := range []string{"one", "two"} {
		r.h.requireNothingOf(credentialhost.CredentialID(bindingRecordID(credentialPluginID, connection)), nil)
	}
}

// requireNothingLeft requires that the installation left nothing of the plugin, that the store holds no record of it once the plugin
// is installed again, with the erasure that was owed settled before it was, and that the plugin installed again lists no binding and
// is started with nothing bound. A rollback that did not owe has the store clean before that, which owedUntilReinstalled says it did.
func (r *rolledBackBindings) requireNothingLeft(owedUntilReinstalled bool) {
	h := r.h
	t := h.t
	t.Helper()
	h.requireRolledBack()
	if !owedUntilReinstalled {
		r.requireNothingOfTheBindings()
	}
	if r.commitFails {
		h.fixCommit()
	}
	delete(h.pm.managers, rollbackProbe)
	_, err := h.pm.InstallPluginFromPath(r.archive)
	require.NoError(t, err, "the plugin is installed again")
	r.requireNothingOfTheBindings()
	requireStartsWithNothingBound(t, h.pm, r.last.Load(), credentialPluginID, "one", "two")
}

// A write that is under way when the installation rolls back holds the erase up until its record is written, and what it wrote is
// erased with the rest. It is answered as made, or, when the rollback erased before it had its table, as refused, as for an uninstall
// (credential_binding_erase_test.go).
func TestAWriteOfABindingThatIsUnderWayWhenARollbackErasesLandsFirstAndIsErasedWithTheRest(t *testing.T) {
	for _, kind := range rollbackKinds() {
		for _, name := range lateBindingNames() {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				h := newRollbackHost(t)
				r := h.loadWithBindings(kind.commitFails)
				write := r.write(name)
				parked := h.holding().parkWrite(t, "put")
				written := writer(write.run)
				receive(t, parked.entered, "the write is inside the store's call, and holds the gate")

				r.stage.let()
				waited := waitsAtTheGate(t, "(*CredentialRecords).OnPluginUninstalled", func() bool { return len(r.installed) > 0 })
				parked.release()

				if err := receive(t, written, "the write").err; err != nil {
					require.ErrorIs(t, err, ErrCredentialPluginNotBound)
				}
				require.Error(t, receive(t, r.installed, "the installation"), "and the installation is rolled back")
				require.True(t, waited, "the erase waited for the write that was under way")
				r.requireNothingLeft(false)
			})
		}
	}
}

// A write that comes while the rollback erases waits for it where it has to, and is refused with a typed error: it finds the plugin not
// bound, which the rollback retired before it erased. It writes nothing.
func TestAWriteOfABindingThatComesWhileARollbackErasesFindsThePluginNotBoundAndWritesNothing(t *testing.T) {
	for _, kind := range rollbackKinds() {
		for _, name := range lateBindingNames() {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				h := newRollbackHost(t)
				parked := h.holding().parkErase(t)
				r := h.loadWithBindings(kind.commitFails)
				write := r.write(name)

				r.stage.let()
				receive(t, parked.entered, "the rollback is inside the store's erase, and holds the gate")
				written := writer(write.run)
				waited := waitsAtTheGate(t, "(*pluginManager).writeBinding", func() bool { return len(written) > 0 })
				parked.release()

				got := receive(t, written, "the write")
				require.ErrorIs(t, got.err, ErrCredentialPluginNotBound, "the write is refused with a typed error")
				require.Zero(t, got.value, "and nothing was applied")
				require.Error(t, receive(t, r.installed, "the installation"))
				if name == "Clear" {
					require.True(t, waited, "the write waited for the erase that was under way")
				}
				r.requireNothingLeft(false)
			})
		}
	}
}

// A change whose caller gave up while the plugin loaded, and whose table is made by a goroutine of its own after the installation has
// been rolled back, leaves nothing of the plugin; the change that its caller makes again is refused.
func TestAnAbandonedChangeThatIsFinishedAfterARollbackLeavesNothingAndIsRefusedWhenItsCallerAsksAgain(t *testing.T) {
	for _, kind := range rollbackKinds() {
		t.Run(kind.name, func(t *testing.T) {
			h := newRollbackHost(t)
			r := h.loadWithBindings(kind.commitFails)
			registration := newGivingUpConnection()
			t.Cleanup(registration.free)
			h.pm.credentialBinds.changes = registration
			ctx, giveUp := context.WithCancel(t.Context())
			abandoned := make(chan changeAnswer, 1)
			go func() {
				outcome, err := h.pm.SetCredentialBinding(ctx, credentialPluginID, "two", api, r.token, BindingApplyAtNextStart)
				abandoned <- changeAnswer{outcome, err}
			}()
			receive(t, registration.asked, "the change to be in the records and wait for the registration")
			giveUp()
			got := receive(t, abandoned, "the change, whose caller gave up")
			require.ErrorIs(t, got.err, context.Canceled)
			require.Equal(t, BindingSavedForNextStart, got.outcome.Applied)

			r.stage.let()
			require.Error(t, receive(t, r.installed, "the installation"), "the installation is rolled back")
			registration.free()
			awaitLanding(t, &h.pm.credentialBinds)

			_, err := r.write("Set").run()
			require.ErrorIs(t, err, ErrCredentialPluginNotBound, "the change that its caller makes again is refused")
			r.requireNothingLeft(false)
		})
	}
}

// A rollback whose erase fails in a store that can be read owes the erasure and completes: a write of a binding that comes after it is
// refused with a typed error, and what is owed is the one erasure and no other, until the plugin is installed again and settles it.
func TestAWriteOfABindingAfterARollbackThatOwesItsErasureIsRefusedAndNothingIsOwedBeyondIt(t *testing.T) {
	h := newRollbackHost(t)
	r := h.loadWithBindings(false)
	h.holding().hookErase(func(string, func() error) error { return credentialstore.ErrIO })

	r.stage.let()

	require.Error(t, receive(t, r.installed, "the installation"), "the installation is rolled back")
	h.requireRolledBack()
	require.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure is owed")
	_, err := r.write("Set").run()
	require.ErrorIs(t, err, ErrCredentialPluginNotBound, "a set is refused: the plugin is not bound")
	_, err = r.write("Clear").run()
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err), "and a clear is refused until the erasure is settled")
	require.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "neither of them owes more")

	h.holding().hookErase(nil)

	r.requireNothingLeft(true)
}
