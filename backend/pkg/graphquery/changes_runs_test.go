package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The runs of a window that follows links, of a window of populations that names no connection, and of a diff.

// ranAction records a run of an action that touched resources of one environment of the world, a second after the last thing recorded. The resources need not be in the world: the
// history may hold a run that names what it holds nothing of. A run is told by its action.
func (w *hubWorld) ranAction(action string, touched ...*linktest.Resource) {
	w.t.Helper()
	w.ranActionAfter(time.Second, action, touched...)
}

// ranActionAfter is ranAction a given time after the last thing recorded: none at all records the run at the instant of it.
func (w *hubWorld) ranActionAfter(wait time.Duration, action string, touched ...*linktest.Resource) {
	w.t.Helper()
	if wait > 0 {
		w.ref.Advance(wait)
	}
	stamp, digest := w.ref.Clock(), strings.Repeat("a", 64)
	links := make([]graphhistory.ActionLink, len(touched))
	for i, r := range touched {
		links[i] = graphhistory.ActionLink{
			Node: graphhistory.Ref{Environment: w.envs[r.Environment], Type: r.Type, Scope: scopeKeyOf(r.Scope), Name: r.Name}, Incarnation: "", Role: graphhistory.ActionRoleTarget, Disposition: "",
		}
	}
	require.NoError(w.t, w.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: w.envs[touched[0].Environment], RunID: action, PluginID: touched[0].Plugin, ActionID: action, DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person",
		Outcome: "succeeded", Started: stamp, Finished: stamp, Links: links,
	}))
}

// linkedWindow reads every page of a window around a resource of the world, as a window of the host does.
func linkedWindow(t *testing.T, w *hubWorld, root *linktest.Resource, request ChangesRequest) []Changes {
	t.Helper()
	principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), root)
	request.Target = w.target(root)
	return w.changePages(ctx, principal, request)
}

// actionsOf lists the actions of the runs of some pages, in the order the pages tell them.
func actionsOf(pages []Changes) []string {
	actions := []string{}
	for i := range pages {
		for j := range pages[i].Runs {
			actions = append(actions, pages[i].Runs[j].ActionID)
		}
	}
	return actions
}

// withoutRunNames blanks the name that the hub gives a run it does not tell the whole of: a keyed digest, which is random for every hub, so that no two worlds' are alike.
func withoutRunNames(pages []Changes) []Changes {
	for i := range pages {
		for j := range pages[i].Runs {
			pages[i].Runs[j].RunID = ""
		}
	}
	return pages
}

func TestTheRunsOfAWindowThatFollowsLinksAreThoseOfTheResourcesItTellsOf(t *testing.T) {
	root := gadget()
	far := widget("far", farName, false, false)
	hidden := widget("hidden", hiddenName, false, true)
	world := func() *hubWorld {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far, hidden}, 1)
		w.ranAction("restart-root", &root)
		w.ranAction("restart-hidden", &hidden)
		w.ranAction("restart-both", &far, &hidden)
		w.ranAction("restart-far", &far)
		return w
	}

	linked := linkedWindow(t, world(), &root, ChangesRequest{Down: 1})

	require.Len(t, linked, 1)
	assert.Equal(t, []string{"restart-root", "restart-both", "restart-far"}, actionsOf(linked), "the runs that touched the gadget and the widget it is linked to, and no run of the one that the host refuses")
	both := linked[0].Runs[1]
	require.Len(t, both.Links, 1, "a run that touched a resource the caller may not read is told with the links to the others alone")
	assert.Equal(t, farName, both.Links[0].Resource.Reference.Address.ID)
	assert.NotContains(t, jsonOf(t, linked), hiddenName)

	unlinked := linkedWindow(t, world(), &root, ChangesRequest{Down: 1, Links: LinksOff})

	assert.Equal(t, []string{"restart-root"}, actionsOf(unlinked), "a window that follows no link has the gadget alone: the widget is its neighbour by a key only")
}

