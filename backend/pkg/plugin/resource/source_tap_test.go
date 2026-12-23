package resource

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// openedBeside opens a list of the rig's Pods for a window, answers it with the rows, and opens the detail of one Pod for the same window. It returns the list's view, the stream the plugin
// opened for the list, and the detail's view.
func openedBeside(ctx context.Context, t *testing.T, rig *audienceRig, pod, incarnation string, rows ...string) (viewdata.Opened, scriptedSourceOpen, viewdata.Opened) {
	t.Helper()
	list := rig.open(ctx, t)
	open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(open, rows...)
	synctest.Wait()
	arm := rig.ctrl.ViewArm()
	detail, err := arm.Open(ctx, objectBindingOf(rig.target, pod, incarnation), viewdata.Reader{})
	require.NoError(t, err)
	// Let the tap publish its snapshot. Only a view that joined after that
	// publication needs Sync; otherwise Sync requests a second snapshot.
	synctest.Wait()
	if !viewOf(rig.ctrl, detail.ViewID).synced {
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
	}
	return list, open, detail
}

func restrictTapReader(rig *audienceRig, owner *invocation.Scope, object string) *atomic.Bool {
	deny := new(atomic.Bool)
	rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if p.Owner() == owner.Principal().Owner() && operation == viewdata.OperationOpen && target.Object == object && deny.Load() {
			return errReaderRefused
		}
		return nil
	}))
	return deny
}

func TestTapReaderNeedsCollectionAndReferenceAtOpenAndPublication(t *testing.T) {
	for _, id := range []string{"", "a"} {
		t.Run("deny-"+id, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				reader, ctx := rig.window(t)
				deny := restrictTapReader(rig, reader, id)
				list := rig.open(ctx, t)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				snapshot(open, "a")
				synctest.Wait()
				arm := rig.ctrl.ViewArm()
				binding := objectBindingOf(rig.target, "a", "")
				deny.Store(true)
				_, err := arm.Open(ctx, binding, viewdata.Reader{})
				require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)

				deny.Store(false)
				detail, err := arm.Open(ctx, binding, viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				require.Equal(t, []string{"a"}, rig.delivered(t, detail))
				deny.Store(true)
				upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
				synctest.Wait()
				require.False(t, rig.hasView(detail))
				require.Equal(t, []string{"a"}, rig.delivered(t, detail))
				require.Equal(t, id != "", rig.hasView(list), "a collection refusal also retires the window's list")
			})
		})
	}
}

func TestTapReaderRevokedAtNativeDispatchAndPull(t *testing.T) {
	for _, sink := range []string{"native", "pull"} {
		t.Run(sink, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTapReaderRevokedAtSink(t, sink == "pull") })
		})
	}
}

func checkTapReaderRevokedAtSink(t *testing.T, page bool) {
	t.Helper()
	rig := newAudienceRig(t, nil)
	owner, ctx := rig.window(t)
	deny := restrictTapReader(rig, owner, "a")
	d := newDeliveryUnderTest()
	rig.ctrl.sources.delivery = d.Delivery
	window := newDeliveredWindow()
	if page {
		d.windows.reach(owner.Principal().Owner(), &deliveredPage{deliveredWindow: window})
	} else {
		d.windows.reach(owner.Principal().Owner(), window)
	}
	list, open, detail := openedBeside(ctx, t, rig, "a", "", "a")
	// The detail snapshot completes immediately. Keep the clock inside its
	// batch interval so the change below is still pending at revocation.
	require.Empty(t, rig.provider.opens)
	cursor := detail.PullCursor
	if page {
		first := d.pageBatch(owner.Principal().Owner(), detail.ViewID, cursor)
		require.NotEmpty(t, first.Events)
		cursor = first.Cursors[detail.ViewID]
	}
	upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
	synctest.Wait()
	require.True(t, rig.hasView(detail))
	if page {
		d.clock.advance(d.interval)
		synctest.Wait()
	}
	deny.Store(true)
	if page {
		batch, err := rig.ctrl.ViewArm().Pull(ctx, []string{detail.ViewID}, map[string]string{detail.ViewID: cursor})
		require.NoError(t, err)
		for _, event := range batch.Events {
			require.Empty(t, event.Upserts)
			require.Empty(t, event.Records)
		}
	} else {
		d.clock.advance(d.interval)
		synctest.Wait()
		for _, batch := range window.batches {
			for _, event := range batch {
				if event.ViewID == detail.ViewID {
					require.Empty(t, event.Upserts)
				}
			}
		}
	}
	require.False(t, rig.hasView(detail))
	require.True(t, rig.hasView(list))
}

