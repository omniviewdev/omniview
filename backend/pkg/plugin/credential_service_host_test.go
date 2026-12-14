package plugin

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What a credential can be entered of is what the plugins that run declare and take, whichever plugin declares each: a type that a plugin
// declares and no slot takes is not one, and neither is a type whose declarer does not run.
func TestTheTypesThatACredentialCanBeEnteredOfAreWhatRunningPluginsDeclareAndTakeWhicheverPluginDeclaresThem(t *testing.T) {
	f := newBindingFixture(t)
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, nil, nil)
	require.NotNil(t, service.ListCredentialTypes(), "a list is a list on the wire, with no plugin running too")
	require.Empty(t, service.ListCredentialTypes(), "no plugin runs")

	f.install(bindingPluginA, storedInventory(bindingPluginA))
	f.install(bindingPluginB, credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: bindingPluginB + ".orphan/v1", Fields: []credential.Field{{Name: "token", Secret: true, Required: true}}}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{tokenOf(bindingPluginA)}}},
	})

	listed := service.ListCredentialTypes()
	ids := make([]string, 0, len(listed))
	for _, declared := range listed {
		ids = append(ids, declared.ID)
	}
	want := []string{tokenOf(bindingPluginA), loginOf(bindingPluginA), jwtOf(bindingPluginA), credential.TypeBearer, credential.TypeBasic}
	slices.Sort(want)
	require.Equal(t, want, ids, "the types of the plugin that declares and takes them, in the order of their IDs, and not the type that no slot takes")
	for _, declared := range listed {
		require.NotEmpty(t, declared.Fields, declared.ID)
		if declared.ID == tokenOf(bindingPluginA) {
			require.Equal(t, "token", declared.Fields[0].Name)
			require.True(t, declared.Fields[0].Secret)
		}
	}

	require.NoError(t, f.pm.UnloadPlugin(bindingPluginA))
	require.Empty(t, service.ListCredentialTypes(), "a type of a plugin that does not run is not one that a credential can be entered of, though a slot of another plugin takes it")
}

// A credential says what uses it: the bindings that name it, by plugin, connection and slot, and the recipes that read it, by the plugin that issues
// them and the name of the input. A plugin that a target rejected it for is told, and no other.
func TestWhatUsesACredentialIsToldByTheBindingsAndTheRecipesThatNameItAndWhichPluginsATargetRejectedItFor(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	ctx := t.Context()
	session := f.createToken(issuerTwo, "the-session")
	shared := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("the-shared"))

	uses, err := f.service.ListCredentialUses(ctx, string(session))
	require.NoError(t, err)
	require.NotNil(t, uses)
	require.Empty(t, uses, "nothing uses it yet")
	uses, err = f.service.ListCredentialUses(ctx, "01234567890123456789012345")
	require.NoError(t, err)
	require.Empty(t, uses, "and nothing uses a credential that is not there")

	connTwo, connOne, connThree := bindingConnection("two"), bindingConnection("one"), bindingConnection("three")
	_, err = f.service.SetCredentialBinding(ctx, issuerTwo, connTwo, api, string(session), BindingApplyModeNextStart)
	require.NoError(t, err)
	made, err := f.service.CreateIssuedCredential(ctx, chainedRequest(map[string]string{"session": string(session)}))
	require.NoError(t, err)
	_, err = f.service.SetCredentialBinding(ctx, bindingPluginA, connOne, api, string(shared), BindingApplyModeNextStart)
	require.NoError(t, err)

	require.Equal(t, []CredentialUse{
		{Kind: CredentialUseBinding, Plugin: issuerTwo, Connection: connTwo, Slot: api, Recipe: "", Status: CredentialReady},
		{Kind: CredentialUseInput, Plugin: issuerTwo, Connection: "", Slot: "session", Recipe: made.ID, Status: CredentialReady},
	}, mustUses(t, f.service, session), "a binding of a plugin that runs, and an input of a recipe of the plugin that issues it")
	require.Equal(t, []CredentialUse{
		{Kind: CredentialUseBinding, Plugin: bindingPluginA, Connection: connOne, Slot: api, Recipe: "", Status: CredentialReady},
	}, mustUses(t, f.service, shared))

	// Two plugins use one credential, and a target that rejected it for the one says so for the one.
	_, err = f.service.SetCredentialBinding(ctx, issuerTwo, connThree, api, string(shared), BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Len(t, mustUses(t, f.service, shared), 2)
	stored := f.pm.StoredCredentials()
	reader := credentialhost.Requester{Plugin: bindingPluginA, Connection: connOne, Slot: api}
	live, err := stored.Lease(ctx, reader, shared)
	require.NoError(t, err)
	require.NoError(t, stored.Reject(ctx, reader, shared, live.Handle, live.Revision))
	stored.Release(live)

	statusOf := map[string]CredentialStatus{}
	for _, use := range mustUses(t, f.service, shared) {
		statusOf[use.Plugin] = use.Status
	}
	require.Equal(t, map[string]CredentialStatus{bindingPluginA: CredentialNeedsAttention, issuerTwo: CredentialReady}, statusOf)
	listed, err := f.service.ListCredentials(ctx)
	require.NoError(t, err)
	for _, info := range listed {
		if info.ID == shared {
			require.Equal(t, CredentialNeedsAttention, info.Status, "the host's list says that some plugin's target rejected it")
		}
		if info.ID == session {
			require.Equal(t, CredentialReady, info.Status)
		}
	}
	views, err := f.service.ListCredentialBindings(ctx, bindingPluginA, "")
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, CredentialNeedsAttention, views[0].Status)
	views, err = f.service.ListCredentialBindings(ctx, issuerTwo, "")
	require.NoError(t, err)
	for _, view := range views {
		require.Equal(t, CredentialReady, view.Status, "the other plugin is served it as it was")
	}

	// A replacement of the material is every plugin's, and ends the rejection.
	_, err = f.service.ReplaceCredentialMaterial(ctx, string(shared), materialOf(t, map[string]string{"token": "the-new-one"}))
	require.NoError(t, err)
	for _, use := range mustUses(t, f.service, shared) {
		require.Equal(t, CredentialReady, use.Status, use.Plugin)
	}

	// What ends a use takes it from the list.
	require.NoError(t, f.service.DeleteCredential(ctx, string(made.ID)))
	require.Equal(t, []CredentialUse{
		{Kind: CredentialUseBinding, Plugin: issuerTwo, Connection: connTwo, Slot: api, Recipe: "", Status: CredentialReady},
	}, mustUses(t, f.service, session), "the recipe is gone, and its input with it")
	_, err = f.service.ClearCredentialBinding(ctx, issuerTwo, connTwo, api, BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Empty(t, mustUses(t, f.service, session))

	// A credential that is gone is used by nothing, though the bindings that name it are still there, dangling: that is the bindings' to say.
	require.NoError(t, f.service.DeleteCredential(ctx, string(shared)))
	require.Empty(t, mustUses(t, f.service, shared))
	dangling, err := f.service.ListCredentialBindings(ctx, bindingPluginA, "")
	require.NoError(t, err)
	require.Len(t, dangling, 1)
	require.Equal(t, shared, dangling[0].Credential)
	require.False(t, dangling[0].Exists, "the binding names a credential that is not there")
}

