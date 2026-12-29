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

// The reset of the credential store erases every stored credential and binding of every plugin, and ends what every connection
// authenticates with: it is denied to a remote audit browser, by name and by id, whatever it is given, and no verdict holds what it was
// given. The MCP relay serves plugin tools and its own, never a method of a service of the host, so an MCP caller reaches the reset by
// no way that this gate would have to refuse; the relay's own service has no credential method at all.
func TestTheGateRefusesAResetOfTheCredentialStoreByNameAndByIdAndRecordsNothingOfWhatItWasGiven(t *testing.T) {
	const sentinel = "audit-reset-sentinel-17c3d8e4a2"
	policy, err := auditgate.Default()
	require.NoError(t, err)
	fqn := credentialServiceFQN + "ResetCredentialStore"
	rule, ok := policy.Method(fqn)
	require.True(t, ok, "the reset has a row")
	require.Equal(t, auditgate.Deny, rule.Decision)
	require.NotEmpty(t, rule.Reason)

	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Wails-Client-Id", "test-client_1")
	for name, key := range map[string]string{
		"by name": `"methodName":` + strconv.Quote(fqn),
		"by id":   `"methodID":` + strconv.FormatUint(uint64(auditgate.MethodID(fqn)), 10),
	} {
		for _, confirmation := range []string{string(plugin.CredentialStoreEraseEverything), sentinel, ""} {
			body := `{"object":0,"method":0,"args":{"call-id":"c1",` + key + `,"args":[` + strconv.Quote(confirmation) + `]}}`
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

	relay := reflect.TypeOf((*mcprelay.ServiceWrapper)(nil))
	for i := range relay.NumMethod() {
		require.NotContains(t, strings.ToLower(relay.Method(i).Name), "credential",
			"the relay's service has no method that reaches the credentials of the host")
	}
}
