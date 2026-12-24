package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The boundary admits the backend of a plugin for the reads of its own plugin's connections that the SDK has, through the rule of the access package, and for nothing else. It certifies nothing for it: a
// plugin's count of a population is never whole, so the hub counts none for it.
func TestAuthorityAdmitsAPluginForItsOwnGraphReadsAndNothingElse(t *testing.T) {
	a := NewAuthority()
	t.Cleanup(a.Retire)
	plugin := invocation.ForPlugin("p1").Principal()
	own := invocation.Target{Provider: "p1", Connection: "c"}
	for _, operation := range access.PluginOperations() {
		require.NoError(t, a.Authorize(plugin, operation, own), operation)
		require.NoError(t, a.Authorize(plugin, operation, invocation.Target{}), "%s: a read that names no connection", operation)
		require.Error(t, a.Authorize(plugin, operation, invocation.Target{Provider: "p2", Connection: "c"}), "%s: another plugin's connection", operation)
	}
	for _, operation := range []string{"graphquery.Linked", "graphquery.Dependents", "graphquery.Statement", "resource.Get", "resource.Action", "tools.call", ""} {
		require.Error(t, a.Authorize(plugin, operation, own), operation)
	}
	require.False(t, a.CoversGraphPopulation(plugin, "graphquery.Neighbourhood", own), "no whole population is certified for a plugin")
	require.False(t, a.CoversResourceGets(plugin, own))
	// The other kinds that are not the host's own stay as they were: a plugin's UI and a window of no scope read nothing through the relay's authority.
	require.Error(t, a.Authorize(invocation.NewScope(invocation.KindPluginUI).Principal(), "graphquery.Info", own))
}
