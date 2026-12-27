package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A live walk reads the keys of a member with the reader the ingest reads them with, from the same body: the two give the same keys for one member, whatever the kind of the key.

func TestIngestKeysALiveWalkReadsTheKeysOfAMemberAsTheIngestWritesThem(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	policy := NewGraphKeyPolicy(&fakeKeyHasher{ready: true}, func(kind string) bool { return kind == "p1.token" })
	rig.ingest.SetKeyPolicy(policy)
	live := NewGraphLive(rig.ctrl, nil)
	live.SetKeyPolicy(policy)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
		{Kind: "p1.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}}, []link.KindSpec{ownKind("token"), ownKind("serial")}, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"token": tokenA, "groups": groupA + ", " + groupB + ", web", "serial": "sn-0001"}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	written := keysOf(rig.sink.of("part", "pods"))["pod-1"]
	require.Len(t, written, 4, "the token as its hash, the two groups, the serial")

	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")
	root := sourceTestRecord(target.Target, "pod-1", "uid-1").Reference
	walk, err := live.newWalk(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root},
		Up: 0, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Admit: nil,
	})
	require.NoError(t, err)
	defer walk.close()
	_, err = walk.run(testInvocationContext())
	require.NoError(t, err)

	read := walk.keys[refOf(root.Address)]
	assert.Equal(t, written, read, "the walk and the ingest give the same keys for one member: the same values, in the same order, with the hash of the sensitive kind")
	assert.Positive(t, walk.keyBytes[refOf(root.Address)], "what the walk holds is charged to it")
	requireNoLeak(t, tokenA, read, rig.sink.all(), rig.logs.Records())
}

// The condition of a field is read by the walk as it is by the ingest: a member that meets it holds the key of the field, and one that does not holds none, and nothing of it is left out.
func TestIngestKeysALiveWalkReadsTheConditionOfAFieldAsTheIngestReadsIt(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	live := NewGraphLive(rig.ctrl, nil)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses", When: &link.KeyCondition{Path: "spec.mode", Values: []string{"balanced"}, Prefix: false}},
	}}, nil, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "", keyedBody(map[string]string{"mode": "balanced", "groups": groupA + ", web"}), nil),
		ingestObservation(pods, "pod-2", "", keyedBody(map[string]string{"mode": "plain", "groups": groupB + ", web"}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	written := keysOf(rig.sink.of("part", "pods"))
	require.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}, written["pod-1"])
	require.Empty(t, written["pod-2"])
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")

	keysOfWalk := func(name string) []graphhistory.Key {
		root := sourceTestRecord(target.Target, name, "").Reference
		walk, err := live.newWalk(testInvocationContext(), graphquery.LiveRequest{
			Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root},
			Up: 0, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Admit: nil,
		})
		require.NoError(t, err)
		defer walk.close()
		_, err = walk.run(testInvocationContext())
		require.NoError(t, err)
		return walk.keys[refOf(root.Address)]
	}

	assert.Equal(t, written["pod-1"], keysOfWalk("pod-1"), "the member that meets the condition holds the key that the ingest wrote")
	assert.Empty(t, keysOfWalk("pod-2"), "and the member that does not holds none")
}

// A linked read that follows links is joined by the hub from the keys of its roots, which the walk reads for it; one that follows none reads no key.
func TestGraphLiveLinkedReadsTheKeysOfItsRootsOnlyWhenAskedFor(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	live := NewGraphLive(rig.ctrl, nil)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA}), nil),
		ingestObservation(pods, "pod-2", "uid-2", keyedBody(map[string]string{"groups": groupB}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")
	gone := sourceTestRecord(target.Target, "pod-0", "uid-0").Reference
	first := sourceTestRecord(target.Target, "pod-1", "uid-1").Reference
	second := sourceTestRecord(target.Target, "pod-2", "uid-2").Reference

	read := func(keys bool, types ...string) graphquery.LiveLinked {
		out, err := live.Linked(testInvocationContext(), graphquery.LiveRequest{
			Operation: graphquery.OperationLinked, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &first},
			Up: 1, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxLinkedPerRoot, Admit: nil, Keys: keys,
		}, []resourcev2.ResourceReference{gone, first, second}, types)
		require.NoError(t, err)
		return out
	}

	got := read(true, "nodes")
	assert.Equal(t, []graphquery.LiveKeys{
		{Node: 1, Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}},
		{Node: 2, Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupB, Relationship: "uses"}}},
	}, got.Keys, "by the place of the root among the ones given, and none for a root that is not listed")
	assert.Empty(t, read(false, "nodes").Keys)

	// What holds the keys may be of another connection alone, whose types this one does not know.
	far := read(true, "groups")
	assert.Equal(t, got.Keys, far.Keys)
	for i := range far.Roots {
		assert.Empty(t, far.Roots[i].Edges, "the relationships that the body declares are not what was asked for")
		assert.Zero(t, far.Roots[i].Count)
	}
}

// One row whose document is not complete does not take the answer from the others: whether a key links it is not known, which its count says.
func TestGraphLiveLinkedAnswersTheOtherRootsOfOneWhoseDocumentIsNotComplete(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	live := NewGraphLive(rig.ctrl, nil)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	part := ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA}), nil)
	part.Record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/spec"}, Reason: "cut"}
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, part, ingestObservation(pods, "pod-2", "uid-2", keyedBody(map[string]string{"groups": groupB}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")
	first := sourceTestRecord(target.Target, "pod-1", "uid-1").Reference
	second := sourceTestRecord(target.Target, "pod-2", "uid-2").Reference

	out, err := live.Linked(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationLinked, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &first},
		Up: 1, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxLinkedPerRoot, Admit: nil, Keys: true,
	}, []resourcev2.ResourceReference{first, second}, []string{"groups"})

	require.NoError(t, err)
	assert.Equal(t, []graphquery.LiveKeys{{Node: 1, Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupB, Relationship: "uses"}}}}, out.Keys)
	assert.Equal(t, graphquery.Count{N: 0, AtLeast: true}, out.Roots[0].Count)
	assert.Equal(t, graphquery.Count{N: 0, AtLeast: false}, out.Roots[1].Count)
	assert.Contains(t, out.Truncation.Causes, graphquery.CauseScan)
}

func TestIngestKeysALiveWalkDropsTheKeysOfAMemberThatIsGone(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	live := NewGraphLive(rig.ctrl, nil)
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"}}}, nil, nil)
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"groups": groupA}), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")
	root := sourceTestRecord(target.Target, "pod-1", "uid-1").Reference
	walk, err := live.newWalk(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root},
		Up: 0, Down: 1, Relationships: nil, MaxNodes: graphquery.MaxNeighbourhoodNodes, Admit: nil,
	})
	require.NoError(t, err)
	defer walk.close()
	_, err = walk.run(testInvocationContext())
	require.NoError(t, err)
	ref := refOf(root.Address)
	require.NotEmpty(t, walk.keys[ref])
	charged := walk.metadataUsed

	walk.dropKeys(ref)

	assert.Empty(t, walk.keys[ref])
	assert.Zero(t, walk.keyBytes[ref])
	assert.Less(t, walk.metadataUsed, charged, "what the keys were charged is given back")
}
