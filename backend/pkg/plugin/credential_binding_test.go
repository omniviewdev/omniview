package plugin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The bindings of a plugin's connections to the credentials that its slots take (credential_binding.go), over a real credential
// store in a real state root, opened with the development custody, with the plugins' processes faked: what a binding needs to be
// set, what is kept and where, what a start of a bound connection is attached or refused, and what the store's states and the
// plugin's life do to bindings. The same API against a real plugin process and the real controller is in
// credential_binding_child_test.go.

const (
	bindingPluginA = "bound-a"
	bindingPluginB = "bound-b"
	// bindingSlotNarrow is a slot that takes the plugin's login type and no other: the type of the credentials most tests make is
	// not one it takes.
	bindingSlotNarrow = "narrow"
)

// bindingInventory is what a plugin that declares storedInventory, and a slot that takes its login type alone, pinned of its
// declarations.
func bindingInventory(owner string) credential.Inventory {
	inventory := storedInventory(owner)
	inventory.Slots = append(inventory.Slots, credential.Slot{Name: bindingSlotNarrow, Accepts: []string{loginOf(owner)}})
	return inventory
}

// bindingFixture is a manager whose credential records are over a real store, and whose plugins' processes are fakes of the
// SDK's client of the bind.
type bindingFixture struct {
	t       *testing.T
	cf      *credentialStoreFixture
	pm      *pluginManager
	records *CredentialRecords
	fakes   map[string]*credentialClientFake
	// custody is what the host's store is opened with, and held is the store the host holds, as the application holds one while it
	// can be used (Empty or Ready), with a hook of a test in front of it when it has one. A store that cannot be used is opened
	// anew for each attempt.
	custody keycustody.Custody
	held    recordStore
	// openErr, when it is set, is why the records can get no store; probe, when it is set, is told of every store that the records are
	// asked for.
	openErr error
	probe   *registrationProbe
}

func newBindingFixture(t *testing.T) *bindingFixture {
	t.Helper()
	cf := newCredentialStoreFixtureFor(t)
	f := &bindingFixture{t: t, cf: cf, custody: cf.custody, fakes: make(map[string]*credentialClientFake)}
	f.wire(cf.pm)
	return f
}

// wire gives the manager the records over the store, and the process of each plugin that it loads.
func (f *bindingFixture) wire(pm *pluginManager) {
	f.t.Helper()
	pm.ctx = f.t.Context()
	f.pm = pm
	f.held = f.open(f.t.Context())
	f.records = recordsOver(pm.stateRoot, f.storeFor, f.custody.Kind(), pm.logger)
	pm.backendFactory = func(meta config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return credentialFakeBackend(f.fakes[meta.ID]), nil
	}
	pm.AddUninstallObserver(f.records)
	pm.SetCredentialRecords(f.records)
}

func (f *bindingFixture) open(ctx context.Context) recordStore {
	store, err := credentialstore.Open(ctx, f.pm.stateRoot, f.custody, time.Now)
	require.NoError(f.t, err)
	return store
}

// storeFor is the source of the records' stores: the one the host holds while it can be used, and one opened for the attempt when
// it cannot.
func (f *bindingFixture) storeFor(ctx context.Context) (recordStore, error) {
	if f.probe != nil {
		f.probe.storeCall()
	}
	if f.openErr != nil {
		return nil, f.openErr
	}
	if state := f.held.State(); state == credentialstore.Empty || state == credentialstore.Ready {
		return f.held, nil
	}
	store, err := credentialstore.Open(ctx, f.pm.stateRoot, f.custody, time.Now)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// hooked puts a hooked store in front of the store the host holds.
func (f *bindingFixture) hooked() *hookedStore {
	f.t.Helper()
	store, ok := f.held.(*credentialstore.Store)
	require.True(f.t, ok, "the store the host holds is a real one")
	front := &hookedStore{Store: store}
	f.held = front
	return front
}

// install installs the plugin, whose process answers with the declarations, and loads it.
func (f *bindingFixture) install(id string, inventory credential.Inventory) *credentialClientFake {
	f.t.Helper()
	fake := &credentialClientFake{inventory: inventory}
	f.fakes[id] = fake
	installPluginFixture(f.t, f.pm, id, []string{credential.PluginID}, true)
	f.load(id)
	return fake
}

func (f *bindingFixture) load(id string) {
	f.t.Helper()
	_, err := f.pm.LoadPlugin(id, nil)
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = f.pm.UnloadPlugin(id) })
}

// restart is the host over the same files with nothing in memory: a new manager, with the store opened again, that loads the
// plugins again. A plugin's declarations are what they were.
func (f *bindingFixture) restart() {
	f.t.Helper()
	old := f.pm
	for id := range f.fakes {
		require.NoError(f.t, old.UnloadPlugin(id))
	}
	pm := newTestManager(f.t)
	pm.stateRoot, pm.pluginsRoot = old.stateRoot, old.pluginsRoot
	pm.pidTracker = NewPIDTracker(old.stateRoot)
	pm.logger = old.logger
	f.wire(pm)
	for id, fake := range f.fakes {
		f.fakes[id] = &credentialClientFake{inventory: fake.inventory}
		f.load(id)
	}
}

