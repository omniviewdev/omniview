package plugin

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

// A credential is the host's and no plugin's (credential_stored.go): one record serves every plugin that takes its type, a plugin's
// rejection of it is that plugin's alone, and what the departure of a plugin leaves of it is the credential.

// No plugin ID opens the host's records, and what a plugin's view holds is bindings alone: the plugin SDK refuses a plugin the ID that the host's
// records are owned under, and the door refuses it as an owner.
func TestNoPluginIDOpensTheHostsRecordsAndAPluginsViewHoldsNoCredential(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "a-token")

	for _, owner := range []string{"", credentialstore.HostOwner} {
		_, err := f.records.OwnerView(t.Context(), owner)
		require.ErrorIs(t, err, credentialstore.ErrInvalid, "the owner %q", owner)
	}
	require.Error(t, sdkstate.ValidateComponent(credentialstore.HostOwner), "no plugin can have the ID that the host's records are owned under")

	view, err := f.records.OwnerView(t.Context(), storedPluginA)
	require.NoError(t, err)
	listed, err := view.List(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed, "a plugin's view holds its bindings, and the credential that it may read is not one")
	_, err = view.Get(t.Context(), string(id))
	require.Error(t, err, "the credential is not in the plugin's view")
}

// One credential, two consumers: each is served the same credential, one plugin's target rejecting it leaves the other served, and a
// replacement of the material is every plugin's.
func TestOneCredentialIsServedToEveryPluginThatTakesItsTypeAndOnePluginsRejectionIsItsOwn(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	id := f.create(storedPluginA, credential.TypeBearer, "shared", tokenMaterial("host-secret"))

	revisionA, textA := f.leased(storedPluginA, id, "token")
	revisionB, textB := f.leased(storedPluginB, id, "token")
	require.Equal(t, "host-secret", textA)
	require.Equal(t, "host-secret", textB)
	require.Equal(t, revisionA, revisionB, "it is one credential")

	live, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	require.NoError(t, f.stored.Reject(t.Context(), who(storedPluginA), id, live.Handle, live.Revision))
	f.stored.Release(live)

	_, err = f.lease(storedPluginA, id)
	require.Error(t, err, "what the target of the first plugin rejected is not served to it")
	_, textB = f.leased(storedPluginB, id, "token")
	require.Equal(t, "host-secret", textB, "and the second plugin is served as it was")
	require.Equal(t, CredentialReady, f.info(storedPluginA, id).Status, "the credential is the host's and a plugin's rejection does not write it")

	_, err = f.stored.Replace(t.Context(), id, tokenMaterial("new-secret"))
	require.NoError(t, err)
	for _, plugin := range []string{storedPluginA, storedPluginB} {
		revision, text := f.leased(plugin, id, "token")
		require.Equal(t, "new-secret", text, plugin)
		require.Greater(t, revision, revisionA, plugin)
	}
}

// A type that a plugin declares and no slot takes is a placeholder: a credential of it would be read by nobody, so none is entered.
func TestACredentialOfATypeThatNoPluginTakesIsNotEntered(t *testing.T) {
	f := newStoredFixture(t)
	f.mu.Lock()
	f.bound["placeholder"] = credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: "placeholder.token/v1", Fields: []credential.Field{{Name: "token", Secret: true, Required: true}}}},
		Slots: []credential.Slot{},
	}
	f.mu.Unlock()

	_, err := f.stored.Create(t.Context(), NewCredential{Type: "placeholder.token/v1", Label: "nobody reads it", Material: tokenMaterial("x")})

	var invalid *CredentialInvalidError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, StoredReasonType, invalid.Reason)
	listed, err := f.stored.List(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed, "nothing was written")
}

