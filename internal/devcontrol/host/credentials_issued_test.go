//go:build devcontrol

package host

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

// The operations for the credentials that plugins issue reach the same service that the page reaches, as the others do (credentials_test.go).

// issuerManager is a credential manager that also says which issuers the plugins that run declare, and keeps no recipe: what the service is
// asked of one that has none is a refusal, in the service's words.
type issuerManager struct {
	*credentialManager
	issuers []plugin.CredentialIssuer
}

func (m *issuerManager) CredentialIssuers() []plugin.CredentialIssuer { return m.issuers }

func (m *issuerManager) IssuedCredentials() *plugin.IssuedCredentials { return nil }

func newIssuerFixture(t *testing.T, issuers ...plugin.CredentialIssuer) (*plugin.CredentialService, *devcontrol.Client) {
	t.Helper()
	service := plugin.NewCredentialService(&issuerManager{credentialManager: &credentialManager{}, issuers: issuers}, &recordingEmitter{}, nil)
	return service, startCredentialRoute(t, service)
}

// The issuers that the service lists are what the client reads: served or not, and why not.
func TestTheIssuersOfTheServiceAreReadByTheClient(t *testing.T) {
	_, client := newIssuerFixture(t,
		plugin.CredentialIssuer{
			Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: plugin.IssuerReasonNone,
			Parameters: []plugin.CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Required: false, Format: ""}},
			Inputs:     []plugin.CredentialIssuerInput{{Name: "vault", Accepts: []string{"vault.token/v1"}}},
		},
		plugin.CredentialIssuer{
			Plugin: "oidc", Issuer: "sso", Produces: "core.bearer/v1", Serving: false, Reason: plugin.IssuerReasonAsksAPerson,
			Parameters: []plugin.CredentialIssuerParameter{}, Inputs: []plugin.CredentialIssuerInput{},
		},
	)
	answer, err := call(t, client, "credentials.issuers", devcontrol.EmptyParams{})
	if err != nil {
		t.Fatal(err)
	}
	var got []devcontrol.CredentialIssuer
	strictDecode(t, answer.Result, &got)
	want := []devcontrol.CredentialIssuer{
		{
			Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: "",
			Parameters: []devcontrol.CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Required: false, Format: ""}},
			Inputs:     []devcontrol.CredentialIssuerInput{{Name: "vault", Accepts: []string{"vault.token/v1"}}},
		},
		{
			Plugin: "oidc", Issuer: "sso", Produces: "core.bearer/v1", Serving: false, Reason: "asks-a-person",
			Parameters: []devcontrol.CredentialIssuerParameter{}, Inputs: []devcontrol.CredentialIssuerInput{},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("issuers %+v, want %+v", got, want)
	}
}

func TestAHostWhosePluginsDeclareNoIssuerListsNone(t *testing.T) {
	_, client := newIssuerFixture(t)
	answer, err := call(t, client, "credentials.issuers", devcontrol.EmptyParams{})
	if err != nil {
		t.Fatal(err)
	}
	var got []devcontrol.CredentialIssuer
	strictDecode(t, answer.Result, &got)
	if len(got) != 0 {
		t.Fatalf("issuers %+v", got)
	}
}