func TestAPodsDetailBesideItsListReadsTheListAndAsksThePluginNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
		opens, _ := rig.provider.drain()
		require.Empty(t, opens, "a Pods list with a Pod's detail open is one plugin watch")
		require.Equal(t, 2, rig.sessions(), "the detail is a session of its own, with the readers and the admission of its own")

		end := lastBindingEvent(t, rig, detail)
		require.Equal(t, viewdata.PhaseReady, end.State.Phase)
		require.Equal(t, viewdata.FreshnessLive, end.State.Freshness)
		requireCoverageRows(t, rig.events, detail, end, "a")

		upserted(open, coverageObservation(open.request.Target, "b", "", "2"))
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail), "a change of the Pod reaches its detail, and a change of its neighbour does not")
		require.Equal(t, []string{"a", "b"}, rig.rows(t, list))
	})
}

func TestTapNeverCrossesWindowsEvenForTheSameObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, a := rig.window(t)
		_, b := rig.window(t)
		list, upstream, first := openedBeside(a, t, rig, "a", "", "a")
		arm := rig.ctrl.ViewArm()
		second, err := arm.Open(b, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(b, second.ViewID))
		synctest.Wait()
		require.NotSame(t, rig.sessionOf(first), rig.sessionOf(second))
		require.Len(t, rig.provider.opens, 1)
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(own, "a")
		synctest.Wait()
		before := rig.events.EventsWithKey(second.ViewID)
		upserted(upstream, coverageObservation(upstream.request.Target, "a", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, first))
		require.NoError(t, arm.Close(a, list.ViewID))
		synctest.Wait()
		require.Equal(t, before, rig.events.EventsWithKey(second.ViewID))
		upserted(own, coverageObservation(own.request.Target, "a", "", "3"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, second))
	})
}

func TestTapOwnerLeavesWhileAnotherWindowStillReadsTheList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, a := rig.window(t)
		_, b := rig.window(t)
		list, upstream, detail := openedBeside(a, t, rig, "a", "", "a")
		other := rig.open(b, t)
		synctest.Wait()
		require.Same(t, rig.sessionOf(list), rig.sessionOf(other))
		require.NoError(t, rig.ctrl.closeView(a, "p1", list.ViewID))
		synctest.Wait()
		require.Len(t, rig.provider.opens, 1)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "a")
		synctest.Wait()
		upserted(upstream, coverageObservation(upstream.request.Target, "a", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a"}, rig.delivered(t, detail))
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, other))
	})
}

func TestADetailAsksThePluginForItsOwnStreamWhenNoListCoversIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(own, "a", "b")
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)

		// A list that opens while the detail is read does not take the detail from its stream: the join is made when a session opens.
		rig.open(ctx, t)
		sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		require.Equal(t, 2, rig.sessions())
	})
}

func TestAListThatLosesItsLastReaderHandsItsDetailToAStreamOfItsOwnAndTheDetailSeesNoGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		told := len(rig.events.EventsWithKey(detail.ViewID))

		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the detail opens a stream of its own before its cover lingers out")
		own := opens[0]
		require.Equal(t, 2, rig.sessions(), "the list stays for a reader that may return")
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told)
		require.Equal(t, []string{"a"}, rig.rows(t, detail))
		sourceSend(own.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(own.request.Target, "a", "b")}})
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told)
		sourceSend(own.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told, "no reset, replay or status reveals a clean hand-over")
		end := lastBindingEvent(t, rig, detail)
		require.Equal(t, viewdata.PhaseReady, end.State.Phase)
		require.Equal(t, viewdata.FreshnessLive, end.State.Freshness)
		require.Equal(t, []string{"a"}, rig.rows(t, detail))
		told = len(rig.delivered(t, detail))

		keepNoneIdle(rig.ctrl)
		synctest.Wait()
		require.Equal(t, 1, rig.sessions(), "the list is closed when the host needs its memory, and nothing reads it")
		upserted(own, coverageObservation(own.request.Target, "a", "", "3"))
		synctest.Wait()
		require.Len(t, rig.delivered(t, detail), told+1, "the detail follows its own stream")
		require.Equal(t, viewdata.FreshnessLive, lastBindingEvent(t, rig, detail).State.Freshness)
	})
}

func TestTapHandoverKeepsChangesLiveUntilReplacementBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, upstream, detail := openedBeside(ctx, t, rig, "a", "", "a")
		cover := rig.sessionOf(list)
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		update := coverageObservation(own.request.Target, "a", "", "2")
		upserted(upstream, update)
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))
		require.Equal(t, viewdata.FreshnessLive, lastBindingEvent(t, rig, detail).State.Freshness)
		told := len(rig.events.EventsWithKey(detail.ViewID))
		sourceSend(own.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{update}}})
		sourceSend(own.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Empty(t, cover.taps)
		upserted(upstream, coverageObservation(upstream.request.Target, "a", "", "3"))
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told)
		require.Equal(t, []string{"a"}, rig.rows(t, detail))
	})
}

