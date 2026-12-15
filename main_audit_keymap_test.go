package main

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/auditgate"
)

// TestKeymapChoicesStayDeniedToARemoteWindow pins that the keyboard bindings are a person's choice in a window of the host: a view-only browser
// that reaches the host from outside reads the settings (it is told which chords the host commands have) and never changes them, whichever
// binding the call carries. The chord of a host command and the chord of an accepted action are one document, written by the one settings
// call, so that call is what stays denied.
func TestKeymapChoicesStayDeniedToARemoteWindow(t *testing.T) {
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

	for name, document := range map[string]string{
		"a chord for a host command": `{"version":1,"revision":1,"bindings":[{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"}]}`,
		"a command left without one": `{"version":1,"revision":2,"bindings":[{"kind":"command","command":"host.search","chord":null}]}`,
		"an accepted action":         `{"version":1,"revision":3,"bindings":[{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"}]}`,
		"the document emptied":       `{"version":1,"revision":4,"bindings":[]}`,
	} {
		body := `{"object":0,"method":0,"args":{"call-id":"c1","methodName":` + strconv.Quote(commit) + `,"args":[{"kind":"host"},{"keymap.bindings":` + strconv.Quote(document) + `}]}}`
		verdict := policy.EvaluateRuntime(runtimeRequest(body))
		require.False(t, verdict.Allowed, name)
		require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, name)
		require.Equal(t, commit, verdict.FQN, name)
		require.Empty(t, verdict.Forward, "%s: nothing is forwarded upstream", name)
	}

	rule, ok := policy.Method(read)
	require.True(t, ok, read)
	require.Equal(t, auditgate.Allow, rule.Decision, "the page reads the settings that hold the keyboard bindings")
}
