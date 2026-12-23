package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The stream is the only source of rows. An independent enumeration would see a different revision.
type pageRig struct {
	*audienceRig
	reads atomic.Int32
}

func newPageRig(t *testing.T) *pageRig {
	t.Helper()
	rig := &pageRig{audienceRig: newAudienceRig(t, nil)}
	rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		rig.reads.Add(1)
		return resourcev2.SourcePage{Records: []resourcev2.Record{sourceTestRecord(request.Target, "newer", "")}, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: "bestEffort"}, nil
	}
	return rig
}

func (r *pageRig) open(ctx context.Context, t *testing.T, first viewdata.First, projection viewdata.Projection) viewdata.Opened {
	t.Helper()
	binding := resourcesBindingOf(r.target)
	binding.First = first
	arm := r.ctrl.ViewArm()
	view, err := arm.Open(ctx, binding, viewdata.Reader{Projection: projection})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, view.ViewID))
	return view
}

func (r *pageRig) upstream(t *testing.T) scriptedSourceOpen {
	t.Helper()
	synctest.Wait()
	opens, _ := r.provider.drain()
	require.Len(t, opens, 1)
	return opens[0]
}

func stagePage(open scriptedSourceOpen, ids ...string) {
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, ids...)}})
	synctest.Wait()
}

func (r *pageRig) eventsOf(t *testing.T, view viewdata.Opened) []viewdata.Event {
	t.Helper()
	var events []viewdata.Event
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		events = append(events, requireSourceViewEvent(t, emitted))
	}
	return events
}

func idsOf(records []viewdata.ViewRecord) []string {
	ids := make([]string, len(records))
	for i, record := range records {
		ids[i] = record.Record.Reference.Address.ID
	}
	return ids
}

func TestFirstPageComesOnlyFromTheStagedSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		read := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
		rig.ctrl.sources.now = func() time.Time { return read }
		scope, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		upstream := rig.upstream(t)
		require.Zero(t, rig.reads.Load(), "the page must not start a second provider read")
		require.Empty(t, rig.eventsOf(t, view))
		stagePage(upstream, "r3", "r1", "r2")
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(events))
		page := events[0]
		require.Equal(t, "1", page.Sequence)
		require.Equal(t, []string{"r3", "r1", "r2"}, idsOf(page.Records))
		require.Equal(t, "snapshotting", page.Status.State)
		require.Equal(t, resourcev2.Count{Kind: "unknown"}, page.Status.Count)
		key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), resourcesBindingOf(rig.target), graphquery.DetailTrimmed)
		require.NoError(t, err)
		require.Equal(t, viewdata.DataState{
			Phase: viewdata.PhaseLoading, Freshness: viewdata.FreshnessStale, Coverage: viewdata.CoveragePartial, AsOf: read,
			Source: viewdata.StateSource{Owner: viewdata.OwnerSessions, Key: key.String()},
		}, *page.State)
		stagePage(upstream, "r4")
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, view.ViewID))
		synctest.Wait()
		require.Len(t, rig.eventsOf(t, view), 1, "neither another frame nor a second Sync repeats a page")
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		after := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage, "snapshot", "snapshotEnd"}, kindsOf(after))
		require.NotEqual(t, page.ViewGeneration, after[1].ViewGeneration)
		require.Equal(t, "1", after[1].Sequence)
		require.Equal(t, []string{"r1", "r2", "r3", "r4"}, slices.Sorted(slices.Values(idsOf(after[1].Records))))
		for _, row := range page.Records {
			i := slices.IndexFunc(after[1].Records, func(r viewdata.ViewRecord) bool { return r.Key == row.Key })
			require.GreaterOrEqual(t, i, 0)
			require.Equal(t, row.Record, after[1].Records[i].Record)
		}
		require.Equal(t, viewdata.PhaseReady, after[2].State.Phase)
		require.Equal(t, viewdata.CoverageComplete, after[2].State.Coverage)
		require.Zero(t, rig.reads.Load())
	})
}

