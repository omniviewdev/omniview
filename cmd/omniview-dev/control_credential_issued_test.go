package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

// The commands for the credentials that plugins issue are tested as the others are (control_credential_commands_test.go): against the
// fake of the route, which answers as the host's does, with the canary as the value that no output may hold.

const issuedParameters = `{"candidate":"2m-renewable","maxLeaseSeconds":"120"}`

// issuerValues are the values of the typed parameters of an issuer, as a person writes them in the file that --issuer-parameters-file names.
const issuerValues = `{"role":"view","namespace":"team-a"}`

// issuedBase is the command that makes an issued credential, to which a test adds or takes away what it tries.
func issuedBase(extra ...string) []string {
	return append([]string{
		"credentials", "create-issued", "--issuer-plugin", "fakevault", "--issuer", "token", "--label", "fixture token",
		"--parameters-file", "-",
	}, extra...)
}

// without is the arguments with the flag, and its value, taken out.
func without(args []string, flag string) []string {
	var kept []string
	for i := 0; i < len(args); i++ {
		if args[i] == flag {
			i++
			continue
		}
		kept = append(kept, args[i])
	}
	return kept
}

func TestIssuedCredentialCommandParameters(t *testing.T) {
	for _, tt := range []struct {
		args                     []string
		input, operation, params string
	}{
		{[]string{"credentials", "issuers"}, "", "credentials.issuers", `{}`},
		{[]string{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"}, "",
			"credentials.candidates", `{"issuerPlugin":"fakevault","issuer":"token"}`},
		{issuedBase(), issuedParameters, "credentials.create-issued",
			`{"issuerPlugin":"fakevault","issuer":"token","parameters":{"candidate":"2m-renewable","maxLeaseSeconds":120},"label":"fixture token"}`},
		// The longest lease is optional: the service reads none as its default.
		{issuedBase(), `{"candidate":"renewable"}`, "credentials.create-issued",
			`{"issuerPlugin":"fakevault","issuer":"token","parameters":{"candidate":"renewable","maxLeaseSeconds":0},"label":"fixture token"}`},
		// Whether a number is one that the service admits is for the service to say.
		{issuedBase(), `{"candidate":"renewable","maxLeaseSeconds":"-5"}`, "credentials.create-issued",
			`{"issuerPlugin":"fakevault","issuer":"token","parameters":{"candidate":"renewable","maxLeaseSeconds":-5},"label":"fixture token"}`},
		{[]string{"credentials", "reset-recipe", "--credential", "issue-0123"}, "",
			"credentials.reset-recipe", `{"credentialID":"issue-0123"}`},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if err != nil {
				t.Fatal(err)
			}
			if command.operation != tt.operation {
				t.Fatalf("operation %q, want %q", command.operation, tt.operation)
			}
			got, _ := json.Marshal(command.params)
			if string(got) != tt.params {
				t.Fatalf("params %s, want %s", got, tt.params)
			}
		})
	}
}

func TestIssuedCredentialChangesWaitByDefault(t *testing.T) {
	for _, args := range [][]string{
		issuedBase(),
		{"credentials", "reset-recipe", "--credential", "c"},
	} {
		command, err := parseControlCommandForTest(args, strings.NewReader(issuedParameters), &bytes.Buffer{})
		if err != nil || !command.wait {
			t.Fatalf("%v waits=%v err=%v", args, command.wait, err)
		}
		command, err = parseControlCommandForTest(append(args, "--wait=false"), strings.NewReader(issuedParameters), &bytes.Buffer{})
		if err != nil || command.wait {
			t.Fatalf("%v with --wait=false waits=%v err=%v", args, command.wait, err)
		}
	}
}