func (f *bindingFixture) create(plugin, typeID string, m credential.Material) credentialhost.CredentialID {
	f.t.Helper()
	id, err := f.pm.StoredCredentials().Create(f.t.Context(), NewCredential{Type: typeID, Label: "a credential", Material: m})
	require.NoError(f.t, err)
	return id
}

func (f *bindingFixture) createToken(plugin, token string) credentialhost.CredentialID {
	f.t.Helper()
	return f.create(plugin, tokenOf(plugin), tokenMaterial(token))
}

func (f *bindingFixture) createLogin(plugin string) credentialhost.CredentialID {
	f.t.Helper()
	return f.create(plugin, loginOf(plugin), material(map[string]string{"user": "ada", "secret": "login-secret"}))
}

// set and clear change a binding, at the next start, and require that they are made.
func (f *bindingFixture) set(plugin, connection, slot string, id credentialhost.CredentialID) BindingOutcome {
	f.t.Helper()
	outcome, err := f.pm.SetCredentialBinding(f.t.Context(), plugin, connection, slot, id, BindingApplyAtNextStart)
	require.NoError(f.t, err)
	return outcome
}

func (f *bindingFixture) clear(plugin, connection, slot string) BindingOutcome {
	f.t.Helper()
	outcome, err := f.pm.ClearCredentialBinding(f.t.Context(), plugin, connection, slot, BindingApplyAtNextStart)
	require.NoError(f.t, err)
	return outcome
}

func (f *bindingFixture) listed(plugin, connection string) []CredentialBinding {
	f.t.Helper()
	listed, err := f.pm.CredentialBindings(f.t.Context(), plugin, connection)
	require.NoError(f.t, err)
	return listed
}

// attach is the start of a connection as the controller makes it: the host's bindings of the connection are loaded first, which
// calls the records, and then the attach is asked for, which does not.
func (f *bindingFixture) attach(plugin, connection string, epoch uint64) error {
	if err := f.pm.LoadCredentialBindings(f.t.Context(), plugin, connection); err != nil {
		return err
	}
	return f.pm.AttachCredentialSources(f.t.Context(), plugin, connection, epoch)
}

// attached is what the plugin's client was given, in order.
func (f *bindingFixture) attached(plugin string) []credentialAttached {
	fake := f.fakes[plugin]
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return slices.Clone(fake.attached)
}

// summaries is what the store holds of the plugin's bindings, as the door lists it.
func (f *bindingFixture) summaries(plugin string) []credentialstore.Summary {
	f.t.Helper()
	view, err := f.records.OwnerView(f.t.Context(), plugin)
	require.NoError(f.t, err)
	summaries, err := view.List(f.t.Context())
	require.NoError(f.t, err)
	return summaries
}

// table is what the manager's table holds of the plugin's connection.
func (f *bindingFixture) table(plugin, connection string) map[string]credentialhost.CredentialID {
	f.pm.credentialBinds.mu.Lock()
	defer f.pm.credentialBinds.mu.Unlock()
	return f.pm.credentialBinds.desired[plugin][connection]
}

// requireReason requires that err is the refusal of a binding for the reason.
func requireReason(t *testing.T, err error, reason BindingReason) {
	t.Helper()
	var refused *CredentialBindingError
	require.ErrorAs(t, err, &refused)
	require.ErrorIs(t, err, ErrCredentialBinding)
	require.Equal(t, reason, refused.Reason)
}

// bindingConnection is a connection whose ID holds the sentinel, which nothing that is logged, listed or returned as an error may
// say, and no file of the state root may hold in the clear.
func bindingConnection(name string) string { return name + "-" + storedSentinel }

func TestABindingIsRefusedForEachRuleItBreaksAndNothingIsChanged(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	token := f.createToken(bindingPluginA, "secret-a")
	foreign := f.createToken(bindingPluginB, "secret-b")
	ctx := t.Context()
	connection := bindingConnection("conn")
	absent := credentialhost.CredentialID("absent-" + storedSentinel)

	for name, row := range map[string]struct {
		connection, slot string
		id               credentialhost.CredentialID
		check            func(error)
	}{
		"a slot the plugin does not declare": {connection, "undeclared-" + storedSentinel, token,
			func(err error) { requireReason(t, err, BindingReasonSlot) }},
		"a credential that is not there": {connection, api, absent,
			func(err error) { require.ErrorIs(t, err, ErrCredentialNotFound) }},
		"a credential of a type that another plugin declares, which the slot does not take": {connection, api, foreign,
			func(err error) { requireReason(t, err, BindingReasonType) }},
		"no credential": {connection, api, "",
			func(err error) { require.ErrorIs(t, err, ErrCredentialNotFound) }},
		"a type that the slot does not take": {connection, bindingSlotNarrow, token,
			func(err error) { requireReason(t, err, BindingReasonType) }},
		"no connection": {"", api, token,
			func(err error) { requireReason(t, err, BindingReasonConnection) }},
		"a connection longer than a bind remembers": {strings.Repeat("c", maxBindingConnectionBytes+1), api, token,
			func(err error) { requireReason(t, err, BindingReasonConnection) }},
		"a connection that is not text": {"\xff\xfe", api, token,
			func(err error) { requireReason(t, err, BindingReasonConnection) }},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, err := f.pm.SetCredentialBinding(ctx, bindingPluginA, row.connection, row.slot, row.id, BindingApplyNow)

			row.check(err)
			require.Zero(t, outcome, "nothing was applied")
			require.NotContains(t, err.Error(), storedSentinel, "and nothing that was given is in the refusal")
		})
	}

	// A plugin that is not loaded has no declarations to check a binding against.
	require.NoError(t, f.pm.UnloadPlugin(bindingPluginB))
	_, err := f.pm.SetCredentialBinding(ctx, bindingPluginB, connection, api, foreign, BindingApplyNow)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound)
	_, err = f.pm.SetCredentialBinding(ctx, "nobody", connection, api, token, BindingApplyNow)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound)
	_, err = f.pm.ClearCredentialBinding(ctx, bindingPluginA, "", api, BindingApplyNow)
	requireReason(t, err, BindingReasonConnection)

	require.Empty(t, f.listed(bindingPluginA, ""), "no refusal bound anything")
	require.Empty(t, f.summaries(bindingPluginA), "and the store holds none")
	require.Empty(t, f.summaries(bindingPluginB))
	require.Nil(t, f.table(bindingPluginA, connection))
	require.Equal(t, []string{credentialStoreFile, credentialLockFile}, credentialFilesOf(t, f.cf.svc.Root()),
		"the files are the credentials' own: no refusal wrote a record of a binding")
}