func TestFirstSyncAfterSourceCompletionDeliversOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		view, err := arm.Open(ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err)
		snapshot(rig.upstream(t), "pod")
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, view))

		require.NoError(t, arm.Sync(ctx, view.ViewID))
		synctest.Wait()
		events := rig.eventsOf(t, view)
		require.Len(t, events, 2)
		require.Equal(t, "snapshot", events[0].Kind)
		require.Equal(t, "pod", events[0].Records[0].Record.Reference.Address.ID)
		require.Equal(t, "snapshotEnd", events[1].Kind)
		require.Equal(t, events[0].ViewGeneration, events[1].ViewGeneration)
		time.Sleep(2 * viewdata.BatchInterval)
		synctest.Wait()
		require.Len(t, rig.eventsOf(t, view), 2)
	})
}

func TestFirstPageWaitsForSyncEvenWhenJoiningMidSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		_, cctx := rig.window(t)
		plain := rig.open(actx, t, viewdata.FirstNone, viewdata.Projection{})
		upstream := rig.upstream(t)
		arm := rig.ctrl.ViewArm()
		binding := resourcesBindingOf(rig.target)
		binding.First = viewdata.FirstPage
		before, err := arm.Open(bctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		stagePage(upstream, "r2", "r1")
		after, err := arm.Open(cctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()
		for _, v := range []viewdata.Opened{before, after, plain} {
			require.Empty(t, rig.eventsOf(t, v))
		}
		require.NoError(t, arm.Sync(bctx, before.ViewID))
		synctest.Wait()
		require.Empty(t, rig.eventsOf(t, after), "another window's Sync does not release this window's page")
		require.NoError(t, arm.Sync(cctx, after.ViewID))
		synctest.Wait()
		a, b := rig.eventsOf(t, before), rig.eventsOf(t, after)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(a))
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(b))
		require.Equal(t, []string{"r2", "r1"}, idsOf(a[0].Records))
		require.Equal(t, idsOf(a[0].Records), idsOf(b[0].Records))
		require.NotEqual(t, a[0].Records[0].Key, b[0].Records[0].Key)
		require.Empty(t, rig.eventsOf(t, plain))
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		warm := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()
		for _, v := range []viewdata.Opened{plain, warm} {
			require.Equal(t, []string{"snapshot", "snapshotEnd"}, kindsOf(rig.eventsOf(t, v)))
			require.Equal(t, []string{"r1", "r2"}, rig.rows(t, v))
		}
		require.Zero(t, rig.reads.Load())
	})
}

func TestFirstPageSizesTheProjectedEnvelopeAndKeepsStagingOwned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		cut := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{Fields: []string{"/name"}, Facts: []string{"tier"}, DisplayName: true})
		whole := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		upstream := rig.upstream(t)
		ids := []string{"r3", "r1", "r2"}
		observations := observationsOf(upstream.request.Target, ids...)
		// Just over one batch in the host's conservative JSON estimate, but only if the reader takes the extra field.
		blob := resourcev2.Value{Kind: "string", String: strings.Repeat("x", viewdata.BatchBytes/(len(ids)*jsonByteExpansion))}
		name := "not on a page"
		for i := range observations {
			observations[i].Record.Body.Map["extra"] = blob
			observations[i].DisplayName = &name
		}
		sourceSend(upstream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
		synctest.Wait()
		projected, full := rig.eventsOf(t, cut), rig.eventsOf(t, whole)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(projected))
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(full))
		require.Equal(t, ids, idsOf(projected[0].Records))
		require.Empty(t, projected[0].State.Truncated)
		require.Equal(t, ids[:2], idsOf(full[0].Records))
		require.Equal(t, viewdata.TruncationLimit, full[0].State.Truncated)
		for i, row := range projected[0].Records {
			require.Equal(t, map[string]resourcev2.Value{"name": {Kind: "string", String: ids[i]}}, viewdatatest.Exact(row.Record).Map)
			require.Equal(t, "partial", row.Record.Coverage.Kind)
			require.Equal(t, "complete", row.ProjectedFrom)
			require.Empty(t, row.DisplayName)
			require.Empty(t, row.Facts)
			require.Nil(t, row.Visuals)
		}
		for _, row := range full[0].Records {
			require.Contains(t, viewdatatest.Exact(row.Record).Map, "extra")
			require.Equal(t, "complete", row.Record.Coverage.Kind)
			require.Empty(t, row.DisplayName)
		}
		delete(observations[0].Record.Body.Map, "extra")
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		for _, event := range rig.eventsOf(t, whole) {
			if event.Kind == "snapshot" {
				for _, row := range event.Records {
					require.Contains(t, viewdatatest.Exact(row.Record).Map, "extra")
				}
			}
		}
		require.Equal(t, []string{"r1", "r2", "r3"}, rig.rows(t, whole))
	})
}