// The parameters come in as the material does: from a file or from standard input, and from nowhere else.
func TestIssuedParametersComeFromAFileOrStandardInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "parameters.json")
	if err := os.WriteFile(file, []byte(issuedParameters), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile, err := parseControlCommandForTest(append(without(issuedBase(), "--parameters-file"), "--parameters-file", file), strings.NewReader("ignored"), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	fromInput, err := parseControlCommandForTest(issuedBase(), strings.NewReader(issuedParameters), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	for name, command := range map[string]controlCommand{"file": fromFile, "standard input": fromInput} {
		params, ok := command.params.(devcontrol.CredentialCreateIssuedParams)
		if !ok || params.Parameters != (devcontrol.CredentialIssuedParameters{Candidate: "2m-renewable", MaxLeaseSeconds: 120}) {
			t.Fatalf("%s: wrong parameters: %+v", name, command.params)
		}
	}
}

func TestIssuedCredentialCommandsRejectInvalidInputBeforeTheHost(t *testing.T) {
	file := filepath.Join(t.TempDir(), "parameters.json")
	if err := os.WriteFile(file, []byte(issuedParameters), 0o600); err != nil {
		t.Fatal(err)
	}
	// What a refusal must not show, in the parameters that it refuses.
	badParameters := []string{
		canary, `{"candidate":"` + canary + `"`, `["` + canary + `"]`, `null`, ``, `{"candidate":null}`, `{"candidate":7}`,
		`{"candidate":"` + canary + `"} ` + canary, `{"candidate":"c","maxLeaseSeconds":3600}`,
		`{"candidate":"c","maxLeaseSeconds":"` + canary + `"}`, `{"candidate":"c","maxLeaseSeconds":"99999999999999999999"}`,
		`{"candidate":"c","maxLeaseSeconds":""}`, `{"candidate":"c","maxLeaseSeconds":"1.5"}`,
		`{"candidate":"c","` + canary + `":"x"}`, `{"candidate":"c","token":"` + canary + `"}`,
	}
	type attempt struct {
		args  []string
		input string
	}
	attempts := []attempt{
		{[]string{"credentials", "issuers", "--plugin", "p"}, ""},
		{[]string{"credentials", "issuers", "extra"}, ""},
		{[]string{"credentials", "candidates", "--issuer", "token"}, ""},
		{[]string{"credentials", "candidates", "--issuer-plugin", "fakevault"}, ""},
		{[]string{"credentials", "candidates", "--issuer-plugin", "a/b", "--issuer", "token"}, ""},
		{[]string{"credentials", "candidates", "--plugin", "kubernetes", "--issuer-plugin", "fakevault", "--issuer", "token"}, ""},
		{issuedBase("--plugin", "kubernetes"), issuedParameters},
		{without(issuedBase(), "--issuer-plugin"), issuedParameters},
		{without(issuedBase(), "--issuer"), issuedParameters},
		{without(issuedBase(), "--label"), issuedParameters},
		{without(issuedBase(), "--parameters-file"), issuedParameters},
		{append(without(issuedBase(), "--parameters-file"), "--parameters-file", filepath.Join(t.TempDir(), "absent")), ""},
		{append(without(issuedBase(), "--parameters-file"), "--parameters-file", canary), ""},
		{[]string{"credentials", "reset-recipe"}, ""},
		{[]string{"credentials", "reset-recipe", "--plugin", "p", "--credential", "c"}, ""},
		{[]string{"credentials", "reset-recipe", "--credential", "c", "--parameters-file", file}, ""},
	}
	for _, input := range badParameters {
		attempts = append(attempts, attempt{issuedBase(), input})
	}
	for _, tt := range attempts {
		t.Run(strings.Join(tt.args, " ")+"/"+tt.input[:min(len(tt.input), 24)], func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if devcontract.ExitCode(err) != 2 {
				t.Fatalf("not a usage error: %v %+v", err, command)
			}
			if strings.Contains(err.Error(), canary) {
				t.Fatal("the error shows what was given")
			}
			var out, diagnostics bytes.Buffer
			if code := runWithInput(context.Background(), tt.args, strings.NewReader(tt.input), &out, &diagnostics); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if strings.Contains(out.String()+diagnostics.String(), canary) {
				t.Fatal("an output shows what was given")
			}
		})
	}
}

// A flag that tries to take the parameters is a flag that does not exist, as it is for the material, and a refusal never says what it was
// given.
func TestNoFlagTakesTheParametersOfAnIssuedCredential(t *testing.T) {
	for _, extra := range [][]string{
		{"--parameters", issuedParameters}, {"--parameters=" + canary}, {"--candidate", canary}, {"--candidate=" + canary},
		{"--max-lease-seconds", "120"}, {"--maxLeaseSeconds=" + canary}, {"--ttl", canary}, {canary},
		{"--issuer-parameters", issuerValues}, {"--issuer-parameters=" + canary}, {"--issuer-parameter", "role=" + canary}, {"--role", canary},
		{"--namespace=" + canary},
	} {
		for _, withJSON := range []bool{false, true} {
			args := append(issuedBase(), extra...)
			if withJSON {
				args = append(args, "--json")
			}
			var out, diagnostics bytes.Buffer
			if code := runWithInput(context.Background(), args, strings.NewReader(issuedParameters), &out, &diagnostics); code != 2 {
				t.Fatalf("%q was accepted: exit %d", extra, code)
			}
			if strings.Contains(out.String()+diagnostics.String(), canary) {
				t.Fatalf("%q was echoed: %s %s", extra, &out, &diagnostics)
			}
		}
	}
}

// issuedRecipe is an issued credential of the kubernetes plugin, made by the issuer of the fixture, with the lease that stands.
func issuedRecipe(id, label string, parameters devcontrol.CredentialIssuedParameters, lease devcontrol.CredentialLease) devcontrol.CredentialInfo {
	status := "ready"
	if lease.State == "needs-attention" {
		status = "needs-attention"
	}
	return devcontrol.CredentialInfo{
		ID: id, Type: "core.bearer/v1", Label: label, Status: status, Kind: "issued",
		Issued:  &devcontrol.CredentialIssuance{IssuerPlugin: "fakevault", Issuer: "token", Parameters: parameters, Lease: lease},
		Updated: time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC),
	}
}

