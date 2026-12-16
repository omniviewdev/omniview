package resource

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// These are the guarantees of a live walk that hold whatever the plugin and the person do while it reads: what it names to a caller is still the caller's to be told, what it
// keeps of what it read is forgotten with the thing, and a catalog that changes under it is not read as the catalog it began with.

// walkOver runs a live walk of the holder of the connection, which the members named in the sources are owned by, and settles it: the first population the sources are asked
// for is the members, and the test says which of them the plugin lists.
func walkOver(t *testing.T, ctrl *controller, provider *refusingMemberProvider, request graphquery.LiveRequest, members ...string) (graphquery.LiveNeighbourhood, error) {
	t.Helper()
	type outcome struct {
		answer graphquery.LiveNeighbourhood
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), request)
		done <- outcome{answer, err}
	}()
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	observations := make([]resourcev2.SourceObservation, 0, len(members))
	for _, id := range members {
		observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, id, "holder"))})
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	select {
	case result := <-done:
		return result.answer, result.err
	case <-time.After(30 * time.Second):
		t.Fatal("the live walk did not settle")
		return graphquery.LiveNeighbourhood{}, nil
	}
}

func TestGraphLivePathCannotRuleOutAChainThroughAnUnreadHolder(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"}
	provider.GetRelationshipsFunc = ownedByName
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	from := sourceTestRecord(peer.Target, "a", "").Reference
	to := sourceTestRecord(peer.Target, "c", "").Reference
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationPath, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &from},
		Up: 2, Down: 2, Admit: func(context.Context, resourcev2.ResourceReference) error { return nil },
	}
	done := make(chan struct{})
	var path graphquery.Path
	var err error
	go func() {
		defer close(done)
		path, err = NewGraphLive(ctrl, ctrl.boundary).Path(testInvocationContext(), request, to)
	}()
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, "a", ""))},
		{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, "c", ""))},
	}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	select {
	case <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the path search did not finish")
	}
	assert.False(t, path.Found)
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, path.Coverage.Unread)
	assert.True(t, path.Truncation.Truncated)
	assert.Contains(t, path.Truncation.Causes, graphquery.CauseScan)
}

// revokingProvider is a plugin that refuses to list one type, and whose refusal is the moment that the caller loses the permission to read it.
type revokingProvider struct {
	*refusingMemberProvider
	revoke func()
}

func (p *revokingProvider) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	if request.Target.Type == p.refused {
		p.revoke()
	}
	return p.refusingMemberProvider.OpenSourceStream(ctx, request)
}

// A type that the plugin refused to list is named in the answer, with why. It is named to a caller that may read it: the permission is asked again before the answer is made, as it
// is of every population the walk read, and a caller that lost it meanwhile is refused and told nothing of the type.
func TestGraphLiveRechecksATypeThePluginRefusedBeforeNamingIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var revoked atomic.Bool
	provider := &revokingProvider{
		refusingMemberProvider: &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"},
		revoke:                 func() { revoked.Store(true) },
	}
	provider.GetRelationshipsFunc = ownedByName
	registerMockPlugin(ctrl, "p1", provider)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if revoked.Load() && target.ResourceType == "native::Pod" {
			return resourcev2.NewError("FORBIDDEN", "The permission to read this was revoked.")
		}
		return nil
	}))
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "holder", "").Reference

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Down: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})

	require.True(t, revoked.Load(), "the plugin was asked to list the type, and refused")
	require.Error(t, err, "a caller that lost the permission to read the type is refused")
	assert.Empty(t, answer.Unread, "and the type is not named to it")
}

// A walk bounded to two nodes whose second child the caller may not be shown answers with the resource and its first child, and says that nothing was cut: what a walk counts toward
// its bounds, and what its truncation says, is what the caller may see, so that a resource that is refused is not told to exist by the bound that its being there would cut.
func TestGraphLiveCountsOnlyWhatTheCallerMayBeShownTowardItsBounds(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "holder", "").Reference
	var asked []string
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Down: 1, MaxNodes: 2,
		Admit: func(_ context.Context, reference resourcev2.ResourceReference) error {
			asked = append(asked, reference.Address.ID)
			if reference.Address.ID == "member-1" {
				return resourcev2.NewError("FORBIDDEN", "The caller may not read this.")
			}
			return nil
		},
	}

	answer, err := walkOver(t, ctrl, provider, request, "member-0", "member-1")

	require.NoError(t, err)
	named := make([]string, 0, len(answer.Nodes))
	for _, node := range answer.Nodes {
		named = append(named, node.Resource.Reference.Address.ID)
	}
	assert.Equal(t, []string{"holder", "member-0"}, named, "the resource and the one child the caller may be shown")
	assert.False(t, answer.Truncation.Truncated, "the child that is refused is not one more node than the bound holds")
	assert.NotContains(t, asked, "holder", "the resource that the call names is not asked")
	assert.Contains(t, asked, "member-1", "and a resource of the walk is asked before it is counted")
}

