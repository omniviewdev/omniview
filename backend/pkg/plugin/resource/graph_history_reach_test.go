package resource

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func ingestAdmitAll() *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
}

func ingestConnectionTarget() graphquery.Target {
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "conn-1"}, Reference: nil}
}

func TestIngestReachNamesTheTypesOfAConnectedConnectionAndNothingElse(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	ingestBaselineOfBoth(t, rig)

	reach, err := rig.ingest.reach(testInvocationContext(), ingestAdmitAll(), ingestConnectionTarget())

	require.NoError(t, err)
	assert.Equal(t, graphhistory.Environment("env-1"), reach.Environment)
	assert.ElementsMatch(t, []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}, reach.Allow)
	located, found := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "pod-1"})
	require.True(t, found)
	assert.Equal(t, "p1", located.PluginID)
	assert.Equal(t, "conn-1", located.Route.Connection)
	assert.Equal(t, "pod-1", located.Reference.Address.ID)
	assert.Equal(t, "pods", located.Reference.Address.Type)
	assert.Equal(t, "p1", located.Reference.Address.Provider)
	assert.NotEmpty(t, located.Reference.Address.Authority, "the authority of the connection's own session names the resource")
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-other", Type: "pods", Scope: "", Name: "pod-1"})
	assert.False(t, found, "a resource of another environment is not named")
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "events", Scope: "", Name: "e"})
	assert.False(t, found, "nor one of a type that was not reached")
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "not a scope key=%zz", Name: "pod-1"})
	assert.False(t, found)
}

func TestIngestReachLeavesOutATypeTheBoundaryRefuses(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	ingestBaselineOfBoth(t, rig)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.ResourceType == "nodes" {
			return errors.New("denied")
		}
		return nil
	}))

	reach, err := rig.ingest.reach(testInvocationContext(), boundary, ingestConnectionTarget())

	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: ""}}, reach.Allow, "the caller may read the pods and not the nodes")
}

func TestIngestReachSaysWhyAConnectionHasNoHistory(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	boundary := ingestAdmitAll()

	_, err := rig.ingest.reach(testInvocationContext(), boundary, ingestConnectionTarget())
	assert.Equal(t, "UNAVAILABLE", ingestErrorCode(err), "a connection that is not connected is read by nobody")

	ingestBaselineOfBoth(t, rig)
	events := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p1", Authority: "a", Type: "events", Scope: nil, ID: "e"}, Incarnation: nil}
	target := ingestConnectionTarget()
	target.Reference = &events
	_, err = rig.ingest.reach(testInvocationContext(), boundary, target)
	assert.Equal(t, "NOT_FOUND", ingestErrorCode(err), "a type that was not recorded has no history")

	var inert *GraphIngest
	_, err = inert.reach(testInvocationContext(), boundary, ingestConnectionTarget())
	assert.Equal(t, "NOT_FOUND", ingestErrorCode(err), "a host without an ingest records nothing")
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
