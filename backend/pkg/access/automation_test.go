package access_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// callOf is a call of an action run on a connection, as the hub names it to its boundary.
func callOf(plugin, connection string) invocation.Target {
	target := target(plugin, connection)
	target.ResourceType, target.Action = "widgets", "restart"
	return target
}

func TestAnAutomationIsAdmittedForTheOperationsOfAnActionRunOnItsGrantsConnection(t *testing.T) {
	caller := automation("p1", "a")
	for _, operation := range []string{"resource.GetActions", "resource.Action", "resource.ActionPreview"} {
		require.NoError(t, access.AuthorizeAutomation(caller, operation, callOf("p1", "a")), operation)
	}
}

// What an automation may not ask the host to do is every other operation the host names, and the ones it does not: the list is closed, not a list of what is
// refused.
func TestAnAutomationIsRefusedEveryOtherOperation(t *testing.T) {
	caller := automation("p1", "a")
	for _, operation := range []string{
		"", "resource.StreamAction", "resource.Mutate", "resource.DeleteBatch.Withdraw", "resource.Get", "resource.List", "resource.Find", "resource.Catalog",
		"resource.Features", "resource.ListConnections", "resource.GetConnection", "resource.StartConnection", "resource.ResolveTarget",
		"graph.Statement", "graph.Neighbourhood", "tools.call", "extension.command", "metric.Query",
		"resource.action", "resource.Action ", "resource.ActionPreviews", "resource.Actions",
	} {
		require.ErrorIs(t, access.AuthorizeAutomation(caller, operation, callOf("p1", "a")), access.ErrNotGranted, "operation %q", operation)
	}
}

func TestAnAutomationIsRefusedEveryConnectionButItsGrants(t *testing.T) {
	caller := automation("p1", "a")
	for _, tc := range []struct {
		name   string
		target invocation.Target
	}{
		{"another connection of the same plugin", callOf("p1", "b")},
		{"the same connection name of another plugin", callOf("p2", "a")},
		{"another plugin and another connection", callOf("p2", "c")},
		{"a target that names no connection", callOf("p1", "")},
		{"a target that names no plugin", callOf("", "a")},
		{"a target that names nothing", invocation.Target{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, operation := range []string{"resource.GetActions", "resource.Action", "resource.ActionPreview"} {
				require.ErrorIs(t, access.AuthorizeAutomation(caller, operation, tc.target), access.ErrNotGranted, operation)
			}
		})
	}
}

// Two automations are two grants: neither is admitted on the other's connection, whatever the connection's name and plugin.
func TestOneAutomationIsNotAdmittedOnAnotherGrantsConnection(t *testing.T) {
	first, second := automation("p1", "a"), automation("p1", "b")

	require.NoError(t, access.AuthorizeAutomation(first, "resource.Action", callOf("p1", "a")))
	require.NoError(t, access.AuthorizeAutomation(second, "resource.Action", callOf("p1", "b")))
	require.ErrorIs(t, access.AuthorizeAutomation(first, "resource.Action", callOf("p1", "b")), access.ErrNotGranted)
	require.ErrorIs(t, access.AuthorizeAutomation(second, "resource.Action", callOf("p1", "a")), access.ErrNotGranted)
}

// The rule is for the kind: a caller of any other kind has no grant, and a target with no plugin and no connection must not be taken for the grant of a
// caller that has none.
func TestOnlyAnAutomationIsAdmittedByItsGrant(t *testing.T) {
	for name, caller := range map[string]invocation.Principal{
		"the host": host(), "a window": window(), "a plugin's UI": pluginUI("p1"), "a plugin": plugin("p1"), "an agent": agent(),
		"a principal of no kind": {},
	} {
		for _, target := range []invocation.Target{callOf("p1", "a"), {}} {
			require.ErrorIs(t, access.AuthorizeAutomation(caller, "resource.Action", target), access.ErrNotGranted, name)
		}
	}
}
