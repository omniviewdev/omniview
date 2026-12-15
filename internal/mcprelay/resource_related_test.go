package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fakeLive answers a walk with what it was given, and keeps what it was asked.
type fakeLive struct {
	answer  graphquery.LiveNeighbourhood
	err     error
	calls   int
	request graphquery.LiveRequest
}

func (f *fakeLive) Neighbourhood(_ context.Context, request graphquery.LiveRequest) (graphquery.LiveNeighbourhood, error) {
	f.calls++
	f.request = request
	return f.answer, f.err
}

func relatedRoute() resourcev2.AccessRoute { return resourcev2.AccessRoute{Connection: "route-a"} }

func relatedReference(id string) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: "fixture", Authority: "auth", Type: "opaque/items", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns"}}, ID: id},
	}
}

func relatedNodeOf(id string) graphquery.Node {
	reference := relatedReference(id)
	return graphquery.Node{Resource: graphquery.Resource{PluginID: "fixture", Subject: resourcev2.Subject{Route: relatedRoute(), Reference: &reference}}}
}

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
	return RelatedRequest{PluginID: "fixture", Reference: relatedReference("root"), Route: relatedRoute(), Direction: direction, RelationshipType: nil, Limit: graphquery.DefaultRelated}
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

			_, err := NewLiveRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), request)

			require.NoError(t, err)
			require.Equal(t, 1, live.calls)
			require.Equal(t, tc.up, live.request.Up)
			require.Equal(t, tc.down, live.request.Down)
			require.Equal(t, []string{"uses"}, live.request.Relationships)
			require.Equal(t, graphquery.MaxNeighbourhoodNodes, live.request.MaxNodes)
			require.Equal(t, opGraphRelated, live.request.Operation)
			require.Equal(t, "root", live.request.Target.Reference.Address.ID)
		})
	}
}

// What the walk found between two resources that are not the one asked about is not one of its relationships: the tool answers the edges that read from the resource or to it, as the side
// that was named, and an edge that the walk crossed back is not of the other side.
func TestLiveRelatedAnswersOnlyTheEdgesOfTheResourceOfTheSideNamed(t *testing.T) {
	labels := func(result RelatedResult) []string {
		out := make([]string, 0, len(result.Edges))
		for _, edge := range result.Edges {
			out = append(out, edge.Label)
		}
		return out
	}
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
			var asked []string
			result, err := NewLiveRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest(tc.direction))

			require.NoError(t, err)
			require.Equal(t, tc.labels, labels(result))
			require.False(t, result.Truncated)
			read := [2]string{result.Edges[0].Source.Reference.Address.ID, result.Edges[0].Target.Reference.Address.ID}
			require.Equal(t, tc.reads, read, "an edge reads from its source to its target, as the walk read it")
		})
	}

	var asked []string
	none, err := NewLiveRelated(&fakeLive{answer: graphquery.LiveNeighbourhood{Nodes: []graphquery.Node{relatedNodeOf("root")}}}, relatedBoundary(&asked, ""), relatedValidate).
		GetRelated(relatedCall(), relatedRequest("both"))
	require.NoError(t, err)
	require.NotNil(t, none.Edges, "no edges is an empty list, never nothing")
	require.Empty(t, none.Edges)
}

// The resource the call names is admitted first, for the operation the call is bound to, and every resource the answer cites is admitted again for it before the answer is returned: one
// the call may not name fails the whole read, and what a read does not return is never admitted for.
func TestLiveRelatedAdmitsTheResourceFirstAndEveryResourceItCites(t *testing.T) {
	var asked []string
	result, err := NewLiveRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest("outgoing"))

	require.NoError(t, err)
	require.Len(t, result.Edges, 1)
	require.Equal(t, []string{opGraphRelated + " root", opGraphRelated + " a"}, asked, "the root, then the one resource the answer cites")

	asked = nil
	result, err = NewLiveRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, "b"), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))

	require.Error(t, err)
	require.Empty(t, result.Edges, "a read that cites a resource the call may not name returns none of what it found")

	asked = nil
	live := &fakeLive{answer: relatedAnswer()}
	_, err = NewLiveRelated(live, relatedBoundary(&asked, "root"), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))

	require.Error(t, err)
	require.Zero(t, live.calls, "a resource the call may not name reads nothing")
}

// A reference is checked against the binding of its route as well, for the resource asked about and for each one the answer cites.
func TestLiveRelatedChecksEveryReferenceAgainstTheBindingOfItsRoute(t *testing.T) {
	var asked, validated []string
	validate := func(_ context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
		validated = append(validated, reference.Address.ID)
		if reference.Address.ID == "a" {
			return resourcev2.NewError("NOT_FOUND", "the binding does not know it")
		}
		return nil
	}

	_, err := NewLiveRelated(&fakeLive{answer: relatedAnswer()}, relatedBoundary(&asked, ""), validate).GetRelated(relatedCall(), relatedRequest("outgoing"))

	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	require.Equal(t, []string{"root", "a"}, validated)

	empty := relatedRequest("outgoing")
	empty.Route.Connection = ""
	live := &fakeLive{answer: relatedAnswer()}
	_, err = NewLiveRelated(live, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), empty)
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err))
	require.Zero(t, live.calls)
}

// A limit cuts the edges that were found and says so, as does a walk that a bound cut; a limit or a direction that is not one is refused before anything is read.
func TestLiveRelatedCutsAtTheLimitAndRefusesWhatItCannotRead(t *testing.T) {
	var asked []string
	boundary := relatedBoundary(&asked, "")

	request := relatedRequest("both")
	request.Limit = 1
	result, err := NewLiveRelated(&fakeLive{answer: relatedAnswer()}, boundary, relatedValidate).GetRelated(relatedCall(), request)
	require.NoError(t, err)
	require.Len(t, result.Edges, 1)
	require.True(t, result.Truncated)

	cut := relatedAnswer()
	cut.Truncation = graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseNodes}}
	result, err = NewLiveRelated(&fakeLive{answer: cut}, boundary, relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))
	require.NoError(t, err)
	require.Len(t, result.Edges, 2)
	require.True(t, result.Truncated, "a walk that a bound cut says so")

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
		_, err = NewLiveRelated(live, boundary, relatedValidate).GetRelated(relatedCall(), bad)
		require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err), name)
	}
	require.Zero(t, live.calls)
}

// What the walk fails with is what the call fails with: the live graph's refusals reach the relay, which tells an agent its own fixed words.
func TestLiveRelatedFailsWithWhatTheWalkFailedWith(t *testing.T) {
	var asked []string
	failure := resourcev2.NewError("UNAVAILABLE", "The connection is not connected.")

	result, err := NewLiveRelated(&fakeLive{err: failure}, relatedBoundary(&asked, ""), relatedValidate).GetRelated(relatedCall(), relatedRequest("both"))

	require.ErrorIs(t, err, failure)
	require.Empty(t, result.Edges)
}
