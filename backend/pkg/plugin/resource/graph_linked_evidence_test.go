package resource

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type linkedNode struct {
	plugin, connection, typ, id string
}

// neighbourhoodWith is an answer whose first node is the target, a widget of acme, with a key link from it to each of the others.
func neighbourhoodWith(others ...linkedNode) graphquery.Neighbourhood {
	node := func(of linkedNode) graphquery.Node {
		return graphquery.Node{Resource: graphquery.Resource{PluginID: of.plugin, Subject: resourcev2.Subject{
			Route:     resourcev2.AccessRoute{Connection: of.connection},
			Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: of.plugin, Authority: "a", Type: of.typ, ID: of.id}},
		}}}
	}
	answer := graphquery.Neighbourhood{Nodes: []graphquery.Node{node(linkedNode{"acme", "east", "widgets", "target"})}}
	for i, other := range others {
		answer.Nodes = append(answer.Nodes, node(other))
		answer.Edges = append(answer.Edges, graphquery.Edge{Source: 0, Target: i + 1, Type: "mounts", Sense: graphquery.SenseForward, Via: &graphquery.Via{Kind: "k", Value: "secret-value", Rule: "r", Strength: "strong"}})
	}
	return answer
}

func listed(evidence *access.LinkedEvidence) []string {
	var out []string
	for _, item := range evidence.Items {
		out = append(out, item.Direction+" "+item.Plugin+"/"+item.Type+"/"+item.Name)
	}
	return out
}

func TestTheQuestionListsTheKeyLinksOfTheTarget(t *testing.T) {
	answer := neighbourhoodWith(
		linkedNode{"acme", "east", "gadgets", "b"}, linkedNode{"other", "west", "claims", "a"}, linkedNode{"acme", "east", "gadgets", "a"},
	)
	// The one to the first of them is held by the other end, and two of one identity are one thing.
	answer.Edges[0].Source, answer.Edges[0].Target = answer.Edges[0].Target, 0
	answer.Edges[1].Sense = graphquery.SenseSymmetric
	// A declared edge and an edge between two others are no evidence.
	answer.Nodes = append(answer.Nodes, neighbourhoodWith(linkedNode{"acme", "east", "pods", "declared"}).Nodes[1])
	answer.Edges = append(answer.Edges, graphquery.Edge{Source: 0, Target: 4, Type: "owns"}, graphquery.Edge{Source: 1, Target: 4, Type: "mounts", Via: &graphquery.Via{Kind: "k"}})

	evidence := linkedOf("acme", &answer)

	require.NotNil(t, evidence)
	assert.Equal(t, []string{"same other/claims/a", "to acme/gadgets/a", "from acme/gadgets/b"}, listed(evidence), "another plugin's first, then by type and name")
	assert.Equal(t, access.LinkedResource{Direction: "same", Relationship: "mounts", Plugin: "other", Type: "claims", Connection: "west", Name: "a", Hidden: false}, evidence.Items[0])
	assert.False(t, evidence.Partial)
	assert.NotContains(t, fmt.Sprintf("%+v", *evidence), "secret-value")
}

func TestTheQuestionListsEightLinksAndCountsTheRest(t *testing.T) {
	others := make([]linkedNode, 9)
	for i := range others {
		others[i] = linkedNode{"other", "west", "claims", fmt.Sprintf("claim-%d", i)}
	}
	answer := neighbourhoodWith(others...)

	evidence := linkedOf("acme", &answer)

	require.Len(t, evidence.Items, access.MaxLinkedEvidence)
	assert.Equal(t, 1, evidence.Omitted)
	assert.True(t, evidence.Consistent())
}

func TestAHiddenFarEndSaysItsPluginAndTypeAndNothingElse(t *testing.T) {
	answer := neighbourhoodWith(linkedNode{"other", "west", "claims", "private-name"})
	answer.Nodes[1].Stub = &graphquery.Stub{Plugin: "other", Type: "claims"}

	evidence := linkedOf("acme", &answer)

	require.Len(t, evidence.Items, 1)
	assert.Equal(t, access.LinkedResource{Direction: "", Relationship: "mounts", Plugin: "other", Type: "claims", Connection: "", Name: "", Hidden: true}, evidence.Items[0])
	// The walk tells the hidden resources of one type and rule as one: how many there are is not known.
	assert.True(t, evidence.Partial)
}

