package resource

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The facts of a derived link are the attributes of the edge the ingest records for it, as far as its plugin declares the history keeps them: a fact it tracks as changes, and no other. A change of such
// a fact is a change of the edge, which ends and begins again, and a fact that is kept as last known or that is not kept moves no edge.

const (
	testMountPath = "mountPath"
	testReadOnly  = "readOnly"
	testWeight    = "weight"
)

// ingestEdgeFactFields declares the facts that the links of a pod carry, one tracked in each way a plugin can.
func ingestEdgeFactFields() []resourcev2.FactField {
	return []resourcev2.FactField{
		{Name: testMountPath, Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: testReadOnly, Kind: resourcev2.FactKindBool, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: testWeight, Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackLatest},
		{Name: testIcon, Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackNone},
	}
}

// ingestMount is a derived link of a pod that carries facts: an owner of the pod, as the pod holds it.
func ingestMount(open scriptedSourceOpen, id string, facts map[string]resourcev2.FactValue) resourcev2.DerivedLink {
	held := ingestLink(open, "nodes", id)
	held.Facts = facts
	return held
}

// ingestPodWithLinks is a pod on the first node that holds the links it is given, as a source observes it.
func ingestPodWithLinks(open scriptedSourceOpen, name string, links ...resourcev2.DerivedLink) resourcev2.SourceObservation {
	observation := ingestObservationFacts(open, name, "uid-"+name, ingestNodeName("node-1"), nil, nil)
	observation.Derived.Links = links
	return observation
}

// ingestEdgeAttributesRig is a rig whose pods declare the facts of ingestEdgeFactFields and the relation owns for their links, which a node of the rig is the target of.
func ingestEdgeAttributesRig(t *testing.T, policy *resourcev2.HistoryPolicy, facts []resourcev2.FactField) *ingestRig {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", facts, policy)
	rig.provider.declareLinks("pods", resourcev2.LinkRelationOwns)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn()}})
	return rig
}

// attributesOfEdges lists the attributes of the edges of a recorded resource by relationship, as text, in order.
func attributesOfEdges(upsert graphhistory.Upsert) map[string][]string {
	held := make(map[string][]string)
	for _, edge := range upsert.Edges {
		held[edge.Relationship] = append(held[edge.Relationship], string(edge.Attributes))
	}
	for _, texts := range held {
		slices.Sort(texts)
	}
	return held
}

