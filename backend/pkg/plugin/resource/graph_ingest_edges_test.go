package resource

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A pod selects the nodes it may run on by their labels (spec.nodeSelector), and runs on one (spec.nodeName). The nodes are the
// members that a selector selects, and the pod is the holder: an invented relationship, which is all these tests need of one.

func ingestNodeSelector() resourcev2.RelationshipDescriptor {
	return ingestDeclared(resourcev2.RelSelects, "nodes", resourcev2.EdgeOutgoing, &resourcev2.RelationshipExtractor{
		Method: resourcev2.MethodLabelSelector, FieldPath: "spec.nodeSelector", LabelSelector: nil,
	})
}

func ingestRunsOn() resourcev2.RelationshipDescriptor {
	return ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))
}

// ingestSelectingPod is the body of a pod that runs on a node and selects the nodes with these labels.
func ingestSelectingPod(node string, selector map[string]string) map[string]resourcev2.Value {
	pairs := make(map[string]resourcev2.Value, len(selector))
	for key, value := range selector {
		pairs[key] = resourcev2.Value{Kind: "string", String: value}
	}
	return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{
		"nodeName": {Kind: "string", String: node}, "nodeSelector": {Kind: "map", Map: pairs},
	}}}
}

// selectedOf returns the names of the nodes a recorded pod selects.
func selectedOf(upsert graphhistory.Upsert) []string {
	var names []string
	for _, edge := range upsert.Edges {
		if edge.Relationship == string(resourcev2.RelSelects) {
			names = append(names, edge.Target.Name)
		}
	}
	return names
}

func ingestSend(open scriptedSourceOpen, changes ...resourcev2.SourceChange) {
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}})
}

func ingestUpsert(observation resourcev2.SourceObservation) resourcev2.SourceChange {
	return resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &observation}
}

func TestIngestRecordsTheEdgesOfASelectorAndRecordsItsHolderAgainWhenALabelChanges(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	selects := ingestNodeSelector()
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), selects}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted,
		ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a"}),
		ingestObservation(nodes, "node-2", "", map[string]resourcev2.Value{}, map[string]string{"zone": "b"}))
	rig.waitFrames(t, "the nodes are listed", func(sink *ingestSink) bool { return len(sink.of("end", "nodes")) == 1 })
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", map[string]string{"zone": "a"}), nil))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	listed := rig.sink.of("part", "pods")[0].upserts[0]
	assert.Equal(t, []string{"node-1"}, selectedOf(listed), "the pod holds an edge to the node its selector selects, and to none of the other")
	assert.Contains(t, listed.EdgeOrigins, graphextract.Origin(selects))
	var edge graphhistory.Edge
	for _, held := range listed.Edges {
		if held.Relationship == "selects" {
			edge = held
		}
	}
	assert.Equal(t, graphhistory.Edge{
		Relationship: "selects", Sense: graphhistory.SenseForward, Label: "label of selects", Origin: graphextract.Origin(selects),
		Target: graphhistory.Ref{Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"},
	}, edge)

	// A label of the other node changes, and the pod, which did not, is recorded again with the nodes it selects now.
	ingestSend(nodes, ingestUpsert(ingestObservation(nodes, "node-2", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a"})))
	rig.waitFrames(t, "the pod is recorded again", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })
	again := rig.sink.of("update", "pods")[0]
	require.Len(t, again.upserts, 1)
	assert.Equal(t, "pod-1", again.upserts[0].Name)
	assert.Equal(t, []string{"node-1", "node-2"}, selectedOf(again.upserts[0]))
	assert.Contains(t, again.upserts[0].EdgeOrigins, graphextract.Origin(selects))

	// A node that goes is no longer selected.
	gone := sourceTestRecord(nodes.request.Target, "node-1", "").Reference
	ingestSend(nodes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &gone})
	rig.waitFrames(t, "the pod is recorded again without it", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 2 })
	assert.Equal(t, []string{"node-2"}, selectedOf(rig.sink.of("update", "pods")[1].upserts[0]))

	// A label that changes nothing a selector selects records nothing.
	ingestSend(nodes, ingestUpsert(ingestObservation(nodes, "node-2", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a", "rack": "7"})))
	rig.waitFrames(t, "the node is recorded", func(sink *ingestSink) bool { return len(sink.of("update", "nodes")) == 3 })
	assert.Len(t, rig.sink.of("update", "pods"), 2, "no pod selects it differently")
}

func TestIngestDoesNotClaimASelectorBeforeTheTypeItSelectsIsListed(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	selects := ingestNodeSelector()
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), selects}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", ingestSelectingPod("node-1", map[string]string{"zone": "a"}), nil))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	early := rig.sink.of("part", "pods")[0].upserts[0]
	assert.Empty(t, selectedOf(early))
	assert.NotContains(t, early.EdgeOrigins, graphextract.Origin(selects), "the history is told nothing of what the pod selects, and a history that holds some keeps it: that it selects nothing is not known")
	assert.Contains(t, early.EdgeOrigins, graphextract.Origin(ingestRunsOn()), "what it can say, it says")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted,
		ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a"}))
	rig.waitFrames(t, "the pod is recorded again", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })
	late := rig.sink.of("update", "pods")[0].upserts[0]
	assert.Equal(t, []string{"node-1"}, selectedOf(late), "the nodes are listed, and the pod says what it selects")
	assert.Contains(t, late.EdgeOrigins, graphextract.Origin(selects))
}