// Candidates, a recipe and a reset are the service's, and a refusal of them is told in its words: here the one that a manager that keeps no
// recipe gives, whatever the operation, with the exit status of its class.
func TestARefusalOfAnIssuedOperationReachesTheClientInTheServicesWords(t *testing.T) {
	service, client := newIssuerFixture(t)
	ctx := context.Background()
	for _, tt := range []struct {
		operation string
		params    any
		direct    func() error
	}{
		{"credentials.candidates", devcontrol.CredentialCandidatesParams{IssuerPlugin: "i", Issuer: "token"},
			func() error { _, e := service.ListCredentialCandidates(ctx, "i", "token"); return e }},
		{"credentials.create-issued", devcontrol.CredentialCreateIssuedParams{
			PluginID: "p", IssuerPlugin: "i", Issuer: "token", Label: "l", Parameters: devcontrol.CredentialIssuedParameters{Candidate: "c", MaxLeaseSeconds: 120},
		}, func() error {
			_, e := service.CreateIssuedCredential(ctx, "p", plugin.CreateIssuedCredentialRequest{
				IssuerPlugin: "i", Issuer: "token", Label: "l", Parameters: plugin.IssuedParameters{Candidate: "c", MaxLeaseSeconds: 120},
			})
			return e
		}},
		{"credentials.reset-recipe", devcontrol.CredentialResetRecipeParams{PluginID: "p", CredentialID: "c"},
			func() error { _, e := service.ResetIssuedCredential(ctx, "p", "c"); return e }},
	} {
		t.Run(tt.operation, func(t *testing.T) {
			want := appError(t, tt.direct())
			response, callErr := call(t, client, tt.operation, tt.params)
			if response.Error == nil || response.Error.Code != want.Code || response.Error.Message != want.Detail || devcontract.ExitCode(callErr) != 5 {
				t.Fatalf("the route answered %+v (exit %d), the service %s: %s", response.Error, devcontract.ExitCode(callErr), want.Code, want.Detail)
			}
			if want.Code == "" || want.Detail == "" {
				t.Fatalf("a refusal has a code and a sentence: %+v", response.Error)
			}
		})
	}
}

// The client reads the answers that issued credentials add as types of its own, as it reads the others. Each is held to what the service
// writes, and the service's own answer for each is read by the client with no field left over.
func TestEveryIssuedAnswerTheClientReadsHasTheShapeThatTheServiceWrites(t *testing.T) {
	for _, pair := range []struct{ client, service reflect.Type }{
		{reflect.TypeFor[devcontrol.CredentialIssuer](), reflect.TypeFor[plugin.CredentialIssuer]()},
		{reflect.TypeFor[devcontrol.CredentialIssuerParameter](), reflect.TypeFor[plugin.CredentialIssuerParameter]()},
		{reflect.TypeFor[devcontrol.CredentialIssuerInput](), reflect.TypeFor[plugin.CredentialIssuerInput]()},
		{reflect.TypeFor[devcontrol.CredentialCandidate](), reflect.TypeFor[plugin.CredentialCandidate]()},
		{reflect.TypeFor[devcontrol.CredentialIssuance](), reflect.TypeFor[plugin.CredentialIssuance]()},
		{reflect.TypeFor[devcontrol.CredentialIssuedParameters](), reflect.TypeFor[plugin.IssuedParameters]()},
		{reflect.TypeFor[devcontrol.CredentialRecipeReset](), reflect.TypeFor[plugin.IssuedCredentialReset]()},
	} {
		if problem := shapeProblem(pair.client.Name(), pair.client, pair.service); problem != "" {
			t.Errorf("%s", problem)
		}
	}
	// A client may read fewer fields than the service writes, so that the one table that holds a credential to the service's (in
	// credentials_test.go) would pass without the two that say how a credential comes to be.
	fields := jsonFields(reflect.TypeFor[devcontrol.CredentialInfo]())
	for _, name := range []string{"kind", "issued"} {
		if _, read := fields[name]; !read {
			t.Errorf("the client does not read %q of a credential", name)
		}
	}
	// The request that makes a recipe is what the service takes of it.
	request := jsonFields(reflect.TypeFor[plugin.CreateIssuedCredentialRequest]())
	for name := range jsonFields(reflect.TypeFor[devcontrol.CredentialCreateIssuedParams]()) {
		if _, taken := request[name]; !taken && name != "pluginID" {
			t.Errorf("the client sends %q, which the service does not take of a recipe", name)
		}
	}
}