// issuedAnswers are the results that the fake route gives for the operations of issued credentials, and for the list that shows them.
func issuedAnswers() map[string]any {
	expires := time.Date(2026, 12, 7, 21, 30, 5, 0, time.UTC)
	parameters := devcontrol.CredentialIssuedParameters{Candidate: "2m-renewable", MaxLeaseSeconds: 120}
	recipe := func(id, label string, lease devcontrol.CredentialLease) devcontrol.CredentialInfo {
		return issuedRecipe(id, label, parameters, lease)
	}
	// A credential of the issuer that declares typed parameters, with the values that it was made with.
	values := map[string]string{"role": "view", "namespace": "team-a"}
	made := recipe("issue-0123", "fixture token", devcontrol.CredentialLease{State: "idle"})
	made.Issued.Issuer, made.Issued.IssuerParameters = "typed", values
	made.Issued.Inputs = map[string]string{"vault": "TOKEN001"}
	typed := recipe("issue-typed", "a typed one", devcontrol.CredentialLease{State: "active", Expires: &expires})
	typed.Issued.Issuer, typed.Issued.IssuerParameters = "typed", values
	// A credential that reads another, which is gone.
	chained := recipe("issue-chained", "a chained one", devcontrol.CredentialLease{State: "needs-attention", Failure: "input-gone", Input: "vault"})
	chained.Issued.Inputs = map[string]string{"vault": "TOKEN001"}
	// A credential that two plugins read, and whose lease is told for each of them: the whole is the worse of the two.
	shared := recipe("issue-shared", "a shared one", devcontrol.CredentialLease{State: "needs-attention", Failure: "refused"})
	shared.Issued.Leases = []devcontrol.CredentialConsumerLease{
		{Plugin: "alpha", Lease: devcontrol.CredentialLease{State: "active", Expires: &expires}},
		{Plugin: "beta", Lease: devcontrol.CredentialLease{State: "needs-attention", Failure: "refused"}},
	}
	return map[string]any{
		"credentials.issuers": []devcontrol.CredentialIssuer{
			{Plugin: "fakevault", Issuer: "token", Produces: "core.bearer/v1", Serving: true, Reason: "", Parameters: []devcontrol.CredentialIssuerParameter{}},
			{
				Plugin: "fakevault", Issuer: "typed", Produces: "core.bearer/v1", Serving: true, Reason: "",
				Parameters: []devcontrol.CredentialIssuerParameter{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Required: false, Format: ""}},
			},
			{Plugin: "oidc", Issuer: "sso", Produces: "core.bearer/v1", Serving: false, Reason: "asks-a-person"},
			{
				Plugin: "vault", Issuer: "kv", Produces: "core.basic/v1", Serving: true, Reason: "",
				Inputs: []devcontrol.CredentialIssuerInput{{Name: "vault", Accepts: []string{"vault.token/v1", "core.bearer/v1"}}},
			},
			{Plugin: "cloud", Issuer: "role", Produces: "core.bearer/v1", Serving: false, Reason: "revokes"},
		},
		"credentials.candidates": []devcontrol.CredentialCandidate{
			{Key: "2m-renewable", Type: "core.bearer/v1", IdentityLabel: "2 minutes, renewable", Provenance: "fixture", TargetClaims: []devcontrol.CredentialTargetClaim{}},
			{Key: "admin", Type: "core.bearer/v1", IdentityLabel: "", Provenance: "", PrivilegeTier: &devcontrol.CredentialPrivilegeTier{Scale: "vault", Ordinal: 2},
				TargetClaims: []devcontrol.CredentialTargetClaim{{Kind: "origin", Value: "https://127.0.0.1:8200"}, {Kind: "cluster", Value: "kind-1"}}},
		},
		"credentials.create-issued": made,
		"credentials.reset-recipe":  devcontrol.CredentialRecipeReset{Reset: true},
		"credentials.list": []devcontrol.CredentialInfo{
			{ID: "STORED01", Type: "core.bearer/v1", Label: "kind reader", Revision: 3, Status: "ready", Kind: "stored",
				Updated: time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)},
			recipe("issue-active", "an active one", devcontrol.CredentialLease{State: "active", Expires: &expires}),
			recipe("issue-parked", "a parked one", devcontrol.CredentialLease{State: "needs-attention"}),
			recipe("issue-failing", "a failing one", devcontrol.CredentialLease{State: "issuing", Failure: "access-required"}),
			typed, chained, shared,
			{ID: "BROKEN01", Label: "kept", Status: "damaged", Kind: ""},
		},
	}
}