// The plugin that declared a type may be uninstalled while credentials of it stay: they are kept, listed and deletable, and their material
// cannot be replaced while nobody declares the type, because the host does not know its schema.
func TestTheCredentialsOfATypeWhoseDeclarerWasUninstalledAreKeptListedAndDeletable(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	id := f.create(storedPluginA, tokenOf(storedPluginA), "the declarer's", tokenMaterial("kept"))

	f.unbind(storedPluginA)

	listed, err := f.stored.List(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1, "the credential outlives the plugin that declared its type")
	require.Equal(t, id, listed[0].ID)
	_, err = f.stored.Replace(t.Context(), id, tokenMaterial("new"))
	require.Error(t, err, "its schema is not known while its declarer is not running")
	require.NoError(t, f.stored.Delete(t.Context(), id))
	listed, err = f.stored.List(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed)
}

// A store that a version which kept each credential for one plugin wrote is refused as it is: nothing is converted or read, and a reset of the
// store clears the refusal.
func TestAStoreThatHoldsCredentialsOfAnEarlierFormIsRefusedAndNothingIsConverted(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	record := credentialstore.Record{
		ID: "EARLIERFORMCREDENTIAL0001", Owner: storedPluginA, Kind: credentialstore.KindCredential, Meta: map[string]string{"format": "1"},
	}.WithSecret([]byte("earlier-secret"))
	require.NoError(t, f.store.Put(t.Context(), record))

	_, err := f.stored.List(t.Context())

	var unusable *CredentialsUnavailableError
	require.ErrorAs(t, err, &unusable)
	require.Equal(t, StoredReasonLegacyRecords, unusable.Reason)
	_, err = f.stored.Create(t.Context(), NewCredential{Type: tokenOf(storedPluginA), Label: "new", Material: tokenMaterial("x")})
	require.ErrorAs(t, err, &unusable, "nothing is written beside what is refused")
	require.Equal(t, StoredReasonLegacyRecords, unusable.Reason)
	kept, err := f.store.Get(t.Context(), "EARLIERFORMCREDENTIAL0001")
	require.NoError(t, err, "the record is left as it is: it is not converted, and a reset is what ends it")
	kept.Wipe()
}

// A use of a binding is held to the type that its slot takes: a credential is the host's, so what keeps a plugin from a credential of a type
// that its slot does not take, besides the bind that is refused for it and the start that is refused for it, is that no lease of another type
// leaves the router.
func TestTheRouterServesNoLeaseOfATypeThatTheSlotDoesNotTake(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	router := &credentialRouter{stored: f.pm.StoredCredentials(), issued: f.pm.IssuedCredentials().Cache(), pins: &f.pm.credentialBinds}

	_, err := router.Lease(t.Context(), credentialhost.Requester{Plugin: bindingPluginA, Connection: "conn-1", Slot: bindingSlotNarrow}, token)

	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "a slot that takes logins only is told that nothing is configured for a token")
	lease, err := router.Lease(t.Context(), credentialhost.Requester{Plugin: bindingPluginA, Connection: "conn-1", Slot: api}, token)
	require.NoError(t, err, "and the slot that takes the type is served it")
	router.Release(lease)
}

// The host's own owner is no plugin, and no uninstall, no erasure that an uninstall left owed and no list of such erasures may name it, or the
// credentials of the host would go with a name that reached them. The door refuses it as an owner (OwnerView); the erasures refuse it as the
// store refuses an owner that it cannot name.

// putHostRecord stores a record of the host's own owner beside the records of a scenario's plugins, as the host's credentials are stored.
func putHostRecord(t *testing.T, s *owedScenario) {
	t.Helper()
	record := credentialstore.Record{
		ID: "host-credential", Owner: credentialstore.HostOwner, Kind: credentialstore.KindCredential, Meta: map[string]string{"format": "2"},
	}.WithSecret([]byte("host-secret"))
	require.NoError(t, s.f.store.Put(t.Context(), record))
}