func TestBindingsAreSavedToTheStoreSealedAndTheNextRunOfTheHostReadsThemAndAttachesThem(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	other := f.createToken(bindingPluginB, "secret-b")
	one, two := bindingConnection("one"), bindingConnection("two")

	require.Equal(t, BindingSavedForNextStart, f.set(bindingPluginA, one, api, token).Applied)
	require.Equal(t, BindingSavedForNextStart, f.set(bindingPluginA, one, bindingSlotNarrow, login).Applied, "several slots of one connection")
	require.Equal(t, BindingSavedForNextStart, f.set(bindingPluginA, two, api, token).Applied, "and one credential for several connections")
	f.set(bindingPluginB, one, api, other)
	require.Equal(t, BindingUnchanged, f.set(bindingPluginA, two, api, token).Applied, "a binding that is as asked changes nothing")
	require.Equal(t, BindingUnchanged, f.clear(bindingPluginA, two, bindingSlotNarrow).Applied, "and neither does clearing one that is not there")

	want := []CredentialBinding{
		{Plugin: bindingPluginA, Connection: one, Slot: api, Credential: token},
		{Plugin: bindingPluginA, Connection: one, Slot: bindingSlotNarrow, Credential: login},
		{Plugin: bindingPluginA, Connection: two, Slot: api, Credential: token},
	}
	require.Equal(t, want, f.listed(bindingPluginA, ""), "listed by connection and slot, ids and nothing else")
	require.Equal(t, want[:2], f.listed(bindingPluginA, one))
	require.Empty(t, f.listed(bindingPluginA, "nothing"))
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginB, Connection: one, Slot: api, Credential: other}}, f.listed(bindingPluginB, ""),
		"a plugin lists its own bindings, and the connection ID that two plugins share is two connections")

	// What the store holds: one record for each connection, of the kind of its own, under an id that is not the connection's name,
	// owned by the plugin and sealed with it.
	summaries := f.summaries(bindingPluginA)
	require.Len(t, summaries, 2)
	for _, summary := range summaries {
		require.Equal(t, credentialstore.KindBinding, summary.Kind)
		require.Equal(t, bindingPluginA, summary.Owner)
		require.Equal(t, map[string]string{"format": "1"}, summary.Meta, "the meta says the layout and nothing else")
		require.Contains(t, []string{bindingRecordID(bindingPluginA, one), bindingRecordID(bindingPluginA, two)}, summary.ID)
		require.True(t, strings.HasPrefix(summary.ID, "bind-"))
		require.NotContains(t, summary.ID, storedSentinel)
	}
	require.NotEqual(t, bindingRecordID(bindingPluginA, one), bindingRecordID(bindingPluginB, one), "and the same connection of another plugin has another")
	require.Empty(t, filesHolding(t, f.cf.svc.Root(), storedSentinel), "no file of the state root holds a connection's ID in the clear")

	f.restart()

	require.Equal(t, want, f.listed(bindingPluginA, ""), "the binding is there when the host has started again")
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	require.NoError(t, f.attach(bindingPluginA, two, 0))
	require.NoError(t, f.attach(bindingPluginA, bindingConnection("unbound"), 0))
	attached := f.attached(bindingPluginA)
	require.Len(t, attached, 3)
	require.Equal(t, []string{api, bindingSlotNarrow}, attached[0].slots, "the next start attaches what was bound")
	require.Equal(t, []string{api}, attached[1].slots)
	require.Empty(t, attached[2].slots, "and a connection that was bound to nothing is attached the empty set, as it was")
	require.Equal(t, BindingUnchanged, f.set(bindingPluginA, two, api, token).Applied)

	// Clearing the last binding of a connection removes its record, and a clear is kept too.
	require.Equal(t, BindingSavedForNextStart, f.clear(bindingPluginA, two, api).Applied)
	require.Equal(t, BindingSavedForNextStart, f.clear(bindingPluginA, one, bindingSlotNarrow).Applied)
	require.Len(t, f.summaries(bindingPluginA), 1, "a connection bound to nothing has no record")
	f.restart()
	require.Equal(t, want[:1], f.listed(bindingPluginA, ""))
	require.Equal(t, want[:1], f.listed(bindingPluginA, one))
	require.Empty(t, f.listed(bindingPluginA, two))
}