func TestTheServicesOwnAnswersForIssuedCredentialsAreReadWholeByTheClient(t *testing.T) {
	expires := time.Date(2026, 12, 7, 21, 30, 5, 0, time.UTC)
	for _, tt := range []struct {
		name   string
		answer any
		into   any
	}{
		{"a recipe", plugin.CredentialInfo{
			ID: "issue-1", Plugin: "kubernetes", Type: "core.bearer/v1", Label: "l", Created: expires, Updated: expires, Revision: 0, Status: plugin.CredentialNeedsAttention,
			Kind: plugin.CredentialKindIssued, Issued: &plugin.CredentialIssuance{
				IssuerPlugin: "fakevault", Issuer: "token", Parameters: plugin.IssuedParameters{Candidate: "c", MaxLeaseSeconds: 120},
				IssuerParameters: map[string]string{"role": "view", "namespace": "team-a"}, Inputs: map[string]string{"vault": "TOKEN001"},
				Lease: plugin.IssuedLease{State: plugin.IssuedLeaseNeedsAttention, Expires: &expires, Failure: plugin.IssuedFailureInputGone, Input: "vault"},
			},
		}, new(devcontrol.CredentialInfo)},
		{"an entered credential", plugin.CredentialInfo{
			ID: "c1", Plugin: "kubernetes", Type: "core.bearer/v1", Label: "l", Created: expires, Updated: expires, Revision: 2, Status: plugin.CredentialReady,
			Kind: plugin.CredentialKindStored, Issued: nil,
		}, new(devcontrol.CredentialInfo)},
		{"a candidate", plugin.CredentialCandidate{
			Key: "k", Type: "core.bearer/v1", IdentityLabel: "l", Provenance: "p", PrivilegeTier: &plugin.CredentialPrivilegeTier{Scale: "s", Ordinal: 3},
			TargetClaims: []plugin.CredentialTargetClaim{{Kind: "origin", Value: "https://127.0.0.1:1"}},
		}, new(devcontrol.CredentialCandidate)},
		{"a reset", plugin.IssuedCredentialReset{Reset: true}, new(devcontrol.CredentialRecipeReset)},
		{"an issuer", plugin.CredentialIssuer{
			Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: plugin.IssuerReasonNone,
			Parameters: []plugin.CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}},
			Inputs:     []plugin.CredentialIssuerInput{{Name: "vault", Accepts: []string{"vault.token/v1"}}},
		}, new(devcontrol.CredentialIssuer)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(tt.answer)
			if err != nil {
				t.Fatal(err)
			}
			strictDecode(t, data, tt.into)
			if again, _ := json.Marshal(tt.into); string(again) != string(data) {
				t.Fatalf("the client does not read back what the service wrote:\n%s\n%s", data, again)
			}
		})
	}
}

// What the service is asked to make of the parameters of the operation is every one of them: the values of the typed parameters of the issuer
// as much as the candidate and the cap, which no other test of the adapter would miss the loss of, as the service refuses no more than it is
// asked.
func TestTheRequestThatMakesARecipeCarriesEveryParameterOfTheOperation(t *testing.T) {
	got := issuedRequest(devcontrol.CredentialCreateIssuedParams{
		PluginID: "kubernetes", IssuerPlugin: "vault", Issuer: "typed", Label: "a label",
		Parameters:       devcontrol.CredentialIssuedParameters{Candidate: "key", MaxLeaseSeconds: 120},
		IssuerParameters: map[string]string{"role": "view", "namespace": "team-a"}, Inputs: map[string]string{"vault": "TOKEN001"},
	})
	want := plugin.CreateIssuedCredentialRequest{
		IssuerPlugin: "vault", Issuer: "typed", Label: "a label",
		Parameters:       plugin.IssuedParameters{Candidate: "key", MaxLeaseSeconds: 120},
		IssuerParameters: map[string]string{"role": "view", "namespace": "team-a"}, Inputs: map[string]string{"vault": "TOKEN001"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the service is asked %+v, want %+v", got, want)
	}
}