func TestAHiddenResourceAndTheRunsThatTouchItChangeNothingOfAWindowThatFollowsLinks(t *testing.T) {
	root := gadget()
	far := widget("far", farName, false, false)
	bridge := widget("bridge", hiddenName, false, true)
	bridge.Keys = append(bridge.Keys, keyOf(serialKind, "second", "uses"))
	child := widget("child", "only-behind-bridge", false, false)
	child.Keys = []linktest.Key{keyOf(serialKind, "second", "")}
	// The runs are the same in every world: what differs is whether the history holds the resources that some of them name.
	read := func(limit int, resources ...linktest.Resource) []Changes {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		w.ranAction("a-root", &root)
		w.ranAction("b-bridge", &bridge)
		w.ranAction("c-far-and-bridge", &far, &bridge)
		w.ranAction("d-child", &child)
		w.ranAction("e-far", &far)
		return withoutRunNames(linkedWindow(t, w, &root, ChangesRequest{Down: 2, Limit: limit}))
	}
	for _, limit := range []int{1, 2, 3, 0} {
		t.Run(fmt.Sprintf("page of %d", limit), func(t *testing.T) {
			without := read(limit, root, far)
			require.Equal(t, []string{"a-root", "c-far-and-bridge", "e-far"}, actionsOf(without))

			with := read(limit, root, far, child, bridge)

			assert.Equal(t, without, with, "a refused bridge, its runs and what lies behind it cannot spend a slot, alter a cursor or set a cut")
			assert.NotContains(t, jsonOf(t, with), hiddenName)
			assert.NotContains(t, jsonOf(t, with), child.Name)
		})
	}

	readable := bridge
	readable.Outside = false

	seen := read(0, root, far, child, readable)

	assert.Equal(t, []string{"a-root", "b-bridge", "c-far-and-bridge", "d-child", "e-far"}, actionsOf(seen), "the same runs are told when the bridge is one the caller may read")
}

// windowEntry is where an entry of a page stands in the order of a window: its instant and, at one instant, its rank, which is that of a change of a resource, of a relationship and of a run.
type windowEntry struct {
	at   string
	rank int
	name string
}

func windowEntriesOf(pages []Changes) []windowEntry {
	var entries []windowEntry
	for i := range pages {
		for j := range pages[i].Nodes {
			entries = append(entries, windowEntry{string(pages[i].Nodes[j].At), 0, "node"})
		}
		for j := range pages[i].Edges {
			entries = append(entries, windowEntry{string(pages[i].Edges[j].At), 1, "edge " + string(pages[i].Edges[j].Origin)})
		}
		for j := range pages[i].Runs {
			entries = append(entries, windowEntry{string(pages[i].Runs[j].At), 2, "run"})
		}
	}
	return entries
}

// tiedWindow reads the window around the gadget of a world of two resources that their keys link, in pages of a size, when the one run of the world was recorded at the instant of the link, which
// is that of the listing that made it. It returns what the pages hold and that instant.
func tiedWindow(t *testing.T, limit int) ([]windowEntry, string) {
	t.Helper()
	root := gadget()
	far := widget("far", farName, false, false)
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
	w.ranAction("restart-far", &far)
	var tied Instant
	for _, edge := range linkedWindow(t, w, &root, ChangesRequest{Down: 1})[0].Edges {
		if edge.Origin == OriginKeys {
			tied = edge.At
		}
	}
	require.NotEmpty(t, tied, "the two resources are linked by their keys")
	w.hub.reader = &liar{Reader: w.ref, populationRuns: func(query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		out, err := w.ref.PopulationActionRuns(context.Background(), query)
		for i := range out.Runs {
			out.Runs[i].Recorded = graphhistory.Instant(tied)
		}
		return out, err
	}}
	return windowEntriesOf(linkedWindow(t, w, &root, ChangesRequest{Down: 1, Limit: limit})), string(tied)
}