// A credential is the host's, so a plugin binds it whichever plugin the form that entered it belonged to, when its slot takes the type; the
// bindings are the plugin's own, and the door hands one plugin's to no other.
func TestTwoPluginsBindOneCredentialAndEachHasItsOwnBindings(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	tokenA, tokenB := f.createToken(bindingPluginA, "secret-a"), f.createToken(bindingPluginB, "secret-b")
	bearer := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("secret-shared"))
	shared := bindingConnection("shared")

	f.set(bindingPluginA, shared, api, tokenA)
	_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginB, shared, api, tokenA, BindingApplyAtNextStart)
	requireReason(t, err, BindingReasonType)

	require.Empty(t, f.listed(bindingPluginB, shared), "a binding of the same connection ID under another plugin is not this plugin's")
	require.NoError(t, f.attach(bindingPluginB, shared, 0))
	require.Empty(t, f.attached(bindingPluginB)[0].slots, "and its start is attached nothing")
	require.NoError(t, f.attach(bindingPluginA, shared, 0))
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[0].slots)

	f.set(bindingPluginB, shared, api, tokenB)
	require.Equal(t, tokenA, f.table(bindingPluginA, shared)[api])
	require.Equal(t, tokenB, f.table(bindingPluginB, shared)[api])
	f.restart()
	require.Equal(t, tokenA, f.listed(bindingPluginA, shared)[0].Credential)
	require.Equal(t, tokenB, f.listed(bindingPluginB, shared)[0].Credential)

	// One credential of a type that both plugins take is bound by both, each under a binding of its own.
	other := bindingConnection("other")
	f.set(bindingPluginA, other, api, bearer)
	f.set(bindingPluginB, other, api, bearer)
	require.Equal(t, bearer, f.table(bindingPluginA, other)[api])
	require.Equal(t, bearer, f.table(bindingPluginB, other)[api])

	// The door does not hand one plugin's bindings to another: the view of B holds B's and no others.
	for _, summary := range f.summaries(bindingPluginB) {
		require.Equal(t, bindingPluginB, summary.Owner)
	}
	require.Len(t, f.summaries(bindingPluginB), 2)
	view, err := f.records.OwnerView(t.Context(), bindingPluginB)
	require.NoError(t, err)
	_, err = view.Get(t.Context(), bindingRecordID(bindingPluginA, shared))
	require.ErrorIs(t, err, credentialstore.ErrNotFound, "a record of another plugin is not found, and nothing of it is returned")
}

// A credential that is deleted while it is bound stays bound: the binding is the user's, and the delete is another act of the
// user's. The slot is then told that a credential is required, at the next start and at the next lease, and never started on the
// set that was attached before.
func TestACredentialThatIsDeletedWhileItIsBoundLeavesItsBindingAndFailsTheStartsOfItsConnectionsClosed(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, spare := f.createToken(bindingPluginA, "secret-a"), f.createToken(bindingPluginA, "secret-spare")
	one, two := bindingConnection("one"), bindingConnection("two")
	f.set(bindingPluginA, one, api, token)
	f.set(bindingPluginA, two, api, spare)
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	require.NoError(t, f.attach(bindingPluginA, one, 0), "a set that is current is left alone")
	require.Len(t, f.attached(bindingPluginA), 1)

	require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), token), "a credential that is bound can be deleted")

	require.Len(t, f.listed(bindingPluginA, one), 1, "and the binding stays, naming a credential that is gone")
	require.True(t, f.pm.BindsCredentialSources(bindingPluginA, one))
	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, one, 0),
		"the start of a connection whose set is current fails closed: it is not started on the set it has")
	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, one, 1), "and neither is one that a stop gave a new epoch")
	require.Len(t, f.attached(bindingPluginA), 1, "nothing was attached")
	require.NoError(t, f.attach(bindingPluginA, two, 0), "the connections that are bound to another credential are as they were")

	fresh := f.createToken(bindingPluginA, "secret-fresh")
	f.set(bindingPluginA, one, api, fresh)
	require.NoError(t, f.attach(bindingPluginA, one, 1), "a binding to a credential that is there is attached")
	require.Equal(t, resource.CredentialAttachmentCurrent, f.pm.CredentialSourcesAttachment(bindingPluginA, one, 1))
	f.clear(bindingPluginA, one, api)
	f.clear(bindingPluginA, two, api)
	require.NoError(t, f.attach(bindingPluginA, one, 2), "and a binding that was cleared is attached as nothing")
	require.Empty(t, f.attached(bindingPluginA)[3].slots)
}

