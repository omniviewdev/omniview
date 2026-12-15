package invocation

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPrincipalOfAGrantIsComparableAndEachScopeIsItsOwn(t *testing.T) {
	grant := NewGrantHandle("grant-0001", "plugin-a", "connection-a")
	first, second := ForAutomation(grant), ForAutomation(grant)

	require.NotEqual(t, first.Principal().Owner(), second.Principal().Owner())
	require.NotEqual(t, first.Principal(), second.Principal(), "two scopes of one grant are two principals, as two scopes of one agent session are")
	require.Equal(t, facts(first.Principal()), facts(second.Principal()), "and they hold the same grant")
	counts := map[Principal]int{first.Principal(): 1, second.Principal(): 2}
	require.Equal(t, 1, counts[first.Principal()], "a principal of a grant is comparable: it keys a map, as OwnedBy and the count of calls need")
}

// An id shorter than eight bytes has no label to show, and a grant with no plugin or no connection is for nothing: none of them is a grant.
func TestAGrantHandleIsRefusedWhatCannotBeAGrant(t *testing.T) {
	for name, build := range map[string]func(){
		"an id of seven bytes": func() { NewGrantHandle("grant-1", "plugin-a", "connection-a") },
		"no id":                func() { NewGrantHandle("", "plugin-a", "connection-a") },
		"no plugin":            func() { NewGrantHandle("grant-0001", "", "connection-a") },
		"no connection":        func() { NewGrantHandle("grant-0001", "plugin-a", "") },
		"no handle":            func() { ForAutomation(nil) },
	} {
		require.Panics(t, build, name)
	}
	require.NotPanics(t, func() { NewGrantHandle("grant-01", "plugin-a", "connection-a") }, "eight bytes is the label")
}

func TestOnlyAnAutomationHasAGrant(t *testing.T) {
	window := ForWindow(nil, "", nil)
	for name, scope := range map[string]*Scope{
		"host": NewScope(KindHost), "window": window, "plugin UI": ForPluginUI("plugin-a", window.Principal()),
		"plugin": ForPlugin("plugin-a"), "agent": ForAgent("session-1"),
	} {
		id, plugin, connection := scope.Principal().Grant()
		require.Empty(t, id+plugin+connection, name)
	}
	var none Principal
	id, plugin, connection := none.Grant()
	require.Empty(t, id+plugin+connection)
}

// An automation is not the host and not a window, so it is held to the host's authorizer: a boundary with none refuses it, and one that has an authorizer asks it,
// with the principal that holds the grant.
func TestAnAutomationIsAdmittedOnlyByTheHostsAuthorizer(t *testing.T) {
	scope := ForAutomation(NewGrantHandle("grant-0001", "plugin-a", "connection-a"))
	ctx := scope.Context(context.Background())
	target := Target{Provider: "plugin-a", Connection: "connection-a", Action: "restart"}

	_, err := NewBoundary(nil).Admit(ctx, "resource.Action", target)
	require.Error(t, err, "an automation needs the authorizer of the host")

	var asked Principal
	admitted, err := NewBoundary(AuthorizeFunc(func(p Principal, _ string, _ Target) error {
		asked = p
		return nil
	})).Admit(ctx, "resource.Action", target)
	require.NoError(t, err)
	require.Equal(t, scope.Principal(), asked)
	request, ok := FromContext(admitted)
	require.True(t, ok)
	require.True(t, request.OwnedBy(ctx))
	id, plugin, connection := request.Principal().Grant()
	require.Equal(t, []string{"grant-0001", "plugin-a", "connection-a"}, []string{id, plugin, connection})

	_, err = NewBoundary(AuthorizeFunc(func(Principal, string, Target) error { return errors.New("not covered") })).Admit(ctx, "resource.Action", target)
	require.Error(t, err)
}