func TestTapHandoverNeverRewindsOrRepeatsAChangeAfterBegin(t *testing.T) {
	for _, late := range []string{"list change after Begin", "admission completes after Begin"} {
		t.Run(late, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkTapHandoverOrder(t, late == "admission completes after Begin")
			})
		})
	}
}

func checkTapHandoverOrder(t *testing.T, inFlight bool) {
	t.Helper()
	rig := newAudienceRig(t, nil)
	_, ctx := rig.window(t)
	list := rig.open(ctx, t)
	upstream := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	first := coverageObservation(upstream.request.Target, "a", "", "1")
	second := coverageObservation(upstream.request.Target, "a", "", "2")
	page := resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{first}}}
	sourceSend(upstream.stream, page)
	sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	arm := rig.ctrl.ViewArm()
	detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, detail.ViewID))
	synctest.Wait()
	require.NoError(t, arm.Close(ctx, list.ViewID))
	own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	synctest.Wait()

	var park *gateParking
	if inFlight {
		park = parkTapPublication(rig)
		upserted(upstream, second)
		<-park.reached
	}
	sourceSend(own.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: own.request.Mode}})
	synctest.Wait()
	if inFlight {
		close(park.release)
	} else {
		upserted(upstream, second)
	}
	synctest.Wait()
	require.Equal(t, []string{"a"}, rig.delivered(t, detail), "the list cannot get ahead of the replacement's snapshot")
	sourceSend(own.stream, page)
	sourceSend(own.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	upserted(own, second)
	synctest.Wait()

	var revisions []string
	for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		for _, row := range append(event.Records, event.Upserts...) {
			revisions = append(revisions, *row.Record.SourceRevision)
		}
	}
	require.Equal(t, []string{"1", "2"}, revisions)
}

func TestTapHandoverLosingTheListBeforeCommitReconnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, upstream, detail := openedBeside(ctx, t, rig, "a", "", "a")
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(own.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: own.request.Mode}})
		synctest.Wait()
		// A terminal list failure leaves just the detail to reconnect.
		sourceSend(upstream.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "RESOURCE_LIMIT"}})
		synctest.Wait()
		require.True(t, streamClosed(own))
		require.Equal(t, viewdata.FreshnessStale, lastBindingEvent(t, rig, detail).State.Freshness)
		time.Sleep(sourceReopenBackoff[0])
		next := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(next, "a")
		require.Equal(t, viewdata.FreshnessLive, lastBindingEvent(t, rig, detail).State.Freshness)
	})
}

func TestADetailOpenedWhileItsListLingersOpensAStreamOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "a")
		synctest.Wait()
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		require.Equal(t, 1, rig.sessions(), "the list lingers: it holds its rows for a reader that may return, and has none")

		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "a session that lingers has no reader to keep it open for a detail: the detail asks the plugin")
	})
}

func TestAChangeMadeWhileADetailChangesStreamsReachesItInTheSnapshotOfItsOwnStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)

		// The Pod changed while the stream opened: its snapshot says so.
		sourceSend(opens[0].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{coverageObservation(opens[0].request.Target, "a", "", "9")}}})
		sourceSend(opens[0].stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"a"}, rig.rows(t, detail))
		end := lastBindingEvent(t, rig, detail)
		require.Equal(t, "changes", end.Kind)
		require.Len(t, end.Upserts, 1)
		require.Equal(t, "9", *end.Upserts[0].Record.SourceRevision)
	})
}

func TestADetailTheListDoesNotHoldIsToldNotFoundOnlyWhenTheListSaysItReadEverything(t *testing.T) {
	for _, tc := range []struct {
		name, enumeration string
		want              viewdata.Phase
	}{
		{"a list that read every Pod", resourcev2.EnumerationExhausted, viewdata.PhaseNotFound},
		{"a list that did not read every Pod", resourcev2.EnumerationPartial, viewdata.PhaseUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				rig.open(ctx, t)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				sourceSend(open.stream, sourceBoundary(tc.enumeration))
				synctest.Wait()
				arm := rig.ctrl.ViewArm()
				detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Empty(t, opens)
				require.Equal(t, tc.want, lastBindingEvent(t, rig, detail).State.Phase)
			})
		})
	}
}