// The edges a member holds are charged to the walk as they are read, and given back when the member is forgotten, so that a selector that selects a great many members is bound
// by what the walk may hold before any of what it found is cut for the answer.
func TestGraphLiveChargesTheEdgesItHoldsToTheMetadataOfTheWalk(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	w := &liveWalk{live: NewGraphLive(ctrl, nil), graph: newLiveGraph(), edgeBytes: map[graphhistory.Ref]int{}}
	holder := graphhistory.Ref{Environment: liveEnvironment, Type: "native::Pod", Scope: "", Name: "selecting"}
	edgesTo := func(count int) []graphhistory.Edge {
		edges := make([]graphhistory.Edge, count)
		for i := range edges {
			target := graphhistory.Ref{Environment: liveEnvironment, Type: "native::Peer", Scope: "", Name: fmt.Sprintf("peer-%d", i)}
			edges[i] = graphhistory.Edge{Relationship: "exposes", Sense: graphhistory.SenseForward, Label: "", Target: target, Origin: "test"}
		}
		return edges
	}

	require.NoError(t, w.holdEdges(holder, edgesTo(1000)))
	held := w.metadataUsed
	assert.GreaterOrEqual(t, held, 1000*liveEdgeBytes, "a thousand edges are charged to the metadata of the walk")
	require.NoError(t, w.holdEdges(holder, edgesTo(10)))
	assert.Less(t, w.metadataUsed, held, "a member that holds fewer edges is charged for fewer")
	w.dropEdges(holder)
	assert.Zero(t, w.metadataUsed, "and nothing for a member that is forgotten")

	require.True(t, ctrl.graphMetadata.reserve(maxGraphAggregateMetadataBytes))
	err := w.holdEdges(holder, edgesTo(1))
	require.Error(t, err, "edges that the walk may not hold are not held")
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	ctrl.graphMetadata.release(maxGraphAggregateMetadataBytes)
}

// A member that a selector selects and that no source lists any more is gone from the graph, not only a member that held edges of its own: what a selector selects is what the
// sources list now.
func TestGraphLiveForgetsAMemberThatWasOnlyEverSelectedWhenItIsNoLongerListed(t *testing.T) {
	const typ = "native::Peer"
	address := resourcev2.ResourceAddress{Provider: "p1", Authority: "authority", Type: typ, Scope: nil, ID: "candidate"}
	header := &sourceMemberHeader{key: "candidate-key", reference: resourcev2.ResourceReference{Address: address}}
	ref := refOf(address)
	w := &liveWalk{
		candidates: map[string]bool{typ: true}, observed: map[graphhistory.Ref]*sourceMemberHeader{ref: header}, index: graphextract.NewIndex(), graph: newLiveGraph(),
	}
	w.index.Put(graphextract.Candidate{Type: typ, Scope: ref.Scope, Name: ref.Name, Labels: map[string]string{"app": "web"}})
	w.index.Cover(typ, graphextract.Coverage{All: true, Scopes: nil})
	holder := graphextract.Holder{Type: "native::Pod", Key: "selecting-pod"}
	want := graphextract.Selection{Type: typ, Scope: ref.Scope, Selector: graphextract.MatchLabels(map[string]string{"app": "web"})}
	selected, _, covered := w.index.Select(holder, "origin", want, 10)
	require.True(t, covered)
	require.Equal(t, []string{"candidate"}, selected, "the selector selects the member while it is listed")

	w.retire(map[string]sourceMember{})

	assert.Empty(t, w.observed, "the member is not one the walk has listed any more")
	selected, total, covered := w.index.Select(holder, "origin", want, 10)
	require.True(t, covered)
	assert.Empty(t, selected, "and what it was selected by is not selected by it")
	assert.Zero(t, total)
}

// A new revision of the catalog that makes a type declare a relation for its links changes what the members of the type are read for. The walk began with the revision it was
// given, and is not carried on as if the declarations were unchanged: a derived link of the new revision would be missing from what it says.
func TestGraphLiveIsNotCarriedOnOverACatalogThatDeclaresLinksItDidNotRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "holder", "").Reference
	ctx := testInvocationContext()
	walk, err := NewGraphLive(ctrl, nil).newWalk(ctx, graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Down: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
	})
	require.NoError(t, err)
	defer walk.close()
	unchanged := walk.catalog
	unchanged.Revision = "r-unchanged"
	changed := walk.catalog
	changed.Revision = "r-links"
	changed.Types = slices.Clone(walk.catalog.Types)
	at := slices.IndexFunc(changed.Types, func(descriptor resourcev2.ResourceType) bool { return descriptor.Type == "native::Peer" })
	require.GreaterOrEqual(t, at, 0)
	changed.Types[at].Links = []string{resourcev2.LinkRelationOwns}

	require.NoError(t, walk.sameDeclarations(ctx, unchanged), "a revision that changes nothing the walk reads does not end it")
	err = walk.sameDeclarations(ctx, changed)

	require.Error(t, err)
	assert.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
}