func TestFirstPageKeepsAnIndivisibleRowThatFitsOnTheWire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		upstream := rig.upstream(t)
		rows := observationsOf(upstream.request.Target, "wide", "next")
		// The sixfold escape bound exceeds a batch; the actual JSON fits.
		rows[0].Record.Body.Map["blob"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", viewdata.BatchBytes/jsonByteExpansion)}
		sourceSend(upstream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
		synctest.Wait()
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(events))
		require.Equal(t, []string{"wide"}, idsOf(events[0].Records))
		require.Equal(t, viewdata.TruncationLimit, events[0].State.Truncated)
	})
}

func TestFirstPageCutsOnlyReturnedRowsBeforeAdmittingReferences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		owner, ctx := rig.window(t)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, op string, target invocation.Target) error {
			if p.Owner() == owner.Principal().Owner() && op == viewdata.OperationOpen && target.Object == "beyond-limit" {
				return errReaderRefused
			}
			return nil
		}))
		arm := rig.ctrl.ViewArm()
		binding := resourcesBindingOf(rig.target)
		binding.First = viewdata.FirstPage
		view, err := arm.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		upstream := rig.upstream(t)
		ids := make([]string, sourceViewChunkRecords)
		for i := range ids {
			ids[i] = "row-" + strconv.Itoa(len(ids)-i)
		}
		for batch := range slices.Chunk(ids, defaultSourceMaxBatchItems) {
			stagePage(upstream, batch...)
		}
		stagePage(upstream, "beyond-limit")
		require.NoError(t, arm.Sync(ctx, view.ViewID))
		synctest.Wait()
		events := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(events))
		require.Equal(t, ids, idsOf(events[0].Records))
		require.Equal(t, viewdata.TruncationLimit, events[0].State.Truncated)
	})
}

func TestFirstPageCannotAdvanceAViewWhenEnqueueFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		binding.First = viewdata.FirstPage
		arm := rig.ctrl.ViewArm()
		opened, err := arm.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		upstream := rig.upstream(t)
		s := rig.sessionOf(opened)
		v := s.views[opened.ViewID]
		stagePage(upstream, "only")
		// The reader cannot reserve even the first record. The next successful delivery must start a fresh sequence.
		limit := v.transientLedger.limit()
		require.True(t, v.transientLedger.reserve(limit))
		require.NoError(t, arm.Sync(ctx, opened.ViewID))
		synctest.Wait()
		v.transientLedger.release(limit)
		require.Empty(t, v.generation)
		require.Zero(t, v.sequence)
		require.Empty(t, rig.eventsOf(t, opened))
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		events := rig.eventsOf(t, opened)
		require.Equal(t, []string{"snapshot", "snapshotEnd"}, kindsOf(events))
		require.Equal(t, "1", events[0].Sequence)
	})
}