func TestAtOneInstantTheChangesOfResourcesComeBeforeTheLinksThatKeysMakeAndTheRunsComeLast(t *testing.T) {
	var whole []windowEntry
	for _, limit := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprintf("page of %d", limit), func(t *testing.T) {
			entries, tied := tiedWindow(t, limit)

			require.True(t, slices.IsSortedFunc(entries, func(a, b windowEntry) int { return cmp.Or(strings.Compare(a.at, b.at), a.rank-b.rank) }),
				"the pages of a window go in order of the instant and, at one instant, the changes of resources, then of links, then the runs: %v", entries)
			atTied := slices.DeleteFunc(slices.Clone(entries), func(e windowEntry) bool { return e.at != tied })
			assert.Equal(t, []windowEntry{{tied, 0, "node"}, {tied, 1, "edge keys"}, {tied, 2, "run"}}, atTied)
			if whole == nil {
				whole = entries
			}
			assert.Equal(t, whole, entries, "the same entries whatever the size of the page")
		})
	}
}

func TestACursorOfAWindowThatFollowsLinksGoesNowhereElse(t *testing.T) {
	root := gadget()
	far := widget("far", farName, false, false)
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
	w.ranAction("restart-far", &far)
	principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), &root)
	request := ChangesRequest{Target: w.target(&root), Down: 1, Limit: 1}
	first, err := w.hub.Changes(ctx, principal, request)
	require.NoError(t, err)
	require.NotEmpty(t, first.Next)

	for name, other := range map[string]ChangesRequest{
		"a window that follows no links": {Target: request.Target, Down: 1, Limit: 1, Links: LinksOff},
		"a window of weak links":         {Target: request.Target, Down: 1, Limit: 1, Links: LinksAll},
		"a window that goes further":     {Target: request.Target, Down: 2, Limit: 1},
		"a window of another instant":    {Target: request.Target, Down: 1, Limit: 1, From: "1700000000000001"},
	} {
		t.Run(name, func(t *testing.T) {
			other.Cursor = first.Next

			_, refused := w.hub.Changes(ctx, principal, other)

			assert.Equal(t, "INVALID_REQUEST", codeOf(refused))
		})
	}

	request.Cursor, request.Limit = first.Next, 3
	_, err = w.hub.Changes(ctx, principal, request)
	require.NoError(t, err, "the size of a page is no part of what a cursor is bound to")
}

// recordRunOn records a run of an action that touched resources of the fixture, a second after the last thing recorded.
func (f *fixture) recordRunOn(id string, nodes ...graphhistory.Ref) {
	f.t.Helper()
	f.ref.Advance(time.Second)
	stamp, digest := f.ref.Clock(), strings.Repeat("a", 64)
	links := make([]graphhistory.ActionLink, len(nodes))
	for i, node := range nodes {
		links[i] = graphhistory.ActionLink{Node: node, Incarnation: "", Role: graphhistory.ActionRoleTarget, Disposition: ""}
	}
	require.NoError(f.t, f.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: f.env, RunID: id, PluginID: "kubernetes", ActionID: "scale", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", Outcome: "succeeded",
		Started: stamp, Finished: stamp, Links: links,
	}))
}

