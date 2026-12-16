package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestGraphLiveSidebarRejectsInvalidCatalogBeforeReadingSelectedType(t *testing.T) {
	set := liveTestSources(t, true)
	set.provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := set.catalog(ctx, request)
		// The selected type is valid. Two other types conflict.
		catalog.Types[2].Type = catalog.Types[1].Type
		return catalog, err
	}
	query := set.sidebar(false)
	query.Count.Types = set.types[:1]
	_, err := set.live.Find(set.context(t, graphquery.OperationFind), set.scope.Principal(), query)
	require.Error(t, err)
	require.Zero(t, set.coldReads.Load())
}

// Deliver the provider's refusal through the session's normal receive-error path,
// synchronously at a point in the read chosen by each test.
func (s *currentDataset) refusal(t *testing.T, open scriptedSourceOpen) func() {
	t.Helper()
	sc := s.ctrl.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	for _, session := range sc.sessions {
		if session.target.Type == open.request.Target.Type && scopeSame(session.target.Scope, open.request.Target.Scope) {
			return func() {
				session.receiveError(open.request.Generation, nil, resourcev2.NewError("FORBIDDEN", "Provider access revoked."))
			}
		}
	}
	t.Fatal("missing open session")
	return nil
}

func TestGraphLiveFindDiscardsRefusedCandidatesAndRefillsItsPage(t *testing.T) {
	set := liveTestSources(t, false)
	refuse := set.refusal(t, set.list(t, "children", 1))
	set.list(t, "owners", 1)
	ctx := set.context(t, graphquery.OperationFind)
	request := graphquery.LiveRequest{Target: set.connection, Operation: graphquery.OperationFind}
	request.Admit = func(_ context.Context, ref resourcev2.ResourceReference) error {
		if ref.Address.Type == "children" {
			// The visitor receives a candidate, then its snapshot refuses to commit.
			refuse()
		}
		return nil
	}
	page, err := NewGraphLive(set.ctrl, set.boundary).Find(ctx, request, graphquery.FindRequest{Target: set.connection, Limit: 1})
	require.NoError(t, err)
	require.Len(t, page.Matches, 1)
	require.Equal(t, "owners", page.Matches[0].Resource.Reference.Address.Type)
	require.Empty(t, page.Next)
	require.False(t, page.Truncation.Truncated)
	require.Len(t, page.Coverage.Unread, 1)
	require.Equal(t, "children", page.Coverage.Unread[0].Type)
	require.Equal(t, graphquery.UnreadRefused, page.Coverage.Unread[0].Reason)
}

func TestGraphLiveRefusedPopulationCannotProjectVisitedMembers(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 1)
	refuse := set.refusal(t, set.list(t, "children", 1))
	ctx := set.context(t, graphquery.OperationNeighbourhood)
	request := graphquery.LiveRequest{
		Target: set.target(set.pools, "member-00000"), Operation: graphquery.OperationNeighbourhood, Down: 1,
		Admit: func(_ context.Context, ref resourcev2.ResourceReference) error {
			if ref.Address.Type == "children" {
				refuse()
			}
			return nil
		},
	}
	walk, err := NewGraphLive(set.ctrl, set.boundary).newWalk(ctx, request)
	require.NoError(t, err)
	defer walk.close()
	answer, err := walk.run(ctx)
	require.NoError(t, err)
	require.Len(t, answer.Unread, 1)
	require.Equal(t, graphquery.UnreadRefused, answer.Unread[0].Reason)
	require.Len(t, answer.Nodes, 1)
	require.Empty(t, answer.Edges, "a revoked member's edge must not appear under partial coverage")
	require.Zero(t, walk.memberMetadataCharge, "a revoked listing must not consume later levels' metadata budget")
}

func TestGraphLiveSidebarDoesNotTrustBestEffortContinuity(t *testing.T) {
	set := liveTestSources(t, false)
	set.bestEffort = true
	set.list(t, "owners", 2)
	set.provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		// The provider removed one row but its best-effort stream omitted the change.
		return liveCountPage("exact", "1"), nil
	}
	query := graphquery.FindRequest{Target: set.connection, Count: &graphquery.FindCount{Types: []string{"owners"}}}
	out, err := set.live.Find(set.context(t, graphquery.OperationFind), set.scope.Principal(), query)
	require.NoError(t, err)
	require.Len(t, out.Counts, 1)
	require.Equal(t, &graphquery.Count{N: 1}, out.Counts[0].Count)
}

func TestGraphLiveSidebarRejectsCoverRevokedDuringAnotherList(t *testing.T) {
	set := liveTestSources(t, false)
	refuse := set.refusal(t, set.list(t, "owners", 2))
	var listed []string
	set.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		listed = append(listed, request.Target.Type)
		refuse()
		return liveCountPage("exact", "1"), nil
	}
	query := graphquery.FindRequest{Target: set.connection, Count: &graphquery.FindCount{Types: []string{"owners", "children"}}}
	out, err := set.live.Find(set.context(t, graphquery.OperationFind), set.scope.Principal(), query)
	require.Equal(t, []string{"children"}, listed)
	require.Error(t, err)
	require.Empty(t, out.Counts)
}

func TestGraphLiveSidebarSharesScopedWorkIncludingRejectedRows(t *testing.T) {
	set := liveTestSources(t, true)
	types := set.types[:3]
	set.list(t, types[0], 4) // Two matching and two rejected rows, all four charged.
	for _, typ := range types[1:] {
		set.listRows(t, typ, 4, func(open scriptedSourceOpen, kind string, id int) resourcev2.SourceObservation {
			return liveDatasetRow(open, kind, 2*id) // Every row matches; iteration order doesn't matter.
		})
	}
	ctx := set.context(t, graphquery.OperationFind)
	request := graphquery.LiveRequest{Target: set.connection, Operation: graphquery.OperationFind}
	walk, err := NewGraphLive(set.ctrl, set.boundary).prepareWalk(ctx, request, false)
	require.NoError(t, err)
	defer walk.close()
	out, err := walk.countTypes(ctx, types, set.sidebar(true).Scope, 6)
	require.NoError(t, err)
	require.Len(t, out.Counts, 3)
	require.Equal(t, &graphquery.Count{N: 2}, out.Counts[0].Count)
	require.Equal(t, &graphquery.Count{N: 2, AtLeast: true}, out.Counts[1].Count)
	require.Equal(t, &graphquery.Count{AtLeast: true}, out.Counts[2].Count)
	require.Contains(t, out.Truncation.Causes, graphquery.CauseScan)
	out, err = walk.countTypes(ctx, types, nil, 0)
	require.NoError(t, err)
	require.False(t, out.Truncation.Truncated)
	for _, row := range out.Counts {
		require.Equal(t, &graphquery.Count{N: 4}, row.Count, "an exact scope needs no scan")
	}
	require.Zero(t, set.coldReads.Load())
}
