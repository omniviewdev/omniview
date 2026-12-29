package plugin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/auditgate"
)

const credentialServiceFQN = "github.com/omniviewdev/omniview/backend/pkg/plugin.CredentialService."

// credentialClasses is the class of every method of the credential service, and why: a method that takes material, or changes what a
// connection authenticates with, is denied to a remote audit browser, which is the most that the gate can say (it has no class between
// the two). The reads answer metadata, ids and fixed codes, and nothing that could carry material, a handle or a reference.
func credentialClasses() map[string]auditgate.Decision {
	return map[string]auditgate.Decision{
		"CreateCredential":          auditgate.Deny,
		"CreateIssuedCredential":    auditgate.Deny,
		"ResetIssuedCredential":     auditgate.Deny,
		"ReplaceCredentialMaterial": auditgate.Deny,
		"RenameCredential":          auditgate.Deny,
		"DeleteCredential":          auditgate.Deny,
		"SetCredentialBinding":      auditgate.Deny,
		"ClearCredentialBinding":    auditgate.Deny,
		"ResetCredentialStore":      auditgate.Deny,
		"SignInConnection":          auditgate.Deny,
		"CancelSignIn":              auditgate.Deny,
		"GetCredentialDeclarations": auditgate.Allow,
		"GetCredentialPlainFields":  auditgate.Deny,
		"ListCredentials":           auditgate.Allow,
		"ListCredentialTypes":       auditgate.Allow,
		"ListCredentialUses":        auditgate.Allow,
		"ListCredentialBindings":    auditgate.Allow,
		"GetCredentialStoreStatus":  auditgate.Allow,
		"ListCredentialIssuers":     auditgate.Allow,
		"ListCredentialCandidates":  auditgate.Allow,
		"ListCredentialRevocations": auditgate.Allow,
		"SuggestCredentials":        auditgate.Allow,
	}
}

// Every method that Wails binds on the credential service is classified, with the class above, and the service has no other exported
// method: a method that is added without a row is one that the gate does not know.
func TestEveryCredentialServiceMethodIsClassifiedAsItIsHandled(t *testing.T) {
	policy, err := auditgate.Default()
	require.NoError(t, err)
	service := reflect.TypeOf((*plugin.CredentialService)(nil))
	var bound []string
	for i := range service.NumMethod() {
		bound = append(bound, service.Method(i).Name)
	}
	var classified []string
	for name, decision := range credentialClasses() {
		classified = append(classified, name)
		rule, ok := policy.Method(credentialServiceFQN + name)
		require.True(t, ok, "%s has a row", name)
		require.Equal(t, decision, rule.Decision, name)
		byID, ok := policy.MethodByID(auditgate.MethodID(credentialServiceFQN + name))
		require.True(t, ok, "%s has a row by id", name)
		require.Equal(t, decision, byID.Decision, name)
		require.NotEmpty(t, rule.Reason, name)
	}
	sort.Strings(bound)
	sort.Strings(classified)
	require.Equal(t, classified, bound, "the bound methods of the credential service are the ones that are classified")
}

// A policy that leaves a method of the credential service unclassified is one that the gate refuses to run with.
func TestAPolicyThatLeavesACredentialMethodUnclassifiedFailsTheCheck(t *testing.T) {
	data, err := os.ReadFile("../../../internal/auditgate/policy.json")
	require.NoError(t, err)
	var file map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &file))
	var methods []map[string]any
	require.NoError(t, json.Unmarshal(file["methods"], &methods))
	kept := methods[:0]
	for _, method := range methods {
		if method["fqn"] != credentialServiceFQN+"CreateCredential" {
			kept = append(kept, method)
		}
	}
	require.Len(t, kept, len(methods)-1)
	file["methods"], err = json.Marshal(kept)
	require.NoError(t, err)
	data, err = json.Marshal(file)
	require.NoError(t, err)
	policy, err := auditgate.Parse(data)
	require.NoError(t, err)

	var unclassified *auditgate.UnclassifiedError
	require.ErrorAs(t, policy.Verify(&plugin.CredentialService{}), &unclassified)
}

// A call that takes material is refused by the gate, by name and by id, and the verdict holds nothing of its arguments: a sentinel
// entered as material is in no field of it.
func TestTheGateRefusesACallThatTakesMaterialAndRecordsNothingOfIt(t *testing.T) {
	const sentinel = "audit-sentinel-6c0e2f9d41"
	policy, err := auditgate.Default()
	require.NoError(t, err)
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Wails-Client-Id", "test-client_1")
	for _, name := range []string{"CreateCredential", "ReplaceCredentialMaterial"} {
		fqn := credentialServiceFQN + name
		for _, key := range []string{
			`"methodName":` + strconv.Quote(fqn),
			`"methodID":` + strconv.FormatUint(uint64(auditgate.MethodID(fqn)), 10),
		} {
			body := `{"object":0,"method":0,"args":{"call-id":"c1",` + key +
				`,"args":["plugin",{"type":"t","label":"l","material":{"token":"` + sentinel + `"}}]}}`
			verdict := policy.EvaluateRuntime(auditgate.RuntimeRequest{
				Method: http.MethodPost, Path: "/wails/runtime", RawQuery: "", Header: header, Body: []byte(body),
				ClientID: "test-client_1", CallIDPrefix: "s1/",
			})
			require.False(t, verdict.Allowed, name)
			require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, name)
			require.Equal(t, fqn, verdict.FQN, name)
			require.Empty(t, verdict.Forward, "a refused call is forwarded nowhere")
			require.NotContains(t, fmt.Sprintf("%v|%+v|%#v", verdict, verdict, verdict), sentinel, name)
		}
	}
}

// The credential events are classified one by one, exactly, and allowed: they carry ids and fixed codes only.
func TestTheCredentialEventsAreClassifiedExactly(t *testing.T) {
	policy, err := auditgate.Default()
	require.NoError(t, err)
	want := map[string]bool{
		plugin.EventCredentialChanged: false, plugin.EventCredentialBindingChanged: false, plugin.EventCredentialStoreStatusChanged: false,
		plugin.EventCredentialStoreReset: false, plugin.EventCredentialLeaseChanged: false,
	}
	for _, rule := range policy.EventRules() {
		if _, ok := want[rule.Name]; ok {
			require.Equal(t, auditgate.MatchExact, rule.Match, rule.Name)
			require.Equal(t, auditgate.Allow, rule.Decision, rule.Name)
			want[rule.Name] = true
		}
	}
	for name, found := range want {
		require.True(t, found, "%s has an exact row", name)
	}
}
