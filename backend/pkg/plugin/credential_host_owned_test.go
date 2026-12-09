package plugin

import (
	"testing"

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