func TestIngestRecordsTheFactsALinkCarriesAsTheAttributesOfItsEdgeThatTheKitReferenceReadsBack(t *testing.T) {
	rig := ingestEdgeAttributesRig(t, nil, ingestEdgeFactFields())
	etc := func(path string) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{
			testMountPath: resourcev2.StringFact(path), testReadOnly: resourcev2.BoolFact(true), testWeight: resourcev2.NumberFact(3), testIcon: resourcev2.StringFact("x"),
		}
	}
	_, pods := ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPodWithLinks(open, "pod-1",
			ingestMount(open, "node-1", etc("/etc/a")), ingestMount(open, "node-1", map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact("/etc/b")}),
			ingestMount(open, "node-2", map[string]resourcev2.FactValue{testWeight: resourcev2.NumberFact(1)}))}
	})

	listed := rig.sink.of("part", "pods")[0].upserts[0]
	require.NoError(t, listed.Validate(), "what the ingest sends is held to the bounds of the history, edges with their facts included")
	assert.Empty(t, rig.sink.violations())
	assert.Equal(t, map[string][]string{
		"owns":    {"", `{"mountPath":"/etc/a","readOnly":true}`, `{"mountPath":"/etc/b"}`},
		"runs_on": {""},
	}, attributesOfEdges(listed), "the facts the type tracks as changes, in the order of their names: the fact kept as last known, and the fact that is not kept, are not among them, and two links that differ in their facts are two edges")

	// The edges are read back from the history as they were sent.
	history := graphhistorytest.NewReference()
	t.Cleanup(func() { assert.NoError(t, history.Close(context.Background())) })
	environment := replayInto(t, history, rig)
	read := func() []string {
		result, err := history.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
			Root: graphhistory.Ref{Environment: environment, Type: "pods", Scope: "", Name: "pod-1"}, Down: 1, Up: 1,
			Allow: []graphhistory.Population{{Environment: environment, Type: "pods", Scope: ""}, {Environment: environment, Type: "nodes", Scope: ""}},
		})
		require.NoError(t, err)
		var links []string
		for _, held := range result.Links {
			links = append(links, fmt.Sprintf("%s %s %s", held.Relationship, held.Target.Name, string(held.Attributes)))
		}
		slices.Sort(links)
		return links
	}
	assert.Equal(t, []string{
		`owns node-1 {"mountPath":"/etc/a","readOnly":true}`, `owns node-1 {"mountPath":"/etc/b"}`, "owns node-2 ", "runs_on node-1 ",
	}, read())

	// A change of a fact that the plugin tracks as changes is a change of the edge: the pod is sent again, and the edge that held the old fact ends.
	ingestChanged(pods, ingestPodWithLinks(pods, "pod-1",
		ingestMount(pods, "node-1", etc("/etc/c")), ingestMount(pods, "node-1", map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact("/etc/b")}),
		ingestMount(pods, "node-2", map[string]resourcev2.FactValue{testWeight: resourcev2.NumberFact(1)})))
	updates := ingestWaitUpdates(t, rig, 1)
	require.Len(t, updates, 1)
	assert.Equal(t, map[string][]string{
		"owns":    {"", `{"mountPath":"/etc/b"}`, `{"mountPath":"/etc/c","readOnly":true}`},
		"runs_on": {""},
	}, attributesOfEdges(updates[0]))
	replayFrames(t, history, environment, rig.sink.all()[len(rig.sink.all())-1:])
	assert.Equal(t, []string{
		`owns node-1 {"mountPath":"/etc/b"}`, `owns node-1 {"mountPath":"/etc/c","readOnly":true}`, "owns node-2 ", "runs_on node-1 ",
	}, read(), "the edge that held the old fact is no longer current")

	// A change of a fact that is kept as last known, or that is not kept, is no change of any edge: nothing is sent for it.
	moved := etc("/etc/c")
	moved[testWeight], moved[testIcon] = resourcev2.NumberFact(99), resourcev2.StringFact("y")
	ingestChanged(pods, ingestPodWithLinks(pods, "pod-1",
		ingestMount(pods, "node-1", moved), ingestMount(pods, "node-1", map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact("/etc/b")}),
		ingestMount(pods, "node-2", map[string]resourcev2.FactValue{testWeight: resourcev2.NumberFact(2)})))
	all := ingestFlushed(t, rig, pods, ingestPod(pods, "marker", nil, nil))
	assert.Len(t, slices.DeleteFunc(slices.Clone(all), func(upsert graphhistory.Upsert) bool { return upsert.Name != "pod-1" }), 1,
		"the pod was sent for the change of a fact that makes a version of an edge, and for no change of the others")
}

func TestIngestRecordsNoFactOfALinkOfASensitiveType(t *testing.T) {
	rig := ingestEdgeAttributesRig(t, &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}, ingestEdgeFactFields())
	ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPodWithLinks(open, "secret-1", ingestMount(open, "node-1", map[string]resourcev2.FactValue{
			testMountPath: resourcev2.StringFact("/etc/a"), testReadOnly: resourcev2.BoolFact(true),
		}))}
	})

	listed := rig.sink.of("part", "pods")[0].upserts[0]
	assert.Equal(t, map[string][]string{"owns": {""}, "runs_on": {""}}, attributesOfEdges(listed), "the relationships of a sensitive type are recorded, and none of their facts")
}

