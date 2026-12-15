package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fakeLive answers a walk with what it was given, and keeps what it was asked. It leaves out of its answer, as the live graph does, every resource that the request's admission refuses, and the
// edges of it, before the answer is made.
type fakeLive struct {
	answer  graphquery.LiveNeighbourhood
	err     error
	calls   int
	request graphquery.LiveRequest
}

func (f *fakeLive) Neighbourhood(ctx context.Context, request graphquery.LiveRequest) (graphquery.LiveNeighbourhood, error) {
	f.calls++
	f.request = request
	if f.err != nil {
		return graphquery.LiveNeighbourhood{}, f.err
	}
	answer := f.answer
	if request.Admit == nil {
		return answer, nil
	}
	position := make(map[int]int, len(answer.Nodes))
	var nodes []graphquery.Node
	for i, node := range answer.Nodes {
		if i != 0 && request.Admit(ctx, *node.Resource.Reference) != nil {
			continue
		}
		position[i] = len(nodes)
		nodes = append(nodes, node)
	}
	var edges []graphquery.Edge
	for _, edge := range answer.Edges {
		source, sourceKept := position[edge.Source]
		target, targetKept := position[edge.Target]
		if sourceKept && targetKept {
			edge.Source, edge.Target = source, target
			edges = append(edges, edge)
		}
	}
	answer.Nodes, answer.Edges = nodes, edges
	return answer, nil
}

// countingPool is the pool of the graph services of a test: it runs what it is given and counts it.
type countingPool struct{ runs atomic.Int32 }

func (p *countingPool) Run(ctx context.Context, run func(context.Context) error) error {
	p.runs.Add(1)
	return run(ctx)
}

// newRelated is the reader of a test: it refuses a read over the limit of its session at once, as a read that waits would make the outcome of a test wait on a clock.
func newRelated(live graphquery.Live, boundary *invocation.Boundary, validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error) *LiveRelated {
	reader := NewLiveRelated(live, boundary, validate, &countingPool{})
	reader.sessions.wait = 0
	return reader
}

func relatedRoute() resourcev2.AccessRoute { return resourcev2.AccessRoute{Connection: "route-a"} }

// relatedTypes are the types the lane of a call advertises a get tool for: items, in every namespace, and scoped, in the namespace ns alone. No other type is advertised.
func relatedTypes() map[string]RouteType {
	namespaces := []resourcev2.Dimension{{Name: "namespace"}}
	only := []string{"ns"}
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &only}}
	every := []resourcev2.Capability{{Operation: resourcev2.OperationGet}, {Operation: resourcev2.OperationEnumerate}}
	narrow := []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: scope}, {Operation: resourcev2.OperationEnumerate, Scope: scope}}
	return map[string]RouteType{
		"opaque/getonly": {
			Descriptor: resourcev2.ResourceType{Type: "opaque/getonly", IdentityDimensions: namespaces, QueryDimensions: namespaces, Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet}}},
			Target:     resourcev2.ReadTarget{Provider: "fixture", Authority: "auth", Type: "opaque/getonly"},
		},
		"opaque/items": {
			Descriptor: resourcev2.ResourceType{Type: "opaque/items", IdentityDimensions: namespaces, QueryDimensions: namespaces, Capabilities: every},
			Target:     resourcev2.ReadTarget{Provider: "fixture", Authority: "auth", Type: "opaque/items"},
		},
		"opaque/scoped": {
			Descriptor: resourcev2.ResourceType{Type: "opaque/scoped", IdentityDimensions: namespaces, QueryDimensions: namespaces, Capabilities: narrow},
			Target:     resourcev2.ReadTarget{Provider: "fixture", Authority: "auth", Type: "opaque/scoped"},
		},
	}
}

func relatedReferenceOf(typ, namespace, id string) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: "fixture", Authority: "auth", Type: typ, Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}, ID: id},
	}
}

func relatedReference(id string) resourcev2.ResourceReference {
	return relatedReferenceOf("opaque/items", "ns", id)
}

