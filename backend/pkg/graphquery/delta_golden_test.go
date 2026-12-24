package graphquery

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The corpus that says why the Graph page applies no change of a neighbourhood itself. Each case is a neighbourhood as the hub answers it, the changes that the hub tells of what happened next
// (a page of changes that was read, or a delta of a watch), and the neighbourhood as the hub answers it then: where the three differ, the changes do not say what the hub's answer is (a
// relationship beyond the walk that a modification opens is told by nothing, a resource that two sweeps reach at two distances, the marks that the answer carries). The page reads again for
// every change after the instant its read is complete up to, and the case says so: `readAgain` is true in every case. The page's test (`ui-next/graph/core/delta.golden.test.ts`) loads
// the files, and `GRAPHQUERY_UPDATE_GOLDEN=1 go test ./backend/pkg/graphquery/ -run TestTheDeltaCases` writes them again from the hub.

// deltaCase is one case of the file.
type deltaCase struct {
	Name string `json:"name"`
	// Steps is how far the walk went each way, and MaxNodes the most nodes it was asked to hold.
	Steps    int `json:"steps"`
	MaxNodes int `json:"maxNodes"`
	// Links says whether the walk followed the links that keys make.
	Links bool `json:"links"`
	// Since is the instant the first answer is complete up to, which the changes are applied after, and empty when the changes are all of the history.
	Since Instant `json:"since"`
	// ReadAgain says that the changes cannot say what the second answer is: the page must read, and never apply.
	ReadAgain bool            `json:"readAgain"`
	Before    Neighbourhood   `json:"before"`
	Changes   any             `json:"changes"`
	After     Neighbourhood   `json:"after"`
	Why       json.RawMessage `json:"why"`
}

type deltaSpec struct {
	name      string
	steps     int
	maxNodes  int
	why       string
	readAgain bool
	// setup runs before the first read, and change between it and the second.
	setup  func(f *fixture)
	change func(f *fixture)
}

const deltaRoot = "web-0"

func (f *fixture) deltaPopulation(typ string) graphhistory.Population {
	return graphhistory.Population{Environment: f.env, Type: typ, Scope: ""}
}

func (f *fixture) deltaNode(name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: name}
}

// updatePod records the root pod again, owned by the replica set and holding the edges given besides.
func (f *fixture) updatePod(revision string, edges ...graphhistory.Edge) {
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	all := append([]graphhistory.Edge{edgeOf(set, "owns", graphhistory.SenseInverse)}, edges...)
	f.ref.Advance(time.Second)
	require.NoError(f.t, f.ref.Update(f.deltaPopulation("pods"), []graphhistory.Upsert{upsertOf(namespaceDefault, deltaRoot, revision, "uid-"+deltaRoot, all...)}, nil))
}

func (f *fixture) updateNodes(upserts []graphhistory.Upsert, removes []graphhistory.Remove) {
	f.ref.Advance(time.Second)
	require.NoError(f.t, f.ref.Update(f.deltaPopulation("nodes"), upserts, removes))
}

func (f *fixture) runsOn(name string) graphhistory.Edge {
	return edgeOf(f.deltaNode(name), "runs_on", graphhistory.SenseForward)
}

func (f *fixture) runsOnWith(name, facts string) graphhistory.Edge {
	held := f.runsOn(name)
	held.Attributes = json.RawMessage(facts)
	return held
}