// A plugin that is updated declares its slots again, and a binding can name a slot that it no longer declares, or one that no
// longer takes the credential's type. The start of such a connection fails closed, the other connections of the plugin are as they
// were, and the binding can always be cleared.
func TestAPluginThatDeclaresItsSlotsAnotherWayFailsTheStartsOfTheConnectionsThatNamedThemAndTheBindingsCanBeCleared(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one, two := bindingConnection("one"), bindingConnection("two")
	f.set(bindingPluginA, one, api, token)
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	redeclare := func(slots ...credential.Slot) {
		t.Helper()
		require.NoError(t, f.pm.UnloadPlugin(bindingPluginA))
		f.pm.credentialBinds.stopping.Wait()
		inventory := bindingInventory(bindingPluginA)
		inventory.Slots = slots
		f.fakes[bindingPluginA] = &credentialClientFake{inventory: inventory}
		f.load(bindingPluginA)
	}

	// The slot is gone.
	redeclare(credential.Slot{Name: "renamed", Accepts: []string{tokenOf(bindingPluginA)}})
	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, one, 0), "a slot that is gone fails the start closed")
	require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
	require.True(t, f.pm.BindsCredentialSources(bindingPluginA, one), "and the host says it binds the connection, so that a connection nobody lists is refused too")
	require.NoError(t, f.attach(bindingPluginA, two, 0), "a connection that was bound to nothing starts as it did")
	require.Len(t, f.listed(bindingPluginA, one), 1, "the binding is kept")
	_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyNow)
	requireReason(t, err, BindingReasonSlot)
	require.Equal(t, BindingSavedForNextStart, f.clear(bindingPluginA, one, api).Applied, "a slot that is gone can be cleared")
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	require.Empty(t, f.summaries(bindingPluginA))

	// The slot takes another type now.
	f.set(bindingPluginA, one, "renamed", token)
	redeclare(credential.Slot{Name: "renamed", Accepts: []string{loginOf(bindingPluginA)}})
	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, one, 5), "a type that the slot no longer takes fails the start closed")
	_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, "renamed", token, BindingApplyNow)
	requireReason(t, err, BindingReasonType)
	login := f.createLogin(bindingPluginA)
	f.set(bindingPluginA, one, "renamed", login)
	require.NoError(t, f.attach(bindingPluginA, one, 5), "and one that it takes is attached")
}

func TestAConnectionCannotBeBoundToMoreSlotsThanOneAttachCarries(t *testing.T) {
	declare := func(prefix string) credential.Inventory {
		inventory := storedInventory(bindingPluginA)
		inventory.Slots = nil
		for i := range maxCredentialSources {
			inventory.Slots = append(inventory.Slots, credential.Slot{
				Name: prefix + "-" + string(rune('a'+i/26)) + string(rune('a'+i%26)), Accepts: []string{tokenOf(bindingPluginA)},
			})
		}
		return inventory
	}
	f := newBindingFixture(t)
	first := declare("first")
	f.install(bindingPluginA, first)
	token := f.createToken(bindingPluginA, "secret-a")
	connection := bindingConnection("full")
	for _, slot := range first.Slots {
		f.set(bindingPluginA, connection, slot.Name, token)
	}
	require.Len(t, f.listed(bindingPluginA, connection), maxCredentialSources)
	f.restart()
	require.Len(t, f.listed(bindingPluginA, connection), maxCredentialSources, "a record of the most a connection may have is read")

	// The plugin is updated and declares other slots: the old ones are still bound, and a binding that would make more than an
	// attach carries is refused, so that no record is written that could not be read back.
	second := declare("second")
	require.NoError(t, f.pm.UnloadPlugin(bindingPluginA))
	f.fakes[bindingPluginA] = &credentialClientFake{inventory: second}
	f.load(bindingPluginA)
	_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, connection, second.Slots[0].Name, token, BindingApplyNow)
	requireReason(t, err, BindingReasonTooManySlots)
	require.Len(t, f.listed(bindingPluginA, connection), maxCredentialSources)
	f.clear(bindingPluginA, connection, first.Slots[0].Name)
	f.set(bindingPluginA, connection, second.Slots[0].Name, token)
	require.Len(t, f.listed(bindingPluginA, connection), maxCredentialSources)
}

func TestTheUninstallOfAPluginErasesItsBindingsAndAPluginInstalledAgainStartsWithNone(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	tokenA, tokenB := f.createToken(bindingPluginA, "secret-a"), f.createToken(bindingPluginB, "secret-b")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, tokenA)
	f.set(bindingPluginB, one, api, tokenB)
	require.Len(t, f.listed(bindingPluginA, ""), 1)

	_, err := f.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)

	f.pm.credentialBinds.mu.Lock()
	_, held := f.pm.credentialBinds.desired[bindingPluginA]
	_, read := f.pm.credentialBinds.read[bindingPluginA]
	f.pm.credentialBinds.mu.Unlock()
	require.False(t, held || read, "the manager holds nothing of the plugin's bindings")
	require.Empty(t, f.summaries(bindingPluginA), "the store holds none of its records")
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginB, Connection: one, Slot: api, Credential: tokenB}}, f.listed(bindingPluginB, ""),
		"and no other plugin's")

	installPluginFixture(t, f.pm, bindingPluginA, []string{credential.PluginID}, true)
	f.load(bindingPluginA)
	require.Empty(t, f.listed(bindingPluginA, ""), "a plugin installed again under the ID has none of the old one's")
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	require.Empty(t, f.attached(bindingPluginA)[0].slots)
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, one))
}

