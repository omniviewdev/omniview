package resource

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A selector is answered from the labels of the members its source last listed, and it claims what it selects only while that
// source observes the type. These tests take the source of the selected type out from under a selector, as a gap in the
// continuity of its session does and as a session does that now lists only part of its type, and ask what the history is told of
// the selector meanwhile: nothing, so that it keeps the edges it holds, until the type is listed again.

// toldOf returns what the history was told of a resource by the updates the sink took of its type, in order.
func (r *ingestRig) toldOf(typ, name string) []graphhistory.Upsert {
	var told []graphhistory.Upsert
	for _, frame := range r.sink.of("update", typ) {
		for _, upsert := range frame.upserts {
			if upsert.Name == name {
				told = append(told, upsert)
			}
		}
	}
	return told
}

// claimsLast says that the last thing the history was told of a resource lists the origin.
func (r *ingestRig) claimsLast(typ, name, origin string) bool {
	told := r.toldOf(typ, name)
	return len(told) > 0 && slices.Contains(told[len(told)-1].EdgeOrigins, origin)
}

// selectedIn lists the nodes a pod selects in a history now, with the instant each edge began.
func selectedIn(t *testing.T, history *graphhistorytest.Reference, environment graphhistory.Environment, pod string) map[string]graphhistory.Instant {
	t.Helper()
	result, err := history.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
		Root: graphhistory.Ref{Environment: environment, Type: "pods", Scope: "", Name: pod}, Down: 1, Relationships: []string{"selects"},
		Allow: []graphhistory.Population{{Environment: environment, Type: "pods", Scope: ""}, {Environment: environment, Type: "nodes", Scope: ""}},
	})
	require.NoError(t, err)
	selected := make(map[string]graphhistory.Instant, len(result.Links))
	for _, link := range result.Links {
		selected[link.Target.Name] = link.From
	}
	return selected
}

func zoneLabel(zone string) map[string]string { return map[string]string{"zone": zone} }