func TestADiffCarriesTheRunsOfItsWindowThatTouchedItsNeighbourhood(t *testing.T) {
	f := busyFixture(t)
	f.recordRunOn("run-set", graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"})
	diff := func(request DiffRequest) Changes {
		t.Helper()
		answer, err := f.hub.Diff(f.ctx, f.principal, request, WithDetail(DetailFull))
		require.NoError(t, err)
		return answer
	}
	ids := func(runs []ChangeRun) []string {
		named := []string{}
		for i := range runs {
			named = append(named, runs[i].RunID)
		}
		return named
	}

	alone := diff(DiffRequest{Target: f.pod("web-0"), From: Instant(f.began)})
	around := diff(DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})

	assert.Equal(t, []string{"run-1", "run-a", "run-c", "run-d", "run-e"}, ids(alone.Runs), "the runs that touched the pod, oldest first: none of another pod or of the set it belongs to")
	assert.Equal(t, []string{"run-1", "run-a", "run-c", "run-d", "run-e", "run-set"}, ids(around.Runs), "and those of its neighbours when the diff goes around it")
	assert.Empty(t, around.Next, "a diff has no page to follow")
	at := make(map[string]Instant)
	for i := range alone.Runs {
		at[alone.Runs[i].RunID] = alone.Runs[i].At
	}

	between := diff(DiffRequest{Target: f.pod("web-0"), From: at["run-a"], To: at["run-d"]})

	assert.Equal(t, []string{"run-c", "run-d"}, ids(between.Runs), "the runs recorded after the earlier instant and up to the later")

	trimmed, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began)})
	require.NoError(t, err)
	require.Len(t, trimmed.Runs, len(alone.Runs))
	assert.NotEqual(t, "run-1", trimmed.Runs[0].RunID, "without a request for the whole of a run the hub names it for the caller")
	assert.Empty(t, trimmed.Runs[0].SessionLabel)
	assert.Empty(t, trimmed.Runs[0].ParamsHash)
}

func TestADiffSaysWhenItLeavesRunsOut(t *testing.T) {
	f := busyFixture(t)
	for i := range MaxActionRuns {
		f.recordRun(fmt.Sprintf("many-%03d", i), "web-0")
	}

	answer, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began)}, WithDetail(DetailFull))

	require.NoError(t, err)
	assert.Len(t, answer.Runs, MaxActionRuns)
	assert.Equal(t, "run-1", answer.Runs[0].RunID, "the oldest are the ones it keeps")
	assert.True(t, answer.Truncation.Truncated)
	assert.Contains(t, answer.Truncation.Causes, CauseRows)
}

func TestAWindowOfPopulationsThatNamesNoConnectionIsHeldToWhatItsWindowMayRead(t *testing.T) {
	r := newWatchRig(t, false)
	r.listPods("web-0")
	foreign := r.foreignNodes()
	require.NoError(t, r.ref.BeginSnapshot(foreign))
	require.NoError(t, r.ref.SnapshotPart(foreign, []graphhistory.Upsert{upsertOf("", "node-9", "1", "uid-node-9")}))
	require.NoError(t, r.ref.EndSnapshot(foreign, true))
	for action, node := range map[string]graphhistory.Ref{
		"ran-on-pod":  podRef(r.env, "web-0"),
		"ran-on-node": {Environment: r.other, Type: "nodes", Scope: "", Name: "node-9"},
	} {
		r.ref.Advance(time.Second)
		stamp, digest := r.ref.Clock(), strings.Repeat("a", 64)
		require.NoError(t, r.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
			Environment: node.Environment, RunID: action, PluginID: "kubernetes", ActionID: action, DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", Outcome: "succeeded",
			Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{{Node: node, Incarnation: "", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
		}))
	}
	scope := invocation.NewScope(invocation.KindWindow)
	ask := func(permits func(connection string) bool) Changes {
		t.Helper()
		boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
			if !permits(target.Connection) {
				return access.ErrNotPermitted
			}
			return nil
		}))
		ctx, err := boundary.Admit(scope.Context(t.Context()), OperationChanges, invocation.Target{})
		require.NoError(t, err)
		page, err := r.hub.Changes(ctx, scope.Principal(), ChangesRequest{Limit: MaxChangeEntries})
		require.NoError(t, err)
		return page
	}

	all := ask(func(string) bool { return true })
	held := ask(func(connection string) bool { return connection != rigOtherConn })

	assert.Contains(t, jsonOf(t, all), "node-9", "a window that reads both connections is told of the node")
	assert.ElementsMatch(t, []string{"ran-on-pod", "ran-on-node"}, actionsOf([]Changes{all}))
	assert.NotContains(t, jsonOf(t, held), "node-9", "the connection that the window may not read is no part of what a read that names none holds")
	assert.Equal(t, []string{"ran-on-pod"}, actionsOf([]Changes{held}))
}