// An uninstall that names the host's owner erases nothing and owes nothing: the host's credentials are where they were.
func TestAnUninstallThatNamesTheHostsOwnerErasesNoCredentialAndOwesNothing(t *testing.T) {
	s := newReadyScenario(t)
	putHostRecord(t, s)

	require.NoError(t, s.records.OnPluginUninstalled(t.Context(), credentialstore.HostOwner))

	store := s.f.open(t, s.custody)
	require.Equal(t, []string{"host-credential"}, recordIDs(t, store, credentialstore.HostOwner), "the host's credential is where it was")
	require.Equal(t, []string{"kept-token"}, recordIDs(t, store, keptPlugin), "as are the bindings of the plugins")
	require.Empty(t, s.faults.erasedOwners(), "the store was asked to erase no owner")
	owed, err := s.records.owed.read()
	require.NoError(t, err)
	require.Empty(t, owed, "and nothing is owed")
}

// A list of erasures owed that names the host's owner is not a list: it cannot be relied on, so no owner's records are opened, the file is left
// as it is, and the credentials of the host are not erased over what it says.
func TestAListOfErasuresOwedThatNamesTheHostsOwnerIsUnreadableAndNothingIsErasedOverIt(t *testing.T) {
	s := newReadyScenario(t)
	putHostRecord(t, s)
	path := filepath.Join(s.root(), owedFile)
	require.NoError(t, os.WriteFile(path, encodeOwed([]string{credentialstore.HostOwner}), 0o600))
	before := listState(t, path)

	view, err := s.records.HostView(t.Context())
	require.ErrorIs(t, err, ErrOwedListUnreadable, "the host's credentials are not opened over a list that names their owner")
	require.Nil(t, view)
	_, err = s.records.OwnerView(t.Context(), keptPlugin)
	require.ErrorIs(t, err, ErrOwedListUnreadable, "and no plugin's bindings are")

	require.Equal(t, before, listState(t, path), "the list was not repaired or removed")
	require.Equal(t, []string{"host-credential"}, recordIDs(t, s.f.open(t, s.custody), credentialstore.HostOwner), "and nothing was erased over it")
	require.Empty(t, s.faults.erasedOwners())
}

// The host's owner is never put on the list of erasures owed, and what settles an owner from the list refuses it as well.
func TestTheHostsOwnerIsNeverPutOnTheListOfErasuresOwedNorSettledFromIt(t *testing.T) {
	s := newReadyScenario(t)
	putHostRecord(t, s)
	ctx := t.Context()
	require.False(t, validOwedOwner(credentialstore.HostOwner), "it is not an owner that a list may name")
	require.True(t, validOwedOwner("host"), "though the name of a plugin that is like it is")

	require.ErrorIs(t, s.records.recordSince(credentialstore.HostOwner, s.records.resetCount()), credentialstore.ErrInvalid)
	owed, err := s.records.owed.read()
	require.NoError(t, err)
	require.Empty(t, owed, "nothing was put on the list")

	store, err := s.records.storeFor(ctx)
	require.NoError(t, err)
	require.NoError(t, s.records.mu.enter(ctx))
	err = s.records.settleLocked(ctx, store, credentialstore.HostOwner)
	s.records.mu.leave()
	require.NoError(t, err, "an owner that the store cannot name owns no record, and leaves the list")
	require.Equal(t, []string{"host-credential"}, recordIDs(t, s.f.open(t, s.custody), credentialstore.HostOwner), "and its credentials were not erased")
	require.Empty(t, s.faults.erasedOwners())
}

