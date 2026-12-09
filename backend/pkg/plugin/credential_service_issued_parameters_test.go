package plugin

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The typed parameters of an issuer, as the credential service tells them: which an issuer declares, which a credential is made with, and
// which the list shows again. What the host keeps and checks of them is tested in credential_issued_parameters_test.go, and what the SDK's
// client of a real process makes of them in credential_issued_child_test.go.

// declareTyped makes the second plugin declare an issuer of the typed parameters (typedParameters), which the scripted issuer answers for.
func (f *issuedService) declareTyped() {
	f.t.Helper()
	f.install(issuerTwo, credential.Inventory{Issuers: []credential.IssuerDeclaration{{
		ID: "typed", Produces: credential.TypeBearer, Revocation: credential.TTLBound, Parameters: typedParameters(),
	}}})
	f.withIssuer(issuerTwo, f.client)
}

// typedRequest is a request for a credential of the typed issuer, with these values for its parameters.
func typedRequest(values map[string]string) CreateIssuedCredentialRequest {
	return CreateIssuedCredentialRequest{
		IssuerPlugin: issuerTwo, Issuer: "typed", Parameters: IssuedParameters{Candidate: "ttl60s", MaxLeaseSeconds: 0},
		IssuerParameters: values, Label: "the typed one",
	}
}

func TestTheParametersThatAnIssuerDeclaresAreListedInTheOrderInWhichItDeclaresThemAndAnIssuerThatDeclaresNoneListsAnEmptyList(t *testing.T) {
	f := newIssuedService(t)
	f.declareTyped()

	listed := f.service.ListCredentialIssuers()

	require.Equal(t, []CredentialIssuer{
		{
			Plugin: issuerOne, Issuer: "k8s", Produces: credential.TypeBearer, Serving: true, Reason: IssuerReasonNone, Parameters: []CredentialIssuerParameter{},
			Inputs: []CredentialIssuerInput{},
		},
		{
			Plugin: issuerTwo, Issuer: "typed", Produces: credential.TypeBearer, Serving: true, Reason: IssuerReasonNone,
			Parameters: []CredentialIssuerParameter{
				{Name: "role", Required: true, Format: "text", Choices: []CredentialChoice{}},
				{Name: "namespace", Required: false, Format: "text", Choices: []CredentialChoice{}},
			},
			Inputs: []CredentialIssuerInput{},
		},
	}, listed)
	encoded, err := json.Marshal(listed)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"parameters":[]`, "and the frontend gets a list for an issuer that declares none, not nothing")
}

// The values that a credential is made with are shown with it, and are what its issuer is asked with: the values that were given, and not
// the map that the caller still holds. A credential of an issuer that declares no parameter has an empty object, which a frontend reads
// as it reads every other answer of the service.
func TestACredentialIsMadeWithTheValuesOfTheParametersOfItsIssuerAndTheyAreListedAgainAndGivenToTheIssuer(t *testing.T) {
	f := newIssuedService(t)
	f.declareTyped()
	f.issuing()
	ctx := t.Context()
	values := map[string]string{"role": "view", "namespace": "a team, with spaces"}

	made, err := f.service.CreateIssuedCredential(ctx, bindingPluginA, typedRequest(values))

	require.NoError(t, err)
	require.Equal(t, map[string]string{"role": "view", "namespace": "a team, with spaces"}, made.Issued.IssuerParameters)
	values["role"] = "edit"
	plain := f.issue("ttl60s")
	require.NotNil(t, plain.Issued.IssuerParameters)
	require.Empty(t, plain.Issued.IssuerParameters)
	encoded, err := json.Marshal(plain.Issued)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"issuerParameters":{}`)

	listed, err := f.service.ListCredentials(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, []credentialhost.CredentialID{made.ID, plain.ID}, idsOf(listed))
	require.Equal(t, map[string]string{"role": "view", "namespace": "a team, with spaces"}, listed[0].Issued.IssuerParameters,
		"the credential keeps what it was made with, whatever the caller does to its map")
	require.Equal(t, made, listed[0], "and what the list shows of it is what the call that made it answered")

	require.NoError(t, f.takeLease(made.ID))
	asked := f.client.asked()
	require.Len(t, asked, 1)
	require.Equal(t, "typed", asked[0].IssuerID)
	require.Equal(t, map[string]string{"role": "view", "namespace": "a team, with spaces"}, asked[0].Parameters)
	require.Equal(t, map[string]string{"role": "view", "namespace": "a team, with spaces"}, listed[0].Issued.IssuerParameters)
}

