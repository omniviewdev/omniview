package plugin_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/auditgate"
	"github.com/omniviewdev/omniview/internal/mcprelay"
)

// A credential that a plugin issues is made, and reset after the host stopped asking its issuer for it, only by the person at the
// window: both are denied to a remote audit browser, by name and by id, whatever they are given, and no verdict holds what they were
// given. The calls that only read (which issuers are declared, what one of them offers) are allowed, and so is the event that tells
// that a lease changed, which carries two ids. The MCP relay serves plugin tools and its own, never a method of a service of the host,
// so an MCP caller reaches neither a recipe nor a lease by any way that this gate would have to refuse.
func TestTheGateRefusesToMakeOrResetAnIssuedCredentialByNameAndByIdAndRecordsNothingOfWhatItWasGiven(t *testing.T) {
	const sentinel = "audit-issued-sentinel-5b81e0c7d3"
	policy, err := auditgate.Default()
	require.NoError(t, err)
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Wails-Client-Id", "test-client_1")
	for _, name := range []string{"CreateIssuedCredential", "ResetIssuedCredential"} {
		fqn := credentialServiceFQN + name
		rule, ok := policy.Method(fqn)
		require.True(t, ok, "%s has a row", name)
		require.Equal(t, auditgate.Deny, rule.Decision, name)
		require.NotEmpty(t, rule.Reason, name)
		for method, key := range map[string]string{
			"by name": `"methodName":` + strconv.Quote(fqn),
			"by id":   `"methodID":` + strconv.FormatUint(uint64(auditgate.MethodID(fqn)), 10),
		} {
			body := `{"object":0,"method":0,"args":{"call-id":"c1",` + key +
				`,"args":["plugin",{"issuerPlugin":"issuer","issuer":"k8s","parameters":{"candidate":"` + sentinel + `","maxLeaseSeconds":3600},` +
				`"issuerParameters":{"role":"` + sentinel + `"},"inputs":{"vault":"` + sentinel + `"},"label":"` + sentinel + `"}]}}`
			verdict := policy.EvaluateRuntime(auditgate.RuntimeRequest{
				Method: http.MethodPost, Path: "/wails/runtime", RawQuery: "", Header: header, Body: []byte(body),
				ClientID: "test-client_1", CallIDPrefix: "s1/",
			})
			require.False(t, verdict.Allowed, "%s %s", name, method)
			require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, "%s %s", name, method)
			require.Equal(t, fqn, verdict.FQN, "%s %s", name, method)
			require.Empty(t, verdict.Forward, "a refused call is forwarded nowhere")
			require.NotContains(t, fmt.Sprintf("%v|%+v|%#v", verdict, verdict, verdict), sentinel, "%s %s", name, method)
		}
	}
	for _, name := range []string{"ListCredentialIssuers", "ListCredentialCandidates"} {
		rule, ok := policy.Method(credentialServiceFQN + name)
		require.True(t, ok, "%s has a row", name)
		require.Equal(t, auditgate.Allow, rule.Decision, name)
	}

	var lease *auditgate.EventRule
	for _, rule := range policy.EventRules() {
		if rule.Name == plugin.EventCredentialLeaseChanged {
			lease = &rule
		}
	}
	require.NotNil(t, lease, "the lease event has a row")
	require.Equal(t, auditgate.MatchExact, lease.Match)
	require.Equal(t, auditgate.Allow, lease.Decision)

	relay := reflect.TypeOf((*mcprelay.ServiceWrapper)(nil))
	for i := range relay.NumMethod() {
		name := strings.ToLower(relay.Method(i).Name)
		for _, word := range []string{"credential", "issuer", "lease", "recipe", "candidate"} {
			require.NotContains(t, name, word, "the relay's service has no method that reaches an issued credential")
		}
	}
}