// squeezed is an answer with the runs of spaces of each line made one, so that what a test expects does not depend on the width of a column.
func squeezed(answer string) string {
	lines := strings.Split(answer, "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	return strings.Join(lines, "\n")
}

func TestIssuedCredentialCommandsPrintTheAnswersOfTheService(t *testing.T) {
	route := newCredentialRoute()
	route.results = issuedAnswers()
	root, requests := controlFixture(t, nil, route.handle)
	values := filepath.Join(t.TempDir(), "issuer-parameters.json")
	if err := os.WriteFile(values, []byte(issuerValues), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args  []string
		input string
		want  []string
	}{
		{[]string{"credentials", "issuers"}, "", []string{
			"PLUGIN ISSUER PRODUCES SERVED PARAMETERS WHY NOT INPUTS", "fakevault token core.bearer/v1 yes - - -",
			"fakevault typed core.bearer/v1 yes role (required, format text), namespace -",
			"oidc sso core.bearer/v1 no - asks-a-person: it may ask the user to sign in or to answer",
			"vault kv core.basic/v1 yes - - vault (vault.token/v1 or core.bearer/v1)",
			"cloud role core.bearer/v1 no - revokes: its leases are revoked upstream",
		}},
		{[]string{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"}, "", []string{
			"KEY TYPE IDENTITY PROVENANCE TIER TARGET CLAIMS", "2m-renewable core.bearer/v1 2 minutes, renewable fixture - -",
			"admin core.bearer/v1 - - vault:2 origin=https://127.0.0.1:8200, cluster=kind-1",
		}},
		{append(issuedBase(), "--issuer-parameters-file", values), issuedParameters, []string{
			"created issued credential issue-0123", "issuer: fakevault/typed", "candidate: 2m-renewable", "max lease: 120 seconds",
			"lease: idle", "issuer parameters:", "namespace = team-a", "role = view", "inputs:", "vault = credential TOKEN001", "nothing is issued yet",
		}},
		{[]string{"credentials", "reset-recipe", "--credential", "issue-0123"}, "", []string{
			"reset: the host had stopped asking the issuer for credential issue-0123, and asks again now",
		}},
		{[]string{"credentials", "list"}, "", []string{
			"ID KIND TYPE LABEL STATUS ISSUER LEASE EXPIRES REVISION UPDATED PARAMETERS INPUTS READ BY",
			"STORED01 stored core.bearer/v1 kind reader ready - - - 3 2026-12-07T20:00:00Z -",
			"issue-active issued core.bearer/v1 an active one ready fakevault/token active 2026-12-07T21:30:05Z - 2026-12-07T21:00:00Z -",
			"issue-parked issued core.bearer/v1 a parked one needs-attention fakevault/token needs-attention - - 2026-12-07T21:00:00Z -",
			"issue-failing issued core.bearer/v1 a failing one ready fakevault/token issuing (access-required) - - 2026-12-07T21:00:00Z -",
			"issue-typed issued core.bearer/v1 a typed one ready fakevault/typed active 2026-12-07T21:30:05Z - 2026-12-07T21:00:00Z namespace=team-a, role=view -",
			"issue-chained issued core.bearer/v1 a chained one needs-attention fakevault/token needs-attention (input-gone: vault) - - 2026-12-07T21:00:00Z - vault=TOKEN001",
			"issue-shared issued core.bearer/v1 a shared one needs-attention fakevault/token needs-attention (refused) - - 2026-12-07T21:00:00Z - - " +
				"alpha=active, beta=needs-attention (refused)",
			"BROKEN01 unknown kept damaged - - - 0",
		}},
	} {
		t.Run(strings.Join(tt.args[:2], " "), func(t *testing.T) {
			stdout, stderr, code := runCredentialCommand(t, root, tt.input, tt.args...)
			if code != 0 || stderr != "" || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
				t.Fatalf("exit %d, stderr %q, stdout %s", code, stderr, stdout)
			}
			for _, text := range tt.want {
				if !strings.Contains(squeezed(stdout), text) {
					t.Errorf("stdout lacks %q:\n%s", text, stdout)
				}
			}
		})
	}
	if sent := credentialRequests(*requests); len(sent) != 5 {
		t.Fatalf("the route received %d credential operations, want 5", len(sent))
	}
}

// The default cap is shown as the host's, and an issued credential that has a lease already is not told that nothing is issued.
func TestAnIssuedCredentialIsToldWithItsLeaseAndItsCap(t *testing.T) {
	made := issuedRecipe("issue-0123", "fixture token", devcontrol.CredentialIssuedParameters{Candidate: "2m-renewable", MaxLeaseSeconds: 0},
		devcontrol.CredentialLease{State: "active"})
	route := newCredentialRoute()
	route.results["credentials.create-issued"] = made
	root, _ := controlFixture(t, nil, route.handle)
	stdout, stderr, code := runCredentialCommand(t, root, issuedParameters, issuedBase()...)
	if code != 0 || stderr != "" || !strings.Contains(stdout, "max lease: the host's default") || strings.Contains(stdout, "nothing is issued yet") ||
		strings.Contains(stdout, "issuer parameters") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestIssuedCredentialCommandsSayWhenThereIsNothingToShow(t *testing.T) {
	route := newCredentialRoute()
	route.results = map[string]any{
		"credentials.issuers": []devcontrol.CredentialIssuer{}, "credentials.candidates": []devcontrol.CredentialCandidate{},
		"credentials.reset-recipe": devcontrol.CredentialRecipeReset{Reset: false},
	}
	root, _ := controlFixture(t, nil, route.handle)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"credentials", "issuers"}, "no issuers: no plugin that runs with credential support declares one"},
		{[]string{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"}, "no candidates: issuer token of plugin fakevault offers none"},
		{[]string{"credentials", "reset-recipe", "--credential", "issue-0123"},
			"unchanged: the host had not stopped asking the issuer for credential issue-0123, and it was left as it was"},
	} {
		stdout, stderr, code := runCredentialCommand(t, root, "", tt.args...)
		if code != 0 || stderr != "" || !strings.Contains(stdout, tt.want) {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", tt.args, code, stdout, stderr)
		}
	}
}