func deltaSpecs() []deltaSpec {
	return []deltaSpec{
		{
			name: "a fact of the root changes", steps: 1, why: "no resource and no relationship came or went: the answer is the same", readAgain: true,
			change: func(f *fixture) { f.updatePod("9", f.runsOn("node-1")) },
		},
		{
			name: "a resource comes and a relationship places it", steps: 1, why: "a resource and a relationship came: only the hub says what a neighbourhood holds", readAgain: true,
			change: func(f *fixture) {
				f.updateNodes([]graphhistory.Upsert{upsertOf("", "node-2", "1", "")}, nil)
				f.updatePod("2", f.runsOn("node-1"), f.runsOn("node-2"))
			},
		},
		{
			name: "the answer was cut by the node limit and a resource goes", steps: 1, maxNodes: 2, why: "the room that it frees is for a resource that the changes do not tell", readAgain: true,
			change: func(f *fixture) {
				f.updatePod("2")
				f.updateNodes(nil, []graphhistory.Remove{{Scope: "", Name: "node-1", Incarnation: "", EventTime: ""}})
			},
		},
		{
			name: "a relationship names a resource that the history does not hold, and the history comes to hold it", steps: 1, why: "the name was a node that no state is held of, and now a state is", readAgain: true,
			setup:  func(f *fixture) { f.updatePod("2", f.runsOn("node-1"), f.runsOn("node-3")) },
			change: func(f *fixture) { f.updateNodes([]graphhistory.Upsert{upsertOf("", "node-3", "1", "")}, nil) },
		},
		{
			name: "a resource goes and a relationship that is held names it", steps: 1, why: "the history keeps the relationship: a read holds the name again, as a resource that no state is held of", readAgain: true,
			change: func(f *fixture) {
				f.updateNodes(nil, []graphhistory.Remove{{Scope: "", Name: "node-1", Incarnation: "", EventTime: ""}})
			},
		},
		{
			name: "a resource is recreated as another object", steps: 1, why: "the relationships it had are not told", readAgain: true,
			setup: func(f *fixture) { f.updateNodes([]graphhistory.Upsert{upsertOf("", "node-1", "1", "uid-node-1")}, nil) },
			change: func(f *fixture) {
				f.updateNodes([]graphhistory.Upsert{upsertOf("", "node-1", "1", "uid-node-1-again")}, nil)
			},
		},
		{
			name: "two relationships join the same ends and one goes", steps: 1, why: "they differ in facts that the changes do not carry: which of them went is not told", readAgain: true,
			setup: func(f *fixture) {
				f.updatePod("2", f.runsOnWith("node-1", `{"path":"/a"}`), f.runsOnWith("node-1", `{"path":"/b"}`))
			},
			change: func(f *fixture) { f.updatePod("3", f.runsOnWith("node-1", `{"path":"/a"}`)) },
		},
		{
			name: "the facts of a relationship change", steps: 1, why: "an edge that ended and one that began, and the changes carry no facts", readAgain: true,
			setup:  func(f *fixture) { f.updatePod("2", f.runsOnWith("node-1", `{"path":"/a"}`)) },
			change: func(f *fixture) { f.updatePod("3", f.runsOnWith("node-1", `{"path":"/b"}`)) },
		},
		{
			name: "a relationship that a resource declared goes", steps: 1, why: "a relationship went: only the hub says what a neighbourhood holds, and what the relationship was the only path to", readAgain: true,
			setup:  func(f *fixture) { f.updatePod("2", f.runsOn("node-1")) },
			change: func(f *fixture) { f.updatePod("3") },
		},
	}
}