// A plugin's view deletes the records of its own owner and no other's. The bindings are the grants, and with every credential in the host's one
// namespace they are all that a plugin's view holds: one plugin's view cannot take another's grant away, though both have a binding of a
// connection of the same ID.
func TestAPluginsViewDeletesOnlyItsOwnersBindingsEvenForAConnectionOfTheSameID(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	bearer := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("secret-shared"))
	shared := bindingConnection("shared")
	f.set(bindingPluginA, shared, api, bearer)
	f.set(bindingPluginB, shared, api, bearer)
	viewA, err := f.records.OwnerView(t.Context(), bindingPluginA)
	require.NoError(t, err)
	viewB, err := f.records.OwnerView(t.Context(), bindingPluginB)
	require.NoError(t, err)

	require.ErrorIs(t, viewB.Delete(t.Context(), bindingRecordID(bindingPluginA, shared)), credentialstore.ErrNotFound, "another plugin's binding is not found")
	require.Equal(t, bearer, f.listed(bindingPluginA, shared)[0].Credential, "and it is still there")
	require.ErrorIs(t, viewA.Delete(t.Context(), "no-such-record"), credentialstore.ErrNotFound)

	require.NoError(t, viewA.Delete(t.Context(), bindingRecordID(bindingPluginA, shared)))
	require.Empty(t, f.listed(bindingPluginA, shared), "its own is deleted")
	require.Equal(t, bearer, f.listed(bindingPluginB, shared)[0].Credential, "and the other plugin's is as it was")
}

// A read of the host's credentials does not wait for the gate of the writes: while an erase holds it (the uninstall of a plugin, which erases
// its bindings), every lease, current lease, subscription and list is answered, whichever plugin reads and whichever is erased.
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
		infos, err := f.stored.List(t.Context())
		if err != nil {
			t.Error("the list was refused:", err)
		}
		assert.Len(t, infos, 2, "and the host's list")
		assert.Equal(t, "secret-of-a", text(storedPluginA, idA), "and the plugin whose bindings are being erased reads the credential that stays")
	})

	parked.release()
	require.NoError(t, receive(t, erased, "the erase"))
}

// What a target's rejection made of a plugin's grants ends with the plugin's bind, as it ends with the replacement of the material and with a new
// binding of the slot: what the plugin reads next it reads through the references of a bind that is new.
func TestTheEndOfAPluginsBindForgetsTheRejectionsOfItsGrants(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	bearer := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("secret"))
	stored := f.pm.StoredCredentials()
	reader := credentialhost.Requester{Plugin: bindingPluginA, Connection: bindingConnection("one"), Slot: api}
	live, err := stored.Lease(t.Context(), reader, bearer)
	require.NoError(t, err)
	require.NoError(t, stored.Reject(t.Context(), reader, bearer, live.Handle, live.Revision))
	stored.Release(live)
	require.True(t, stored.Rejected(bindingPluginA, bearer), "the rejection is remembered while the bind lives")

	require.NoError(t, f.pm.UnloadPlugin(bindingPluginA))

	require.False(t, stored.Rejected(bindingPluginA, bearer), "and ends with the bind")
}

// aLoginTwoPluginsTake is plugin A, whose page made a login, and plugin B, whose slot also takes A's login type: two plugins and one
// credential, with the host's service over them and a person who says yes.
func aLoginTwoPluginsTake(t *testing.T) (*bindingFixture, *CredentialService, credentialhost.CredentialID) {
	t.Helper()
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	inventoryB := bindingInventory(bindingPluginB)
	for i := range inventoryB.Slots {
		if inventoryB.Slots[i].Name == api {
			inventoryB.Slots[i].Accepts = append(inventoryB.Slots[i].Accepts, loginOf(bindingPluginA))
		}
	}
	f.install(bindingPluginB, inventoryB)
	return f, NewCredentialService(f.pm, &testRecordingEmitter{}, &answeringApprover{}), f.createLogin(bindingPluginA)
}

// bindAt binds the slot api of the plugin's connection to the credential, at the next start, and requires that it is bound.
func bindAt(t *testing.T, svc *CredentialService, plugin, connection string, id credentialhost.CredentialID) {
	t.Helper()
	_, err := svc.SetCredentialBinding(t.Context(), plugin, connection, api, string(id), BindingApplyModeNextStart)
	require.NoError(t, err)
}