func TestACreateWhoseValuesTheIssuerDoesNotTakeIsRefusedNamingTheParameterAndNothingIsWrittenToldOrAsked(t *testing.T) {
	const leak = "leak-2d41b8"
	f := newIssuedService(t)
	f.declareTyped()
	for name, tc := range map[string]struct {
		values         map[string]string
		code, instance string
	}{
		"a required one that is left out": {map[string]string{"namespace": "a"}, "CREDENTIAL_ISSUER_PARAMETER_MISSING", "role"},
		"none at all":                     {nil, "CREDENTIAL_ISSUER_PARAMETER_MISSING", "role"},
		"a value that is bad":             {map[string]string{"role": leak + "\n"}, "CREDENTIAL_ISSUER_PARAMETER_INVALID", "role"},
		"a name that is not declared":     {map[string]string{"role": "view", leak: "x"}, "CREDENTIAL_ISSUER_PARAMETER_UNKNOWN", ""},
	} {
		t.Run(name, func(t *testing.T) {
			info, err := f.service.CreateIssuedCredential(t.Context(), bindingPluginA, typedRequest(tc.values))

			requireRefusal(t, err, tc.code, apperror.TypeValidation)
			app := asAppError(t, err)
			require.Equal(t, tc.instance, app.Instance, "the parameter, for the form to mark, when the issuer declares it")
			require.NotContains(t, app.Error(), leak, "and nothing that was entered")
			require.NotContains(t, app.Detail, leak)
			require.Equal(t, CredentialInfo{}, info)
			listed, listErr := f.service.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, listErr)
			require.Empty(t, listed, "nothing was written")
			require.Empty(t, f.events.names(), "and nobody was told")
			require.Empty(t, f.client.asked(), "and the issuer was not asked for a lease")
		})
	}
}

// The values of a recipe are in its record and not in the list of records, so that the list reads the record of each recipe that has
// them. A recipe whose record does not say what its meta says is listed all the same, without values, and a person can delete it
// (DeleteCredential deletes any record of the plugin's); one that is deleted while the list is made is not listed, and does not fail it.
func TestTheValuesOfARecipeAreReadFromItsRecordForTheListAndARecipeThatCannotBeReadWholeIsListedWithoutThem(t *testing.T) {
	f := newIssuedFixture(t)
	ctx := t.Context()
	plain := f.create(goodRecipe())
	f.takes(typedParameters()...)
	values := map[string]string{"role": "view", "namespace": "default"}
	typed := f.create(recipeWith(values))
	vanishing := f.create(recipeWith(map[string]string{"role": "gone"}))

	listed, err := f.issued.List(ctx, issuedConsumer)

	require.NoError(t, err)
	require.Len(t, listed, 3)
	byID := make(map[credentialhost.CredentialID]IssuedCredentialInfo, len(listed))
	for _, info := range listed {
		byID[info.ID] = info
	}
	require.Nil(t, byID[plain].Parameters, "a recipe that has none has none, and its record is not read for them")
	require.Equal(t, values, byID[typed].Parameters)

	view, err := f.records.OwnerView(ctx, issuedConsumer)
	require.NoError(t, err)
	record, meta, err := f.issued.fetch(ctx, view, typed)
	require.NoError(t, err)
	record.Wipe()
	damaged := credentialstore.Record{
		ID: string(typed), Owner: "", Kind: credentialstore.KindCredential, Meta: encodeIssuedMeta(meta), Updated: time.Time{},
	}.WithSecret([]byte{issuedSecretLayout})
	defer damaged.Wipe()
	require.NoError(t, f.records.enterWrites(ctx))
	require.NoError(t, view.Put(ctx, damaged))
	f.records.leaveWrites()

	listed, err = f.issued.List(ctx, issuedConsumer)

	require.NoError(t, err)
	byID = make(map[credentialhost.CredentialID]IssuedCredentialInfo, len(listed))
	for _, info := range listed {
		byID[info.ID] = info
	}
	require.Len(t, byID, 3, "the recipe is listed")
	require.Nil(t, byID[typed].Parameters, "and its values are not known")
	_, err = f.issued.Info(ctx, issuedConsumer, typed)
	require.ErrorIs(t, err, ErrCredentialNotFound, "it is not read whole, and so it is served to nothing")
	require.NoError(t, f.stored.Delete(ctx, issuedConsumer, typed), "and it can be deleted")

	hooked := &hookedStore{}
	f.front = func(store *credentialstore.Store) recordStore {
		hooked.Store = store
		return hooked
	}
	f.reopen(credentialstore.Ready)
	hooked.hooks(func(id string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		if id == string(vanishing) {
			require.NoError(t, hooked.Store.Delete(ctx, id), "another caller deletes the recipe once its summary was listed")
		}
		return next()
	}, nil)

	listed, err = f.issued.List(ctx, issuedConsumer)

	require.NoError(t, err, "a recipe that was deleted meanwhile is not an error of the list")
	require.Len(t, listed, 1)
	require.Equal(t, plain, listed[0].ID)
}
