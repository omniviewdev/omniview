package plugin

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The recipes of the credentials that plugins issue, over a manager (its service, its bindings and its lease cache) whose credential
// records are over a real store, with the processes of the plugins faked: the consumer binds the recipes, and the issuer is a client that a
// test scripts (what the issuer says is tested with real processes in credential_issued_pair_test.go).

// issuedHost is that manager, with the consumer and the issuer plugin loaded, and the service over it.
type issuedHost struct {
	*bindingFixture
	client *scriptedIssuerClient
	svc    *CredentialService
}

func newIssuedHost(t *testing.T) *issuedHost {
	t.Helper()
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(issuerOne, credential.Inventory{Issuers: []credential.IssuerDeclaration{{
		ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
	}}})
	client := &scriptedIssuerClient{
		candidates: candidatesOf(credential.TypeBearer, "ttl60s"),
		issue: func(credential.IssueRequest) (credential.IssueResult, error) {
			return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
		},
	}
	// The fake of the SDK's client that the bind of a test holds has no issuer calls: the issuer's are the scripted ones.
	b := &f.pm.credentialBinds
	b.mu.Lock()
	process := b.processes[issuerOne]
	process.issuer = client
	b.processes[issuerOne] = process
	b.mu.Unlock()
	return &issuedHost{bindingFixture: f, client: client, svc: NewCredentialService(f.pm, &testRecordingEmitter{}, nil)}
}

// cache is the lease cache of the recipes, which the registry of every bind gets its leases from.
func (f *issuedHost) cache() *credentialhost.LeaseCache { return f.pm.IssuedCredentials().Cache() }

// recipe makes a recipe of the consumer's.
func (f *issuedHost) recipe() credentialhost.CredentialID {
	f.t.Helper()
	id, err := f.pm.IssuedCredentials().Create(f.t.Context(), bindingPluginA, NewIssuedCredential{
		IssuerPlugin: issuerOne, Issuer: "k8s", Candidate: "ttl60s", Label: "the issued one", MaxTTL: 0,
	})
	require.NoError(f.t, err)
	return id
}

// warm has a watcher watch the recipe, and the issuer make a lease of it, which is served and given back. The issuer is asked once for it.
func (f *issuedHost) warm(id credentialhost.CredentialID) chan credential.Replacement {
	f.t.Helper()
	told := make(chan credential.Replacement, 16)
	_, end, err := f.cache().Subscribe(f.t.Context(), who(bindingPluginA), id, func(next credential.Replacement) { told <- next })
	require.NoError(f.t, err)
	f.t.Cleanup(end)
	lease, err := f.cache().Lease(f.t.Context(), who(bindingPluginA), id)
	require.NoError(f.t, err)
	f.cache().Release(lease)
	require.Equal(f.t, credential.StatusActive, receive(f.t, told, "the watcher is told of the lease").Status)
	return told
}

// requireForgotten requires that the cache holds nothing of the recipe: its watcher was told that it is unbound, no lease is the current
// one or is served for it, and the issuer was asked for no more leases than it was, in all.
func (f *issuedHost) requireForgotten(id credentialhost.CredentialID, told <-chan credential.Replacement, issues int) {
	f.t.Helper()
	require.Equal(f.t, credential.StatusUnbound, receive(f.t, told, "the watcher is told that the recipe is gone").Status)
	_, current := f.cache().Current(f.t.Context(), who(bindingPluginA), id)
	require.False(f.t, current, "no lease of it is the current one")
	_, err := f.cache().Lease(f.t.Context(), who(bindingPluginA), id)
	require.ErrorIs(f.t, err, credentialhost.ErrNotConfigured, "and none is served for it")
	require.Len(f.t, f.client.asked(), issues, "and the issuer was asked for nothing after")
}

// The service deletes any credential of a plugin that it is given the ID of, a recipe included (a recipe is a record of the plugin's, and
// the service's list does not show it, but its ID is known to whoever made it), and the lease cache forgets the recipe as it does when the
// recipe's own API deletes it: its watchers are told that it is unbound, and no lease is served for it, and none is issued, from then on.
// The door tells the cache of every record that it deletes, which the store deleted or deleted and owes its last steps for, and one that
// fails authentication is deleted all the same.
func TestARecipeThatTheServiceDeletesIsForgottenByTheLeaseCacheAndNothingIsServedOrIssuedForItAfter(t *testing.T) {
	for name, arrange := range map[string]func(f *issuedHost, id credentialhost.CredentialID){
		"a record that the store deleted": func(*issuedHost, credentialhost.CredentialID) {},
		"a record that the store deleted and owes its last steps for": func(f *issuedHost, _ credentialhost.CredentialID) {
			f.hooked().hookDelete(func(_ string, next func() error) error {
				_ = next()
				return credentialstore.ErrCommitIncomplete
			})
		},
		"a record that fails authentication": func(f *issuedHost, id credentialhost.CredentialID) {
			damagingOver(f.bindingFixture).mark(string(id))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedHost(t)
			id := f.recipe()
			told := f.warm(id)
			arrange(f, id)

			require.NoError(t, f.svc.DeleteCredential(t.Context(), bindingPluginA, string(id)))

			f.requireForgotten(id, told, 1)
		})
	}
}