func relatedNodeAt(reference resourcev2.ResourceReference) graphquery.Node {
	return graphquery.Node{Resource: graphquery.Resource{PluginID: "fixture", Subject: resourcev2.Subject{Route: relatedRoute(), Reference: &reference}}}
}

func relatedNodeOf(id string) graphquery.Node { return relatedNodeAt(relatedReference(id)) }

// relatedAnswer is a walk of three resources: the one asked about, a, and b, with an edge to a that reads from the resource, one to it that reads from b, and one between a and b.
func relatedAnswer() graphquery.LiveNeighbourhood {
	return graphquery.LiveNeighbourhood{
		Nodes: []graphquery.Node{relatedNodeOf("root"), relatedNodeOf("a"), relatedNodeOf("b")},
		Edges: []graphquery.Edge{
			{Source: 0, Target: 1, Type: "uses", Label: "uses a", Sense: graphquery.SenseForward},
			{Source: 2, Target: 0, Type: "owns", Label: "owned by b", Sense: graphquery.SenseInverse},
			{Source: 1, Target: 2, Type: "uses", Label: "a uses b", Sense: graphquery.SenseForward},
		},
	}
}

// relatedBoundary admits every resource, and keeps the operation and the object of each admission in the order they were asked.
func relatedBoundary(asked *[]string, refuse string) *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		*asked = append(*asked, operation+" "+target.Object)
		if target.Object != "" && target.Object == refuse {
			return errors.New("the call may not name this")
		}
		return nil
	}))
}

func relatedCall() context.Context {
	return invocation.NewScope(invocation.KindWindow).Context(context.Background())
}

func relatedValidate(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error {
	return nil
}

func relatedRequest(direction string) RelatedRequest {
	return RelatedRequest{
		PluginID: "fixture", Reference: relatedReference("root"), Route: relatedRoute(), Direction: direction, RelationshipType: nil, Limit: graphquery.DefaultRelated, Types: relatedTypes(),
	}
}

// related reads the answer given as the call of a window does, with every resource admitted.
func related(t *testing.T, answer graphquery.LiveNeighbourhood, request RelatedRequest) (RelatedResult, error) {
	t.Helper()
	var asked []string
	return newRelated(&fakeLive{answer: answer}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), request)
}

func relatedLabels(result RelatedResult) []string {
	out := make([]string, 0, len(result.Edges))
	for _, edge := range result.Edges {
		out = append(out, edge.Label)
	}
	return out
}

// The tool tells an agent what it always did: the nodes carry the key the host issues for them, in the order the old graph gave their members, and an answer with no edges is an empty list.
func TestRelatedResultIsTheJSONTheToolAlwaysReturned(t *testing.T) {
	reference := relatedReference("root")
	node := RelatedNode{PluginID: "fixture", Reference: reference, Route: relatedRoute()}
	encoded, err := json.Marshal(ResourceRelatedResult{
		Route: relatedRoute(), Reference: reference, Edges: []RelatedEdge{{Source: node, Target: node, Type: resourcev2.RelOwns, Label: "owns <x>"}}, Truncated: true,
	})
	require.NoError(t, err)
	const address = `{"provider":"fixture","authority":"auth","type":"opaque/items","scope":[{"dimension":"namespace","value":"ns"}],"id":"root"}`
	const key = `"[\"omniview.address.v1\",\"fixture\",\"auth\",\"opaque/items\",[[\"namespace\",\"ns\"]],\"root\"]"`
	const resource = `{"pluginId":"fixture","reference":{"address":` + address + `},"route":{"connection":"route-a"},"key":` + key + `}`
	require.JSONEq(t, `{"route":{"connection":"route-a"},"reference":{"address":`+address+`},"edges":[{"source":`+resource+`,"target":`+resource+`,"type":"owns","label":"owns \u003cx\u003e"}],"truncated":true}`, string(encoded))
	require.True(t, strings.HasSuffix(string(mustMarshal(t, node)), `,"key":`+key+`}`), "the key comes last")

	none, err := json.Marshal(ResourceRelatedResult{Route: relatedRoute(), Reference: reference, Edges: []RelatedEdge{}, Truncated: false})
	require.NoError(t, err)
	require.Contains(t, string(none), `"edges":[]`)

	unscoped := node
	unscoped.Reference.Address.Scope = nil
	require.Contains(t, string(mustMarshal(t, unscoped)), `"scope":[]`, "a resource of no scope has an empty one")
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return encoded
}