func TestIngestAnswersNoSelectorFromMembersItNoLongerObservesAndClaimsItAgainWhenTheyAreListed(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	timers := retryTestClock(rig.ctrl)
	selects := ingestNodeSelector()
	origin := graphextract.Origin(selects)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), selects}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	none := map[string]resourcev2.Value{}
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted,
		ingestObservation(nodes, "node-1", "", none, zoneLabel("a")), ingestObservation(nodes, "node-2", "", none, zoneLabel("b")))
	rig.waitFrames(t, "the nodes are listed", func(sink *ingestSink) bool { return len(sink.of("end", "nodes")) == 1 })
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", zoneLabel("a")), nil),
		ingestObservation(pods, "pod-2", "", ingestSelectingPod("node-1", zoneLabel("a")), nil))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	for _, listed := range rig.sink.of("part", "pods")[0].upserts {
		assert.Equal(t, []string{"node-1"}, selectedOf(listed), "both pods select the node of zone a: "+listed.Name)
		assert.Contains(t, listed.EdgeOrigins, origin)
	}
	history := graphhistorytest.NewReference()
	environment := replayEnvironment(t, history, rig)
	listedFrames := rig.sink.all()
	replayFrames(t, history, environment, listedFrames)
	pod1, pod2 := selectedIn(t, history, environment, "pod-1"), selectedIn(t, history, environment, "pod-2")
	require.Len(t, pod1, 1)
	require.Len(t, pod2, 1)
	require.Contains(t, pod1, "node-1")
	require.Contains(t, pod2, "node-1")

	// The session of the nodes loses its continuity, and its source stops observing them. Meanwhile node-2 is deleted and node-3 is
	// made, which nothing tells the host, and pod-1 is edited to select the nodes of zone b: an index that still answered would
	// open an edge to node-2, which is gone, and know nothing of node-3.
	sourceSend(nodes.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	rig.waitFrames(t, "the nodes are reset", func(sink *ingestSink) bool { return len(sink.of("reset", "nodes")) == 1 })
	ingestSend(pods,
		ingestUpsert(ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", zoneLabel("b")), nil)),
		ingestUpsert(ingestObservation(pods, "pod-9", "", ingestSelectingPod("node-1", zoneLabel("c")), nil)))
	rig.waitFrames(t, "pod-9 is recorded, and so is every change that came before it", func(*ingestSink) bool { return len(rig.toldOf("pods", "pod-9")) > 0 })
	for _, name := range []string{"pod-1", "pod-2", "pod-9"} {
		for _, told := range rig.toldOf("pods", name) {
			assert.NotContains(t, told.EdgeOrigins, origin, "while the nodes are not observed the history is not told what %s selects, so that it keeps what it holds", name)
			assert.Empty(t, selectedOf(told), name)
		}
	}
	gapFrames := rig.sink.all()
	replayFrames(t, history, environment, gapFrames[len(listedFrames):])
	assert.Equal(t, pod1, selectedIn(t, history, environment, "pod-1"), "the history keeps the edge pod-1 held, and opens none to node-2, which is gone")
	assert.Equal(t, pod2, selectedIn(t, history, environment, "pod-2"))

	// The session opens again and lists the nodes as they are: node-2 is gone and node-3 is there. The selectors are claimed again.
	retryTestTick(t, timers, time.Second)
	reopened := rig.open(t, "nodes")
	ingestSnapshot(reopened, resourcev2.EnumerationExhausted,
		ingestObservation(reopened, "node-1", "", none, zoneLabel("a")), ingestObservation(reopened, "node-3", "", none, zoneLabel("b")))
	rig.waitFrames(t, "the selectors are claimed again", func(*ingestSink) bool {
		return rig.claimsLast("pods", "pod-1", origin) && rig.claimsLast("pods", "pod-9", origin)
	})
	again := func(name string) graphhistory.Upsert {
		told := rig.toldOf("pods", name)
		return told[len(told)-1]
	}
	assert.Equal(t, []string{"node-3"}, selectedOf(again("pod-1")), "the pod that was edited selects what is listed now of zone b, and not the node that was deleted")
	assert.Empty(t, selectedOf(again("pod-9")), "and a selector that selects nothing claims that")
	assert.Empty(t, rig.toldOf("pods", "pod-2"), "pod-2 selects what it did, and the history is told nothing of it, in the gap or after it: it is not recorded again for a gap of the nodes")

	// The history after all that: pod-1 selects the node that was made, pod-2 selects node-1 as it did, and its edge was never closed
	// and opened again, which would have given it another start.
	replayFrames(t, history, environment, rig.sink.all()[len(gapFrames):])
	assert.Equal(t, []string{"node-3"}, slices.Sorted(mapKeys(selectedIn(t, history, environment, "pod-1"))))
	assert.Equal(t, pod2, selectedIn(t, history, environment, "pod-2"), "the same edge, from the same instant")
}

func TestIngestAnswersNoSelectorFromMembersWhoseSessionNowListsOnlyPartOfThem(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	selects := ingestNodeSelector()
	origin := graphextract.Origin(selects)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), selects}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	none := map[string]resourcev2.Value{}
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted,
		ingestObservation(nodes, "node-1", "", none, zoneLabel("a")), ingestObservation(nodes, "node-2", "", none, zoneLabel("b")))
	rig.waitFrames(t, "the nodes are listed", func(sink *ingestSink) bool { return len(sink.of("end", "nodes")) == 1 })
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", zoneLabel("a")), nil))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	require.Equal(t, []string{"node-1"}, selectedOf(rig.sink.of("part", "pods")[0].upserts[0]))

	// The credential of the plugin loses access to node-1: the session says that it lists only part of the nodes now, and no longer
	// lists it. The node is still there, and the host cannot see it, so that the pod that selects it must not be said to select
	// nothing, and what it is edited to select must not be answered from the nodes that are left.
	gone := sourceTestRecord(nodes.request.Target, "node-1", "").Reference
	sourceSend(nodes.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
		Changes:  []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Observation: nil, Reference: &gone, SourceRevision: nil}},
		Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationPartial, Consistency: resourcev2.ConsistencyBestEffort, Limitations: nil},
	}})
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(rig.ingest.recording("p1", "conn-1").Types, func(recorded GraphHistoryRecordedType) bool {
			return recorded.Type == "nodes" && recorded.State == GraphHistoryTypeIncomplete
		})
	}, 10*time.Second, time.Millisecond, "the host follows the type and cannot read it")
	ingestSend(pods,
		ingestUpsert(ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", zoneLabel("b")), nil)),
		ingestUpsert(ingestObservation(pods, "pod-9", "", ingestSelectingPod("node-1", zoneLabel("c")), nil)))
	rig.waitFrames(t, "pod-9 is recorded, and so is every change that came before it", func(*ingestSink) bool { return len(rig.toldOf("pods", "pod-9")) > 0 })

	for _, name := range []string{"pod-1", "pod-9"} {
		for _, told := range rig.toldOf("pods", name) {
			assert.NotContains(t, told.EdgeOrigins, origin, "the history is not told what %s selects, and keeps the edges it holds", name)
			assert.Empty(t, selectedOf(told), name)
		}
	}
	history := graphhistorytest.NewReference()
	environment := replayInto(t, history, rig)
	assert.Contains(t, selectedIn(t, history, environment, "pod-1"), "node-1", "the edge to the node the host can no longer see is not closed")
}

func TestIngestSaysWhichSelectorsItCannotAnswerYet(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	retryTestClock(rig.ctrl)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), ingestNodeSelector()}})
	unrecorded := func() []string { return rig.ingest.recording("p1", "conn-1").UnrecordedRelationships }
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	require.Eventually(t, func() bool { return len(rig.ingest.recording("p1", "conn-1").Types) == 2 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []string{"selects"}, unrecorded(), "no node is listed yet, so no selector is answered, and the host records no edge of the relationship")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, zoneLabel("a")))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", zoneLabel("a")), nil))
	require.Eventually(t, func() bool { return len(unrecorded()) == 0 }, 10*time.Second, time.Millisecond, "the nodes are listed, and the selector is answered")

	sourceSend(nodes.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	require.Eventually(t, func() bool { return slices.Equal(unrecorded(), []string{"selects"}) }, 10*time.Second, time.Millisecond,
		"the session of the nodes lost its continuity, and the selector is answered by none until they are listed again")
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for key := range m {
			if !yield(key) {
				return
			}
		}
	}
}
