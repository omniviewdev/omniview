//go:build devcontrol

package devcontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// The operations for the credentials that plugins issue are held to what the operations of every other credential are (credentials_server_test.go):
// the schema of their parameters, the shape of their answers, and the code, the sentence and the exit of each refusal.

func issuedFixtureInfo(p CredentialCreateIssuedParams) CredentialInfo {
	return CredentialInfo{
		ID: "issue-1", Type: "core.bearer/v1", Label: p.Label, Status: "ready", Kind: "issued",
		Issued: &CredentialIssuance{
			IssuerPlugin: p.IssuerPlugin, Issuer: p.Issuer, Parameters: p.Parameters, IssuerParameters: p.IssuerParameters, Lease: CredentialLease{State: "idle"},
			Leases: []CredentialConsumerLease{},
		},
	}
}

func (f *recordingCredentials) Issuers(context.Context) (any, error) {
	return []CredentialIssuer{{
		Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: "",
		Parameters: []CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Required: false, Format: ""}},
	}}, f.take("issuers", nil)
}

func (f *recordingCredentials) Candidates(_ context.Context, p CredentialCandidatesParams) (any, error) {
	return []CredentialCandidate{{
		Key: "2m-renewable", Type: "core.bearer/v1", IdentityLabel: "2 minutes, renewable", Provenance: "fixture",
		PrivilegeTier: &CredentialPrivilegeTier{Scale: "fixture", Ordinal: 1}, TargetClaims: []CredentialTargetClaim{{Kind: "origin", Value: "https://127.0.0.1:1"}},
	}}, f.take("candidates", p)
}

func (f *recordingCredentials) CreateIssued(_ context.Context, p CredentialCreateIssuedParams) (any, error) {
	return issuedFixtureInfo(p), f.take("create-issued", p)
}

func (f *recordingCredentials) ResetRecipe(_ context.Context, p CredentialResetRecipeParams) (any, error) {
	return CredentialRecipeReset{Reset: true}, f.take("reset-recipe", p)
}

func TestIssuedCredentialOperationsReachTheServiceWithTheirParameters(t *testing.T) {
	create := CredentialCreateIssuedParams{
		IssuerPlugin: "fakevault", Issuer: "token", Label: "fixture token",
		Parameters:       CredentialIssuedParameters{Candidate: "2m-renewable", MaxLeaseSeconds: 120},
		IssuerParameters: map[string]string{"role": "view", "namespace": "team-a"},
	}
	for _, tt := range []struct {
		operation string
		params    any
		change    bool
		asked     string
		want      any
	}{
		{"credentials.issuers", map[string]any{}, false, "issuers", nil},
		{"credentials.candidates", map[string]any{"issuerPlugin": "fakevault", "issuer": "token"}, false, "candidates",
			CredentialCandidatesParams{IssuerPlugin: "fakevault", Issuer: "token"}},
		{"credentials.create-issued", map[string]any{
			"issuerPlugin": "fakevault", "issuer": "token", "label": "fixture token",
			"parameters":       map[string]any{"candidate": "2m-renewable", "maxLeaseSeconds": 120},
			"issuerParameters": map[string]any{"role": "view", "namespace": "team-a"},
		}, true, "create-issued", create},
		{"credentials.reset-recipe", map[string]any{"credentialID": "issue-1"}, true, "reset-recipe",
			CredentialResetRecipeParams{CredentialID: "issue-1"}},
	} {
		t.Run(tt.operation, func(t *testing.T) {
			service := &recordingCredentials{}
			s := credentialServer(t, service)
			response := send(t, s, tt.operation, tt.params, nil)
			switch {
			case tt.change && (response.Status != "accepted" || response.OperationID == "" || len(response.Result) != 0):
				t.Fatalf("a change is an accepted operation: %+v", response)
			case !tt.change && (response.Status != "succeeded" || response.OperationID != "" || len(response.Result) == 0):
				t.Fatalf("a read answers at once: %+v", response)
			}
			if tt.change {
				if response = waitOperation(t, s, response); response.Status != "succeeded" || response.Error != nil {
					t.Fatalf("the operation did not succeed: %+v", response)
				}
			}
			if got := service.asked(tt.asked); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("the service was asked %+v, want %+v", got, tt.want)
			}
		})
	}
}

