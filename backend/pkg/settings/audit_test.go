package settings

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/auditgate"
)

// auditedBinding is the audit gateway's policy and the names of the methods that Wails binds on Binding.
func auditedBinding(t *testing.T) (*auditgate.Policy, map[string]struct{}) {
	t.Helper()
	policy, err := auditgate.Default()
	require.NoError(t, err)
	fqns, err := auditgate.BoundMethodFQNs((*Binding)(nil))
	require.NoError(t, err)
	bound := make(map[string]struct{}, len(fqns))
	for _, fqn := range fqns {
		bound[fqn] = struct{}{}
	}
	return policy, bound
}

// bindingCall is a bound call with the given body, as a remote audit browser sends it.
func bindingCall(body string) auditgate.RuntimeRequest {
	return auditgate.RuntimeRequest{
		Method: "POST", Path: "/wails/runtime", RawQuery: "",
		Header: map[string][]string{"Content-Type": {"application/json"}, "X-Wails-Client-Id": {"test-client_1"}},
		Body:   []byte(body), ClientID: "test-client_1", CallIDPrefix: "s1/",
	}
}