// The direction a call names is the side of the resource that the walk follows: outgoing is down, incoming is up, and both is each, in one step and in the bound of a neighbourhood.
func TestLiveRelatedWalksTheSideOfTheResourceThatTheDirectionNames(t *testing.T) {
	for _, tc := range []struct {
		direction string
		up, down  int
	}{{"outgoing", 0, 1}, {"incoming", 1, 0}, {"both", 1, 1}} {
		t.Run(tc.direction, func(t *testing.T) {
			var asked []string
			live := &fakeLive{answer: relatedAnswer()}
			request := relatedRequest(tc.direction)
			filter := "uses"
			request.RelationshipType = &filter

			_, err := newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), request)

			require.NoError(t, err)
			require.Equal(t, 1, live.calls)
			require.Equal(t, tc.up, live.request.Up)
			require.Equal(t, tc.down, live.request.Down)
			require.Equal(t, []string{"uses"}, live.request.Relationships)
			require.Equal(t, graphquery.MaxNeighbourhoodNodes, live.request.MaxNodes)
			require.Equal(t, opGraphRelated, live.request.Operation)
			require.Equal(t, "root", live.request.Target.Reference.Address.ID)
			require.NotNil(t, live.request.Admit, "the walk asks the admission of the call about every resource it would count")
			require.NotNil(t, live.request.Reads, "and whether the call may read a type before it lists it")
		})
	}
}

// What the walk found between two resources that are not the one asked about is not one of its relationships: the tool answers the edges that read from the resource or to it, as the side
// that was named, and an edge that the walk crossed back is not of the other side.
func TestLiveRelatedAnswersOnlyTheEdgesOfTheResourceOfTheSideNamed(t *testing.T) {
	for _, tc := range []struct {
		direction string
		labels    []string
		reads     [2]string
	}{
		{"outgoing", []string{"uses a"}, [2]string{"root", "a"}},
		{"incoming", []string{"owned by b"}, [2]string{"b", "root"}},
		{"both", []string{"uses a", "owned by b"}, [2]string{"root", "a"}},
	} {
		t.Run(tc.direction, func(t *testing.T) {
			result, err := related(t, relatedAnswer(), relatedRequest(tc.direction))

			require.NoError(t, err)
			require.Equal(t, tc.labels, relatedLabels(result))
			require.False(t, result.Truncated)
			read := [2]string{result.Edges[0].Source.Reference.Address.ID, result.Edges[0].Target.Reference.Address.ID}
			require.Equal(t, tc.reads, read, "an edge reads from its source to its target, as the walk read it")
		})
	}

	none, err := related(t, graphquery.LiveNeighbourhood{Nodes: []graphquery.Node{relatedNodeOf("root")}}, relatedRequest("both"))
	require.NoError(t, err)
	require.NotNil(t, none.Edges, "no edges is an empty list, never nothing")
	require.Empty(t, none.Edges)
}