// What the service answers is encoded as it is, and a client reads it back: the issuers, the candidates with their tier and claims, a recipe with
// its lease, and whether a reset did anything.
func TestIssuedCredentialResultsAreTheAnswersOfTheService(t *testing.T) {
	s := credentialServer(t, &recordingCredentials{})
	var issuers []CredentialIssuer
	if read := send(t, s, "credentials.issuers", map[string]any{}, nil); json.Unmarshal(read.Result, &issuers) != nil ||
		!reflect.DeepEqual(issuers, []CredentialIssuer{{
			Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: "",
			Parameters: []CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Required: false, Format: ""}},
		}}) {
		t.Fatalf("issuers %s", read.Result)
	}
	var candidates []CredentialCandidate
	read := send(t, s, "credentials.candidates", map[string]any{"issuerPlugin": "fakevault", "issuer": "token"}, nil)
	if json.Unmarshal(read.Result, &candidates) != nil || len(candidates) != 1 || candidates[0].Key != "2m-renewable" ||
		candidates[0].PrivilegeTier == nil || candidates[0].PrivilegeTier.Ordinal != 1 || len(candidates[0].TargetClaims) != 1 {
		t.Fatalf("candidates %s", read.Result)
	}
	change := waitOperation(t, s, send(t, s, "credentials.create-issued", map[string]any{
		"issuerPlugin": "fakevault", "issuer": "token", "label": "l",
		"parameters":       map[string]any{"candidate": "c", "maxLeaseSeconds": 0},
		"issuerParameters": map[string]any{"role": "view"},
	}, nil))
	var info CredentialInfo
	if json.Unmarshal(change.Result, &info) != nil || info.Kind != "issued" || info.Issued == nil || info.Issued.Lease.State != "idle" || info.Issued.Parameters.Candidate != "c" ||
		!reflect.DeepEqual(info.Issued.IssuerParameters, map[string]string{"role": "view"}) {
		t.Fatalf("create-issued %s", change.Result)
	}
	var reset CredentialRecipeReset
	change = waitOperation(t, s, send(t, s, "credentials.reset-recipe", map[string]any{"credentialID": "issue-1"}, nil))
	if json.Unmarshal(change.Result, &reset) != nil || !reset.Reset {
		t.Fatalf("reset-recipe %s", change.Result)
	}
}

// The parameters of an operation are held to its schema, and what the schema does not say is refused before the service is asked.
func TestIssuedCredentialParametersAreHeldToTheirSchemas(t *testing.T) {
	parameters := map[string]any{"candidate": "c", "maxLeaseSeconds": 120}
	create := func(change func(map[string]any)) map[string]any {
		params := map[string]any{"issuerPlugin": "i", "issuer": "token", "label": "l", "parameters": parameters}
		change(params)
		return params
	}
	for _, tt := range []struct {
		name      string
		operation string
		params    any
	}{
		{"issuers with parameters", "credentials.issuers", map[string]any{"pluginID": "p"}},
		{"candidates with an unknown field", "credentials.candidates", map[string]any{"issuerPlugin": "i", "issuer": "token", "extra": 1}},
		{"candidates with the plugin of a consumer", "credentials.candidates", map[string]any{"pluginID": "p", "issuerPlugin": "i", "issuer": "token"}},
		{"candidates that are null", "credentials.candidates", nil},
		{"an unknown field of a recipe", "credentials.create-issued", create(func(p map[string]any) { p["force"] = true })},
		{"parameters that are not an object", "credentials.create-issued", create(func(p map[string]any) { p["parameters"] = "c" })},
		{"parameters with an unknown name", "credentials.create-issued", create(func(p map[string]any) { p["parameters"] = map[string]any{"candidate": "c", "ttl": 1} })},
		{"a longest lease that is text", "credentials.create-issued", create(func(p map[string]any) { p["parameters"] = map[string]any{"candidate": "c", "maxLeaseSeconds": "120"} })},
		{"a longest lease that is not whole", "credentials.create-issued", create(func(p map[string]any) { p["parameters"] = map[string]any{"candidate": "c", "maxLeaseSeconds": 1.5} })},
		{"a candidate that is not text", "credentials.create-issued", create(func(p map[string]any) { p["parameters"] = map[string]any{"candidate": []string{"c"}} })},
		{"issuer parameters that are not an object", "credentials.create-issued", create(func(p map[string]any) { p["issuerParameters"] = "role" })},
		{"issuer parameters that are a list", "credentials.create-issued", create(func(p map[string]any) { p["issuerParameters"] = []string{"role"} })},
		{"an issuer parameter that is not text", "credentials.create-issued", create(func(p map[string]any) { p["issuerParameters"] = map[string]any{"role": 7} })},
		{"an issuer parameter that is an object", "credentials.create-issued", create(func(p map[string]any) { p["issuerParameters"] = map[string]any{"role": map[string]any{"a": "b"}} })},
		{"a recipe made as material is", "credentials.create-issued", create(func(p map[string]any) { p["material"] = map[string]string{"token": materialCanary} })},
		{"a recipe for the plugin of a consumer, which a recipe has none of", "credentials.create-issued", create(func(p map[string]any) { p["pluginID"] = "p" })},
		{"a reset with a label", "credentials.reset-recipe", map[string]any{"credentialID": "c", "label": "l"}},
		{"a reset with a plugin", "credentials.reset-recipe", map[string]any{"pluginID": "p", "credentialID": "c"}},
		{"a reset that is null", "credentials.reset-recipe", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := &recordingCredentials{}
			s := credentialServer(t, service)
			response := send(t, s, tt.operation, tt.params, nil)
			encoded, _ := json.Marshal(response)
			if response.Error == nil || response.Error.Code != "invalid_params" || response.OperationID != "" || service.calls() != 0 {
				t.Fatalf("accepted: %s (service asked %d times)", encoded, service.calls())
			}
			if strings.Contains(string(encoded), materialCanary) {
				t.Fatalf("the refusal shows the parameters: %s", encoded)
			}
		})
	}
}