// An uninstall that completed over a store that only a person can open owes the erasure of the plugin's records, bindings
// included. The plugin installed again is refused them, as it is refused its credentials, until the erasure is settled; its
// connections are attached nothing meanwhile, and once the key is back the old bindings are gone.
func TestAnErasureThatAnUninstallOwedRefusesBindingsUntilItIsSettledAndSettlesThemWithTheRecords(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	// The plugin is loaded; its uninstall is what the store being unreadable owes the erasure of.
	custody, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
	f.custody = custody
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State())

	_, err := f.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, []string{bindingPluginA}, owedOnDisk(t, f.cf.svc.Root()), "the erasure is owed")

	installPluginFixture(t, f.pm, bindingPluginA, []string{credential.PluginID}, true)
	f.load(bindingPluginA)
	_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyNow)
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err), "a binding is refused as a credential is")
	_, err = f.pm.CredentialBindings(t.Context(), bindingPluginA, "")
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err))
	require.NoError(t, f.attach(bindingPluginA, one, 0), "a start is not refused for it: nothing that was bound is read")
	require.Empty(t, f.attached(bindingPluginA)[0].slots, "its connections are attached nothing")
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, one))

	f.custody = restore()
	f.held = f.open(t.Context())
	require.Empty(t, f.listed(bindingPluginA, ""), "once the key is back the records of the old plugin are erased, bindings among them")
	require.Empty(t, owedOnDisk(t, f.cf.svc.Root()))
	require.NoError(t, f.attach(bindingPluginA, one, 1))
	require.Empty(t, f.attached(bindingPluginA)[1].slots)
	fresh := f.createToken(bindingPluginA, "secret-new")
	f.set(bindingPluginA, one, api, fresh)
	require.Equal(t, fresh, f.listed(bindingPluginA, one)[0].Credential)
}

// A store that cannot be read fails a start of a bound connection closed, with the class of a credential store that cannot be read
// (and not that of a credential that is required), and leaves the start of a connection that is bound to nothing as it was.
func TestAStoreThatCannotBeReadFailsTheStartOfABoundConnectionClosedAndNotThatOfAnUnboundOne(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
	f.set(bindingPluginA, bound, api, token)
	require.NoError(t, f.attach(bindingPluginA, bound, 0))
	flaky := f.cf.custody

	flaky.fail(keycustody.ErrLocked)
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 0),
		"the start of a bound connection fails closed, whether its set is current or not")
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 1))
	require.NoError(t, f.attach(bindingPluginA, unbound, 0), "the start of a connection that is bound to nothing is as it was")
	require.NoError(t, f.attach(bindingPluginA, unbound, 1))
	attached := f.attached(bindingPluginA)
	require.Len(t, attached, 3, "the bound connection's set, and the two empty ones")
	require.Empty(t, attached[1].slots)
	_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, unbound, api, token, BindingApplyNow)
	require.Equal(t, StoredReasonCustodyLocked, unavailableOf(t, err), "a binding cannot be saved while the store cannot be read")
	require.Nil(t, f.table(bindingPluginA, unbound), "and nothing of it is in the table")
	_, err = f.pm.ClearCredentialBinding(t.Context(), bindingPluginA, bound, api, BindingApplyNow)
	require.Equal(t, StoredReasonCustodyLocked, unavailableOf(t, err))
	require.NotNil(t, f.table(bindingPluginA, bound), "what the table says stays: a clear that was not saved is not made")

	flaky.fail(nil)
	require.NoError(t, f.attach(bindingPluginA, bound, 1), "the lock ended, and the connection is attached what it is bound to")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[3].slots)
}

// A host that starts with a store file whose key it does not have cannot read the bindings of a plugin's connections, and does not guess: the
// start of a connection that is bound is refused, with the class of a credential store that cannot be read and nothing attached, for a plugin
// that falls back to what it finds itself would run on that as a connection that is connected. What the file says in the clear tells which are
// bound, and a connection that it has no record of bindings for is started (credential_binding_index_test.go). The plugin's bindings are read at
// the first start after the store can be read, and the bound connection is then attached what it is bound to.
func TestAHostThatStartsWithAStoreFileItCannotReadRefusesTheStartOfABoundConnectionUntilItCan(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
	f.set(bindingPluginA, bound, api, token)
	custody, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
	f.custody = custody
	f.restart()
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State())

	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 0), "a start of the bound connection is refused")
	require.NoError(t, f.attach(bindingPluginA, unbound, 0), "and one that the file has no record of bindings for is started")
	require.Len(t, f.attached(bindingPluginA), 1, "nothing was attached for the bound connection")
	require.Empty(t, f.attached(bindingPluginA)[0].slots, "and the one that was started is attached the empty set, which is nothing")
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, bound), "and nothing is known of what is bound")
	_, err := f.pm.CredentialBindings(t.Context(), bindingPluginA, "")
	require.Equal(t, StoredReasonKeyMissing, unavailableOf(t, err))

	f.custody = restore()
	f.held = f.open(t.Context())
	require.NoError(t, f.attach(bindingPluginA, bound, 1))
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[1].slots, "the first start after the store can be read is attached what it was bound to")
	require.True(t, f.pm.BindsCredentialSources(bindingPluginA, bound))
	require.NoError(t, f.attach(bindingPluginA, unbound, 0), "and a connection that is bound to nothing is attached the empty set, which it was attached already")
	require.Empty(t, f.attached(bindingPluginA)[0].slots)
}