func TestFirstPageAdmitsEachReferenceAtPublicationAndRetiresOnlyTheRefusedOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, op string, target invocation.Target) error {
			if p.Owner() == b.Principal().Owner() && op == viewdata.OperationOpen && target.Object == "protected" {
				return errReaderRefused
			}
			return nil
		}))
		allowed := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
		refused := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		upstream := rig.upstream(t)
		stagePage(upstream, "first", "protected")
		require.False(t, rig.hasView(refused))
		require.Empty(t, rig.delivered(t, refused))
		require.Equal(t, []string{"first", "protected"}, rig.delivered(t, allowed))
		require.True(t, rig.hasView(allowed))
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Empty(t, rig.delivered(t, refused))
		require.Equal(t, []string{"first", "protected"}, rig.rows(t, allowed))
	})
}

// Hold the native queue between publication and its recipient check.
type heldWindows struct {
	inner   viewdata.Windows
	entered chan struct{}
	release chan struct{}
}

func (w *heldWindows) WindowOf(owner string) (application.Window, error) {
	w.entered <- struct{}{}
	<-w.release
	return w.inner.WindowOf(owner)
}

// Return a switch that withdraws either the collection or only the second row.
func (r *pageRig) revocation(owner *invocation.Scope, deny string) func() {
	var refused atomic.Bool
	r.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, op string, target invocation.Target) error {
		if p.Owner() == owner.Principal().Owner() && op == viewdata.OperationOpen && refused.Load() &&
			(deny == "collection" && target.Object == "" || deny == "object" && target.Object == "r2") {
			return errReaderRefused
		}
		return nil
	}))
	return func() { refused.Store(true) }
}

func TestFirstPageRechecksTheReaderAndLiveBindingAtHandOff(t *testing.T) {
	for _, lose := range []string{"collection", "object", "generation", "epoch", "authority", "commit"} {
		t.Run(lose, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newPageRig(t)
				owner, ctx := rig.window(t)
				revoke := rig.revocation(owner, lose)
				held := &heldWindows{inner: testViewWindows{emitter: rig.events}, entered: make(chan struct{}, 4), release: make(chan struct{})}
				rig.ctrl.sources.delivery.SetWindows(held)
				view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
				upstream := rig.upstream(t)
				stagePage(upstream, "r1", "r2")
				s := rig.sessionOf(view)
				reached := len(held.entered)
				switch lose {
				case "collection", "object":
					revoke()
				case "commit":
					sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
					synctest.Wait()
				default:
					rig.retireBinding(lose)
				}
				close(held.release)
				synctest.Wait()
				require.Positive(t, reached, "the page reached the queue before the change")
				if lose == "commit" {
					require.Equal(t, []string{"snapshot", "snapshotEnd"}, kindsOf(rig.eventsOf(t, view)))
				} else {
					require.Empty(t, rig.delivered(t, view))
				}
				if lose == "collection" || lose == "object" {
					require.False(t, rig.hasView(view))
				}
				require.Zero(t, s.viewTransientLedger.used)
			})
		})
	}
}

// Retire just the live controller binding. The session's own stamp has not moved yet.
func (r *pageRig) retireBinding(change string) {
	c := r.ctrl
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	plugin := c.plugins["p1"]
	connection := r.target.Target.Route.Connection
	switch change {
	case "generation":
		delete(c.plugins, "p1")
	case "epoch":
		if plugin.sourceEpoch == nil {
			plugin.sourceEpoch = make(map[string]uint64)
		}
		plugin.sourceEpoch[connection]++
	case "authority":
		delete(plugin.catalogBindings, connection)
	}
}

func TestFirstPageRechecksTheLiveBindingBeforePublication(t *testing.T) {
	for _, change := range []string{"generation", "epoch", "authority"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newPageRig(t)
				_, ctx := rig.window(t)
				opened := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
				upstream := rig.upstream(t)
				s := rig.sessionOf(opened)
				v := s.views[opened.ViewID]
				rig.retireBinding(change)
				stagePage(upstream, "stale")
				require.Empty(t, rig.delivered(t, opened))
				require.Zero(t, v.sequence, "no page was published, even to the view's own queue")
				require.Zero(t, s.viewTransientLedger.used)
			})
		})
	}
}