func TestTheDeltaCasesAreWhatTheHubSays(t *testing.T) {
	cases := make([]deltaCase, 0, len(deltaSpecs())+1)
	for _, spec := range deltaSpecs() {
		f := newFixture(t, false)
		if spec.setup != nil {
			spec.setup(f)
		}
		request := NeighbourhoodRequest{Target: f.pod(deltaRoot), Up: spec.steps, Down: spec.steps, MaxNodes: spec.maxNodes}
		before, err := f.hub.Neighbourhood(f.ctx, f.principal, request)
		require.NoError(t, err, spec.name)
		spec.change(f)
		changes, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod(deltaRoot), Up: spec.steps, Down: spec.steps, From: before.Settled})
		require.NoError(t, err, spec.name)
		after, err := f.hub.Neighbourhood(f.ctx, f.principal, request)
		require.NoError(t, err, spec.name)
		cases = append(cases, deltaCase{
			Name: spec.name, Steps: spec.steps, MaxNodes: spec.maxNodes, Links: false, Since: before.Settled, ReadAgain: spec.readAgain, Before: before, Changes: changes, After: after, Why: mustJSON(t, spec.why),
		})
	}

	// A neighbourhood that follows links: the changes of a window of the history hold the relationship that keys made, which no resource declared.
	web := gadget()
	far := widget("far", farName, false, false)
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{web, far}, 1)
	root := w.byID("gadget")
	scope := invocation.NewScope(invocation.KindWindow)
	before, err := w.read(scope, "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksOff}, WithPerson())
	require.NoError(t, err)
	principal, ctx := w.callerFor(OperationChanges, scope, root)
	changes, err := w.hub.Changes(ctx, principal, ChangesRequest{Target: w.target(root), Up: 1, Down: 1}, WithPerson())
	require.NoError(t, err)
	after, err := w.read(scope, "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, WithPerson())
	require.NoError(t, err)
	cases = append(cases, deltaCase{
		Name: "a relationship that keys made comes", Steps: 1, MaxNodes: 0, Links: true, Since: "", ReadAgain: true, Before: before, Changes: changes, After: after,
		Why: mustJSON(t, "no resource declared it, and the history omits the links that only the live index knows"),
	})

	requireGoldenOf(t, "deltaCases.json", cases)
}

// read asks for the neighbourhood of the Ingress as a window of the host does, following the links that keys make as the page does.
func (r *ingressRig) read(steps int) Neighbourhood {
	r.t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(r.t.Context(), scope), OperationNeighbourhood, invocation.Target{Provider: "kubernetes", Connection: "k1"})
	require.NoError(r.t, err)
	got, err := r.hub.Neighbourhood(ctx, scope.Principal(), NeighbourhoodRequest{Target: r.root().Root.Target, Up: steps, Down: steps}, WithPerson())
	require.NoError(r.t, err)
	return got
}

// relabel gives a security group a new version that differs in a label alone, with the keys it has.
func (r *ingressRig) relabel(id, revision string) {
	r.t.Helper()
	resource, found := r.fixture.Resource(id)
	require.True(r.t, found)
	keys, _ := r.fixture.Keys(resource)
	labels := map[string]string{"revision": revision}
	for name, value := range resource.Labels {
		labels[name] = value
	}
	population := graphhistory.Population{Environment: r.recorded.Environments["aws"], Type: resource.Type, Scope: resource.Scope}
	r.ref.Pass()
	require.NoError(r.t, r.ref.Update(population, []graphhistory.Upsert{{
		Scope: resource.Scope, Name: resource.Name, Incarnation: "", Keys: keys, Labels: labels, WithheldLabels: nil, Attributes: resource.Body,
		SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}}, nil))
	require.NoError(r.t, r.ref.Flush(context.Background()))
}