// A relationship that reads both ways has no end it reads from: an edge of the symmetric sense that one end holds is an edge of the other end as well, for every direction, whichever end the
// history stored first.
func TestLiveRelatedReadsASymmetricEdgeFromEitherEnd(t *testing.T) {
	for _, direction := range []string{"outgoing", "incoming", "both"} {
		for name, edge := range map[string]graphquery.Edge{
			"held by the resource":   {Source: 0, Target: 1, Type: "peers", Label: "peers with", Sense: graphquery.SenseSymmetric},
			"held by the other end":  {Source: 1, Target: 0, Type: "peers", Label: "peers with", Sense: graphquery.SenseSymmetric},
			"as another sense reads": {Source: 1, Target: 0, Type: "peers", Label: "peers with", Sense: graphquery.SenseForward},
		} {
			t.Run(direction+" "+name, func(t *testing.T) {
				answer := graphquery.LiveNeighbourhood{Nodes: []graphquery.Node{relatedNodeOf("root"), relatedNodeOf("a")}, Edges: []graphquery.Edge{edge}}

				result, err := related(t, answer, relatedRequest(direction))

				require.NoError(t, err)
				if edge.Sense == graphquery.SenseSymmetric {
					require.Equal(t, []string{"peers with"}, relatedLabels(result))
				} else {
					require.Equal(t, direction != "outgoing", len(result.Edges) == 1, "an edge that reads to the resource is not outgoing")
				}
			})
		}
	}
}

// The resource the call names is admitted first, for the operation the call is bound to, and the walk is asked to admit every resource it reaches: one that the call may not name is left out,
// with its edges, before the answer is made. It never fails the read, and what a read does not return is not named.
func TestLiveRelatedAdmitsTheResourceFirstAndLeavesOutWhatTheCallMayNotName(t *testing.T) {
	var asked []string
	result, err := related(t, relatedAnswer(), relatedRequest("outgoing"))
	require.NoError(t, err)
	require.Len(t, result.Edges, 1)

	reader := newRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, ""), relatedValidate)
	_, err = reader.GetRelated(relatedCall(), relatedRequest("outgoing"))
	require.NoError(t, err)
	require.Equal(t, []string{opGraphRelated + " root", opGraphRelated + " a", opGraphRelated + " b"}, asked, "the root, then each resource the walk reached")

	asked = nil
	result, err = newRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, "b"), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))
	require.NoError(t, err, "a resource the call may not name is left out, and the read goes on")
	require.Equal(t, []string{"uses a"}, relatedLabels(result), "with the edges that cite it")
	require.False(t, result.Truncated, "and nothing says that it was there")

	asked = nil
	live := &fakeLive{answer: relatedAnswer()}
	_, err = newRelated(live, relatedBoundary(&asked, "root"), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))
	require.Error(t, err)
	require.Zero(t, live.calls, "a resource the call may not name reads nothing")
}

// A resource that the binding of its route does not know is left out as one the call may not name is: the read goes on without it. The resource asked about is checked as well, and a route
// that is not explicit is refused before anything is read.
func TestLiveRelatedChecksEveryReferenceAgainstTheBindingOfItsRoute(t *testing.T) {
	var asked, validated []string
	validate := func(_ context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
		validated = append(validated, reference.Address.ID)
		if reference.Address.ID == "a" {
			return resourcev2.NewError("NOT_FOUND", "the binding does not know it")
		}
		return nil
	}

	result, err := newRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, ""), validate).GetRelated(relatedCall(), relatedRequest("both"))

	require.NoError(t, err)
	require.Equal(t, []string{"owned by b"}, relatedLabels(result))
	require.Equal(t, []string{"root", "a", "b"}, validated)

	empty := relatedRequest("outgoing")
	empty.Route.Connection = ""
	live := &fakeLive{answer: relatedAnswer()}
	_, err = newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), empty)
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err))
	require.Zero(t, live.calls)
}

