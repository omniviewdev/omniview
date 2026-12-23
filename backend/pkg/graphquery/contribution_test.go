package graphquery

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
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

// asked is the contributor's read of the asks about a resource of a world, as the person's own window.
func (w *hubWorld) asked(t *testing.T, contributor, subject string, asks ...LinkedAsk) Contribution {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID(subject)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	got, err := w.hub.Contributed(ctx, principal, w.target(r), ContributionRequest{Asks: asks}, WithContribution(invocation.ForPluginUI(contributor, principal).Principal()))
	require.NoError(t, err)
	require.Len(t, got.Asks, len(asks))
	return got
}

func typesOf(answer AskAnswer) []string {
	var types []string
	for i := range answer.Nodes {
		types = append(types, answer.Nodes[i].Resource.Reference.Address.Type)
	}
	return types
}

func TestEachAskOfAContributionIsAnsweredByItself(t *testing.T) {
	for _, awsLive := range []bool{false, true} {
		w, _ := ingressWorld(t, awsLive)
		w.wholly()

		got := w.asked(t, "aws", ingressWeb,
			LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}},
			LinkedAsk{ID: "groups", Kinds: []string{"securitygroups"}},
			LinkedAsk{ID: "none", Kinds: []string{"listeners"}, Relationships: []string{"nothing-says-this"}},
		)

		for i, kind := range []string{"certificates", "securitygroups"} {
			assert.Equal(t, LinkedYes, got.Asks[i].Linked, "live %v %s", awsLive, kind)
			require.NotEmpty(t, got.Asks[i].Nodes)
			for _, typ := range typesOf(got.Asks[i]) {
				assert.Equal(t, kind, typ, "an ask lists its own kinds only")
			}
			if !awsLive {
				assert.False(t, got.Asks[i].Truncated, "all of what matches is listed")
			}
			assert.NotEmpty(t, got.Asks[i].Nodes[0].Resource.Handle)
			assert.Equal(t, 1, got.Asks[i].Edges[0].Source+got.Asks[i].Edges[0].Target, "the ends are the subject and the first of the ask's own list")
		}
		assert.Equal(t, LinkedNo, got.Asks[2].Linked, "every index is listed, so an ask with no match is answered no")
		assert.Empty(t, got.Asks[2].Nodes)
	}
}

func TestAContributionIsToldNothingOfTheHostOrOfAnotherPlugin(t *testing.T) {
	w, _ := ingressWorld(t, false)
	w.wholly()

	got := w.asked(t, "acme", ingressWeb, LinkedAsk{ID: "theirs", Kinds: []string{"certificates", "omniview/connection", "ingresses"}})

	assert.NotEqual(t, LinkedYes, got.Asks[0].Linked)
	assert.Empty(t, got.Asks[0].Nodes)
	assert.NotContains(t, jsonOf(t, got), "omniview/")
}

func TestASubjectThatIsOnlyLiveIsLinkedToTheContributorsResources(t *testing.T) {
	w, fixture := ingressWorld(t, true)
	w.wholly()
	// A certificate that the fixture links to the ingress, which no history holds.
	var certificate string
	for to := range linkedFrom(fixture, ingressWeb) {
		if strings.Contains(to, "/certificates/") {
			certificate = to
		}
	}
	require.NotEmpty(t, certificate)

	got := w.asked(t, "kubernetes", certificate, LinkedAsk{ID: "ingresses", Kinds: []string{"ingresses"}})

	assert.False(t, got.Unrecorded)
	assert.Equal(t, LinkedYes, got.Asks[0].Linked)
	assert.Equal(t, []string{"ingresses"}, typesOf(got.Asks[0]))
}

// feedReads records the instants that the changes of populations are read from.
type feedReads struct {
	Reader
	from []graphhistory.Instant
}

func (f *feedReads) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	f.from = append(f.from, query.From)
	return f.Reader.PopulationChanges(ctx, query)
}

func TestAnAnswerThatWithholdsItsInstantStillComparesAgainstIt(t *testing.T) {
	// The reach is whole when the read decides to follow links and no longer is when the history answers, as it is for a read that the links widen to members it does not read all of: the
	// answer then withholds the instant of the snapshot. The point of the change is found by counting, whatever the number of populations.
	withheld := 0
	for whole := 1; whole <= 40; whole++ {
		w, _ := ingressWorld(t, false)
		reads := &feedReads{Reader: w.hub.reader, from: nil}
		w.hub.reader = reads
		calls := 0
		w.hub.wholePopulation = func(context.Context, string, access.Location) bool { calls++; return calls <= whole }

		got, err := w.contributed(t, "aws", ingressWeb, awsFixtureTypes)

		require.NoError(t, err)
		if got.Settled != "" || len(got.Roots[0].Nodes) == 0 {
			continue
		}
		withheld++
		require.NotEmpty(t, reads.from, "whole %d: a root that was replaced since the snapshot is found out by what changed since", whole)
		assert.NotEmpty(t, reads.from[0])
	}
	require.NotZero(t, withheld, "no answer of this world withholds its instant, so the test proves nothing")
}

func TestAContributorThatCannotFollowLinksIsToldNothingIsKnown(t *testing.T) {
	w, _ := ingressWorld(t, false)
	// Without the right to read every member of its populations, a reader follows no link of a recorded resource.
	got := w.asked(t, "aws", ingressWeb, LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
}
