package resource

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A session can say, after it listed a type, that it now lists only part of it: that is how a plugin reports a credential that
// lost access to some of what it listed. The generation of the session does not change, and nothing is listed again, so what the
// connection reads of the type must end when the session says it.

func TestGraphHistoryAConnectionStopsReadingATypeWhenItsSessionSaysItNowListsOnlyPartOfIt(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	_, pods := rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	ctx := context.Background()
	_, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	require.NoError(t, err, "the pods are read while the listing is whole")

	observation := ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), map[string]string{"app": "web"})
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
		Changes:  []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observation, Reference: nil, SourceRevision: nil}},
		Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationPartial, Consistency: resourcev2.ConsistencyBestEffort, Limitations: nil},
	}})

	require.Eventually(t, func() bool { return !rig.reaches(reachFull, "pods") }, 10*time.Second, time.Millisecond, "the connection reads none of a type its session lists only in part")
	_, err = rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	assert.Equal(t, "NOT_FOUND", codeOf(t, err))
	assert.True(t, rig.reaches(reachFull, "nodes"), "and the types its session said nothing of are still read")
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(rig.ingest.recording("p1", reachFull).Types, func(recorded GraphHistoryRecordedType) bool {
			return recorded.Type == "pods" && recorded.State == GraphHistoryTypeIncomplete
		})
	}, 10*time.Second, time.Millisecond, "and the host says it follows the type and cannot read it, not that it records it")
}
