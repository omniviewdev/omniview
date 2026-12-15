package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	observed := []ingestReached{
		{typ: "nodes", environment: "env-2", units: []string{""}},
		{typ: "pods", environment: "env-1", units: []string{""}},
	}
	about := func(typ string) graphquery.Target {
		target := reachPod(reachFull, "x-1")
		target.Reference.Address.Type = typ
		return target
	}

	environment, found := reachEnvironment(observed, about("pods"))
	assert.True(t, found)
	assert.Equal(t, graphhistory.Environment("env-1"), environment, "a read about a pod is in the environment of the pods")
	environment, found = reachEnvironment(observed, about("nodes"))
	assert.True(t, found)
	assert.Equal(t, graphhistory.Environment("env-2"), environment, "and one about a node in the environment of the nodes")
	_, found = reachEnvironment(observed, about("secrets"))
	assert.False(t, found, "and a read about a kind that is not observed has none")
	environment, found = reachEnvironment(observed, reachTarget(reachFull))
	assert.True(t, found)
	assert.Equal(t, graphhistory.Environment("env-2"), environment, "a read about no resource is in the environment of the first kind observed")
}
