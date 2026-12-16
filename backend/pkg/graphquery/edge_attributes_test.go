package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// An edge holds the attributes it was recorded with, and the reads that return edges (a neighbourhood, a path, the chain of an explanation) tell them. What an edge holds is the history's to say and is held to the
// bounds of an edge, and the attributes of an edge to a resource the caller may not read are never told, because the edge is not.

const (
	directMount = `{"mode":"direct","weight":3}`
	classified  = `{"classified":"yes"}`
)

func withEdgeFacts(held graphhistory.Edge, attributes string) graphhistory.Edge {
	held.Attributes = json.RawMessage(attributes)
	return held
}

// recordEdgeFacts records the first pod again with the edge to its node holding facts. The pod is of the revision it had, so that its own state does not change: one second later, an edge ends and another begins.
func (f *fixture) recordEdgeFacts(t *testing.T, attributes string) {
	t.Helper()
	f.ref.Advance(time.Second)
	node, set := graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}, graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, "web-0", "4", "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse), withEdgeFacts(edgeOf(node, "runs_on", graphhistory.SenseForward), attributes)),
	}, nil))
}

// factsOfEdges lists the attributes of the edges of an answer by the relationship of each, as text, with the position of the pod it is held by.
func factsOfEdges(nodes []Node, edges []Edge) []string {
	held := make([]string, 0, len(edges))
	for _, edge := range edges {
		held = append(held, fmt.Sprintf("%s %s>%s %s", edge.Type, nodes[edge.Source].Resource.Reference.Address.ID, nodes[edge.Target].Resource.Reference.Address.ID, string(edge.Attributes)))
	}
	return held
}

func indented(t *testing.T, answer any) string {
	t.Helper()
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	var shown bytes.Buffer
	require.NoError(t, json.Indent(&shown, encoded, "", "  "))
	return shown.String()
}

func TestANeighbourhoodAPathAndAnExplanationTellTheAttributesOfTheirEdgesAndAnEdgeRecordedWithNoneHoldsNone(t *testing.T) {
	f := newFixture(t, false)
	f.recordEdgeFacts(t, directMount)
	read := func(operation string) context.Context { return agentRead(f.ctx, t, operation) }

	hood, err := f.hub.Neighbourhood(read(OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"runs_on web-0>node-1 " + directMount, "owns rs-1>web-0 "}, factsOfEdges(hood.Nodes, hood.Edges),
		"the edge that was recorded with facts tells them as they were recorded, and the one that was recorded with none tells none: never an empty object")
	requireGolden(t, "neighbourhoodEdgeAttributes.json", indented(t, hood))

	// The edge is read as it was at each instant: before the facts were recorded it held none, and the edge that holds them began when they were recorded.
	before, err := f.hub.Neighbourhood(read(OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), At: Instant(f.began), Up: 1, Down: 1})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"runs_on web-0>node-1 ", "owns rs-1>web-0 "}, factsOfEdges(before.Nodes, before.Edges))
	for _, edge := range hood.Edges {
		if edge.Type == "runs_on" {
			assert.Greater(t, string(edge.From), string(f.began), "the edge that holds the facts began after the first listing, as the one it replaced ended then")
		}
	}

	route, err := f.hub.Path(read(OperationPath), f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2})
	require.NoError(t, err)
	assert.Equal(t, []string{"runs_on web-0>node-1 " + directMount, "runs_on web-1>node-1 "}, factsOfEdges(route.Nodes, route.Edges))
	requireGolden(t, "pathEdgeAttributes.json", indented(t, route))

	explained, err := f.hub.Explain(read(OperationExplain), f.principal, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1"), Hops: 2})
	require.NoError(t, err)
	assert.Equal(t, []string{"runs_on web-0>node-1 " + directMount, "runs_on web-1>node-1 "}, factsOfEdges(explained.Nodes, explained.Edges), "the chain of an explanation is the chain of a path")
}

func TestAnAnchoredWalkOrdersParallelEdgesByFactsBeforeTheirEnd(t *testing.T) {
	w := newAnchorWorld(t, false)
	uses := edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward)
	a, b := withEdgeFacts(uses, `{"path":"/a"}`), withEdgeFacts(uses, `{"path":"/b"}`)
	record := func(edges ...graphhistory.Edge) {
		t.Helper()
		require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets"}, []graphhistory.Upsert{
			upsertOf("", "gadget-1", "2", "uid-gadget-1", edges...),
		}, nil))
	}
	record(b, a)
	at := Instant(w.ref.Clock())
	w.ref.Advance(time.Second)
	record(b)

	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, At: at})
	require.NoError(t, err)
	require.Len(t, hood.Edges, 2)
	assert.Equal(t, hood.Edges[0].From, hood.Edges[1].From)
	assert.Equal(t, a.Attributes, hood.Edges[0].Attributes)
	assert.NotEmpty(t, hood.Edges[0].To)
	assert.Equal(t, b.Attributes, hood.Edges[1].Attributes)
	assert.Empty(t, hood.Edges[1].To)
}