// The cases of a neighbourhood that follows links, as the page asks for it, and the deltas of the host's watch that tell what happened next: a delta tells the changes of keys of its window, which a page of changes that was
// read does not.
func TestTheDeltaCasesOfALinkedNeighbourhoodAreWhatTheHubSays(t *testing.T) {
	cases := make([]deltaCase, 0, 2)
	for _, spec := range []struct {
		name, why string
		readAgain bool
		setup     func(r *ingressRig, shared string)
		change    func(r *ingressRig, shared string)
	}{
		{
			name: "a fact of a held resource changes, with links followed", readAgain: true,
			why:    "the delta tells that no key moved and the graph is the same: still a read, because the same page of a resource at the walk's last step or of one that two sweeps reach hides what a read gains (see the depth and cycle cases)",
			setup:  func(r *ingressRig, shared string) { r.securityGroup(shared, true) },
			change: func(r *ingressRig, shared string) { r.relabel(shared, "2") },
		},
		{
			name: "a resource gains a key that links it, with links followed", readAgain: true,
			why:    "the watch tells the key and the link that it made: only the hub says what the neighbourhood holds then",
			setup:  func(r *ingressRig, shared string) { r.securityGroup(shared, false) },
			change: func(r *ingressRig, shared string) { r.securityGroup(shared, true) },
		},
	} {
		rig := newIngressRig(t)
		source := rig.linkSource([]graphhistory.KeyLinkRule{usesGroupRule()})
		require.NoError(t, rig.ref.SetKeyLinkRules(t.Context(), []graphhistory.KeyLinkRule{usesGroupRule()}))
		feedType(source, "aws", "a1", "securitygroups")
		shared := rig.fixture.SharedSecurityGroup()
		spec.setup(rig, shared)
		rig.settle()
		window, ctx := rig.window()
		// The walk goes two steps, so that the far end of the link stands inside its last step.
		changes := rig.root()
		changes.Root.Up, changes.Root.Down = 2, 2
		watched := rig.watchRoot(window, ctx, changes)
		before := rig.read(2)
		spec.change(rig, shared)
		rig.settle()
		rig.step()
		delta := rig.next(window, ctx, watched, watched.Cursor)
		// A cursor is sealed for its caller and differs in every run: it is no part of what the page is held to.
		delta.Cursor = ""
		cases = append(cases, deltaCase{
			Name: spec.name, Steps: 2, MaxNodes: 0, Links: true, Since: before.Settled, ReadAgain: spec.readAgain, Before: before, Changes: delta, After: rig.read(2), Why: mustJSON(t, spec.why),
		})
	}

	requireGoldenOf(t, "deltaCasesLinked.json", cases)
}

// read asks for the neighbourhood that a watch follows, as a window does.
func (r *watchRig) read(request NeighbourhoodRequest) Neighbourhood {
	r.t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(r.t.Context(), scope), OperationNeighbourhood, invocation.Target{Provider: rigPlugin, Connection: rigConnection})
	require.NoError(r.t, err)
	got, err := r.hub.Neighbourhood(ctx, scope.Principal(), request)
	require.NoError(r.t, err)
	return got
}

// A held resource at the depth limit is modified so that it gains a relationship to a resource beyond the limit. The question: does the page that a watch tells hold the relationship, or only the
// modification, while a fresh read gains the mark that the walk goes on past its last step?
func TestTheDeltaCasesAtTheDepthLimitAreWhatTheHubSays(t *testing.T) {
	cases := make([]deltaCase, 0, 2)
	for _, links := range []bool{false, true} {
		rig := newWatchRig(t, true)
		node := func(name string, edges ...graphhistory.Edge) graphhistory.Upsert {
			return upsertOf("", name, "1", "uid-"+name, edges...)
		}
		nodeRef := func(name string) graphhistory.Ref {
			return graphhistory.Ref{Environment: rig.env, Type: "nodes", Scope: "", Name: name}
		}
		require.NoError(t, rig.ref.BeginSnapshot(rig.nodes()))
		require.NoError(t, rig.ref.SnapshotPart(rig.nodes(), []graphhistory.Upsert{node("node-1"), node("node-2")}))
		require.NoError(t, rig.ref.EndSnapshot(rig.nodes(), true))
		require.NoError(t, rig.ref.BeginSnapshot(rig.pods()))
		require.NoError(t, rig.ref.SnapshotPart(rig.pods(), []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edgeOf(nodeRef("node-1"), "runs_on", graphhistory.SenseForward))}))
		require.NoError(t, rig.ref.EndSnapshot(rig.pods(), true))
		rig.settle()
		changes := rig.rootOf("web-0", links)
		changes.Root.Up, changes.Root.Down = 1, 1
		request := NeighbourhoodRequest{Target: changes.Root.Target, Up: 1, Down: 1}
		before := rig.read(request)
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, changes)

		rig.ref.Pass()
		require.NoError(t, rig.ref.Update(rig.nodes(), []graphhistory.Upsert{upsertOf("", "node-1", "2", "uid-node-1", edgeOf(nodeRef("node-2"), "uses", graphhistory.SenseForward))}, nil))
		rig.settle()
		rig.step()
		delta := rig.next(window, ctx, watched, watched.Cursor)
		delta.Cursor = ""
		cases = append(cases, deltaCase{
			Name: "a held resource at the depth limit gains a relationship beyond it, links " + map[bool]string{false: "off", true: "on"}[links], Steps: 1, MaxNodes: 0, Links: links, Since: before.Settled, ReadAgain: true,
			Before: before, Changes: delta, After: rig.read(request), Why: mustJSON(t, "the page tells the modification and, if it tells nothing of the relationship, the fresh read gains the mark that the walk goes on"),
		})
	}

	requireGoldenOf(t, "deltaCasesDepth.json", cases)
}