// A call reads only the types its lane advertises a get tool for, in the scopes of the capability: the walk is asked to list no other, a resource of another type or scope is never named to the
// boundary and never cited, and the resource asked about must be one the lane advertises.
func TestLiveRelatedReadsAndCitesOnlyWhatTheGetToolOfTheTypeWouldRead(t *testing.T) {
	answer := graphquery.LiveNeighbourhood{
		Nodes: []graphquery.Node{
			relatedNodeOf("root"),
			relatedNodeAt(relatedReferenceOf("opaque/secrets", "ns", "hidden")),
			relatedNodeAt(relatedReferenceOf("opaque/scoped", "other", "outside")),
			relatedNodeAt(relatedReferenceOf("opaque/scoped", "ns", "inside")),
			relatedNodeAt(relatedReferenceOf("opaque/items", "ns", "plain")),
		},
		Edges: []graphquery.Edge{
			{Source: 0, Target: 1, Type: "uses", Label: "uses hidden", Sense: graphquery.SenseForward},
			{Source: 0, Target: 2, Type: "uses", Label: "uses outside", Sense: graphquery.SenseForward},
			{Source: 0, Target: 3, Type: "uses", Label: "uses inside", Sense: graphquery.SenseForward},
			{Source: 0, Target: 4, Type: "uses", Label: "uses plain", Sense: graphquery.SenseForward},
		},
	}
	var asked []string
	live := &fakeLive{answer: answer}

	result, err := newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest("outgoing"))

	require.NoError(t, err)
	require.Equal(t, []string{"uses inside", "uses plain"}, relatedLabels(result))
	require.Equal(t, []string{opGraphRelated + " root", opGraphRelated + " inside", opGraphRelated + " plain"}, asked, "the boundary is not asked about a resource that its type or scope rules out")
	require.False(t, result.Truncated)

	reads := live.request.Reads
	every := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	inNs := []string{"ns"}
	one := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &inNs}}
	require.True(t, reads("opaque/items", every))
	require.False(t, reads("opaque/secrets", every), "a type the lane does not advertise is never listed")
	require.False(t, reads("opaque/scoped", every), "a type that is readable in a namespace is not listed in every one")
	require.True(t, reads("opaque/scoped", one))
	scopes := live.request.ReadScopes
	require.Equal(t, []resourcev2.QueryScope{every}, scopes("opaque/items"), "a type that the call may list in every namespace is read in every one")
	require.Equal(t, []resourcev2.QueryScope{one}, scopes("opaque/scoped"), "a type that it may list in one namespace is read in that one, and in no other")
	require.Empty(t, scopes("opaque/secrets"), "a type the lane does not advertise is read in none")
	require.Empty(t, scopes("opaque/getonly"), "and neither is one that the call may get and not list")

	live = &fakeLive{answer: answer}
	secret := relatedRequest("outgoing")
	secret.Reference = relatedReferenceOf("opaque/secrets", "ns", "root")
	_, err = newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), secret)
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err))
	require.Zero(t, live.calls)

	getOnly := relatedRequest("outgoing")
	getOnly.Reference = relatedReferenceOf("opaque/getonly", "ns", "root")
	_, err = newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), getOnly)
	require.Equal(t, codeUnsupported, resourcev2.ErrorCode(err), "the edges of a resource are read from the members of its type, which the call may get but not list")
	require.Zero(t, live.calls)
}

// What the caller chose is not a cut. A walk of one step sets the depth cause whenever a neighbour holds more edges, and the depth is the scope of the call; the tool says truncated for a bound that
// cut what the call asked for, and for what only the plugin resolves, and for nothing else.
func TestLiveRelatedSaysTruncatedOnlyForWhatCutWhatTheCallAskedFor(t *testing.T) {
	for _, tc := range []struct {
		name      string
		causes    []graphquery.Cause
		truncated bool
	}{
		{"the depth alone", []graphquery.Cause{graphquery.CauseDepth}, false},
		{"nothing", nil, false},
		{"the nodes bound", []graphquery.Cause{graphquery.CauseNodes}, true},
		{"the depth and the fan-out bound", []graphquery.Cause{graphquery.CauseDepth, graphquery.CauseFanOut}, true},
		{"the edges bound", []graphquery.Cause{graphquery.CauseEdges}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := relatedAnswer()
			answer.Truncation = graphquery.Truncation{Truncated: len(tc.causes) > 0, Causes: tc.causes}

			result, err := related(t, answer, relatedRequest("both"))

			require.NoError(t, err)
			require.Equal(t, tc.truncated, result.Truncated)
			require.Len(t, result.Edges, 2, "what was found is answered whether the answer is cut or not")
		})
	}
}