func TestIngestOmitsLinkFactsBeforeFoldingEdgesForSensitiveTargetsAndHistoriesWithoutSupport(t *testing.T) {
	for _, reason := range []string{"sensitive target", "history without support", "capability lookup failed"} {
		t.Run(reason, func(t *testing.T) {
			rig := ingestEdgeAttributesRig(t, nil, ingestEdgeFactFields())
			switch reason {
			case "sensitive target":
				rig.provider.declare("nodes", nil, &resourcev2.HistoryPolicy{Sensitive: true})
			case "capability lookup failed":
				rig.sink.infoErr = graphhistory.ErrUnavailable
			default:
				rig.sink.edgeAttributes = false
			}
			ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
				return []resourcev2.SourceObservation{ingestPodWithLinks(open, "pod-1",
					ingestMount(open, "node-1", map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact("/a")}),
					ingestMount(open, "node-1", map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact("/b")}))}
			})
			listed := rig.sink.of("part", "pods")[0].upserts[0]
			assert.Equal(t, map[string][]string{"owns": {""}, "runs_on": {""}}, attributesOfEdges(listed))
		})
	}
}

func TestIngestDropsCredentialShapedLinkFactsWithoutLoggingTheirValues(t *testing.T) {
	sink, logger := recordingLogger()
	rig := ingestEdgeAttributesRig(t, nil, ingestEdgeFactFields())
	rig.ingest.log = logger
	_, pods := ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPodWithLinks(open, "pod-1", ingestMount(open, "node-1", map[string]resourcev2.FactValue{
			testMountPath: resourcev2.StringFact("https://user:private@example.test/a"), testReadOnly: resourcev2.BoolFact(true),
		}))}
	})
	listed := rig.sink.of("part", "pods")[0].upserts[0]
	assert.Equal(t, []string{`{"readOnly":true}`}, attributesOfEdges(listed)["owns"])
	ingestPassReported(t, rig, pods)
	logs := loggedLines(sink)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0], "count=1 ")
	assert.NotContains(t, logs[0], "private")
}

func TestIngestTheOrderOfLinksChangesNeitherTheClaimedEdgeNorTheDigest(t *testing.T) {
	holder := ingestTestType("widgets")
	holder.Links, holder.Facts = []string{"uses"}, ingestEdgeFactFields()
	target := ingestTestType("gadgets")
	plan := planIngest(resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{holder, target}}, map[string][]resourcev2.RelationshipDescriptor{
		holder.Type: {ingestDeclared(resourcev2.RelUses, target.Type, resourcev2.EdgeOutgoing, ingestFieldPath("spec.target"))},
	}, maxGraphIngestTypes)
	index := slices.IndexFunc(plan.types, func(typ ingestType) bool { return typ.typ == holder.Type })
	require.GreaterOrEqual(t, index, 0)
	typ := &plan.types[index]
	link := func(path string) resourcev2.DerivedLink {
		held := resourcev2.DerivedLink{
			Relation: "uses", Direction: resourcev2.EdgeOutgoing,
			Target: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "acme", Authority: "one", Type: target.Type, ID: "g1"}},
		}
		if path != "" {
			held.Facts = map[string]resourcev2.FactValue{testMountPath: resourcev2.StringFact(path)}
		}
		return held
	}
	links := []resourcev2.DerivedLink{link(""), link("/a"), link("/b")}
	var first graphhistory.Upsert
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		facts, err := derived.NewFactSet(&resourcev2.DerivedFacts{Links: []resourcev2.DerivedLink{links[order[0]], links[order[1]], links[order[2]]}}, nil)
		require.NoError(t, err)
		upsert := graphhistory.Upsert{Name: "w1"}
		typ.attach(&upsert, "env-1", graphextract.Member{Provider: "acme", Body: []byte(`{"spec":{"target":"g1"}}`), Links: facts.Links()}, nil, typ.origins())
		require.NoError(t, upsert.Validate())
		require.Len(t, upsert.Edges, 2)
		for _, edge := range upsert.Edges {
			if edge.Origin == typ.reader.Rules[0].Origin {
				assert.JSONEq(t, `{"mountPath":"/a"}`, string(edge.Attributes))
			} else {
				assert.JSONEq(t, `{"mountPath":"/b"}`, string(edge.Attributes))
			}
		}
		if first.Name == "" {
			first = upsert
		} else {
			assert.Equal(t, first.Edges, upsert.Edges, order)
			assert.Equal(t, digestOf(&first, nil), digestOf(&upsert, nil), order)
		}
	}
}