func TestFirstPageIsReadmittedOnEveryPullAndReleasesItsCharges(t *testing.T) {
	for _, deny := range []string{"collection", "object", "epoch", "close"} {
		t.Run(deny, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newPageRig(t)
				owner, ctx := rig.window(t)
				_, other := rig.window(t)
				revoke := rig.revocation(owner, deny)
				d := newDeliveryUnderTest()
				rig.ctrl.sources.delivery = d.Delivery
				page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
				d.windows.reach(owner.Principal().Owner(), page)
				view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
				stagePage(rig.upstream(t), "r1", "r2")
				s := rig.sessionOf(view)
				require.Greater(t, s.memberLedger.used, s.stagingBytes, "the staging order is charged alongside its owned members")
				require.Positive(t, s.viewTransientLedger.used, "the page is charged until dispatch or discard")
				require.Equal(t, [][]any{{viewdata.Batch{}}}, page.global)
				ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
				foreign, err := rig.ctrl.pullViewEvents(other, ids, since)
				require.NoError(t, err)
				require.Empty(t, foreign)
				own, err := rig.ctrl.pullViewEvents(ctx, ids, since)
				require.NoError(t, err)
				require.Equal(t, []string{view.ViewID + "/page/1"}, eventsOf(own.Events))
				require.Equal(t, []string{"r1", "r2"}, idsOf(own.Events[0].Records))
				switch deny {
				case "close":
					require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
				case "epoch":
					rig.retireBinding(deny)
				default:
					revoke()
				}
				replay, err := rig.ctrl.pullViewEvents(ctx, ids, since)
				require.NoError(t, err)
				for _, event := range replay.Events {
					require.Empty(t, event.Records)
				}
				synctest.Wait()
				require.Zero(t, s.viewTransientLedger.used)
				if deny != "epoch" {
					require.False(t, rig.hasView(view))
					require.Zero(t, s.memberLedger.used)
					require.Zero(t, s.memberLedger.items)
				}
			})
		})
	}
}

func TestFirstPageOwnerRevokedBeforeCommitGetsNoSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
		viewB := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		upstream := rig.upstream(t)
		stagePage(upstream, "r1", "r2")
		require.Equal(t, []string{"r1", "r2"}, rig.delivered(t, viewB))
		gate.refuse(b)
		sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, rig.delivered(t, viewB))
		require.False(t, rig.hasView(viewB))
		events := rig.eventsOf(t, viewB)
		require.Equal(t, []string{viewdata.KindPage, viewdata.KindReset}, kindsOf(events))
		require.Equal(t, sourceResetClosed, events[1].Reset.Reason)
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewA))
	})
}

func TestFirstPageTakesAndReturnsOneWindowSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		_, ctx := rig.window(t)
		schemas := rig.ctrl.SchemaArm()
		schema := schemaViewBinding(rig.target.Target.Type, "")
		open := func() error {
			_, err := schemas.Open(ctx, schema, viewdata.Reader{})
			return err
		}
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		stagePage(rig.upstream(t), "r1")
		require.Equal(t, []string{"r1"}, rig.delivered(t, view))
		for range viewdata.MaxWindowViews - 1 {
			require.NoError(t, open())
		}
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()))
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
		synctest.Wait()
		require.NoError(t, open())
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()))
	})
}

func TestFirstPageNeverCrossesAudiences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, wctx := rig.window(t)
		agent := invocation.ForAgent("agent-session")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		windowView := rig.open(wctx, t, viewdata.FirstPage, viewdata.Projection{})
		window := rig.upstream(t)
		agentView := rig.open(agent.Context(t.Context()), t, viewdata.FirstPage, viewdata.Projection{})
		other := rig.upstream(t)
		stagePage(window, "window")
		stagePage(other, "agent")
		require.Equal(t, 2, rig.sessions())
		require.Equal(t, []string{"window"}, rig.delivered(t, windowView))
		require.Equal(t, []string{"agent"}, rig.delivered(t, agentView))
		require.Zero(t, rig.reads.Load())
	})
}