// The text that plugins give for an issuer, a candidate or a credential is shown as a terminal may be given it: the names and the formats
// of the parameters that an issuer declares, and the values that a credential was made with, as the rest.
func TestIssuedCredentialCommandsShowNoControlCharacterOfAPlugin(t *testing.T) {
	hostile := issuedRecipe("i\x1b[2J", "l\x07", devcontrol.CredentialIssuedParameters{Candidate: "c\x00", MaxLeaseSeconds: 0},
		devcontrol.CredentialLease{State: "active\x1b", Failure: "f\r"})
	hostile.Issued.IssuerParameters = map[string]string{"n\x1b[31m": "v\r\t\x00\x07"}
	route := newCredentialRoute()
	route.results = map[string]any{
		"credentials.issuers": []devcontrol.CredentialIssuer{{
			Plugin: "p\x1b[31m", Issuer: "i\x00", Produces: "t", Serving: false, Reason: "x\ny",
			Parameters: []devcontrol.CredentialIssuerParameter{{Name: "n\x1b[2J", Required: true, Format: "f\x07\t"}},
		}},
		"credentials.candidates": []devcontrol.CredentialCandidate{{Key: "k\x1b[2J", Type: "t", IdentityLabel: "l\r", Provenance: "p\x07",
			PrivilegeTier: &devcontrol.CredentialPrivilegeTier{Scale: "s\x1b", Ordinal: 1}, TargetClaims: []devcontrol.CredentialTargetClaim{{Kind: "k\t", Value: "v\x1b"}}}},
		"credentials.list":          []devcontrol.CredentialInfo{hostile},
		"credentials.create-issued": hostile,
	}
	root, _ := controlFixture(t, nil, route.handle)
	for _, args := range [][]string{
		{"credentials", "issuers"}, {"credentials", "candidates", "--issuer-plugin", "p", "--issuer", "i"}, {"credentials", "list"},
		issuedBase(),
	} {
		stdout, _, code := runCredentialCommand(t, root, issuedParameters, args...)
		if code != 0 || stdout == "" {
			t.Fatalf("%v: exit %d, stdout %q", args, code, stdout)
		}
		if strings.ContainsAny(stdout, "\x1b\x00\x07\r\t") {
			t.Fatalf("%v: a control character reached the terminal: %q", args, stdout)
		}
	}
}

func TestIssuedCredentialJSONOutputIsTheResponseEnvelope(t *testing.T) {
	route := newCredentialRoute()
	route.results = issuedAnswers()
	root, _ := controlFixture(t, nil, route.handle)
	var response devcontract.Response
	stdout, stderr, code := runCredentialCommand(t, root, issuedParameters, append(issuedBase(), "--json")...)
	var info devcontrol.CredentialInfo
	if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &response) != nil || response.Status != "succeeded" ||
		json.Unmarshal(response.Result, &info) != nil || info.Kind != "issued" || info.Issued == nil || info.Issued.Lease.State != "idle" {
		t.Fatalf("exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	stdout, _, code = runCredentialCommand(t, root, "", "credentials", "list", "--json")
	var infos []devcontrol.CredentialInfo
	if code != 0 || json.Unmarshal([]byte(stdout), &response) != nil || json.Unmarshal(response.Result, &infos) != nil || len(infos) != 8 {
		t.Fatalf("a list is metadata in an envelope: exit %d, stdout %s", code, stdout)
	}
	for _, args := range [][]string{{"credentials", "issuers", "--json"}, {"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token", "--json"}} {
		stdout, stderr, code = runCredentialCommand(t, root, "", args...)
		if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &response) != nil || response.Status != "succeeded" || len(response.Result) == 0 {
			t.Fatalf("%v: exit %d, stderr %q, stdout %s", args, code, stderr, stdout)
		}
	}
}

