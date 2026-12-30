package access

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestPluginOperationsAreTheReadsOfTheSDKAndItsWatch(t *testing.T) {
	operations := PluginOperations()
	assert.True(t, slices.IsSorted(operations))
	assert.Equal(t, []string{
		"graphquery.ActionRuns", "graphquery.Catalog", "graphquery.Changes", "graphquery.Coverage", "graphquery.Diff", "graphquery.Explain", "graphquery.Find",
		"graphquery.History", "graphquery.Info", "graphquery.Neighbourhood", "graphquery.Path", "graphquery.Watch",
	}, operations)
	for _, refused := range []string{"graphquery.Linked", "graphquery.Dependents", "graphquery.Statement", "resource.Get", "tools.call", ""} {
		assert.NotContains(t, operations, refused)
	}
	operations[0] = "changed"
	assert.NotEqual(t, "changed", PluginOperations()[0], "the list is a copy")
}

// A plugin's backend is admitted for the reads of the SDK on a connection of its own plugin, or on none (which its rule then expands through its own connections), and for nothing else: not another plugin, a
// connection that names no plugin, an operation that the SDK has no member for, or a call of any other kind.
func TestAuthorizePluginAdmitsOnlyTheSDKsReadsOnTheConnectionsOfItsOwnPlugin(t *testing.T) {
	caller := invocation.ForPlugin("p1").Principal()
	target := func(provider, connection string) invocation.Target {
		return invocation.Target{Provider: provider, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	}
	cases := map[string]struct {
		target   invocation.Target
		admitted bool
	}{
		"its own connection":                      {target("p1", "a"), true},
		"another connection of its own plugin":    {target("p1", "b"), true},
		"none":                                    {target("", ""), true},
		"its own plugin and no connection":        {target("p1", ""), false},
		"a connection that names no plugin":       {target("", "a"), false},
		"another plugin's connection":             {target("p2", "a"), false},
		"another plugin and no connection":        {target("p2", ""), false},
		"the host's own source":                   {target(HostPlugin, HostConnection), false},
		"a plugin whose name begins with its own": {target("p10", "a"), false},
	}
	for _, operation := range PluginOperations() {
		for name, tc := range cases {
			err := AuthorizePlugin(caller, operation, tc.target)
			if tc.admitted {
				require.NoError(t, err, "%s: %s", operation, name)
				continue
			}
			require.ErrorIs(t, err, ErrPluginNotAdmitted, "%s: %s", operation, name)
		}
	}
	for _, operation := range []string{"graphquery.Linked", "graphquery.Dependents", "graphquery.Statement", "resource.Get", "resource.Action", "tools.call", ""} {
		require.ErrorIs(t, AuthorizePlugin(caller, operation, target("p1", "a")), ErrPluginNotAdmitted, "an operation of the host that no plugin reads the graph through: %q", operation)
	}
}

func TestAuthorizePluginRefusesEveryKindButAPluginWithAnId(t *testing.T) {
	own := invocation.Target{Provider: "p1", Connection: "a", ResourceType: "", Object: "", Action: "", Scope: nil}
	window := invocation.NewScope(invocation.KindWindow).Principal()
	for _, caller := range []invocation.Principal{
		window, invocation.NewScope(invocation.KindHost).Principal(), invocation.ForAgent("session-1").Principal(), invocation.ForPlugin("").Principal(),
		invocation.NewScope(invocation.KindPluginUI).Principal(),
	} {
		assert.ErrorIs(t, AuthorizePlugin(caller, "graphquery.Info", own), ErrPluginNotAdmitted, "%s", caller.Kind())
	}
}