func TestTheBindingsOfAConnectionThatWasRemovedAreCleanedAndThoseOfOthersAreNot(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	removed, kept := bindingConnection("removed"), bindingConnection("kept")
	f.set(bindingPluginA, removed, api, token)
	f.set(bindingPluginA, removed, bindingSlotNarrow, login)
	f.set(bindingPluginA, kept, api, token)

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, removed)

	require.Empty(t, f.listed(bindingPluginA, removed))
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, removed))
	require.Len(t, f.summaries(bindingPluginA), 1, "its record is removed from the store")
	require.Len(t, f.listed(bindingPluginA, kept), 1, "and the other connection's binding is as it was")
	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, removed)
	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, "never-bound")
	f.restart()
	require.Empty(t, f.listed(bindingPluginA, removed), "a removal survives a restart")
	require.Len(t, f.listed(bindingPluginA, kept), 1)
	require.NoError(t, f.pm.LoadCredentialBindings(t.Context(), bindingPluginA, kept), "a start of a connection reads the plugin's bindings")

	// A removal that cannot be made is owed, and is written down with no use of the store: the connection is bound to nothing from then
	// on, and its record goes by the first read of the plugin's bindings that the store allows (credential_unbind_test.go has the rest).
	f.cf.custody.fail(keycustody.ErrLocked)
	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, kept)
	require.Equal(t, []string{removalOf(bindingPluginA, kept)}, unbindOnDisk(t, f.cf.svc.Root()))
	f.cf.custody.fail(nil)
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, kept))
	require.Empty(t, f.listed(bindingPluginA, kept))
	require.Empty(t, unbindOnDisk(t, f.cf.svc.Root()), "and nothing is owed once it is made")
}

// A change that the store made and owes its last steps for is a change: the table has it and the caller is told that the store
// owes steps. One that failed without saying whether it was made is read back, and is made when the record is as asked; one that
// failed is not made, and the table and the store say as they did.
func TestAChangeTheStoreOwesStepsForIsMadeAndOneThatFailedIsNotAndTheTableNeverGetsAheadOfTheStore(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	hooked := f.hooked()
	one, two, three := bindingConnection("one"), bindingConnection("two"), bindingConnection("three")
	put := func(answer func(next func() error) error) {
		hooked.hooks(nil, func(_ credentialstore.Record, next func() error) error { return answer(next) })
	}

	put(func(next func() error) error { _ = next(); return credentialstore.ErrCommitIncomplete })
	outcome, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyAtNextStart)
	require.ErrorIs(t, err, ErrCredentialCommitIncomplete, "the store has the change and owes its last steps")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied, "the change was made")
	require.Equal(t, token, f.table(bindingPluginA, one)[api])

	put(func(next func() error) error { _ = next(); return credentialstore.ErrIO })
	outcome, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, two, api, token, BindingApplyAtNextStart)
	require.NoError(t, err, "a change that failed and is in the store is a change that was made")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	require.Equal(t, token, f.table(bindingPluginA, two)[api])

	put(func(func() error) error { return credentialstore.ErrIO })
	_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, three, api, token, BindingApplyAtNextStart)
	require.Equal(t, StoredReasonIO, unavailableOf(t, err), "a change that is not in the store is not made")
	require.Nil(t, f.table(bindingPluginA, three), "and the table has none of it")
	put(func(func() error) error { return credentialstore.ErrTooLarge })
	_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, three, api, token, BindingApplyAtNextStart)
	require.ErrorIs(t, err, ErrCredentialInvalid, "a record that is too large for the store is refused, as any is")
	hooked.hooks(nil, nil)

	f.restart()
	require.Len(t, f.listed(bindingPluginA, ""), 2, "what the next run reads is what the table said")
	require.Empty(t, f.listed(bindingPluginA, three))
}