func TestOneResourceIsListedOnce(t *testing.T) {
	answer := neighbourhoodWith(linkedNode{"other", "west", "claims", "a"})
	again := answer.Edges[0]
	again.Source, again.Target, again.Type = again.Target, again.Source, "uses"
	answer.Edges = append(answer.Edges, again)

	evidence := linkedOf("acme", &answer)

	assert.Equal(t, []string{"to other/claims/a"}, listed(evidence))
	assert.Zero(t, evidence.Omitted)
}

func TestAnAnswerThatIsNotWholeIsPartial(t *testing.T) {
	complete := neighbourhoodWith()
	assert.Nil(t, linkedOf("acme", &complete), "read whole and nothing linked: no member")

	// The walk is one hop: what lies beyond its neighbours is not of this question.
	deeper := neighbourhoodWith()
	deeper.Truncation = graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseDepth}}
	assert.Nil(t, linkedOf("acme", &deeper))

	for name, change := range map[string]func(*graphquery.Neighbourhood){
		"cut by the nodes": func(n *graphquery.Neighbourhood) {
			n.Truncation = graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseDepth, graphquery.CauseNodes}}
		},
		"a connection skipped": func(n *graphquery.Neighbourhood) {
			n.Coverage.Skipped = []graphquery.Skipped{{Plugin: "acme", Connection: "far", Reason: graphquery.SkipNotObserved}}
		},
		"a type still being listed": func(n *graphquery.Neighbourhood) {
			n.Coverage.Indexing = []graphquery.Indexing{{Plugin: "acme", Connection: "east", Type: "gadgets", State: graphquery.IndexListing}}
		},
		"a polled type that was listed long ago": func(n *graphquery.Neighbourhood) {
			n.Coverage.Indexing = []graphquery.Indexing{{Plugin: "acme", Connection: "east", Type: "gadgets", State: graphquery.IndexIndexed, Polled: true, Stale: true}}
		},
		"more types than are listed": func(n *graphquery.Neighbourhood) { n.Coverage.IndexingTotal = 40 },
		"a population not observed":  func(n *graphquery.Neighbourhood) { n.Coverage.Partial = true },
		"a type that is cold": func(n *graphquery.Neighbourhood) {
			n.Coverage.Indexing = []graphquery.Indexing{{Plugin: "acme", Connection: "east", Type: "gadgets", State: graphquery.IndexCold}}
		},
	} {
		answer := neighbourhoodWith()
		change(&answer)
		evidence := linkedOf("acme", &answer)
		require.NotNil(t, evidence, name)
		assert.True(t, evidence.Partial, name)
	}

	polled := neighbourhoodWith()
	polled.Coverage.Indexing = []graphquery.Indexing{{Plugin: "acme", Connection: "east", Type: "gadgets", State: graphquery.IndexIndexed, Polled: true}}
	assert.Nil(t, linkedOf("acme", &polled), "a polled type that was listed is known")
}

// linkReader is the counter over the rig's hub, as the host wires it.
func linkReader(rig *graphArmRig, host *hostWindowRealm) *GraphDependents {
	boundary := invocation.NewBoundary(armAuthority{rig})
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	admission := NewGraphHistoryAdmission(valid, graphTestRealm{host: host}, boundary, rig.settings, rig.ingest, logging.NewNop())
	return NewGraphDependents(boundary, rig.hub, NewGraphReadPool(admission))
}

func linkedToBusyPod(t *testing.T, refuseFar bool) *access.LinkedEvidence {
	t.Helper()
	host := newHostWindowRealm()
	rig := newGraphArmRigOver(t, &host)
	rig.linkPods()
	synctest.Wait()
	reader := rig.hostReader(host)
	target := rig.podTarget("busy")
	if refuseFar {
		rig.refuseConnectionTo(reader.owner, "quiet")
	}
	return linkReader(rig, &host).LinkedResources(reader.ctx, target.PluginID, target.Route, *target.Reference)
}

func TestAResourceThatAKeyLinksIsNamedOfTheTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		evidence := linkedToBusyPod(t, false)

		require.NotNil(t, evidence)
		require.Len(t, evidence.Items, 1, "%+v", *evidence)
		assert.Equal(t, access.LinkedResource{Direction: "to", Relationship: "uses", Plugin: "p1", Type: "pods", Connection: "quiet", Name: "pod-quiet", Hidden: false}, evidence.Items[0])
		assert.True(t, evidence.Consistent())
	})
}

func TestAFarEndOutOfReachIsHidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		evidence := linkedToBusyPod(t, true)

		require.NotNil(t, evidence)
		require.Len(t, evidence.Items, 1, "%+v", *evidence)
		assert.True(t, evidence.Items[0].Hidden)
		assert.Empty(t, evidence.Items[0].Direction, "the walk gives a hidden end no direction, and the question states none")
		assert.Equal(t, "uses", evidence.Items[0].Relationship)
		assert.True(t, evidence.Partial)
		assert.Equal(t, "pods", evidence.Items[0].Type)
		assert.Empty(t, evidence.Items[0].Name+evidence.Items[0].Connection)
	})
}

func TestAWeakLinkIsNoEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGadgetRig(t, link.Weak, false)
		rig.openLink()
		synctest.Wait()
		reader := rig.hostReader(rig.host)
		target := rig.podTarget("busy")
		admitted, err := invocation.NewBoundary(armAuthority{rig.graphArmRig}).Admit(reader.ctx, graphquery.OperationNeighbourhood, referenceTarget(target.PluginID, target.Route, *target.Reference))
		require.NoError(t, err)
		all, err := rig.hub.Neighbourhood(admitted, principalOf(admitted), graphquery.NeighbourhoodRequest{Target: target, Up: 1, Down: 1, Links: graphquery.LinksAll})
		require.NoError(t, err)
		require.True(t, slices.ContainsFunc(all.Edges, func(edge graphquery.Edge) bool { return edge.Via != nil }), "the control: the weak link is there for a read that asks for it")

		evidence := linkReader(rig.graphArmRig, &rig.host).LinkedResources(reader.ctx, target.PluginID, target.Route, *target.Reference)

		if evidence != nil {
			assert.Empty(t, evidence.Items)
			assert.Empty(t, evidence.Reason)
		}
	})
}

// One hop up as well as down: the resource that refers to the target is named of it.
func TestTheResourceThatRefersToTheTargetIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		synctest.Wait()
		reader := rig.hostReader(host)
		target := rig.podTarget("quiet")

		evidence := linkReader(rig, &host).LinkedResources(reader.ctx, target.PluginID, target.Route, *target.Reference)

		require.NotNil(t, evidence)
		assert.Equal(t, []string{"from p1/pods/pod-busy"}, listed(evidence))
	})
}

// The question is a person's own read, so a polled type that is stale is listed again, as for the page of the target.
func TestTheQuestionReadsAsThePersonWhoIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGadgetRig(t, link.Strong, true)
		rig.openLink()
		synctest.Wait()
		reader := rig.hostReader(rig.host)
		target := rig.podTarget("busy")

		linkReader(rig.graphArmRig, &rig.host).LinkedResources(reader.ctx, target.PluginID, target.Route, *target.Reference)
		synctest.Wait()

		assert.NotEmpty(t, rig.source.relist, "the gadgets were not asked to be listed again")
	})
}

func TestARefusedLinkReadIsNotChecked(t *testing.T) {
	deny := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
		return resourcev2.NewError("FORBIDDEN", "No.")
	}))
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "native::Pod", ID: "pod-1"}, Incarnation: new("uid-1")}
	route := resourcev2.AccessRoute{Connection: "conn-1"}
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())

	refused := NewGraphDependents(deny, &graphquery.Hub{}, &GraphReadPool{}).LinkedResources(ctx, "p1", route, reference)
	noGraph := NewGraphDependents(allow, nil, nil).LinkedResources(ctx, "p1", route, reference)

	require.NotNil(t, refused)
	assert.Equal(t, access.LinksNotChecked(), *refused)
	assert.Equal(t, refused, noGraph)
}

// A question lists eight linked resources. Another one past them must still make the next reading differ.
func TestTheQuestionKnowsTheLinksItDoesNotList(t *testing.T) {
	read := func(last string) *access.LinkedEvidence {
		others := make([]linkedNode, access.MaxLinkedEvidence+1)
		for i, name := range append(numbered("claim-", access.MaxLinkedEvidence), last) {
			others[i] = linkedNode{"other", "west", "claims", name}
		}
		answer := neighbourhoodWith(others...)
		return linkedOf("acme", &answer)
	}

	require.Equal(t, read("zz-first").Items, read("zz-second").Items)
	require.NotEqual(t, read("zz-first"), read("zz-second"))
}