func TestADetailThatNamesAnIncarnationIsToldTheListHoldsAnotherAndThenThatItIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		current := coverageObservation(open.request.Target, "a", "new", "1")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{current}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", "old"), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)
		require.Equal(t, viewdata.PhaseReplaced, lastBindingEvent(t, rig, detail).State.Phase)
		require.Empty(t, rig.delivered(t, detail), "the Pod that replaced the one the detail names is not shown to it")

		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &current.Record.Reference},
		}}})
		synctest.Wait()
		require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, detail).State.Phase)
	})
}

func TestADetailReadFromAListIsToldHowCompleteTheListWasAndNeverWhyNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, "a")}})
		end := sourceBoundary(resourcev2.EnumerationPartial)
		end.SnapshotEnd.Coverage.Limitations = []string{"the team of another window cannot be read"}
		sourceSend(open.stream, end)
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Empty(t, opens)

		told := lastBindingEvent(t, rig, detail)
		require.Equal(t, resourcev2.EnumerationPartial, told.Status.Coverage.Enumeration)
		require.Empty(t, told.Status.Coverage.Limitations, "the detail is told how much of the list was read, and not why the rest was not: that speaks of rows it may not read")
		require.Equal(t, viewdata.CoveragePartial, told.State.Coverage)
		require.Equal(t, viewdata.PhaseReady, told.State.Phase)
		var listTold []string
		for _, emitted := range rig.events.EventsWithKey(list.ViewID) {
			if event := requireSourceViewEvent(t, emitted); event.Status != nil && event.Status.Coverage != nil {
				listTold = event.Status.Coverage.Limitations
			}
		}
		require.Equal(t, []string{"the team of another window cannot be read"}, listTold, "the list is told what the plugin said")
	})
}

// Hold only the object grant. The same window's collection must keep reading.
func parkTapPublication(rig *audienceRig) *gateParking {
	park := &gateParking{reached: make(chan struct{}), release: make(chan struct{})}
	var waiting atomic.Bool
	rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if operation == viewdata.OperationOpen && target.Object == "a" && waiting.CompareAndSwap(false, true) {
			close(park.reached)
			<-park.release
		}
		return nil
	}))
	return park
}

func TestTapMergedCoverageCannotProveAnEarlierOmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a")
		arm := rig.ctrl.ViewArm()
		require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)

		// Hold the detail on the preceding upsert while the list replaces
		// its snapshot, then updates coverage without addressing the object.
		park := parkTapPublication(rig)
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		<-park.reached
		require.NoError(t, arm.Refresh(ctx, list.ViewID))
		replacement := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		sourceSend(replacement.stream, sourceBoundary(resourcev2.EnumerationPartial))
		coverage := sourceBoundary(resourcev2.EnumerationExhausted).SnapshotEnd.Coverage
		sourceSend(replacement.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &coverage}})
		synctest.Wait()
		close(park.release)
		synctest.Wait()

		require.Equal(t, viewdata.PhaseUnavailable, lastBindingEvent(t, rig, detail).State.Phase)
		require.Empty(t, rig.rows(t, detail))
	})
}

func TestTapReevaluatesAbsentObjectOnReplacement(t *testing.T) {
	for _, tc := range []struct {
		name, enumeration string
		want              viewdata.Phase
	}{
		{"a snapshot that read every Pod", resourcev2.EnumerationExhausted, viewdata.PhaseNotFound},
		{"a snapshot that did not", resourcev2.EnumerationPartial, viewdata.PhaseUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				_, ctx := rig.window(t)
				list, open, detail := openedBeside(ctx, t, rig, "a", "", "a", "b")
				require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
				again := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				require.NotSame(t, open.stream, again.stream)
				sourceSend(again.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(again.request.Target, "b")}})
				sourceSend(again.stream, sourceBoundary(tc.enumeration))
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Empty(t, opens, "a refresh of the list is read by the detail from the list: the detail opens nothing")
				require.Equal(t, tc.want, lastBindingEvent(t, rig, detail).State.Phase)
				require.Empty(t, rig.rows(t, detail))
				ref := sourceTestRecord(again.request.Target, "a", "").Reference
				sourceSend(again.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
					{Kind: resourcev2.SourceChangeRemove, Reference: &ref},
				}}})
				require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, detail).State.Phase, "an explicit deletion also retires stale membership")
				for _, enumeration := range []string{resourcev2.EnumerationPartial, resourcev2.EnumerationExhausted} {
					require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
					next := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
					sourceSend(next.stream, sourceBoundary(enumeration))
					want := viewdata.PhaseUnavailable
					if enumeration == resourcev2.EnumerationExhausted {
						want = viewdata.PhaseNotFound
					}
					require.Equal(t, want, lastBindingEvent(t, rig, detail).State.Phase, "even an already absent object is reevaluated")
				}
			})
		})
	}
}

