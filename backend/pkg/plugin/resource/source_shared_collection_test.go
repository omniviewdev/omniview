package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// recorded is a list that the host records and one page reads: they are one session, whose first upstream is given.
func recorded(t *testing.T, rig *audienceRig, page context.Context) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	require.NoError(t, rig.ctrl.sources.attachReadInterest(rig.ingest(t)))
	view := openReader(page, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
	synctest.Wait()
	opens, _ := rig.provider.drain()
	require.Len(t, opens, 1)
	snapshot(opens[0], "r1")
	synctest.Wait()
	require.Equal(t, []string{"r1"}, rig.rows(t, view))
	return view, opens[0]
}

// The record that the host keeps of a list has no gap that a page made: a page's refresh tells the page the rows that the session holds, which are the source's now, and reads the source
// again only when the stream is gone.
func TestAPageThatRefreshesLeavesTheStreamTheHostRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		view, upstream := recorded(t, rig, ctx)
		told := len(rig.events.EventsWithKey(view.ViewID))
		time.Sleep(sourceRunRefreshInterval)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.False(t, streamClosed(upstream))
		var kinds []string
		for _, emitted := range rig.events.EventsWithKey(view.ViewID)[told:] {
			kinds = append(kinds, requireSourceViewEvent(t, emitted).Kind)
		}
		require.Equal(t, []string{viewdata.KindReset, "snapshot", "snapshotEnd"}, kinds, "the page is told the rows again")

		sourceSend(upstream.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "gone"}})
		synctest.Wait()
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "a session that failed has no stream to keep")
	})
}

// A page keeps a session that failed open, and nothing reads its source again by itself. The host, which tries a type again until it can record it, does so for the page too.
func TestAReaderThatJoinsASessionThatFailedHasItsSourceReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		view, upstream := recorded(t, rig, ctx)
		sourceSend(upstream.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "gone"}})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)

		again := rig.ingest(t)
		synctest.Wait()
		require.Same(t, rig.sessionOf(view), again.session)
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r2")
		synctest.Wait()
		require.Equal(t, []string{"r2"}, rig.rows(t, view), "the page has its rows again with no retry of its own")
	})
}

// A revision of the catalog ends what the search of a window knows from a session. The host's stream is not closed to prove it again: it goes on under the same contract.
func TestACatalogRevisionLeavesTheStreamTheHostRecordsAndTheSearchOfItsPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		rig := newAudienceRig(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		window, ctx := rig.window(t)
		search := NewObservedResourceSearch(rig.ctrl, window)
		_, upstream := recorded(t, rig, ctx)
		require.Len(t, searchObserved(t, search, "r1", ObservedResourceScope{}).Hits, 1)

		catalog = searchRecoveryCatalog(t, epoch, "renamed")
		catalog.Types[0].DisplayName = "Renamed Pods"
		_, _, err := rig.ctrl.ObserveCatalog(ctx, "p1", rig.target.Target.Route)
		require.NoError(t, err)
		synctest.Wait()
		require.False(t, streamClosed(upstream))
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.Len(t, searchObserved(t, search, "r1", ObservedResourceScope{}).Hits, 1)
		upserted(upstream, observationsOf(upstream.request.Target, "r2")[0])
		synctest.Wait()
		require.Len(t, searchObserved(t, search, "r2", ObservedResourceScope{}).Hits, 1, "and what the stream tells next is found")
	})
}

// A list that is read once is the reader's own. A page may hold one for hours: a listing that the host makes later is not answered from it, nor is one held back by its failure.
func TestAListReadOnceForAPageAnswersNoListingOfTheHost(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "finished", true: "failed"}[failed], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				binding := resourcesBindingOf(rig.target)
				binding.Updates = viewdata.UpdatesNone
				openReader(ctx, t, rig, binding, viewdata.Reader{})
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Len(t, opens, 1)
				if failed {
					sourceSend(opens[0].stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "gone"}})
				} else {
					snapshot(opens[0], "old")
				}
				synctest.Wait()

				admitted, err := rig.ctrl.admit(ctx, viewdata.OperationOpen, readTarget("p1", rig.target.Target))
				require.NoError(t, err)
				listing, err := rig.ctrl.sources.acquire(admitted, "p1", rig.target.Target, "none")
				require.NoError(t, err)
				defer rig.ctrl.sources.releaseInterest(listing)
				synctest.Wait()
				opens, _ = rig.provider.drain()
				require.Len(t, opens, 1)
			})
		})
	}
}
