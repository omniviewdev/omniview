package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A secret that pods mount is linked by no key: the edge is one the provider declared.
func TestWhoUsesTheTargetIsReadFromEveryLinkOfUse(t *testing.T) {
	answer := neighbourhoodWith(
		linkedNode{"acme", "east", "pods", "web-1"}, linkedNode{"acme", "east", "pods", "web-2"}, linkedNode{"acme", "east", "claims", "used-by-the-target"},
		linkedNode{"acme", "east", "sets", "owner"},
	)
	answer.Edges = []graphquery.Edge{
		{Source: 1, Target: 0, Type: "uses", Sense: graphquery.SenseForward},
		{Source: 2, Target: 0, Type: "uses", Sense: graphquery.SenseForward, Via: &graphquery.Via{Kind: "k"}},
		{Source: 0, Target: 3, Type: "uses", Sense: graphquery.SenseForward},
		{Source: 4, Target: 0, Type: "owns", Sense: graphquery.SenseForward},
		{Source: 1, Target: 0, Type: "uses", Sense: graphquery.SenseForward},
	}

	users := usersOf(&answer)

	assert.Equal(t, []actions.User{
		{Plugin: "acme", Type: "pods", Connection: "east", Name: "web-1"}, {Plugin: "acme", Type: "pods", Connection: "east", Name: "web-2"},
	}, users.Read)
	assert.False(t, users.More)
}

func TestAUserOutOfReachOrAnAnswerThatIsNotWholeLeavesRoomForMore(t *testing.T) {
	hidden := neighbourhoodWith(linkedNode{"other", "west", "pods", "private-name"})
	hidden.Nodes[1].Stub = &graphquery.Stub{Plugin: "other", Type: "pods"}
	hidden.Edges = []graphquery.Edge{{Source: 0, Target: 1, Type: "uses"}}
	assert.Equal(t, actions.Users{Read: nil, More: true}, usersOf(&hidden))

	partial := neighbourhoodWith()
	partial.Coverage.Partial = true
	assert.True(t, usersOf(&partial).More)
}

func TestAPodThatUsesAnotherIsReadAsItsUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		synctest.Wait()
		reader := rig.hostReader(host)
		target := rig.podTarget("quiet")

		_, users := linkReader(rig, &host).LinkedResources(reader.ctx, target.PluginID, target.Route, *target.Reference)

		require.Len(t, users.Read, 1, "%+v", users)
		assert.Equal(t, actions.User{Plugin: "p1", Type: "pods", Connection: "busy", Name: "pod-busy"}, users.Read[0])
	})
}

func TestUsersOfOneNameInTwoScopesAreReadAsTwo(t *testing.T) {
	answer := neighbourhoodWith(linkedNode{"acme", "east", "pods", "postgres-0"}, linkedNode{"acme", "east", "pods", "postgres-0"})
	for i, namespace := range []string{"shop", "test"} {
		reference := *answer.Nodes[i+1].Resource.Reference
		reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
		answer.Nodes[i+1].Resource.Reference = &reference
	}
	answer.Edges = []graphquery.Edge{{Source: 1, Target: 0, Type: "uses"}, {Source: 2, Target: 0, Type: "uses"}}

	users := usersOf(&answer)

	require.Len(t, users.Read, 2)
	assert.NotEqual(t, users.Read[0], users.Read[1])
}

func TestALinkReadThatIsRefusedLeavesRoomForMore(t *testing.T) {
	_, users := NewGraphDependents(nil, nil, nil).LinkedResources(t.Context(), "p1", resourcev2.AccessRoute{}, resourcev2.ResourceReference{})

	assert.True(t, users.More)
}