// R reaches A, A reaches B and B reaches R, and the walk goes two steps each way: A is drawn at +1 and is also reached at -2 by the other sweep. A is modified so that it gains a relationship that
// reads from C to A, which the sweep up would follow from A to C at -3, beyond its limit. The page tells the modification of A alone, and a fresh read gains the mark that the walk goes on.
func TestTheDeltaCaseOfACycleIsWhatTheHubSays(t *testing.T) {
	rig := newWatchRig(t, true)
	nodeRef := func(name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: rig.env, Type: "nodes", Scope: "", Name: name}
	}
	root := graphhistory.Ref{Environment: rig.env, Type: "pods", Scope: namespaceDefault, Name: "web-0"}
	require.NoError(t, rig.ref.BeginSnapshot(rig.nodes()))
	require.NoError(t, rig.ref.SnapshotPart(rig.nodes(), []graphhistory.Upsert{
		upsertOf("", "node-1", "1", "uid-node-1", edgeOf(nodeRef("node-2"), "uses", graphhistory.SenseForward)),
		upsertOf("", "node-2", "1", "uid-node-2", edgeOf(root, "uses", graphhistory.SenseForward)),
		upsertOf("", "node-3", "1", "uid-node-3"),
	}))
	require.NoError(t, rig.ref.EndSnapshot(rig.nodes(), true))
	require.NoError(t, rig.ref.BeginSnapshot(rig.pods()))
	require.NoError(t, rig.ref.SnapshotPart(rig.pods(), []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edgeOf(nodeRef("node-1"), "runs_on", graphhistory.SenseForward))}))
	require.NoError(t, rig.ref.EndSnapshot(rig.pods(), true))
	rig.settle()
	changes := rig.rootOf("web-0", false)
	changes.Root.Up, changes.Root.Down = 2, 2
	request := NeighbourhoodRequest{Target: changes.Root.Target, Up: 2, Down: 2}
	before := rig.read(request)
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, changes)

	rig.ref.Pass()
	require.NoError(t, rig.ref.Update(rig.nodes(), []graphhistory.Upsert{
		upsertOf("", "node-1", "2", "uid-node-1", edgeOf(nodeRef("node-2"), "uses", graphhistory.SenseForward), edgeOf(nodeRef("node-3"), "owns", graphhistory.SenseInverse)),
	}, nil))
	rig.settle()
	rig.step()
	delta := rig.next(window, ctx, watched, watched.Cursor)
	delta.Cursor = ""
	requireGoldenOf(t, "deltaCasesCycle.json", []deltaCase{{
		Name: "a resource that two sweeps reach gains a relationship that the other sweep follows beyond its limit", Steps: 2, MaxNodes: 0, Links: false, Since: before.Settled, ReadAgain: true,
		Before: before, Changes: delta, After: rig.read(request), Why: mustJSON(t, "the page tells the modification alone, and a read gains the mark that the walk goes on"),
	}})
}