func TestTapHandoverKeepsPendingPageAndSyncLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		owner, ctx := rig.window(t)
		d := newDeliveryUnderTest()
		rig.ctrl.sources.delivery = d.Delivery
		d.windows.reach(owner.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		d.clock.advance(d.interval)
		synctest.Wait()
		first := d.pageBatch(owner.Principal().Owner(), detail.ViewID, detail.PullCursor)
		require.NotEmpty(t, first.Events)
		require.Equal(t, viewdata.FreshnessLive, first.Events[len(first.Events)-1].State.Freshness)
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		synctest.Wait()
		require.Equal(t, first, d.pageBatch(owner.Principal().Owner(), detail.ViewID, detail.PullCursor))
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, detail.ViewID))
		snapshot(own, "a")
		synctest.Wait()
		d.clock.advance(d.interval)
		synctest.Wait()
		batch := d.pageBatch(owner.Principal().Owner(), detail.ViewID, detail.PullCursor)
		require.NotEmpty(t, batch.Events)
		for _, event := range batch.Events {
			if event.State != nil {
				require.Equal(t, viewdata.FreshnessLive, event.State.Freshness)
			}
		}
		require.Equal(t, viewdata.FreshnessLive, batch.Events[len(batch.Events)-1].State.Freshness)
	})
}

func TestTapReservesLargeDerivedFactsOnSnapshotAndChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := visualCatalog(ctx, request)
			catalog.Types[0].Facts = append(catalog.Types[0].Facts, resourcev2.FactField{Name: "tags", Kind: resourcev2.FactKindStrings})
			return catalog, err
		})
		engine := derived.NewEngine(derived.Options{})
		engine.Start()
		rig.ctrl.SetDerived(engine)
		t.Cleanup(func() {
			rig.ctrl.visualDemand.stop()
			engine.Stop()
		})
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		row := func(tier string) resourcev2.SourceObservation {
			tags := make([]string, 32)
			for i := range tags {
				tags[i] = strings.Repeat(tier, 32)
			}
			return tiered(open.request.Target, "a", tier, map[string]resourcev2.FactValue{"tags": resourcev2.StringsFact(tags)})
		}
		initial := row("gold")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{initial}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		key := coverageAddress(t, initial)
		check := func() {
			t.Helper()
			require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)
			held := rig.sessionOf(list).members[key]
			require.Greater(t, held.facts.Bytes(), sourceMemberBaseBytes)
			require.Same(t, held.facts, rig.sessionOf(detail).members[key].facts)
		}
		check()
		upserted(open, row("silver"))
		check()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, detail))
	})
}

func TestTapRefreshWithEqualRevisionUpdatesProjectedDetail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := factsRig(t, false)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		send := func(name, tier, score string) {
			open := nextOpenOf(t, rig.provider.scriptedSourceProvider, visualPodType)
			row := podRow(open.request.Target, "a", score, true, "1")
			row.Record.Reference.Incarnation = new("uid")
			row.DisplayName = &name
			row.Derived = tiered(open.request.Target, "a", tier, nil).Derived
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row}}})
			sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			synctest.Wait()
		}
		send("Alpha", "gold", "1")
		detail := openReader(ctx, t, rig, objectBindingOf(rig.target, "a", "uid"), viewdata.Reader{
			Projection: viewdata.Projection{Fields: []string{"/score"}, Facts: []string{"tier"}, DisplayName: true},
		})
		synctest.Wait()
		require.Equal(t, []string{"a"}, rig.delivered(t, detail))
		for _, update := range []struct{ name, tier, score string }{
			{"Beta", "gold", "1"},
			{"Beta", "silver", "1"},
			{"Beta", "silver", "2"},
		} {
			require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
			send(update.name, update.tier, update.score)
			row := toldRows(t, rig, detail)["a"]
			require.Equal(t, update.name, row.DisplayName)
			tier, ok := row.Facts["tier"]
			require.True(t, ok)
			encoded, err := tier.MarshalJSON()
			require.NoError(t, err)
			require.JSONEq(t, `"`+update.tier+`"`, string(encoded))
			require.Equal(t, map[string]resourcev2.Value{"score": {Kind: "int64", Int: update.score}}, viewdatatest.Exact(row.Record).Map)
		}
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", list.ViewID))
		send("Beta", "silver", "2")
		require.Equal(t, []string{"a", "a", "a", "a"}, rig.delivered(t, detail), "only an equal observation is suppressed")
	})
}