// ingestLink is a derived link of a pod: an object the pod is owned by, held by the pod.
func ingestLink(open scriptedSourceOpen, typ, id string) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{
		Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "", Facts: nil,
		Target: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{Provider: open.request.Target.Provider, Authority: open.request.Target.Authority, Type: typ, Scope: nil, ID: id}, Incarnation: nil,
		},
	}
}

func ingestObservationLinks(open scriptedSourceOpen, id string, body map[string]resourcev2.Value, links ...resourcev2.DerivedLink) resourcev2.SourceObservation {
	observation := ingestObservation(open, id, "", body, nil)
	observation.Derived.Links = links
	return observation
}

func TestIngestRecordsTheLinksAMemberCarriesToRecordedTypesAndNoOther(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareLinks("pods", resourcev2.LinkRelationOwns)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn()}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservationLinks(pods, "pod-1", ingestNodeName("node-1"),
		ingestLink(pods, "nodes", "node-2"), ingestLink(pods, "nodes", "node-1"), ingestLink(pods, "ghosts", "ghost-1")))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	pod := rig.sink.of("part", "pods")[0].upserts[0]
	require.Len(t, pod.Edges, 3, "the edge of the declaration, and the two links to nodes: the link to a type that is not recorded makes none")
	assert.Equal(t, graphhistory.Edge{
		Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: graphhistory.Ref{Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"}, Origin: "link:owns",
	}, pod.Edges[0], "the pod holds the link, and it reads from the owner to the owned, as the direction the link states")
	assert.Equal(t, "node-2", pod.Edges[1].Target.Name)
	assert.Equal(t, "runs_on", pod.Edges[2].Relationship)
	assert.Contains(t, pod.EdgeOrigins, "link:owns", "the origin of the links is claimed, so that a link that goes closes its edge")
	assert.Len(t, rig.ingest.recording("p1", "conn-1").Types, 2, "a link adds no type to what is recorded")
}

// replayInto sends the frames a sink was given to another history, in the order they came, naming the environment that history gave.
func replayInto(t *testing.T, history *graphhistorytest.Reference, rig *ingestRig) graphhistory.Environment {
	t.Helper()
	environment := replayEnvironment(t, history, rig)
	replayFrames(t, history, environment, rig.sink.all())
	return environment
}

// replayEnvironment names to another history the environment the ingest named to its sink.
func replayEnvironment(t *testing.T, history *graphhistorytest.Reference, rig *ingestRig) graphhistory.Environment {
	t.Helper()
	require.NotEmpty(t, rig.sink.ensured)
	environment, err := history.EnsureEnvironment(context.Background(), rig.sink.ensured[0])
	require.NoError(t, err)
	return environment
}

// replayFrames sends frames to another history, in the order they are given, for the environment it named.
func replayFrames(t *testing.T, history *graphhistorytest.Reference, environment graphhistory.Environment, frames []ingestFrame) {
	t.Helper()
	for _, frame := range frames {
		population := frame.population
		population.Environment = environment
		upserts := slices.Clone(frame.upserts)
		for i := range upserts {
			upserts[i].Edges = slices.Clone(upserts[i].Edges)
			for j := range upserts[i].Edges {
				upserts[i].Edges[j].Target.Environment = environment
			}
		}
		var err error
		switch frame.kind {
		case "begin":
			err = history.BeginSnapshot(population)
		case "part":
			err = history.SnapshotPart(population, upserts)
		case "end":
			err = history.EndSnapshot(population, frame.complete)
		case "update":
			err = history.Update(population, upserts, frame.removes)
		case "reset":
			err = history.Reset(population, frame.reason)
		}
		require.NoError(t, err, "the history takes the frame the ingest sent: "+frame.kind)
	}
}

