package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A live walk reads the keys of a member with the reader the ingest reads them with, from the same body: the two give the same keys for one member, whatever the kind of the key.

func TestIngestKeysALiveWalkReadsTheKeysOfAMemberAsTheIngestWritesThem(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: true}
	sensitive := func(kind string) bool { return kind == "p1.token" }
	rig.ingest.SetKeyHasher(hasher)
	rig.ingest.keys.sensitive = sensitive
	live := NewGraphLive(rig.ctrl, nil)
	live.SetKeyHasher(hasher)
	live.keys.sensitive = sensitive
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