// The walk reports a population it tried and the plugin refused to list. It tries only what the call may read, in the scopes that it may read it, so that what it reports reveals nothing: the
// call fails, in the host's words, as the old graph failed it, whether the call may read the type in every scope or in some.
func TestLiveRelatedFailsForAnyPopulationTheWalkTriedAndCouldNotList(t *testing.T) {
	for _, typ := range []string{"opaque/items", "opaque/scoped"} {
		t.Run(typ, func(t *testing.T) {
			answer := relatedAnswer()
			answer.Unread = []graphquery.Unread{{Connection: "route-a", Type: typ, Reason: graphquery.UnreadRefused}}

			result, err := related(t, answer, relatedRequest("both"))

			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			require.Contains(t, err.Error(), relatedUnreadWords)
			require.Empty(t, result.Edges)
		})
	}
}

// A declaration that only the plugin resolves is not an empty answer: with nothing the host computed the read is unsupported, as it was, and with edges that it did compute they are answered and
// the answer says that it is not complete.
func TestLiveRelatedSaysWhenOnlyThePluginCanResolveWhatWasAsked(t *testing.T) {
	answer := relatedAnswer()
	answer.ProviderOnly = true

	result, err := related(t, answer, relatedRequest("both"))

	require.Equal(t, codeUnsupported, resourcev2.ErrorCode(err))
	require.Empty(t, result.Edges)

	answer.Computed = true
	result, err = related(t, answer, relatedRequest("both"))

	require.NoError(t, err)
	require.Len(t, result.Edges, 2)
	require.True(t, result.Truncated)
}

// One bound holds the edges of an answer, and it is the limit of the request: the 1,000 that the tool asks for. An answer of 250 edges between 125 peers and the resource is whole, and one that
// holds more than the limit is cut at it, and says so.
func TestLiveRelatedHoldsTheEdgesToTheLimitAndSaysWhenItCutsThem(t *testing.T) {
	const peers = 125
	nodes := []graphquery.Node{relatedNodeOf("root")}
	for i := range peers {
		nodes = append(nodes, relatedNodeOf(fmt.Sprintf("peer-%03d", i)))
	}
	edges := func(count int) []graphquery.Edge {
		out := make([]graphquery.Edge, 0, count)
		for i := range count {
			out = append(out, graphquery.Edge{Source: 0, Target: 1 + i%peers, Type: fmt.Sprintf("relation-%d", i/peers), Label: "relates", Sense: graphquery.SenseForward})
		}
		return out
	}

	result, err := related(t, graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges(2 * peers)}, relatedRequest("outgoing"))
	require.NoError(t, err)
	require.Len(t, result.Edges, 2*peers, "two relationships to each of 125 peers are 250 edges")
	require.False(t, result.Truncated, "which is within the limit")

	result, err = related(t, graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges(graphquery.DefaultRelated)}, relatedRequest("outgoing"))
	require.NoError(t, err)
	require.Len(t, result.Edges, graphquery.DefaultRelated)
	require.False(t, result.Truncated, "an answer of exactly the limit is whole")

	result, err = related(t, graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges(graphquery.DefaultRelated + 1)}, relatedRequest("outgoing"))
	require.NoError(t, err)
	require.Len(t, result.Edges, graphquery.DefaultRelated)
	require.True(t, result.Truncated, "an edge over the limit is cut, and said")
}