// Many changes at once, to the same connections and to others, with reads and attaches among them, leave the table what the
// store holds.
func TestChangesMadeAtOnceLeaveTheTableWhatTheStoreHolds(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	connections := []string{bindingConnection("c0"), bindingConnection("c1"), bindingConnection("c2")}
	var wg sync.WaitGroup
	for worker := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := range 12 {
				connection := connections[(worker+round)%len(connections)]
				var err error
				switch round % 4 {
				case 0:
					_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, connection, api, token, BindingApplyAtNextStart)
				case 1:
					_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, connection, bindingSlotNarrow, login, BindingApplyAtNextStart)
				case 2:
					_, err = f.pm.ClearCredentialBinding(t.Context(), bindingPluginA, connection, api, BindingApplyAtNextStart)
				default:
					_, err = f.pm.CredentialBindings(t.Context(), bindingPluginA, connection)
					if err == nil {
						err = f.attach(bindingPluginA, connection, uint64(round))
					}
				}
				if err != nil && !errors.Is(err, resource.ErrCredentialRequired) {
					t.Errorf("a change failed: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	before := f.listed(bindingPluginA, "")

	f.restart()

	require.Equal(t, before, f.listed(bindingPluginA, ""), "the next run reads what the table held")
}

func TestTheAPIOfBindingsListsIdsAndNothingThatCouldCarryASecret(t *testing.T) {
	listedFields := reflect.TypeFor[CredentialBinding]()
	require.Equal(t, 5, listedFields.NumField())
	for i := range listedFields.NumField() {
		require.Contains(t, []reflect.Kind{reflect.String, reflect.Bool}, listedFields.Field(i).Type.Kind(),
			"a listed binding is ids, which are text, and whether its record could be authenticated")
	}
	require.Equal(t, 3, reflect.TypeFor[BindingOutcome]().NumField(),
		"an outcome says what became of the connection, why a restart failed, and whether the connection stopped meanwhile")
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-sentinel-"+storedSentinel)
	f.set(bindingPluginA, bindingConnection("one"), api, token)

	listed, err := f.pm.CredentialBindings(t.Context(), bindingPluginA, "")

	require.NoError(t, err)
	require.NotContains(t, fmt.Sprint(listed), "secret-sentinel", "no material is in what is listed")
	for _, record := range f.cf.sink.Records() {
		require.NotContains(t, record.Message+" "+fmt.Sprint(record.Fields), storedSentinel, "and none in the log")
	}
}

const (
	// transcriptUnwired is a host that was given no credential records.
	transcriptUnwired = "a host with no credential records"
	// transcriptDevelopmentCustody is a host whose records are over a store with the development custody and no file.
	transcriptDevelopmentCustody = "a store with the development custody and no file"
	// transcriptNoCustody is a host whose records are over a store with no custody and no file: the host in production today.
	transcriptNoCustody = "a store with no custody and no file"
)

// What the host does and says for a plugin that declares the credential capability, from its load to its unload, with starts,
// stops, a change and a reload of it in between, as a transcript: each call to the plugin's client, the sets it was attached,
// what the host told and what it logged. A start is what the controller makes of it: the host's bindings of the connection are
// loaded first, which reads the records, and then the attach is asked for. A host that holds credential records over a store with
// no file and has made no binding does all of it as it did before it could bind one, and writes nothing to the state root but the
// lock file of the store.
func bindingTranscript(t *testing.T, mode string) []string {
	t.Helper()
	pm, recorder, logs := newCredentialBindManager(t)
	fake := &credentialClientFake{inventory: bindingInventory(credentialPluginID)}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	var root string
	switch mode {
	case transcriptDevelopmentCustody:
		stored := newStoredFixture(t)
		root = stored.svc.Root()
		pm.SetCredentialRecords(stored.records)
	case transcriptNoCustody:
		stored := newStoredFixture(t)
		root = stored.svc.Root()
		store, err := credentialstore.Open(t.Context(), stored.svc.RootDir(), keycustody.Unavailable{}, time.Now)
		require.NoError(t, err)
		require.Equal(t, credentialstore.Empty, store.State(), "a custody that is unavailable, and no file: the store is empty")
		pm.SetCredentialRecords(recordsOver(stored.svc.RootDir(), func(context.Context) (recordStore, error) { return store, nil },
			keycustody.KindUnavailable, pm.logger))
	}
	ctx := t.Context()
	var lines []string
	say := func(label string, values ...any) {
		lines = append(lines, fmt.Sprint(append([]any{label}, values...)...))
	}
	start := func(connection string, epoch uint64) error {
		if loadErr := pm.LoadCredentialBindings(ctx, credentialPluginID, connection); loadErr != nil {
			return loadErr
		}
		return pm.AttachCredentialSources(ctx, credentialPluginID, connection, epoch)
	}

	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	say("holds", pm.HoldsCredentialSources(credentialPluginID))
	say("asked", pm.CredentialSourcesAttachment(credentialPluginID, "c1", 0))
	say("start c1 epoch 0", start("c1", 0))
	say("asked", pm.CredentialSourcesAttachment(credentialPluginID, "c1", 0))
	say("start c1 epoch 0 again", start("c1", 0))
	say("start c1 after a stop", start("c1", 1))
	say("start c2", start("c2", 0))
	pm.RevokeCredentialSources(credentialPluginID, []string{"c1"})
	say("start c1 after a change", start("c1", 1))
	_, err = pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	say("start c1 after a reload", start("c1", 0))
	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	pm.credentialBinds.stopping.Wait()

	fake.mu.Lock()
	lines = append(lines, "client calls: "+strings.Join(fake.calls, ","))
	for _, attached := range fake.attached {
		lines = append(lines, fmt.Sprint("attach ", attached.connection, " ", attached.revision, " ", strings.Join(attached.slots, ",")))
	}
	lines = append(lines, fmt.Sprint("stops and fences: ", fake.stops, fake.fences))
	fake.mu.Unlock()
	for _, event := range recorder.getEvents() {
		lines = append(lines, "event: "+event.event)
	}
	for _, entry := range logs.logs.All() {
		lines = append(lines, "log: "+entry.Level.String()+" "+entry.Message)
	}
	if root != "" {
		require.Equal(t, []string{credentialStoreFile + ".lock"}, credentialFilesOf(t, root),
			"with nothing bound the store has only its lock file in the state root")
	}
	return lines
}

func TestWiringTheRecordsAndNeverBindingChangesNothingOfWhatTheHostDoesAndWritesNothing(t *testing.T) {
	before := bindingTranscript(t, transcriptUnwired)
	require.Contains(t, before, "client calls: negotiate,declarations,serve,negotiate,declarations,serve", "the transcript is not empty")

	for _, mode := range []string{transcriptDevelopmentCustody, transcriptNoCustody} {
		after := bindingTranscript(t, mode)

		require.Equal(t, before, after, "load, start, stop, change, reload and unload are as they were: %s", mode)
	}
}