func TestIngestSelectorEdgesAndLinksAreReadBackFromTheKitReference(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareLinks("pods", resourcev2.LinkRelationOwns, "uses")
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {
		ingestRunsOn(), ingestNodeSelector(), ingestDeclared(resourcev2.RelUses, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.config")),
	}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted,
		ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a"}),
		ingestObservation(nodes, "node-2", "", map[string]resourcev2.Value{}, map[string]string{"zone": "b"}))
	rig.waitFrames(t, "the nodes are listed", func(sink *ingestSink) bool { return len(sink.of("end", "nodes")) == 1 })
	body := ingestSelectingPod("node-1", map[string]string{"zone": "a"})
	body["spec"].Map["config"] = resourcev2.Value{Kind: "string", String: "node-1"}
	uses := ingestLink(pods, "nodes", "node-1")
	uses.Relation, uses.Direction = "uses", resourcev2.EdgeOutgoing
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservationLinks(pods, "pod-1", body, ingestLink(pods, "nodes", "node-2"), uses))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	ingestSend(nodes, ingestUpsert(ingestObservation(nodes, "node-2", "", map[string]resourcev2.Value{}, map[string]string{"zone": "a"})))
	rig.waitFrames(t, "the pod is recorded again", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })

	history := graphhistorytest.NewReference()
	environment := replayInto(t, history, rig)
	result, err := history.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
		Root: graphhistory.Ref{Environment: environment, Type: "pods", Scope: "", Name: "pod-1"}, Up: 1, Down: 1,
		Allow: []graphhistory.Population{{Environment: environment, Type: "pods", Scope: ""}, {Environment: environment, Type: "nodes", Scope: ""}},
	})
	require.NoError(t, err)

	var links []string
	for _, link := range result.Links {
		links = append(links, fmt.Sprintf("%s %s %s %s", link.Relationship, link.Sense, link.Source.Name, link.Target.Name))
	}
	assert.ElementsMatch(t, []string{
		"runs_on forward pod-1 node-1",
		"selects forward pod-1 node-1",
		"selects forward pod-1 node-2",
		"uses forward pod-1 node-1",
		"owns inverse pod-1 node-2",
	}, links, "the pod holds each edge once: a link that repeats the edge of a declaration is that edge, and the selector selects both nodes after the label of the second changed")
}

func TestIngestRecordsALinkOfAPluginsOwnRelationAndRefusesAnotherPluginsAndSaysSo(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declareLinks("pods", "p1.grants", "other.grants")
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn()}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	own := ingestLink(pods, "nodes", "node-1")
	own.Relation, own.Direction = "p1.grants", resourcev2.EdgeOutgoing
	foreign := ingestLink(pods, "nodes", "node-2")
	foreign.Relation, foreign.Direction = "other.grants", resourcev2.EdgeOutgoing
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservationLinks(pods, "pod-1", ingestNodeName("node-1"), own, foreign))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	pod := rig.sink.of("part", "pods")[0].upserts[0]
	var relationships []string
	for _, edge := range pod.Edges {
		relationships = append(relationships, edge.Relationship+" "+edge.Target.Name)
	}
	assert.ElementsMatch(t, []string{"runs_on node-1", "p1.grants node-1"}, relationships, "a relation of the plugin's own is recorded, and one of another plugin is not")
	assert.Equal(t, []string{"other.grants"}, rig.ingest.recording("p1", "conn-1").UnrecordedRelationships, "the window is told which relationship the host refused")
}

func TestIngestCutsTheEdgesOfAMemberAtTheBoundAndSaysSo(t *testing.T) {
	sink, logger := recordingLogger()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ingest.log = logger
	rig.provider.declareLinks("pods", resourcev2.LinkRelationOwns)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn()}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	const over = 44
	links := make([]resourcev2.DerivedLink, 0, maxGraphIngestEdges+over)
	for i := range maxGraphIngestEdges + over {
		links = append(links, ingestLink(pods, "nodes", fmt.Sprintf("node-%04d", i)))
	}
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservationLinks(pods, "release-1", ingestNodeName("node-0000"), links...))
	rig.waitFrames(t, "the pods are listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })

	release := rig.sink.of("part", "pods")[0].upserts[0]
	assert.Len(t, release.Edges, maxGraphIngestEdges, "a member holds no more edges than the history keeps for one resource")
	require.NoError(t, release.Validate())
	ingestPassReported(t, rig, pods)
	assert.Equal(t, []string{
		fmt.Sprintf("graph history cut the edges of resources that hold more than it records pluginID=p1 connection_id=conn-1 type=pods count=%d limit=256", over+1),
	}, loggedLines(sink), "the cut is said once for the pass, with how many edges it left out: the links, and the edge of the declaration, held more than the bound")
}