func TestTapReaderProjectionIsAppliedPerViewAtBothBoundaries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		row := func(revision string) resourcev2.SourceObservation {
			o := podRow(open.request.Target, "a", revision, true, revision)
			o.Record.Body.Map["a/b"] = resourcev2.Value{Kind: "list", List: []resourcev2.Value{
				{Kind: "string", String: "private"},
				{Kind: "map", Map: map[string]resourcev2.Value{"~name": {Kind: "string", String: revision}, "extra": {Kind: "bool", Bool: true}}},
			}}
			return o
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{row("1")}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		arm := rig.ctrl.ViewArm()
		read := func(fields ...string) viewdata.Opened {
			detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{Projection: viewdata.Projection{Fields: fields}})
			require.NoError(t, err)
			require.NoError(t, arm.Sync(ctx, detail.ViewID))
			synctest.Wait()
			return detail
		}
		score, name, whole := read("/score"), read("/a~1b/1/~0name", "/missing"), read()
		upserted(open, row("2"))
		synctest.Wait()
		require.Empty(t, rig.provider.opens)
		for _, detail := range []viewdata.Opened{score, name, whole} {
			var generation string
			var revisions []string
			for _, emitted := range rig.events.EventsWithKey(detail.ViewID) {
				event := requireSourceViewEvent(t, emitted)
				// Sync may replace a snapshot that already committed. Check every projection, but count revisions in the final generation only.
				if event.ViewGeneration != generation {
					generation, revisions = event.ViewGeneration, revisions[:0]
				}
				for _, rec := range append(event.Records, event.Upserts...) {
					rev := *rec.Record.SourceRevision
					revisions = append(revisions, rev)
					body := viewdatatest.Exact(rec.Record).Map
					switch detail.ViewID {
					case score.ViewID:
						require.Equal(t, map[string]resourcev2.Value{"score": {Kind: "int64", Int: rev}}, body)
						require.Equal(t, "partial", rec.Record.Coverage.Kind)
					case name.ViewID:
						require.Len(t, body, 1)
						items := body["a/b"].List
						require.Len(t, items, 2)
						require.Equal(t, "null", items[0].Kind)
						require.Equal(t, map[string]resourcev2.Value{"~name": {Kind: "string", String: rev}}, items[1].Map)
					case whole.ViewID:
						require.Equal(t, "kept", body["outside"].String)
						require.Equal(t, "private", body["a/b"].List[0].String)
						require.Equal(t, "complete", rec.Record.Coverage.Kind)
					}
				}
			}
			require.Equal(t, []string{"1", "2"}, revisions)
		}
	})
}

func TestTapFailureFencesEverySnapshotStep(t *testing.T) {
	for _, step := range []int{tapStepBegin, tapStepSnapshot, tapStepEnd} {
		tap := new(sourceTap)
		stream := &sourceTapStream{tap: tap, step: step, ctx: t.Context()}
		ended := errors.New("the cover failed")
		tap.fail(ended)
		frame, err := stream.Recv()
		require.ErrorIs(t, err, ended)
		require.Zero(t, frame)
	}
}

func TestTapFullQueueReleasesHeldMembersAndStopsTheSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "a")
		synctest.Wait()
		s := rig.sessionOf(list)
		key := coverageAddress(t, observationsOf(open.request.Target, "a")[0])
		member := s.members[key]
		tap := new(sourceTap)
		tap.initial = member
		member.retain()
		stream := &sourceTapStream{tap: tap, ctx: ctx}
		_, err := stream.Recv()
		require.NoError(t, err)
		for i := range sourceTapItems + 1 {
			member.retain()
			require.Equal(t, i < sourceTapItems, tap.push(tapItem{upsert: member}))
		}
		frame, err := stream.Recv()
		require.ErrorIs(t, err, io.EOF)
		require.Zero(t, frame)
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		keepNoneIdle(rig.ctrl)
		synctest.Wait()
		require.Zero(t, sourceCoverageLedgerItems(s))
	})
}

func TestTapQuietListUnlinksClosedDetailAndReplacedStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a")
		cover := rig.sessionOf(list)
		for range 3 {
			require.NoError(t, rig.ctrl.refreshView(ctx, "p1", detail.ViewID))
			synctest.Wait()
			require.Len(t, cover.taps, 1)
		}
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", detail.ViewID))
		synctest.Wait()
		keepNoneIdle(rig.ctrl)
		synctest.Wait()
		require.Empty(t, cover.taps)
		require.Equal(t, 1, rig.sessions())
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, list))
	})
}

func TestTapListAndDetailCloseTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		cover, object := rig.sessionOf(list), rig.sessionOf(detail)
		start := make(chan struct{})
		closed := make(chan error, 2)
		for _, id := range []string{list.ViewID, detail.ViewID} {
			go func() {
				<-start
				closed <- rig.ctrl.closeView(ctx, "p1", id)
			}()
		}
		close(start)
		require.NoError(t, <-closed)
		require.NoError(t, <-closed)
		synctest.Wait()
		keepNoneIdle(rig.ctrl)
		synctest.Wait()
		require.Zero(t, rig.sessions())
		require.Empty(t, cover.taps)
		require.Zero(t, sourceCoverageLedgerItems(cover))
		require.Zero(t, sourceCoverageLedgerItems(object))
	})
}

func TestTapRetiredWithPluginGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a")
		cover := rig.sessionOf(list)
		require.NoError(t, rig.ctrl.OnPluginStop("p1", defaultMeta()))
		synctest.Wait()
		require.False(t, rig.hasView(detail))
		require.Empty(t, cover.taps)
		require.Zero(t, rig.sessions())
		registerMockPlugin(rig.ctrl, "p1", rig.provider)
		arm := rig.ctrl.ViewArm()
		_, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		requireCode(t, "RESET_REQUIRED", err)
		rig.target = admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "native::Pod")
		reopened, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, reopened.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		sourceSend(own.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, reopened).State.Phase)
		require.Empty(t, rig.delivered(t, reopened))
	})
}

func TestTapReattachesAfterBindingRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		cover, object := rig.sessionOf(list), rig.sessionOf(detail)
		connection := rig.target.Target.Route.Connection
		rig.ctrl.pluginsMu.Lock()
		generation := rig.ctrl.plugins["p1"]
		if generation.sourceEpoch == nil {
			generation.sourceEpoch = make(map[string]uint64)
		}
		generation.sourceEpoch[connection]++
		epoch := generation.sourceEpoch[connection]
		rig.ctrl.pluginsMu.Unlock()
		rig.ctrl.sources.recoverBindingSession(cover, generation, epoch)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "b")
		synctest.Wait()
		rig.ctrl.sources.recoverBindingSession(object, generation, epoch)
		require.Equal(t, viewdata.PhaseNotFound, lastBindingEvent(t, rig, detail).State.Phase)
		require.Empty(t, rig.provider.opens, "the recovered detail uses the already synced list")
		upserted(open, coverageObservation(open.request.Target, "a", "", "3"))
		require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)
	})
}

func TestTapOnlyQueuesChangedCoverageForSlowDetail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, open, detail := openedBeside(ctx, t, rig, "a", "", "a")
		park := parkTapPublication(rig)
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		<-park.reached
		upserted(open, coverageObservation(open.request.Target, "a", "", "3"))
		for i := range sourceTapItems + 3 {
			coverage := sourceBoundary(resourcev2.EnumerationExhausted).SnapshotEnd.Coverage
			if i%2 == 0 {
				coverage.Enumeration = resourcev2.EnumerationPartial
			}
			coverage.Limitations = []string{"private"}
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &coverage}})
		}
		synctest.Wait()
		cover := rig.sessionOf(list)
		queued := 0
		for tap := range cover.taps {
			queued += len(tap.items)
		}
		close(park.release)
		require.Equal(t, 1, queued, "coverage coalesces into the last queued object change")
		end := lastBindingEvent(t, rig, detail)
		require.Equal(t, viewdata.CoveragePartial, end.State.Coverage)
		require.Equal(t, []string{"a", "a", "a"}, rig.delivered(t, detail))
		told := len(rig.events.EventsWithKey(detail.ViewID))
		coverage := sourceBoundary(resourcev2.EnumerationPartial).SnapshotEnd.Coverage
		coverage.Limitations = []string{"different private text"}
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &coverage}})
		synctest.Wait()
		require.Len(t, rig.events.EventsWithKey(detail.ViewID), told)
	})
}

func TestTapScratchBelongsToDetailAndFailsWithResourceLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list := rig.open(ctx, t)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "a")
		synctest.Wait()
		cover := rig.sessionOf(list)
		require.True(t, cover.viewTransientLedger.reserve(maxSourceTransientBytes))
		arm := rig.ctrl.ViewArm()
		detail, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		require.Equal(t, viewdata.PhaseReady, lastBindingEvent(t, rig, detail).State.Phase)
		cover.viewTransientLedger.release(maxSourceTransientBytes)
		object := rig.sessionOf(detail)
		require.True(t, object.viewTransientLedger.reserve(maxSourceTransientBytes))
		upserted(open, coverageObservation(open.request.Target, "a", "", "2"))
		synctest.Wait()
		object.viewTransientLedger.release(maxSourceTransientBytes)
		require.Equal(t, "RESOURCE_LIMIT", object.status.Error.Code)
		require.Equal(t, []string{"a", "a"}, rig.delivered(t, list))
		require.Empty(t, cover.taps)
	})
}