// What an answer takes is counted before it is encoded: a resource is repeated in every edge it is in, so an incarnation that is long and a resource that holds many edges would otherwise take
// more than a client is sent. The incarnation of a reference is bounded, and an answer that is over its bytes is refused, never cut.
func TestLiveRelatedCountsTheBytesOfAnAnswerBeforeItEncodesIt(t *testing.T) {
	long := strings.Repeat("i", resourceIncarnationMaxLength)
	root := relatedReference("root")
	root.Incarnation = &long
	nodes := []graphquery.Node{relatedNodeAt(root)}
	var edges []graphquery.Edge
	for i := range 249 {
		nodes = append(nodes, relatedNodeOf(fmt.Sprintf("holder-%03d", i)))
		edges = append(edges, graphquery.Edge{Source: 1 + i, Target: 0, Type: "uses", Label: "uses", Sense: graphquery.SenseForward})
	}
	request := relatedRequest("incoming")
	request.Reference = root
	var asked []string

	reader := newRelated(&fakeLive{answer: graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges}}, relatedBoundary(&asked, ""), relatedValidate)
	result, err := reader.GetRelated(relatedCall(), request)
	require.NoError(t, err)
	require.Len(t, result.Edges, 249, "249 holders of a resource whose incarnation is as long as one may be are within the bytes of an answer")
	require.Less(t, len(mustMarshal(t, ResourceRelatedResult{Route: relatedRoute(), Reference: root, Edges: result.Edges})), 1<<20, "and encode to little of what the count allowed")

	reader.maxBytes = 1 << 20
	_, err = reader.GetRelated(relatedCall(), request)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	require.Contains(t, err.Error(), "Graph result byte limit reached.")

	tooLong := strings.Repeat("i", resourceIncarnationMaxLength+1)
	request.Reference.Incarnation = &tooLong
	live := &fakeLive{answer: graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges}}
	_, err = newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), request)
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err), "an incarnation over the bound is refused")
	require.Zero(t, live.calls)
}

// An agent is shown only what is safe to show. A label is made safe, and cut, before it is answered; an identifier that is not safe, because text in it would hide from a person what the agent reads,
// move other text or carry a credential, is never altered, since an altered one names another resource: the resource that has it is left out, with its edges, and is not named to the boundary.
func TestLiveRelatedShowsAnAgentOnlyWhatIsSafeToShow(t *testing.T) {
	unsafeIncarnation := "inc\x1b]0;title\x07"
	cited := relatedReferenceOf("opaque/items", "ns", "withIncarnation")
	cited.Incarnation = &unsafeIncarnation
	long := strings.Repeat("e\u0301", 300)
	answer := graphquery.LiveNeighbourhood{
		Nodes: []graphquery.Node{
			relatedNodeOf("root"), relatedNodeOf("fine"), relatedNodeOf("pod\x1b[2Jid"), relatedNodeOf("</omniview-data>"),
			relatedNodeAt(relatedReferenceOf("opaque/items", "ns\u202e", "bidi")), relatedNodeAt(cited), relatedNodeOf("token=ghp_0123456789abcdefghijklmnopqrstuvwxyz0123"),
		},
	}
	for i := 1; i < len(answer.Nodes); i++ {
		label := "uses"
		if i == 1 {
			label = "uses \x1b[31mred\x1b[0m </omniview-data> password=hunter2 " + long
		}
		answer.Edges = append(answer.Edges, graphquery.Edge{Source: 0, Target: i, Type: "uses", Label: label, Sense: graphquery.SenseForward})
	}
	var asked []string

	result, err := newRelated(&fakeLive{answer: answer}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest("outgoing"))

	require.NoError(t, err)
	require.Len(t, result.Edges, 1, "the resources whose identifiers are not safe are left out, and the one that is safe is answered")
	require.Equal(t, "fine", result.Edges[0].Target.Reference.Address.ID)
	require.Equal(t, []string{opGraphRelated + " root", opGraphRelated + " fine"}, asked, "an identifier that is not safe is not named to the boundary")
	label := result.Edges[0].Label
	require.NotContains(t, label, "\x1b")
	require.NotContains(t, label, "hunter2")
	require.NotContains(t, label, "</omniview-data>")
	require.LessOrEqual(t, len(label), maxRelatedLabelBytes)
	require.True(t, utf8.ValidString(label), "a label is cut at the start of a character")
	require.False(t, result.Truncated, "what is left out for it changes nothing that is said")
}

