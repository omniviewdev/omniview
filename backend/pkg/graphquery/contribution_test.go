package graphquery

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A contribution's read: a person's window asks, for the UI of a plugin that contributes to a page, what of that plugin's own resources the page's subject is linked to. The reach and the handles are
// the contributor's; the links are followed as the window follows them.

// contributed reads, for the contributor, what the resource of a world is linked to, as the person's own window.
func (w *hubWorld) contributed(t *testing.T, contributor, root string, types []string, opts ...func(*LinkedRequest)) (Linked, error) {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID(root)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	request := LinkedRequest{Target: w.target(r), Types: types}
	for _, apply := range opts {
		apply(&request)
	}
	return w.hub.Linked(ctx, principal, request, WithContribution(invocation.ForPluginUI(contributor, principal).Principal()))
}

// namesOf are the resources of the scenario that the root of an answer lists.
func (w *hubWorld) namesOf(t *testing.T, root LinkedRoot) []string {
	t.Helper()
	var names []string
	for i := range root.Nodes {
		id, named := w.idOf(&root.Nodes[i])
		require.True(t, named, "a contributor is told its own resources by their names: %+v", root.Nodes[i].Resource)
		names = append(names, id)
	}
	return names
}

func TestAContributionListsWhatOfItsOwnPluginTheSubjectIsLinkedTo(t *testing.T) {
	for _, awsLive := range []bool{false, true} {
		w, fixture := ingressWorld(t, awsLive)
		w.wholly()
		var want []string
		for to := range linkedFrom(fixture, ingressWeb) {
			want = append(want, to)
		}

		control, err := w.linkedRead(invocation.NewScope(invocation.KindWindow), LinkedRequest{Types: awsFixtureTypes}, ingressWeb)
		require.NoError(t, err)
		require.NotEmpty(t, control.Roots[0].Nodes, "the person's own window follows the links, or what is below proves nothing")

		got, err := w.contributed(t, "aws", ingressWeb, awsFixtureTypes)
		require.NoError(t, err)
		require.Len(t, got.Roots, 1)
		root := got.Roots[0]
		assert.True(t, root.Found, "the subject is found, though it is another plugin's")
		assert.ElementsMatch(t, want, w.namesOf(t, root), "live %v", awsLive)
		assert.Equal(t, len(want), root.Count.N)
		for _, node := range root.Nodes {
			assert.NotEmpty(t, node.Resource.Handle, "a handle for each, sealed for the contributor")
			assert.Nil(t, node.Stub)
		}
		assert.NotContains(t, jsonOf(t, got), "ingresses", "nothing of the subject's plugin is told but what was asked about")

		none, err := w.contributed(t, "acme", ingressWeb, awsFixtureTypes)
		require.NoError(t, err)
		assert.Empty(t, none.Roots[0].Nodes, "another plugin's resources are no part of what a contributor reads")
		assert.Zero(t, none.Roots[0].Count.N, "nor of what it counts")
	}
}

func TestAContributionsHandleOpensForItsContributorOnly(t *testing.T) {
	w, _ := ingressWorld(t, false)
	w.wholly()
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID(ingressWeb)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	contributor := invocation.ForPluginUI("aws", principal)
	got, err := w.hub.Linked(ctx, principal, LinkedRequest{Target: w.target(r), Types: awsFixtureTypes}, WithContribution(contributor.Principal()))
	require.NoError(t, err)
	require.NotEmpty(t, got.Roots[0].Nodes)
	handle := got.Roots[0].Nodes[0].Resource.Handle

	for name, scope := range map[string]*invocation.Scope{
		"the contributor": contributor,
		"another plugin":  invocation.ForPluginUI("acme", principal),
		"another window":  invocation.ForPluginUI("aws", invocation.ForWindow(nil, "", nil).Principal()),
	} {
		opened, _ := admittedAs(t, scope, OperationNeighbourhood)
		_, openErr := w.hub.OpenHandle(opened, scope.Principal(), handle)
		assert.Equal(t, name == "the contributor", openErr == nil, "%s: %v", name, openErr)
	}
}

func TestOnlyAPersonsOwnWindowFollowsLinksForAContribution(t *testing.T) {
	w, _ := ingressWorld(t, false)
	w.wholly()
	r := w.byID(ingressWeb)
	window := invocation.ForWindow(nil, "", nil)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	// A call that no transport stamp says is the window's own: a browser page.
	unstamped := context.WithValue(ctx, linkWindows{}, nil)

	got, err := w.hub.Linked(unstamped, principal, LinkedRequest{Target: w.target(r), Types: awsFixtureTypes}, WithContribution(invocation.ForPluginUI("aws", principal).Principal()))

	require.NoError(t, err)
	assert.Empty(t, got.Roots[0].Nodes, "no key link is followed for it")
}