func TestIssuedCredentialOperationsWithoutAServiceAreRefused(t *testing.T) {
	client := credentialClient(t, nil)
	for _, operation := range []string{"credentials.issuers", "credentials.candidates", "credentials.create-issued", "credentials.reset-recipe"} {
		response, err := client.Call(context.Background(), operation, map[string]any{})
		if devcontract.ExitCode(err) != 3 || response.Error == nil || response.Error.Code != "credentials_unavailable" || response.OperationID != "" {
			t.Fatalf("%s: %+v %v", operation, response, err)
		}
	}
}

// A refusal that issued credentials add reaches the client with the service's own code and sentence, and exits with the class of its code,
// whether it answers a read or ends a change.
func TestAnIssuedCredentialRefusalKeepsItsCodeItsSentenceAndItsExit(t *testing.T) {
	for _, tt := range []struct {
		code, sentence string
		exit           int
	}{
		{"CREDENTIAL_ISSUER_INVALID", "That plugin does not offer that issuer, or Omniview does not serve it.", 2},
		{"CREDENTIAL_CANDIDATE_INVALID", "The issuer does not offer that candidate. Reload its candidates and choose one of them.", 2},
		{"CREDENTIAL_ISSUED_ARGUMENT_INVALID", "The plugin, the issuer or the candidate is not text of the kind and size that Omniview admits.", 2},
		{"CREDENTIAL_LEASE_CAP_INVALID", "The longest lease must be 0, for the default, or from 2 to 86400 seconds.", 2},
		{"CREDENTIAL_ISSUER_NOT_RUNNING", "The plugin that issues this credential is not running.", 3},
		{"CREDENTIAL_NOT_FOUND", "That credential no longer exists. Reload the list.", 3},
	} {
		t.Run(tt.code, func(t *testing.T) {
			service := &recordingCredentials{failure: fmt.Errorf("while serving: %w", &CredentialError{Code: tt.code, Message: tt.sentence})}
			client := credentialClient(t, service)
			read, err := client.Call(context.Background(), "credentials.candidates", CredentialCandidatesParams{IssuerPlugin: "i", Issuer: "token"})
			if devcontract.ExitCode(err) != tt.exit || read.Error == nil || read.Error.Code != tt.code || read.Error.Message != tt.sentence {
				t.Fatalf("read: %+v %v", read, err)
			}
			for operation, params := range map[string]any{
				"credentials.create-issued": CredentialCreateIssuedParams{IssuerPlugin: "i", Issuer: "token", Label: "l"},
				"credentials.reset-recipe":  CredentialResetRecipeParams{CredentialID: "c"},
			} {
				accepted, callErr := client.Call(context.Background(), operation, params)
				if callErr != nil {
					t.Fatal(callErr)
				}
				done, waitErr := client.Wait(context.Background(), accepted.OperationID, 2*time.Second)
				if devcontract.ExitCode(waitErr) != tt.exit || done.Status != "failed" || done.Error == nil || done.Error.Code != tt.code || done.Error.Message != tt.sentence {
					t.Fatalf("%s: %+v %v", operation, done, waitErr)
				}
			}
		})
	}
}
