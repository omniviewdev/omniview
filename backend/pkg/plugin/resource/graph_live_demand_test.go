package resource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The bounds and the ownership of what a live walk reads are held here: what it acquires is what the walk needs and no more, what it retains is charged to the limits of the live
// graph, and what it holds is released when it ends or is cancelled.

func TestGraphLiveAggregateRetentionPressureFailsOnlyGraph(t *testing.T) {
	ctrl, events := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = demandFieldRelationships
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	view := sourceTestOpen(t, ctrl, target)
	defer func() { _ = ctrl.closeView(testInvocationContext(), "p1", view.ViewID) }()
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	record := sourceTestRecord(target.Target, "pod", "")
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, view.ViewID, func(event viewdata.Event) bool {
		return event.Kind == "snapshotEnd" && event.Status != nil && event.Status.State == "following"
	})
	require.True(t, ctrl.graphRetained.reserve(maxGraphAggregateRetainedBytes))

	edges, err := liveRelated(testInvocationContext(), NewGraphLive(ctrl, nil), relatedNode{PluginID: "p1", Reference: record.Reference, Route: target.Target.Route}, "outgoing")

	require.Error(t, err)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	require.Empty(t, edges)
	ctrl.graphRetained.release(maxGraphAggregateRetainedBytes)
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, "next", ""))}}}}})
	waitSourceView(t, events, view.ViewID, func(event viewdata.Event) bool { return event.Kind == "changes" && len(event.Upserts) == 1 })
}

func TestGraphLiveNeighbourhoodPreservesCompleteNative20KCorpusAndBoundsTheAnswer(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = demandFieldRelationships
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "worker", "").Reference
	type outcome struct {
		answer graphquery.LiveNeighbourhood
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, err := NewGraphLive(ctrl, nil).Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
			Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Up: 1, Down: 0,
			MaxNodes: graphquery.MaxNeighbourhoodNodes,
		})
		done <- outcome{answer, err}
	}()
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	require.Equal(t, "native::Pod", open.request.Target.Type)
	for start := 0; start < 20000; start += 16 {
		observations := make([]resourcev2.SourceObservation, 0, 16)
		for id := start; id < start+16; id++ {
			record := demandRecord(t, open.request.Target, fmt.Sprintf("pod-%05d", id), "worker")
			observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)})
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))

	select {
	case result := <-done:
		require.NoError(t, result.err)
		require.Len(t, result.answer.Nodes, graphquery.MaxNeighbourhoodNodes, "the root and the first of its holders: no more than a neighbourhood holds")
		require.Len(t, result.answer.Edges, graphquery.MaxNeighbourhoodNodes-1)
		require.True(t, result.answer.Truncation.Truncated)
		require.Equal(t, []graphquery.Cause{graphquery.CauseNodes, graphquery.CauseFanOut}, result.answer.Truncation.Causes, "the root has more holders than a walk follows, and more than a neighbourhood holds")
		for _, edge := range result.answer.Edges {
			require.Equal(t, root.Address, result.answer.Nodes[edge.Target].Resource.Reference.Address)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("complete native 20k graph query did not settle")
	}
	require.Empty(t, provider.opens, "field relationships must not acquire target inventory")
	keepNoneIdle(ctrl)
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("the walk retained native work")
	}
}

// A live walk reads as the audience of the caller it runs for: the walk of window A reads the session that window B's open view reads (one person, one session), and the walk
// leaving takes A out of the session and nothing of B's: its view and its stream stay.
func TestGraphLiveWalkSharesThePersonsSessionWithAnotherWindowsViewAndLeavingKeepsIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = demandFieldRelationships
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := demandRecord(t, target.Target, "pod", "peer")
	a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() {
		ctrl.RetireSourceOwner(a.Principal().Owner())
		ctrl.RetireSourceOwner(b.Principal().Owner())
	})
	bctx := b.Context(t.Context())
	view, err := ctrl.openView(bctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	demandSnapshot(open, record)
	require.NoError(t, ctrl.syncView(bctx, "p1", view.ViewID))

	done := demandRelated(a.Context(t.Context()), NewGraphLive(ctrl, nil), relatedNode{PluginID: "p1", Reference: record.Reference, Route: target.Target.Route}, "outgoing")
	require.Len(t, demandRelatedDone(t, done), 1)
	require.Empty(t, provider.opens, "the walk of one window reads the session of the person: no second upstream opens")
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 1)
	for _, session := range ctrl.sources.sessions {
		require.False(t, session.hasOwner(a.Principal().Owner()), "the walk left the session when it ended")
		require.True(t, session.hasOwner(b.Principal().Owner()))
	}
	require.NotNil(t, ctrl.sources.views[view.ViewID], "and B's view is still open")
	ctrl.sources.mu.Unlock()
	require.False(t, streamClosed(open), "the walk ending did not close the session that B reads")
}

func TestGraphLiveTwoOwnersReleaseIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		provider := demandOwnershipTestProvider()
		provider.GetRelationshipsFunc = demandFieldRelationships
		registerMockPlugin(ctrl, "p1", provider)
		target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
		record := demandRecord(t, target.Target, "pod", "peer")
		live := NewGraphLive(ctrl, nil)
		root := relatedNode{PluginID: "p1", Reference: record.Reference, Route: target.Target.Route}
		first, cancel := context.WithCancel(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
		defer cancel()
		second := invocation.NewScope(invocation.KindWindow).Context(t.Context())
		canceled := demandRelated(first, live, root, "outgoing")
		kept := demandRelated(second, live, root, "outgoing")
		remaining := sourceNextOpen(t, provider.scriptedSourceProvider)

		// The open proves only that one walk arrived. Wait for both to be reading the same session before either leaves.
		synctest.Wait()
		require.Len(t, ctrl.sources.sessions, 1)
		for _, session := range ctrl.sources.sessions {
			require.Len(t, session.ownerSet(), 2)
		}

		cancel()
		require.ErrorIs(t, (<-canceled).err, context.Canceled)
		synctest.Wait()
		require.False(t, streamClosed(remaining), "one owner going stopped the source of the other")
		require.Empty(t, provider.opens, "the two walks read one upstream")
		demandSnapshot(remaining, record)
		require.Len(t, demandRelatedDone(t, kept), 1)
		keepNoneIdle(ctrl)
		synctest.Wait()
		require.True(t, streamClosed(remaining), "the walk that ended kept its source")
	})
}

func TestGraphLiveSaysWhichTypesThePluginRefusedToListAndWalksWhatItCan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"}
	provider.GetRelationshipsFunc = ownedByName
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "holder", "").Reference

	answer, err := NewGraphLive(ctrl, nil).Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Down: 1,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})

	require.NoError(t, err, "a type that the plugin refuses fails nothing: the walk goes on and says what it could not read")
	require.Len(t, answer.Nodes, 1)
	require.Empty(t, answer.Edges)
	require.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, answer.Unread)
}

// Every population a walk reads is admitted again for the operation of the call, as the principal that made the call, and not as the host: a type the caller may not read stops the walk
// before it starts a source.
func TestGraphLivePopulationUsesOriginalOperationAndRejectsDeniedScope(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ != "native::Pod" {
			return nil, nil
		}
		return []resourcev2.RelationshipDescriptor{{Type: resourcev2.RelUses, TargetType: "native::Peer", Extractor: &resourcev2.RelationshipExtractor{Method: "labelSelector", FieldPath: "spec.selector"}}}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := sourceTestRecord(target.Target, "pod", "")
	original := invocation.NewScope(invocation.KindWindow)
	seen := false
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		require.Equal(t, original.Principal(), p)
		require.NotEqual(t, "viewdata.Open", operation)
		if target.ResourceType == "native::Peer" {
			seen = true
			require.Equal(t, graphquery.OperationNeighbourhood, operation)
			return errors.New("peer denied")
		}
		return nil
	}))
	ctrl.boundary = boundary

	answer, err := NewGraphLive(ctrl, boundary).Neighbourhood(original.Context(context.Background()), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &record.Reference}, Down: 1,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})

	require.Error(t, err)
	require.Empty(t, answer.Edges)
	require.True(t, seen)
	require.Empty(t, provider.opens, "a denied plan must not start any populations")
}

// A plugin without the relationships feature has nothing for a walk to read: a window tells that apart from a read that failed.
func TestGraphLiveOfAPluginWithoutRelationshipsSaysTheKindIsOutsideTheGraph(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	registerMockPlugin(ctrl, "p1", plainProvider{ResourceProvider: provider, getter: provider})
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := sourceTestRecord(target.Target, "pod", "")

	_, err := NewGraphLive(ctrl, nil).Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &record.Reference}, Up: 1, Down: 1,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})

	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	require.Equal(t, graphquery.ReadOutsideGraph, graphquery.ReadReasonOf(err))
}

// A declaration the host does not take is said, once for the catalog and by its relation alone, so that its author finds out why a link is missing.
func TestGraphLiveLogsTheDeclarationsItLeavesOutOncePerCatalog(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	logs, logger := recordingLogger()
	ctrl.logger = logger
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
		return []resourcev2.RelationshipDescriptor{reachField("other.holds", "native::Peer", "name")}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := sourceTestRecord(target.Target, "pod-name-that-stays-out", "")
	live := NewGraphLive(ctrl, nil)
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &record.Reference}, Up: 1, Down: 1,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	}

	for range 2 {
		_, err := live.Neighbourhood(testInvocationContext(), request)
		require.NoError(t, err)
	}

	var told []string
	for _, line := range loggedLines(logs) {
		if strings.Contains(line, "relationship declarations") {
			told = append(told, line)
		}
	}
	require.Len(t, told, 1)
	require.Contains(t, told[0], "other.holds")
	require.Contains(t, told[0], "p1")
	require.NotContains(t, told[0], "pod-name-that-stays-out")
}

// A connection whose types declare no relationships has nothing for a walk to read: it acquires no population, and says so with an answer of the resource alone.
func TestGraphLiveKnownNoDeclarationsDoesNotAcquireObjectInventory(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
		return nil, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := sourceTestRecord(target.Target, "pod", "")

	answer, err := NewGraphLive(ctrl, nil).Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &record.Reference}, Up: 1, Down: 1,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})

	require.NoError(t, err)
	require.Len(t, answer.Nodes, 1)
	require.Empty(t, answer.Edges)
	require.Empty(t, provider.opens, "positive empty declaration metadata does not need object acquisition")
}