// A deletion that the store refused changes nothing: the recipe is in the store, and the cache holds what it held.
func TestARecipeWhoseDeletionTheStoreRefusedIsStillServedAndNothingIsForgotten(t *testing.T) {
	f := newIssuedHost(t)
	id := f.recipe()
	told := f.warm(id)
	f.hooked().hookDelete(func(string, func() error) error { return errors.New("the store refused") })

	require.Error(t, f.svc.DeleteCredential(t.Context(), bindingPluginA, string(id)))

	require.Empty(t, told, "the watcher is told nothing")
	lease, err := f.cache().Lease(t.Context(), who(bindingPluginA), id)
	require.NoError(t, err, "and the lease is served")
	f.cache().Release(lease)
	require.Len(t, f.client.asked(), 1, "which the issuer made once")
}

// The cache forgets the recipe that was deleted and no other: the lease of another recipe of the plugin is as it was when a credential that
// was entered is deleted, and when another recipe is.
func TestDeletingACredentialLeavesTheLeaseOfAnotherRecipeOfThePluginAsItWas(t *testing.T) {
	f := newIssuedHost(t)
	kept, doomed := f.recipe(), f.recipe()
	told := f.warm(kept)
	f.warm(doomed)
	entered := f.createToken(bindingPluginA, "entered-secret")

	require.NoError(t, f.svc.DeleteCredential(t.Context(), bindingPluginA, string(entered)))
	require.NoError(t, f.svc.DeleteCredential(t.Context(), bindingPluginA, string(doomed)))

	require.Empty(t, told, "the watcher of the recipe that was kept is told nothing")
	lease, err := f.cache().Lease(t.Context(), who(bindingPluginA), kept)
	require.NoError(t, err)
	f.cache().Release(lease)
	require.Len(t, f.client.asked(), 2, "and the issuer made one lease for each recipe, and no other")
}

// A reset of the credential store erases every record, the recipes among them, and the cache forgets them: a plugin that held a lease of
// one is told that it is unbound, and is served nothing, and nothing is issued for it, from then on.
func TestAResetOfTheCredentialStoreMakesTheLeaseCacheForgetTheRecipesItErasedAndNothingIsServedOrIssuedForThemAfter(t *testing.T) {
	f := newIssuedHost(t)
	id := f.recipe()
	told := f.warm(id)

	_, err := f.svc.ResetCredentialStore(t.Context(), CredentialStoreEraseEverything)

	require.NoError(t, err)
	f.requireForgotten(id, told, 1)
}

// A recipe is bound once the plugin that issues it is installed, whether or not it runs: the start of a connection asks that it does. One
// whose issuer plugin is not installed is a credential that is not there, which nothing could make a lease of.
func TestARecipeIsBoundWhenItsIssuerPluginIsInstalledWhetherOrNotItRunsAndNotWhenItIsNot(t *testing.T) {
	f := newIssuedHost(t)
	view, err := f.records.OwnerView(t.Context(), bindingPluginA)
	require.NoError(t, err)
	recipeOf := func(issuer, suffix string) credentialhost.CredentialID {
		id := credentialhost.CredentialID(issuedIDPrefix + suffix)
		require.NoError(t, f.pm.IssuedCredentials().write(t.Context(), view, id, issuedMeta{
			typeID: credential.TypeBearer, label: "a recipe of " + issuer, created: time.Now(), issuerPlugin: issuer, issuer: "k8s",
			key: "ttl60s", maxTTL: 0,
		}))
		return id
	}
	// A plugin that is installed and is not running has a record of the manager's, as the catalog makes it one when the host starts.
	f.pm.recordsMu.Lock()
	f.pm.records[issuerTwo] = &plugintypes.PluginRecord{
		ID: issuerTwo, Phase: lifecycle.PhaseStopped, Metadata: config.PluginMeta{ID: issuerTwo, Name: issuerTwo, Version: "1.0.0"},
	}
	f.pm.recordsMu.Unlock()
	running, stopped, absent := recipeOf(issuerOne, "OFAPLUGINTHATRUNS"), recipeOf(issuerTwo, "OFAPLUGINTHATISSTOPPED"),
		recipeOf("not-installed", "OFAPLUGINTHATISNOTINSTALLED")
	one, two, three := bindingConnection("one"), bindingConnection("two"), bindingConnection("three")

	f.set(bindingPluginA, one, api, running)
	f.set(bindingPluginA, two, api, stopped)
	_, err = f.pm.SetCredentialBinding(t.Context(), bindingPluginA, three, api, absent, BindingApplyAtNextStart)

	require.ErrorIs(t, err, ErrCredentialNotFound)
	require.Nil(t, f.table(bindingPluginA, three), "and nothing was bound")
}