func TestAChangeOfTheAttributesOfAnEdgeIsToldAsAnEdgeThatEndedAndOneThatBeganWithNoAttributes(t *testing.T) {
	f := newFixture(t, false)
	f.recordEdgeFacts(t, directMount)

	changes, err := f.hub.Changes(agentRead(f.ctx, t, OperationChanges), f.principal, ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})
	require.NoError(t, err)
	diff, err := f.hub.Diff(agentRead(f.ctx, t, OperationDiff), f.principal, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})
	require.NoError(t, err)

	for name, edges := range map[string][]EdgeChange{"changes": changes.Edges, "a diff": diff.Edges} {
		var told []string
		for _, edge := range edges {
			told = append(told, string(edge.Kind)+" "+edge.Type)
		}
		assert.Contains(t, told, "added runs_on", name)
		assert.Contains(t, told, "removed runs_on", name, "the edge that held no facts ended where the edge that holds them began")
	}
	encoded, err := json.Marshal([]any{changes, diff})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "attributes", "a read of changes is slim: it tells that an edge began or ended and never the facts it holds")
	assert.NotContains(t, string(encoded), "weight")
}

func TestTheAttributesOfAnEdgeToAResourceTheCallerMayNotReadAreNeverTold(t *testing.T) {
	f := newFixture(t, true)
	f.ref.Advance(time.Second)
	node, set, secret := graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}, graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}, outsideRef(f)
	require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, "web-1", "1", "uid-web-1", edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward), withEdgeFacts(edgeOf(secret, "mounts", graphhistory.SenseForward), classified)),
	}, nil))
	read := func(operation string) context.Context { return agentRead(f.ctx, t, operation) }

	answers := f.answers()
	hood, err := f.hub.Neighbourhood(read(OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-1"), Up: 1, Down: 1})
	require.NoError(t, err)
	route, err := f.hub.Path(read(OperationPath), f.principal, PathRequest{From: f.pod("web-1"), To: f.pod("web-0"), Direction: PathAny, Hops: 2})
	require.NoError(t, err)
	explained, err := f.hub.Explain(read(OperationExplain), f.principal, ExplainRequest{From: f.pod("web-1"), To: f.secret("token")})
	require.NoError(t, err)
	changes, err := f.hub.Changes(read(OperationChanges), f.principal, ChangesRequest{Target: f.pod("web-1"), Up: 1, Down: 1})
	require.NoError(t, err)
	answers["neighbourhood of the pod"], answers["path from the pod"], answers["explanation of the pod"], answers["changes of the pod"] =
		indented(t, hood), indented(t, route), indented(t, explained), indented(t, changes)

	for name, answer := range answers {
		assert.NotContains(t, answer, "classified", name)
		assert.NotContains(t, strings.ToLower(answer), "token", name)
	}
	for _, edge := range hood.Edges {
		assert.NotEqual(t, "mounts", edge.Type, "the edge itself is not told")
	}
}

func TestALinkedReadTellsTheAttributesOfTheEdgesItListsAndAnEdgeRecordedWithNoneHoldsNone(t *testing.T) {
	f := newFixture(t, false)
	f.recordEdgeFacts(t, directMount)
	roots := f.linkedRoots()[2:3]
	roots[0].Incarnation = nil

	got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: roots, Types: []string{"nodes", "replicasets"}})

	require.NoError(t, err)
	require.Len(t, got.Roots, 1)
	root := got.Roots[0]
	require.Equal(t, []string{"node-1", "rs-1"}, linkedNames(root), "down first, then up")
	require.Len(t, root.Edges, 2)
	assert.JSONEq(t, directMount, string(root.Edges[0].Attributes), "the edge that was recorded with facts tells them as they were recorded")
	assert.Empty(t, root.Edges[1].Attributes, "an edge that was recorded with none tells none")
	encoded, err := json.Marshal(root.Edges[1])
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "attributes", "an edge that holds none has no member for them")
}