// The refusals that issued credentials add are told in the code and the sentence of the service, and exit with the class of their code: 2
// for what was asked, 3 for an issuer or a credential that is not there, and 5 for an issuer that runs and does not serve.
func TestIssuedCredentialRefusalsPrintTheCodeAndTheSentenceOfTheService(t *testing.T) {
	for _, tt := range []struct {
		code     string
		sentence string
		exit     int
	}{
		{"CREDENTIAL_ISSUER_INVALID", "That plugin does not offer that issuer, or Omniview does not serve it. Choose one of the issuers that the list shows as served.", 2},
		{"CREDENTIAL_CANDIDATE_INVALID", "The issuer does not offer that candidate. Reload its candidates and choose one of them.", 2},
		{"CREDENTIAL_ISSUED_ARGUMENT_INVALID", "The plugin, the issuer or the candidate is not text of the kind and size that Omniview admits. Reload the lists and try again.", 2},
		{"CREDENTIAL_LEASE_CAP_INVALID", "The longest lease must be 0, for the default, or from 2 to 86400 seconds. Enter another number of seconds.", 2},
		{"CREDENTIAL_ISSUER_PARAMETER_UNKNOWN", "A value was given for a parameter that the issuer does not take. Give values only for the parameters that the issuer lists.", 2},
		{"CREDENTIAL_ISSUER_PARAMETER_MISSING", `The parameter "role" is required. Enter a value for it.`, 2},
		{"CREDENTIAL_ISSUER_PARAMETER_INVALID", `The value of "role" must be 1 to 2048 bytes of printable text on one line. Enter another value.`, 2},
		{"CREDENTIAL_ISSUER_NOT_RUNNING", "The plugin that issues this credential is not running. Start it and try again.", 3},
		{"CREDENTIAL_ISSUER_FAILED", "The plugin that issues this credential did not answer, or answered with an error. Try again in a moment, and if it keeps failing, check the issuer plugin.", 5},
		{"CREDENTIAL_ISSUER_ACCESS_REQUIRED", "The plugin that issues this credential needs access that Omniview cannot give it: a grant, a sign-in or a credential. Provide it where the plugin asks for it, then try again.", 5},
		{"CREDENTIAL_ISSUER_ANSWER_INVALID", "The answer of the plugin that issues this credential was not valid, and Omniview refused it. This is a defect of the issuer plugin: update it, or report it to its author.", 5},
		{"CREDENTIAL_NOT_FOUND", "That credential no longer exists. Reload the list.", 3},
		{"CREDENTIAL_STORE_UNAVAILABLE", "The credential store is not available. Try again.", 5},
		{"CREDENTIAL_TIMEOUT", "The credential operation took too long. Try again.", 7},
	} {
		t.Run(tt.code, func(t *testing.T) {
			route := newCredentialRoute()
			// Whatever exit the fake route gives is not on the wire: the client makes it of the code.
			for _, operation := range []string{"credentials.candidates", "credentials.create-issued", "credentials.reset-recipe"} {
				route.failures[operation] = devcontract.Fail(0, tt.code, tt.sentence)
			}
			root, _ := controlFixture(t, nil, route.handle)
			for _, args := range [][]string{
				{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"},
				issuedBase(),
				{"credentials", "reset-recipe", "--credential", "issue-0123"},
			} {
				stdout, stderr, code := runCredentialCommand(t, root, issuedParameters, args...)
				if code != tt.exit || stdout != "" || stderr != tt.code+": "+tt.sentence+"\n" {
					t.Fatalf("%v: exit %d (want %d), stdout %q, stderr %q", args[:2], code, tt.exit, stdout, stderr)
				}
				if strings.Contains(stdout+stderr, "2m-renewable") {
					t.Fatalf("%v: a refusal shows the parameters", args[:2])
				}
			}
			stdout, stderr, code := runCredentialCommand(t, root, issuedParameters, append(issuedBase(), "--json")...)
			var failed devcontract.Response
			if code != tt.exit || stderr != "" || json.Unmarshal([]byte(stdout), &failed) != nil || failed.Error == nil || failed.Error.Code != tt.code || failed.Error.Message != tt.sentence {
				t.Fatalf("--json: exit %d, stderr %q, stdout %s", code, stderr, stdout)
			}
		})
	}
}

func TestIssuedCredentialChangesReportAnAcceptedOperationWhenNotWaited(t *testing.T) {
	route := newCredentialRoute()
	route.results = issuedAnswers()
	root, _ := controlFixture(t, nil, route.handle)
	for _, tt := range []struct {
		args  []string
		input string
	}{
		{append(issuedBase(), "--wait=false"), issuedParameters},
		{[]string{"credentials", "reset-recipe", "--credential", "issue-0123", "--wait=false"}, ""},
	} {
		stdout, stderr, code := runCredentialCommand(t, root, tt.input, tt.args...)
		if code != 0 || stderr != "" || !strings.Contains(stdout, "accepted: operation op-"+tt.args[0]+"."+tt.args[1]) {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", tt.args[:2], code, stdout, stderr)
		}
	}
}

// Development control exists only in a development instance. A command that finds anything else at the discovered endpoint sends nothing to it.
func TestIssuedCredentialCommandsRefuseAnInstanceThatIsNotADevelopmentInstance(t *testing.T) {
	route := newCredentialRoute()
	root, requests := controlFixture(t, func(d *devcontract.InstanceDescriptor) { d.Kind = "production" }, route.handle)
	commands := [][]string{
		{"credentials", "issuers"},
		{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"},
		issuedBase(),
		{"credentials", "reset-recipe", "--credential", "issue-0123"},
	}
	for _, args := range commands {
		stdout, stderr, code := runCredentialCommand(t, root, issuedParameters, args...)
		if code != 4 || stdout != "" || !strings.HasPrefix(stderr, "stale_target: ") {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args[:2], code, stdout, stderr)
		}
	}
	if len(credentialRequests(*requests)) != 0 || len(*requests) != len(commands) {
		t.Fatalf("a credential operation reached an instance that is not a development instance: %+v", *requests)
	}
}

// A command that cannot write its answer does not exit as if it had.
func TestIssuedCredentialAnswerThatCannotBeWrittenIsAFailure(t *testing.T) {
	route := newCredentialRoute()
	route.results = issuedAnswers()
	root, _ := controlFixture(t, nil, route.handle)
	for _, args := range [][]string{
		{"credentials", "issuers"},
		{"credentials", "candidates", "--issuer-plugin", "fakevault", "--issuer", "token"},
		{"credentials", "reset-recipe", "--credential", "issue-0123"},
		{"credentials", "list"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var diagnostics bytes.Buffer
			code := runWithInput(context.Background(), append(args, "--workspace", root), strings.NewReader(""), fullOutput{}, &diagnostics)
			if code != 5 || !strings.Contains(diagnostics.String(), "output_failed") {
				t.Fatalf("exit %d, diagnostics %q", code, diagnostics.String())
			}
		})
	}
}

