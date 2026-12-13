package plugin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The inputs of an issuer, as the credential service tells them: which an issuer declares, which a credential is made with, what the list
// shows again, and what it says when the credential that is read is gone. What the host keeps and checks of them is tested in
// credential_issued_inputs_test.go, and what the SDK's client of a real process makes of them in credential_issued_chain_test.go.

// declareChained makes the second plugin declare an issuer that reads a credential of its own plugin as its input, session, and the types
// that a person enters for the plugin.
func (f *issuedService) declareChained() {
	f.t.Helper()
	inventory := storedInventory(issuerTwo)
	inventory.Issuers = []credential.IssuerDeclaration{{
		ID: "chained", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
		Requires: []credential.Slot{{Name: "session", Accepts: []string{tokenOf(issuerTwo)}}},
	}}
	f.install(issuerTwo, inventory)
	f.withIssuer(issuerTwo, f.client)
}

// chainedRequest is a request for a credential of the chained issuer, with these credentials for its inputs.
func chainedRequest(inputs map[string]string) CreateIssuedCredentialRequest {
	return CreateIssuedCredentialRequest{
		IssuerPlugin: issuerTwo, Issuer: "chained", Parameters: IssuedParameters{Candidate: "ttl60s", MaxLeaseSeconds: 0},
		Inputs: inputs, Label: "the chained one",
	}
}

func TestTheInputsThatAnIssuerDeclaresAreListedWithTheTypesThatEachTakesAndAnIssuerThatDeclaresNoneListsAnEmptyList(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()

	listed := f.service.ListCredentialIssuers()

	require.Len(t, listed, 2)
	require.Equal(t, []CredentialIssuerInput{}, listed[0].Inputs)
	require.Equal(t, []CredentialIssuerInput{{Name: "session", Accepts: []string{tokenOf(issuerTwo)}}}, listed[1].Inputs)
	require.True(t, listed[1].Serving, "an issuer that declares inputs is served")
	encoded, err := json.Marshal(listed[0])
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"inputs":[]`, "and the frontend gets a list for an issuer that declares none, not nothing")
}

// The credentials that a recipe is made with are shown with it, and are IDs and no material. A recipe of an issuer that declares no input
// has an empty object, which a frontend reads as it reads every other answer of the service.
func TestACredentialIsMadeWithTheCredentialsThatFillTheInputsOfItsIssuerAndTheyAreListedAgain(t *testing.T) {
	const secret = "the-session-secret-4c1f"
	f := newIssuedService(t)
	f.declareChained()
	f.issuing()
	ctx := t.Context()
	session := f.createToken(issuerTwo, secret)
	inputs := map[string]string{"session": string(session)}

	made, err := f.service.CreateIssuedCredential(ctx, bindingPluginA, chainedRequest(inputs))

	require.NoError(t, err)
	require.Equal(t, map[string]string{"session": string(session)}, made.Issued.Inputs)
	inputs["session"] = "changed"
	plain := f.issue("ttl60s")
	require.NotNil(t, plain.Issued.Inputs)
	require.Empty(t, plain.Issued.Inputs)
	encoded, err := json.Marshal(plain.Issued)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"inputs":{}`)

	listed, err := f.service.ListCredentials(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, []credentialhost.CredentialID{made.ID, plain.ID}, idsOf(listed))
	require.Equal(t, map[string]string{"session": string(session)}, listed[0].Issued.Inputs, "the credential that was named, and not the map that the caller holds")
	encoded, err = json.Marshal(listed)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), secret)
	theirs, err := f.service.ListCredentials(ctx, issuerTwo)
	require.NoError(t, err)
	require.Contains(t, idsOf(theirs), session, "the credential that is read is the host's, and the issuer's plugin takes its type for an input, so it lists it as one that was entered")
}

func TestACreateWhoseInputsTheIssuerDoesNotTakeIsRefusedWithATypedErrorAndNothingIsWrittenToldOrAsked(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	f.install(bindingPluginB, storedInventory(bindingPluginB))
	session := f.createToken(issuerTwo, "secret")
	login := f.createLogin(issuerTwo)
	foreign := f.createToken(bindingPluginB, "of-another-plugin")
	for name, tc := range map[string]struct {
		inputs map[string]string
		code   string
	}{
		"none":                           {nil, "CREDENTIAL_ISSUER_INPUT_MISSING"},
		"a name that is not declared":    {map[string]string{"session": string(session), "other": string(session)}, "CREDENTIAL_ISSUER_INPUT_UNKNOWN"},
		"a credential that is not there": {map[string]string{"session": "absent"}, "CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID"},
		"a credential of a type that another plugin declares": {map[string]string{"session": string(foreign)}, "CREDENTIAL_ISSUER_INPUT_TYPE_INVALID"},
		"a credential of another type":                        {map[string]string{"session": string(login)}, "CREDENTIAL_ISSUER_INPUT_TYPE_INVALID"},
		"a credential that is a recipe":                       {map[string]string{"session": string(f.issue("ttl60s").ID)}, "CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			before, err := f.service.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, err)

			info, createErr := f.service.CreateIssuedCredential(t.Context(), bindingPluginA, chainedRequest(tc.inputs))

			requireRefusal(t, createErr, tc.code, apperror.TypeValidation)
			require.Equal(t, CredentialInfo{}, info)
			after, err := f.service.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, err)
			require.Equal(t, idsOf(before), idsOf(after), "nothing was written")
			require.Empty(t, f.client.asked(), "and the issuer was not asked for a lease")
		})
	}
}

// A credential that a recipe reads is deleted: the list says so, in the words of what the recipe waits for, once the recipe has had a lease.
func TestTheCredentialThatARecipeReadsIsDeletedAndTheListSaysWhichInputTheRecipeWaitsFor(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	f.issuing()
	session := f.createToken(issuerTwo, "secret")
	made, err := f.service.CreateIssuedCredential(t.Context(), bindingPluginA, chainedRequest(map[string]string{"session": string(session)}))
	require.NoError(t, err)
	require.NoError(t, f.takeLease(made.ID))
	require.Equal(t, IssuedLeaseActive, f.leaseState(made.ID).State)

	require.NoError(t, f.service.DeleteCredential(t.Context(), issuerTwo, string(session)))

	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Expires: nil, Failure: IssuedFailureInputGone, Input: "session"}, f.leaseState(made.ID))
	listed, err := f.service.ListCredentials(t.Context(), bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, CredentialNeedsAttention, listed[0].Status, "a credential that waits for what it reads needs attention, as one that was rejected does")
	require.Equal(t, map[string]string{"session": string(session)}, listed[0].Issued.Inputs, "and still names it")
}
