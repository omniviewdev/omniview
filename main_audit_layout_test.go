package main

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/auditgate"
)

// TestLayoutChoicesStayDeniedToARemoteWindow pins that how a person arranges the window is a choice made in a window of the host:
// a view-only browser that reaches the host from outside reads the layout (the lists' columns, the detail pages' tabs and sections,
// the bars' items) and never changes it, whatever the document says. The whole layout is one document committed by the one settings
// call, so that call is what stays denied, and no call of its own reads or writes the layout.
func TestLayoutChoicesStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const service = "github.com/omniviewdev/omniview/backend/pkg/settings.Binding."
	reflected := make(map[string]struct{})
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
	}
	commit := service + "Commit"
	read := service + "GetSnapshot"
	for _, fqn := range []string{commit, read} {
		_, bound := reflected[fqn]
		require.True(t, bound, "%s is not a bound method any more: update this test", fqn)
	}

	for name, values := range map[string]string{
		"a fresh document":        `{"layout.document":"{\"version\":1,\"revision\":1,\"lists\":{},\"details\":{},\"chrome\":{}}"}`,
		"a list's columns":        `{"layout.document":"{\"version\":1,\"revision\":2,\"lists\":{\"kubernetes/k8s:/pods\":{\"columns\":[{\"id\":\"name\",\"hidden\":true}]}},\"details\":{},\"chrome\":{}}"}`,
		"a detail page's tabs":    `{"layout.document":"{\"version\":1,\"revision\":3,\"lists\":{},\"details\":{\"kubernetes/k8s:/pods\":{\"tabs\":[{\"id\":\"logs\"}],\"sections\":[]}},\"chrome\":{}}"}`,
		"the bars' items":         `{"layout.document":"{\"version\":1,\"revision\":4,\"lists\":{},\"details\":{},\"chrome\":{\"statusBar\":[{\"id\":\"clock\",\"hidden\":true}],\"topBar\":[]}}"}`,
		"the layout with another": `{"layout.document":"{}","extensions.enabled":false}`,
	} {
		body := `{"object":0,"method":0,"args":{"call-id":"c1","methodName":` + strconv.Quote(commit) + `,"args":[{"kind":"host"},` + values + `]}}`
		verdict := policy.EvaluateRuntime(runtimeRequest(body))
		require.False(t, verdict.Allowed, name)
		require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, name)
		require.Equal(t, commit, verdict.FQN, name)
		require.Empty(t, verdict.Forward, "%s: nothing is forwarded upstream", name)
	}

	rule, ok := policy.Method(read)
	require.True(t, ok, read)
	require.Equal(t, auditgate.Allow, rule.Decision, "the page reads the layout to draw the arrangement a person chose")
}