// The attributes of an edge are told when the edge is, and an edge of the anchored read is told only for a resource of the caller's own plugin and the anchor: what an edge to a resource that the caller may not read holds
// changes nothing of the answer.
func TestAnAnchoredLinkedReadTellsTheAttributesOfTheEdgesOfItsOwnPluginAndNothingOfWhatItMayNotRead(t *testing.T) {
	record := func(w *anchorWorld, hidden string) {
		w.t.Helper()
		w.ref.Advance(time.Second)
		require.NoError(w.t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
			upsertOf(namespaceDefault, "web-0", "2", "uid-web-0", withEdgeFacts(edgeOf(podRef(w.env, "web-2"), "peers", graphhistory.SenseSymmetric), hidden)),
		}, nil))
		require.NoError(w.t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}, []graphhistory.Upsert{
			upsertOf("", "gadget-1", "2", "uid-gadget-1", withEdgeFacts(edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward), directMount), edgeOf(podRef(w.env, "web-1"), "peers", graphhistory.SenseSymmetric)),
			upsertOf("", "gadget-2", "2", "uid-gadget-2", withEdgeFacts(edgeOf(podRef(w.env, "web-2"), "uses", graphhistory.SenseForward), hidden)),
		}, nil))
	}
	plain, marked := newAnchorWorld(t, true), newAnchorWorld(t, true)
	record(plain, "")
	record(marked, classified)
	request := LinkedRequest{Types: []string{"gadgets", "pods"}}

	request.Target = plain.pod("web-0")
	left, err := plain.linkedAs(plain.ui("acme"), request)
	require.NoError(t, err)
	request.Target = marked.pod("web-0")
	right, err := marked.linkedAs(marked.ui("acme"), request)
	require.NoError(t, err)

	require.Len(t, right.Roots, 1)
	require.Equal(t, []string{"gadget-1"}, listedNames(right.Roots[0]))
	require.Len(t, right.Roots[0].Edges, 1)
	assert.JSONEq(t, directMount, string(right.Roots[0].Edges[0].Attributes), "the edge between the anchor and a resource of the caller's own plugin tells what it holds")
	encoded, err := json.Marshal(right)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "classified", "the attributes of an edge to a resource the caller may not read are nowhere in the answer")
	assert.Equal(t, shape(t, left, nil), shape(t, right, nil), "what those edges hold changes nothing of the answer, its count, its coverage and its marks included")
}

// edgeFactReader can return even malformed details of the stored holder. A read
// that cannot show them must not distinguish them from a link with no facts.
type edgeFactReader struct {
	Reader
	holder     graphhistory.Ref
	attributes json.RawMessage
	enabled    bool
}

func (r *edgeFactReader) Info(ctx context.Context) (graphhistory.Info, error) {
	info, err := r.Reader.Info(ctx)
	info.EdgeAttributes = r.enabled
	return info, err
}

func (r *edgeFactReader) mark(links []graphhistory.Link) {
	for i := range links {
		if links[i].Source == r.holder {
			links[i].Attributes = r.attributes
		}
	}
}

func (r *edgeFactReader) Neighbourhood(ctx context.Context, q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	out, err := r.Reader.Neighbourhood(ctx, q)
	r.mark(out.Links)
	return out, err
}

func (r *edgeFactReader) Path(ctx context.Context, q graphhistory.PathQuery) (graphhistory.PathResult, error) {
	out, err := r.Reader.Path(ctx, q)
	r.mark(out.Links)
	return out, err
}

func (r *edgeFactReader) Linked(ctx context.Context, q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	out, err := r.Reader.Linked(ctx, q)
	for i := range out.Roots {
		r.mark(out.Roots[i].Links)
	}
	return out, err
}

func TestAnAnchoredReadCannotTellWhatTheForeignHolderRecordedOnAnInverseOrSelfLink(t *testing.T) {
	w := newAnchorWorld(t, false)
	root := podRef(w.env, "web-0")
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, "web-0", "2", "uid-web-0",
			edgeOf(graphhistory.Ref{Environment: w.env, Type: "gadgets", Scope: "", Name: "gadget-2"}, "owns", graphhistory.SenseInverse),
			edgeOf(root, "peers", graphhistory.SenseForward)),
	}, nil))
	reader := &edgeFactReader{Reader: w.hub.reader, holder: root, enabled: true}
	w.hub.reader = reader
	read := func() []string {
		hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, Down: 1})
		require.NoError(t, err)
		var types []string
		for _, edge := range hood.Edges {
			types = append(types, edge.Type)
		}
		require.ElementsMatch(t, []string{"owns", "uses", "peers"}, types)
		target := w.pod("web-0")
		target.Reference.Incarnation = nil // Read the update, not the snapshot where this incarnation was first seen.
		listed, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: target, Types: []string{"gadgets"}, PerRoot: 2})
		require.NoError(t, err)
		require.Len(t, listed.Roots, 1)
		require.ElementsMatch(t, []string{"gadget-1", "gadget-2"}, listedNames(listed.Roots[0]))
		return []string{shape(t, hood, nil), shape(t, listed, nil)}
	}
	bare := read()
	for _, facts := range []string{classified, `{"broken":null}`} {
		reader.attributes = json.RawMessage(facts)
		assert.Equal(t, bare, read())
	}
}