func TestIngestCutsTheFactsOfAnEdgeAtTheBoundsOfItsAttributesAndSaysSo(t *testing.T) {
	sink, logger := recordingLogger()
	const declared = graphhistory.MaxEdgeAttributeFacts + 2
	fields := make([]resourcev2.FactField, 0, declared+1)
	facts := make(map[string]resourcev2.FactValue, declared+1)
	for i := range declared {
		name := fmt.Sprintf("f%02d", i)
		fields = append(fields, resourcev2.FactField{Name: name, Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackChanges})
		facts[name] = resourcev2.NumberFact(float64(i))
	}
	fields = append(fields, resourcev2.FactField{Name: "text", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges})
	facts["text"] = resourcev2.StringFact(strings.Repeat("x", resourcev2.MaxFactTextBytes))
	rig := ingestEdgeAttributesRig(t, nil, fields)
	rig.ingest.log = logger
	_, pods := ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPodWithLinks(open, "pod-1", ingestMount(open, "node-1", facts))}
	})

	listed := rig.sink.of("part", "pods")[0].upserts[0]
	require.NoError(t, listed.Validate())
	attributes := attributesOfEdges(listed)["owns"]
	require.Len(t, attributes, 1)
	assert.JSONEq(t, `{"f00":0,"f01":1,"f02":2,"f03":3,"f04":4,"f05":5,"f06":6,"f07":7}`, attributes[0], "the first eight facts by the order of their names are kept")
	ingestPassReported(t, rig, pods)
	assert.Equal(t, []string{
		fmt.Sprintf("graph history left out edge facts outside the recording policy pluginID=p1 connection_id=conn-1 type=pods count=%d limit=%d bytes=%d",
			declared-graphhistory.MaxEdgeAttributeFacts+1, graphhistory.MaxEdgeAttributeFacts, graphhistory.MaxEdgeAttributesBytes),
	}, loggedLines(sink), "the cut is said once for the pass, with how many facts it left out: the two past the eighth, and the text after them")
}

func TestIngestPlanGivesTheLinksOfATypeTheFactsItTracksAsChanges(t *testing.T) {
	pods := ingestTestType("pods", "namespace")
	pods.Facts, pods.Links = ingestEdgeFactFields(), []string{resourcev2.LinkRelationOwns}
	sensitive := ingestTestType("secrets", "namespace")
	sensitive.Facts, sensitive.Links, sensitive.History = ingestEdgeFactFields(), []string{resourcev2.LinkRelationOwns}, &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}
	plain := ingestTestType("configmaps", "namespace")
	plain.Facts = ingestEdgeFactFields()
	nodes := ingestTestType("nodes")
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestRunsOn()}, "secrets": {ingestRunsOn()}, "configmaps": {ingestRunsOn()},
	}

	plan := planIngest(resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{pods, sensitive, plain, nodes}}, declared, maxGraphIngestTypes)

	facts := make(map[string][]string, len(plan.types))
	for _, held := range plan.types {
		facts[held.typ] = held.reader.Links.Facts
	}
	assert.Equal(t, map[string][]string{
		"pods":       {testMountPath, testReadOnly},
		"secrets":    nil,
		"configmaps": nil,
		"nodes":      nil,
	}, facts, "a type that declares links records the facts it tracks as changes, and none when it is sensitive or declares no link")
}
