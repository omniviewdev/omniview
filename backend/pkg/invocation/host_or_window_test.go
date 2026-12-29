package invocation

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// What the host records of itself, and the boundary of the graph's links and statements, are the host's and its windows' alone.
func TestOnlyTheHostAndItsWindowsAreHostOrWindow(t *testing.T) {
	want := map[Kind]bool{
		KindHost: true, KindWindow: true,
		KindPluginUI: false, KindPlugin: false, KindAgent: false, KindAutomation: false,
	}
	// A kind that is declared has its line above: whoever adds one decides here what it is.
	for name, kind := range declaredKinds(t) {
		require.Contains(t, want, kind, name)
	}
	for _, kind := range []Kind{"", "other", KindHost, KindWindow, KindPluginUI, KindPlugin, KindAgent, KindAutomation} {
		require.Equal(t, want[kind], kind.HostOrWindow(), "%q", kind)
	}
}