func TestAHistoryThatDoesNotClaimEdgeFactsHasNoneToTellOnAnyRead(t *testing.T) {
	f := newFixture(t, false)
	reader := &edgeFactReader{Reader: f.hub.reader, holder: podRef(f.env, "web-0")}
	f.hub.reader = reader
	read := func() string {
		ctx := func(operation string) context.Context { return agentRead(f.ctx, t, operation) }
		hood, err := f.hub.Neighbourhood(ctx(OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
		require.NoError(t, err)
		path, err := f.hub.Path(ctx(OperationPath), f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2})
		require.NoError(t, err)
		explanation, err := f.hub.Explain(ctx(OperationExplain), f.principal, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1"), Hops: 2})
		require.NoError(t, err)
		roots := f.linkedRoots()[2:3]
		roots[0].Incarnation = nil
		listed, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: roots, Types: []string{"nodes", "replicasets"}})
		require.NoError(t, err)
		return indented(t, []any{hood, path, explanation, listed})
	}
	bare := read()
	for _, facts := range []string{directMount, `{"broken":null}`} {
		reader.attributes = json.RawMessage(facts)
		assert.Equal(t, bare, read())
	}
}

// edgeAttributeLies are the answers of the history whose edges hold attributes that an edge may not hold, and those that hold what it may.
func edgeAttributeLies() []lie {
	around := func(f *fixture) error {
		_, err := f.hub.Neighbourhood(agentRead(f.ctx, f.t, OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
		return err
	}
	runsOn := func(change func(*graphhistory.Link)) func(*fixture, *liar) {
		return neighbourhoodAnswer(
			func(f *fixture) []graphhistory.Node { return []graphhistory.Node{rootNode(f), liveNode(nodeRef(f), 1)} },
			func(f *fixture) []graphhistory.Link {
				held := storedOn(podOf(f, "web-0"), nodeRef(f), "runs_on", graphhistory.SenseForward)
				change(&held)
				return []graphhistory.Link{held}
			})
	}
	facts := func(count int) string {
		parts := make([]string, count)
		for i := range parts {
			parts[i] = fmt.Sprintf(`"f%d":%d`, i, i)
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	holding := func(name, attributes, code string) lie {
		return lie{name: name, answer: runsOn(func(l *graphhistory.Link) { l.Attributes = json.RawMessage(attributes) }), call: around, code: code}
	}
	onPath := func(name, attributes, code string) lie {
		return pathCase(name, PathRequest{Direction: PathAny, Hops: 2}, code, func(_ *fixture, out *graphhistory.PathResult) { out.Links[0].Attributes = json.RawMessage(attributes) })
	}
	first := strings.Repeat("x", graphhistory.MaxEdgeFactTextBytes)
	longest := `{"f":"` + first + `","g":"` + strings.Repeat("y", graphhistory.MaxEdgeAttributesBytes-len(`{"f":"","g":""}`)-len(first)) + `"}`
	return []lie{
		holding("an edge that holds facts within what an edge holds", directMount, showsAnswer),
		holding("an edge that holds the most facts", facts(graphhistory.MaxEdgeAttributeFacts), showsAnswer),
		holding("an edge that holds the most bytes", longest, showsAnswer),
		holding("an edge that holds more facts than an edge holds", facts(graphhistory.MaxEdgeAttributeFacts+1), internalFault),
		holding("an edge that holds more bytes than an edge holds", longest+" ", internalFault),
		holding("an edge whose attributes are a list", `[1]`, internalFault),
		holding("an edge whose attributes are an object with no fact", `{}`, internalFault),
		holding("an edge whose attributes name a fact twice", `{"a":1,"a":2}`, internalFault),
		holding("an edge whose attributes name a fact that no fact is called", `{"A b":1}`, internalFault),
		holding("an edge with a list of numbers as a fact", `{"a":[1]}`, internalFault),
		{
			name: "an explanation whose chain holds a null fact",
			answer: pathAnswer(func(_ *fixture, out *graphhistory.PathResult) {
				out.Links[0].Attributes = json.RawMessage(`{"a":null}`)
			}),
			call: askExplain(ExplainRequest{Hops: 2}), code: internalFault,
		},
		onPath("a path whose edge holds facts within what an edge holds", directMount, showsAnswer),
		onPath("a path whose edge holds more facts than an edge holds", facts(graphhistory.MaxEdgeAttributeFacts+1), internalFault),
		onPath("a path whose edge holds attributes that are not an object", `"mount"`, internalFault),
		linkedCase("a linked answer whose edge holds facts within what an edge holds", LinkedRequest{}, showsAnswer, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0].Attributes = json.RawMessage(directMount)
		}),
		linkedCase("a linked answer whose edge holds more facts than an edge holds", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0].Attributes = json.RawMessage(facts(graphhistory.MaxEdgeAttributeFacts + 1))
		}),
		linkedCase("a linked answer whose edge holds attributes that are not an object", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0].Attributes = json.RawMessage(`"mount"`)
		}),
	}
}
