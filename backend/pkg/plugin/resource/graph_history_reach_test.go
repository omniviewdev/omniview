package resource

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func ingestAdmitAll() *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
}

func ingestErrorCode(err error) string {
	var coded *resourcev2.ResourceOperationError
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

func TestIngestSaysWhatItRecordsOfAConnection(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	selector := &resourcev2.RelationshipExtractor{Method: "labelSelector", FieldPath: "spec.selector", LabelSelector: nil}
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {
			ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName")),
			ingestDeclared(resourcev2.RelSelects, "nodes", resourcev2.EdgeOutgoing, selector),
		},
	})
	assert.Equal(t, &GraphHistoryRecording{Connected: false, Environment: false, Types: []GraphHistoryRecordedType{}, UnrecordedRelationships: []string{}},
		rig.ingest.recording("p1", "conn-1"), "a connection that is not connected records nothing")

	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	require.Eventually(t, func() bool {
		recording := rig.ingest.recording("p1", "conn-1")
		return recording.Environment && len(recording.Types) == 2 && recording.Types[0].State == GraphHistoryTypeStarting
	}, 10*time.Second, time.Millisecond, "a type that is not listed yet is starting")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "pods")) == 1 && len(sink.of("end", "nodes")) == 1
	})

	require.Eventually(t, func() bool {
		recording := rig.ingest.recording("p1", "conn-1")
		return len(recording.Types) == 2 && recording.Types[0].State == GraphHistoryTypeRecording && recording.Types[1].State == GraphHistoryTypeRecording
	}, 10*time.Second, time.Millisecond)
	recording := rig.ingest.recording("p1", "conn-1")
	assert.True(t, recording.Connected)
	assert.Equal(t, []GraphHistoryRecordedType{
		{Type: "nodes", State: GraphHistoryTypeRecording, Details: GraphHistoryDetailsUndeclared},
		{Type: "pods", State: GraphHistoryTypeRecording, Details: GraphHistoryDetailsUndeclared},
	}, recording.Types, "the plugin of this connection declares facts and the tracking of none of them")
	assert.Equal(t, []string{"selects"}, recording.UnrecordedRelationships, "a selector is not recorded, and the window is told which relationship that leaves out")
}

func TestIngestSaysWhichRecordedTypesCanNeverBeComplete(t *testing.T) {
	selected := []string{"shop"}
	scope := resourcev2.QueryScope{
		{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected},
		{Dimension: "zone", Match: resourcev2.ScopeAny, Values: nil},
	}
	rig := newIngestRig(t, scope, "namespace", "zone")
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)

	require.Eventually(t, func() bool {
		recording := rig.ingest.recording("p1", "conn-1")
		return len(recording.Types) == 2 && recording.Types[0].State == GraphHistoryTypeRecording && recording.Types[1].State == GraphHistoryTypeRecording
	}, 10*time.Second, time.Millisecond)

	assert.Equal(t, []GraphHistoryRecordedType{
		{Type: "nodes", State: GraphHistoryTypeRecording, Partial: false, Details: GraphHistoryDetailsUndeclared},
		{Type: "pods", State: GraphHistoryTypeRecording, Partial: true, Details: GraphHistoryDetailsUndeclared},
	}, rig.ingest.recording("p1", "conn-1").Types,
		"the pods are listed scope by scope as they are met: they are recorded, and a scope that was never listed cannot be ruled out")
}
