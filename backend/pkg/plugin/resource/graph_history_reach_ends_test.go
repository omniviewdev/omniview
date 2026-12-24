package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a connection reads ends when the connection ends, and a connection that has kinds in more than one environment reads each
// kind in the environment of that kind.

func TestGraphHistoryAConnectionThatWasObservingReadsNothingOnceItIsStoppedOrCancelled(t *testing.T) {
	for name, end := range map[string]func(*reachRig){
		"stopped":   func(rig *reachRig) { rig.ingest.connectionStopped("p1", reachFull) },
		"cancelled": func(rig *reachRig) { rig.ingest.connection("p1", reachFull).cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			rig := newReachRig(t, resourcev2.QueryScope{})
			rig.recordFull(t)
			rig.observes(t, reachFull, "pods")
			ctx := context.Background()
			_, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
			require.NoError(t, err, "the pods are read while the connection observes them")
			asked := rig.history.readCount()

			end(rig)

			assert.False(t, rig.reaches(reachFull, "pods"), "a connection that ended observes nothing")
			_, err = rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
			require.Error(t, err)
			assert.Contains(t, []string{"UNAVAILABLE", "NOT_FOUND"}, codeOf(t, err))
			_, err = rig.service.History(ctx, graphquery.HistoryRequest{Target: reachPod(reachFull, "pod-1")})
			require.Error(t, err)
			assert.Equal(t, asked, rig.history.readCount(), "and none of it reaches the history")
		})
	}
}

func TestGraphHistoryTheEnvironmentOfAReadIsTheOneOfTheKindItIsAbout(t *testing.T) {
	scopes := []string{""}
	sources := accesstest.NewSources(accesstest.Connection{
		Key: access.Key{Plugin: "p1", Connection: reachFull}, Provider: "p1", Unobserved: nil,
		Observed: []access.Observed{
			{Type: "nodes", Authority: "authority:" + reachFull, Environment: "env-2", Scopes: scopes},
			{Type: "pods", Authority: "authority:" + reachFull, Environment: "env-1", Scopes: scopes},
		},
	})
	reach, err := access.New(sources).Reach(testInvocationContext(), ingestWindow(), ingestNamed(reachFull))
	require.NoError(t, err)
	about := func(typ string) resourcev2.ResourceReference {
		reference := *reachPod(reachFull, "x-1").Reference
		reference.Address.Type = typ
		return reference
	}
	route := resourcev2.AccessRoute{Connection: reachFull}

	ref, why := reach.Ref("p1", route, about("pods"))
	assert.Equal(t, access.Reads, why)
	assert.Equal(t, graphhistory.Environment("env-1"), ref.Environment, "a read about a pod is in the environment of the pods")
	ref, why = reach.Ref("p1", route, about("nodes"))
	assert.Equal(t, access.Reads, why)
	assert.Equal(t, graphhistory.Environment("env-2"), ref.Environment, "and one about a node in the environment of the nodes")
	_, why = reach.Ref("p1", route, about("secrets"))
	assert.Equal(t, access.NeverRecorded, why, "and a read about a kind that is not observed has none")
	assert.ElementsMatch(t, []graphhistory.Population{{Environment: "env-2", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}, reach.Allow(),
		"a read about the connection alone reads the kinds it observes in each of their environments")
}