func TestADetailOfAnotherAudienceNeverReadsTheListOfAWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "a")
		synctest.Wait()

		agent := invocation.ForAgent("agent-session")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		_, err := rig.ctrl.ViewArm().Open(agent.Context(t.Context()), objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "an agent's detail opens a stream of its own: a window's list is never read for it")

		rig.ctrl.pluginsMu.RLock()
		generation := rig.ctrl.plugins["p1"]
		rig.ctrl.pluginsMu.RUnlock()
		want := sourceCover{pluginID: "p1", audience: access.AudienceOf(agent.Principal()), generation: generation, binding: sourceBinding{}, target: rig.target.Target, live: true, exact: false}
		require.Empty(t, rig.ctrl.sources.coverCandidates(want, nil), "and no session of the window's audience is a candidate for the agent")
	})
}

func TestAListThatIsFilteredOrNarrowerThanAnObjectNeverServesIt(t *testing.T) {
	everyone := resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "region", Match: resourcev2.ScopeAny}}
	for _, tc := range []struct {
		name   string
		scope  resourcev2.QueryScope
		serves bool
	}{
		{"every team in every region", everyone, true},
		{"the team of the object", resourcev2.QueryScope{oneOfScope("team", "blue", "green"), {Dimension: "region", Match: resourcev2.ScopeAny}}, true},
		{"another team", resourcev2.QueryScope{oneOfScope("team", "red"), {Dimension: "region", Match: resourcev2.ScopeAny}}, false},
		{"a region that the plugin picks", resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, oneOfScope("region", "east")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, provider, target := widgetsFixture(t, "team", "region")
				_, ctx := windowScope(t, ctrl)
				arm := ctrl.ViewArm()
				list := viewdata.ResourcesBinding{Plugin: "p1", Connection: "conn-1", Type: "acme::Widget", Scope: tc.scope, Representation: target.Target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone}
				listView, err := arm.Open(ctx, list, viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, listView.ViewID))
				open := sourceNextOpen(t, provider)
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				detail, err := arm.Open(ctx, widgetBinding(target), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, arm.Sync(ctx, detail.ViewID))
				synctest.Wait()
				if tc.serves {
					require.Empty(t, provider.opens, "the list holds every row of the object's collection: no stream is opened for the detail")
				} else {
					require.Len(t, provider.opens, 1, "the list may not hold the object, or may hold less than the plugin gives for it: the detail asks the plugin")
				}
			})
		})
	}
}

func TestAScopeCoversAnotherByTheIdentityItHoldsAndNotByASelectionOnlyDimensionItDoesNot(t *testing.T) {
	identity := []resourcev2.Dimension{{Name: "team"}}
	everyValue := func(dimension string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny}
	}
	for _, tc := range []struct {
		name         string
		outer, inner resourcev2.QueryScope
		want         bool
	}{
		{"the same scope", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{everyValue("team")}, true},
		{"every value holds a value", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{oneOfScope("team", "blue")}, true},
		{"values hold their subset", resourcev2.QueryScope{oneOfScope("team", "blue", "red")}, resourcev2.QueryScope{oneOfScope("team", "red")}, true},
		{"values do not hold every value", resourcev2.QueryScope{oneOfScope("team", "blue")}, resourcev2.QueryScope{everyValue("team")}, false},
		{"values do not hold another value", resourcev2.QueryScope{oneOfScope("team", "blue")}, resourcev2.QueryScope{oneOfScope("team", "blue", "red")}, false},
		{"a selector is the very selector", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x", "y")}, resourcev2.QueryScope{oneOfScope("team", "blue"), oneOfScope("name", "y", "x")}, true},
		{"a selector does not hold another", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x", "y")}, resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, false},
		{"a selector does not hold a wider one", resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, resourcev2.QueryScope{everyValue("team"), everyValue("name")}, false},
		{"every value of a selector is not narrowed by the host", resourcev2.QueryScope{everyValue("team"), everyValue("name")}, resourcev2.QueryScope{everyValue("team"), oneOfScope("name", "x")}, false},
		{"scopes of other dimensions", resourcev2.QueryScope{everyValue("team")}, resourcev2.QueryScope{everyValue("team"), everyValue("name")}, false},
	} {
		require.Equal(t, tc.want, scopeCovers(tc.outer, tc.inner, identity), tc.name)
	}

	address := resourcev2.ResourceAddress{Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}}}
	require.True(t, addressWithinScope(address, resourcev2.QueryScope{everyValue("team")}))
	require.True(t, addressWithinScope(address, resourcev2.QueryScope{oneOfScope("team", "blue")}))
	require.False(t, addressWithinScope(address, resourcev2.QueryScope{oneOfScope("team", "red")}))
}