// A target's rejection is one grant's: the watchers of that grant are told, and neither the plugin's other connection nor another plugin that
// reads the same credential is told or refused. A new binding of the slot ends the rejection.
func TestATargetsRejectionIsOneGrantsAndNeverTheOtherPluginsNorTheOtherConnections(t *testing.T) {
	f, svc, id := aLoginTwoPluginsTake(t)
	bindAt(t, svc, bindingPluginA, "conn-a", id)
	bindAt(t, svc, bindingPluginA, "conn-a2", id)
	bindAt(t, svc, bindingPluginB, "conn-b", id)
	stored := f.pm.StoredCredentials()
	whoA := credentialhost.Requester{Plugin: bindingPluginA, Connection: "conn-a", Slot: api}
	whoA2 := credentialhost.Requester{Plugin: bindingPluginA, Connection: "conn-a2", Slot: api}
	whoB := credentialhost.Requester{Plugin: bindingPluginB, Connection: "conn-b", Slot: api}
	var mu sync.Mutex
	told := map[string][]credential.Replacement{}
	watch := func(name string, who credentialhost.Requester) {
		_, stop, err := stored.Subscribe(t.Context(), who, id, func(replacement credential.Replacement) {
			mu.Lock()
			defer mu.Unlock()
			told[name] = append(told[name], replacement)
		})
		require.NoError(t, err)
		t.Cleanup(stop)
	}
	watch("A", whoA)
	watch("A2", whoA2)
	watch("B", whoB)
	served := func(who credentialhost.Requester) error {
		lease, err := stored.Lease(t.Context(), who, id)
		lease.Wipe()
		return err
	}

	lease, err := stored.Lease(t.Context(), whoA, id)
	require.NoError(t, err)
	require.NoError(t, stored.Reject(t.Context(), whoA, id, lease.Handle, lease.Revision))
	lease.Wipe()

	mu.Lock()
	toldA, toldA2, toldB := told["A"], told["A2"], told["B"]
	mu.Unlock()
	require.Len(t, toldA, 1, "the watcher of the grant that was rejected is told")
	require.Equal(t, credential.StatusNeedsInteraction, toldA[0].Status)
	require.Empty(t, toldA2, "the plugin's other connection is told nothing")
	require.Empty(t, toldB, "and neither is the other plugin")
	require.Error(t, served(whoA), "what the target rejected is not served to the grant")
	require.NoError(t, served(whoA2), "the plugin's other connection is served")
	require.NoError(t, served(whoB), "and so is the other plugin")

	bindAt(t, svc, bindingPluginA, "conn-a", id)
	require.NoError(t, served(whoA), "a new binding of the slot ends the rejection")
}

// The grant that a recipe records is its issuer's: the plugin that issues a recipe that reads a credential is let to read it, and another plugin
// that binds the credential is asked for.
func TestTheGrantThatARecipeRecordsIsItsIssuersAndNoOtherPlugins(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	f.issuing()
	session := f.createToken(issuerTwo, "session-secret")
	approver := &answeringApprover{}
	svc := NewCredentialService(f.pm, &testRecordingEmitter{}, approver)
	_, err := svc.CreateIssuedCredential(t.Context(), bindingPluginA, chainedRequest(map[string]string{"session": string(session)}))
	require.NoError(t, err)
	inventory := bindingInventory("bound-c")
	for i := range inventory.Slots {
		if inventory.Slots[i].Name == api {
			inventory.Slots[i].Accepts = append(inventory.Slots[i].Accepts, tokenOf(issuerTwo))
		}
	}
	f.install("bound-c", inventory)
	approver.says(ErrCredentialGrantDenied)

	_, err = svc.SetCredentialBinding(t.Context(), "bound-c", "conn-c", api, string(session), BindingApplyModeNextStart)

	require.Error(t, err, "a person who says no is obeyed")
	asked := make([]string, 0, len(approver.questions()))
	for _, question := range approver.questions() {
		asked = append(asked, question.Plugin)
	}
	require.Equal(t, []string{issuerTwo, "bound-c"}, asked, "the issuer was asked for its input, and the issuer's grant is no grant to another plugin")
}