// The help of a command says where its input comes from, and does not offer a flag that it does not have.
func TestIssuedCredentialCommandHelp(t *testing.T) {
	for _, tt := range []struct {
		args    []string
		want    []string
		missing []string
	}{
		{[]string{"credentials", "create-issued", "--help"}, []string{"--parameters-file", "--issuer-parameters-file", "--issuer-plugin", "--issuer", "--label",
			`{"candidate":"KEY","maxLeaseSeconds":"3600"}`, `{"role":"view"}`, "typed parameters", "Nothing is issued by it"}, []string{"--plugin "}},
		{[]string{"credentials", "candidates", "--help"}, []string{"--issuer-plugin", "--issuer", "Nothing is issued by it"},
			[]string{"--plugin ", "--parameters-file", "--issuer-parameters-file"}},
		{[]string{"credentials", "issuers", "--help"}, []string{"whether the host serves them"}, []string{"--plugin ", "--issuer-plugin", "--issuer-parameters-file"}},
		{[]string{"credentials", "reset-recipe", "--help"}, []string{"--credential"}, []string{"--parameters-file", "--issuer-parameters-file"}},
	} {
		var out, diagnostics bytes.Buffer
		if code := run(tt.args, &out, &diagnostics); code != 0 {
			t.Fatalf("%v: exit %d, %s", tt.args, code, &diagnostics)
		}
		for _, want := range tt.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v: the help lacks %q:\n%s", tt.args, want, &out)
			}
		}
		for _, missing := range tt.missing {
			if strings.Contains(out.String(), missing) {
				t.Errorf("%v: the help offers %q:\n%s", tt.args, missing, &out)
			}
		}
	}
}