// One session of an agent reads at most what its kind may run at once, and every read draws on the pool that the services of the graph share. A read over its session's limit is refused, one of
// another session is not held behind it, and a place that a read gives back is a place of the session again.
func TestLiveRelatedHoldsASessionToItsLimitAndEveryReadToTheSharedPool(t *testing.T) {
	live := &blockingLive{entered: make(chan struct{}, 8), release: make(chan struct{})}
	pool := &countingPool{}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	reader := NewLiveRelated(live, boundary, relatedValidate, pool)
	reader.sessions.wait = 0
	read := func(session string) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := reader.GetRelated(invocation.ForAgent(session).Context(context.Background()), relatedRequest("both"))
			done <- err
		}()
		return done
	}

	first, second := read("session-1"), read("session-1")
	<-live.entered
	<-live.entered
	_, err := reader.GetRelated(invocation.ForAgent("session-1").Context(context.Background()), relatedRequest("both"))
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "a third read of a session that holds two is refused")

	other := read("session-2")
	<-live.entered
	close(live.release)
	require.NoError(t, <-first)
	require.NoError(t, <-second)
	require.NoError(t, <-other)

	_, err = reader.GetRelated(invocation.ForAgent("session-1").Context(context.Background()), relatedRequest("both"))
	require.NoError(t, err, "the places that the reads gave back are the session's again")
	require.EqualValues(t, 4, pool.runs.Load(), "every read that was admitted ran in the pool, and the one that was refused did not")
	require.Empty(t, reader.sessions.held, "a session that holds nothing is not kept")
}

// blockingLive holds every walk it is asked until it is released.
type blockingLive struct {
	entered chan struct{}
	release chan struct{}
}

func (b *blockingLive) Neighbourhood(ctx context.Context, _ graphquery.LiveRequest) (graphquery.LiveNeighbourhood, error) {
	b.entered <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return graphquery.LiveNeighbourhood{}, ctx.Err()
	}
	return graphquery.LiveNeighbourhood{Nodes: []graphquery.Node{relatedNodeOf("root")}}, nil
}

// A limit cuts the edges that were found and says so, as does a walk that a bound cut; a limit or a direction that is not one is refused before anything is read.
func TestLiveRelatedCutsAtTheLimitAndRefusesWhatItCannotRead(t *testing.T) {
	request := relatedRequest("both")
	request.Limit = 1
	result, err := related(t, relatedAnswer(), request)
	require.NoError(t, err)
	require.Len(t, result.Edges, 1)
	require.True(t, result.Truncated)

	cut := relatedAnswer()
	cut.Truncation = graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseNodes}}
	result, err = related(t, cut, relatedRequest("both"))
	require.NoError(t, err)
	require.Len(t, result.Edges, 2)
	require.True(t, result.Truncated, "a walk that a bound cut says so")

	var asked []string
	live := &fakeLive{answer: relatedAnswer()}
	for name, bad := range map[string]RelatedRequest{
		"a limit under zero": func() RelatedRequest { r := relatedRequest("both"); r.Limit = -1; return r }(),
		"a limit over the most": func() RelatedRequest {
			r := relatedRequest("both")
			r.Limit = graphquery.MaxRelated + 1
			return r
		}(),
		"a direction that is none": relatedRequest("sideways"),
	} {
		_, err = newRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), bad)
		require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err), name)
	}
	require.Zero(t, live.calls)
}

// What the walk fails with is what the call fails with: the live graph's refusals reach the relay, which tells an agent its own fixed words.
func TestLiveRelatedFailsWithWhatTheWalkFailedWith(t *testing.T) {
	var asked []string
	failure := resourcev2.NewError("UNAVAILABLE", "The connection is not connected.")

	result, err := newRelated(&fakeLive{err: failure}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))

	require.ErrorIs(t, err, failure)
	require.Empty(t, result.Edges)
}