// mustUses is the uses of the credential, and requires that they are told.
func mustUses(t *testing.T, service *CredentialService, id credentialhost.CredentialID) []CredentialUse {
	t.Helper()
	uses, err := service.ListCredentialUses(t.Context(), string(id))
	require.NoError(t, err)
	return uses
}

// No answer of the host-wide calls, and no event that they tell, holds what a person entered: every answer is metadata, ids and fixed words.
func TestNothingThatAPersonEnteredIsInAnAnswerOrAnEventOfTheHostWideCalls(t *testing.T) {
	const secret = "host-wide-secret-6e0a1f"
	f := newIssuedService(t)
	f.declareChained()
	ctx := t.Context()
	var told []any
	keep := func(answer any, err error) {
		t.Helper()
		require.NoError(t, err)
		told = append(told, answer)
	}

	created, err := f.service.CreateCredential(ctx, CreateCredentialRequest{
		Type: tokenOf(issuerTwo), Label: "the label", Material: materialOf(t, map[string]string{"token": secret}),
	})
	keep(created, err)
	renamed, err := f.service.RenameCredential(ctx, string(created.ID), "another label")
	keep(renamed, err)
	replaced, err := f.service.ReplaceCredentialMaterial(ctx, string(created.ID), materialOf(t, map[string]string{"token": secret + "-2"}))
	keep(replaced, err)
	plain, err := f.service.GetCredentialPlainFields(ctx, string(created.ID))
	keep(plain, err)
	made, err := f.service.CreateIssuedCredential(ctx, chainedRequest(map[string]string{"session": string(created.ID)}))
	keep(made, err)
	listed, err := f.service.ListCredentials(ctx)
	keep(listed, err)
	keep(f.service.ListCredentialTypes(), nil)
	uses, err := f.service.ListCredentialUses(ctx, string(created.ID))
	keep(uses, err)
	_, err = f.service.SetCredentialBinding(ctx, issuerTwo, bindingConnection("one"), api, string(created.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	bindings, err := f.service.ListCredentialBindings(ctx, issuerTwo, "")
	keep(bindings, err)
	reset, err := f.service.ResetIssuedCredential(ctx, string(made.ID))
	keep(reset, err)
	require.NoError(t, f.service.DeleteCredential(ctx, string(made.ID)))
	require.NoError(t, f.service.DeleteCredential(ctx, string(created.ID)))

	require.Empty(t, plain, "no secret field is in the plain fields of a credential")
	require.NotEmpty(t, f.events.names(), "the changes were told")
	told = append(told, f.events.told(EventCredentialChanged), f.events.told(EventCredentialBindingChanged), f.events.told(EventCredentialLeaseChanged))
	for _, answer := range told {
		encoded, marshalErr := json.Marshal(answer)
		require.NoError(t, marshalErr)
		for _, rendering := range []string{string(encoded), fmt.Sprintf("%v", answer), fmt.Sprintf("%+v", answer), fmt.Sprintf("%#v", answer)} {
			require.NotContains(t, rendering, secret)
		}
	}
	for _, payload := range f.events.told(EventCredentialChanged) {
		changed, isPayload := payload.(CredentialChangedPayload)
		require.True(t, isPayload, "the event carries the credential and the kind of change, and no plugin")
		require.NotEmpty(t, changed.CredentialID)
	}
}