// The credentials that fill the inputs of an issuer come in as NAME=CREDENTIAL_ID, once for each input, and are sent as they are given; a
// pair that is not one, and an input that is named twice, are refused before anything is sent, and a command that names none sends none.
func TestTheInputsOfAnIssuerComeAsNameEqualsCredentialAndAreSentAsGiven(t *testing.T) {
	command, err := parseControlCommandForTest(issuedBase("--input", "vault=TOKEN001", "--input", "audit=A=B"), strings.NewReader(issuedParameters), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	params, ok := command.params.(devcontrol.CredentialCreateIssuedParams)
	if !ok || !maps.Equal(params.Inputs, map[string]string{"vault": "TOKEN001", "audit": "A=B"}) {
		t.Fatalf("wrong inputs: %+v", command.params)
	}
	if sent, _ := json.Marshal(params); !strings.Contains(string(sent), `"inputs":{"audit":"A=B","vault":"TOKEN001"}`) {
		t.Fatalf("the inputs are not sent as they were given: %s", sent)
	}

	command, err = parseControlCommandForTest(issuedBase(), strings.NewReader(issuedParameters), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if sent, _ := json.Marshal(command.params); strings.Contains(string(sent), "inputs") {
		t.Fatalf("a command that names no input sends one: %s", sent)
	}

	for name, extra := range map[string][]string{
		"no equals sign":    {"--input", "vault"},
		"no name":           {"--input", "=TOKEN001"},
		"no credential":     {"--input", "vault="},
		"an input twice":    {"--input", "vault=A", "--input", "vault=B"},
		"one good, one bad": {"--input", "vault=A", "--input", "audit"},
	} {
		t.Run(name, func(t *testing.T) {
			_, refusal := parseControlCommandForTest(issuedBase(extra...), strings.NewReader(issuedParameters), &bytes.Buffer{})
			if refusal == nil || !strings.Contains(refusal.Error(), "--input") {
				t.Fatalf("the refusal is %v", refusal)
			}
		})
	}
}

// The values of the typed parameters of an issuer come in as the material of a credential does: from a file or from standard input and from
// nowhere else. They are sent as the text that they are, and a command that names no file for them sends none.
func TestIssuerParametersComeFromAFileOrStandardInputAndAreSentAsText(t *testing.T) {
	dir := t.TempDir()
	candidate, values := filepath.Join(dir, "parameters.json"), filepath.Join(dir, "issuer-parameters.json")
	for path, content := range map[string]string{candidate: issuedParameters, values: issuerValues} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := without(issuedBase(), "--parameters-file")
	for name, tt := range map[string]struct {
		args  []string
		input string
	}{
		"two files":                        {append(slices.Clone(base), "--parameters-file", candidate, "--issuer-parameters-file", values), "ignored"},
		"standard input for the values":    {append(slices.Clone(base), "--parameters-file", candidate, "--issuer-parameters-file", "-"), issuerValues},
		"standard input for the candidate": {append(slices.Clone(base), "--parameters-file", "-", "--issuer-parameters-file", values), issuedParameters},
	} {
		t.Run(name, func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if err != nil {
				t.Fatal(err)
			}
			params, ok := command.params.(devcontrol.CredentialCreateIssuedParams)
			if !ok || params.Parameters != (devcontrol.CredentialIssuedParameters{Candidate: "2m-renewable", MaxLeaseSeconds: 120}) ||
				!maps.Equal(params.IssuerParameters, map[string]string{"role": "view", "namespace": "team-a"}) {
				t.Fatalf("wrong parameters: %+v", command.params)
			}
			if sent, _ := json.Marshal(params); !strings.Contains(string(sent), `"issuerParameters":{"namespace":"team-a","role":"view"}`) {
				t.Fatalf("the values are not sent as the text that they are: %s", sent)
			}
		})
	}
	command, err := parseControlCommandForTest(issuedBase(), strings.NewReader(issuedParameters), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if sent, _ := json.Marshal(command.params); strings.Contains(string(sent), "issuerParameters") {
		t.Fatalf("a command that names no file for the values sends some: %s", sent)
	}
}

// Values that cannot be used are refused before the host is asked, as the material is, in a sentence that holds none of what was read: not a
// name, not a value, not the path. Which names an issuer declares, and which values it takes, is for the credential service to say.
func TestIssuerParametersThatCannotBeUsedAreRefusedBeforeTheHostAndNothingOfThemIsShown(t *testing.T) {
	file := filepath.Join(t.TempDir(), "parameters.json")
	if err := os.WriteFile(file, []byte(issuedParameters), 0o600); err != nil {
		t.Fatal(err)
	}
	base := append(without(issuedBase(), "--parameters-file"), "--parameters-file", file)
	type attempt struct {
		name  string
		args  []string
		input string
	}
	attempts := []attempt{
		{"a file that is absent", append(slices.Clone(base), "--issuer-parameters-file", filepath.Join(t.TempDir(), "absent")), ""},
		{"a path that is what was meant for the values", append(slices.Clone(base), "--issuer-parameters-file", canary), ""},
		{"standard input that the candidate has read", append(without(issuedBase(), "--parameters-file"), "--parameters-file", "-", "--issuer-parameters-file", "-"),
			issuedParameters},
	}
	for name, input := range map[string]string{
		"text that is not an object": canary,
		"an object that is cut":      `{"role":"` + canary + `"`,
		"an array":                   `["` + canary + `"]`,
		"null":                       `null`,
		"nothing":                    ``,
		"a value that is null":       `{"role":null}`,
		"a value that is a number":   `{"role":7}`,
		"a value that is true":       `{"role":true}`,
		"a value that is an array":   `{"role":["` + canary + `"]}`,
		"a value that is an object":  `{"role":{"` + canary + `":"x"}}`,
		"text after the object":      `{"role":"x"} ` + canary,
		"an object over the limit":   `{"role":"` + strings.Repeat("a", maxCredentialMaterialBytes) + `"}`,
	} {
		attempts = append(attempts, attempt{name, append(slices.Clone(base), "--issuer-parameters-file", "-"), input})
	}
	for _, tt := range attempts {
		t.Run(tt.name, func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if devcontract.ExitCode(err) != 2 {
				t.Fatalf("not a usage error: %v %+v", err, command)
			}
			if strings.Contains(err.Error(), canary) {
				t.Fatal("the error shows what was given")
			}
			var out, diagnostics bytes.Buffer
			if code := runWithInput(context.Background(), tt.args, strings.NewReader(tt.input), &out, &diagnostics); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if strings.Contains(out.String()+diagnostics.String(), canary) {
				t.Fatal("an output shows what was given")
			}
		})
	}
}
