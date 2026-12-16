package resource

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a window's budget says of its views is said on the status of those views (viewdata.HostSourceStatus.Degraded), to that window, and to no other.

// statusesOf are the statuses that the window was told of the view, in order: the status events, and the end of each snapshot.
func statusesOf(window *deliveredWindow, view string) []viewdata.HostSourceStatus {
	window.mu.Lock()
	defer window.mu.Unlock()
	var statuses []viewdata.HostSourceStatus
	for _, batch := range window.batches {
		for _, event := range batch {
			if event.ViewID == view && event.Status != nil && (event.Kind == "status" || event.Kind == "snapshotEnd") {
				statuses = append(statuses, *event.Status)
			}
		}
	}
	return statuses
}

func degradedOf(statuses []viewdata.HostSourceStatus) []bool {
	marks := make([]bool, len(statuses))
	for i, status := range statuses {
		marks[i] = status.Degraded
	}
	return marks
}

// exhaustBudget spends the burst on estimated bytes, then drains one change
// at the sustained rate. The window stays degraded until half the burst returns.
func (d *deliveryUnderTest) exhaustBudget(t *testing.T, owner string) {
	t.Helper()
	v := &sourceView{id: "budget", owner: owner}
	for i := range viewdata.BurstBytes/viewdata.BatchBytes + 1 {
		d.Add(viewdata.Item{View: v, Event: viewEventOf(v.id, viewdata.KindChanges, strconv.Itoa(i+1)), Bytes: viewdata.BatchBytes, Immediate: true})
	}
	d.clock.advance(viewdata.BatchBytes * time.Second / viewdata.SustainedBytes)
	require.True(t, d.degraded(owner))
	require.Zero(t, d.Stats().Held)
}

func TestDeliveryBudgetAnnouncementSurvivesAFullViewQueue(t *testing.T) {
	for _, degraded := range []bool{true, false} {
		t.Run(map[bool]string{true: "degradation", false: "recovery"}[degraded], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := boundedSourceViewFixture(t, 0, 0)
				defer v.close()
				v.session.views = map[string]*sourceView{v.id: v}
				d := newDeliveryUnderTest()
				v.session.coordinator.delivery = d.Delivery
				window := newDeliveredWindow()
				d.windows.reach(v.owner, window)
				if !degraded {
					d.exhaustBudget(t, v.owner)
				}
				v.syncLocked("")
				for range sourceViewQueueItems {
					v.statusLocked()
				}
				require.Len(t, v.queue, sourceViewQueueItems)
				if degraded {
					d.exhaustBudget(t, v.owner)
				} else {
					d.clock.advance(2 * time.Second)
					require.False(t, d.degraded(v.owner))
				}
				v.announceLater()
				go v.emitLoop()
				synctest.Wait()
				d.run(t, time.Second)
				marks := degradedOf(statusesOf(window, v.id))
				require.Len(t, marks, sourceViewQueueItems+2)
				require.Equal(t, degraded, marks[len(marks)-1])
				last := window.batches[len(window.batches)-1]
				require.Equal(t, strconv.Itoa(sourceViewQueueItems+2), last[len(last)-1].Sequence)
				require.Zero(t, d.Stats().Rebuilds)
			})
		})
	}
}

func TestTheViewsOfAWindowOverItsBudgetSayDegradedOnTheirStatusAndTheViewsOfAnotherWindowDoNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		quiet := admittedReadTarget(t, rig.ctrl, "p1", "conn-2", "native::Pod")
		a, actx := rig.window(t)
		b, bctx := rig.window(t)

		// The delivery of each window keeps to a small budget, so that a few changes are over it, and it asks the coordinator what the real delivery does.
		d := newDeliveryUnderTest(viewdata.WithBudget(16<<10, 64<<10))
		announce := d.announce
		d.announce = func(owner string) {
			announce(owner)
			rig.ctrl.sources.announceOwner(owner)
		}
		d.resync = rig.ctrl.sources.resyncOwner
		rig.ctrl.sources.delivery = d.Delivery
		windowA, windowB := newTimedWindow(d.clock), newDeliveredWindow()
		d.windows.reach(a.Principal().Owner(), windowA)
		d.windows.reach(b.Principal().Owner(), windowB)

		// The first window reads the list that changes, and the second one that does not. They are two upstreams: the sessions share nothing.
		busy := rig.open(actx, t)
		other, err := rig.ctrl.OpenSourceView(bctx, "p1", HostSourceViewRequest{TargetID: quiet.TargetID, Target: quiet.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.SyncSourceView(bctx, "p1", other.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 2)
		var feed scriptedSourceOpen
		for _, open := range opens {
			snapshot(open, "r0")
			if open.request.Target.Route.Connection == rig.target.Target.Route.Connection {
				feed = open
			}
		}
		synctest.Wait()
		d.run(t, time.Second)
		require.Equal(t, []bool{false}, degradedOf(statusesOf(windowA.deliveredWindow, busy.ViewID)), "a window within its budget says nothing of it")

		for i := range 60 {
			upserted(feed, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(feed.request.Target, "row-"+strconv.Itoa(i), ""))})
		}
		synctest.Wait()
		d.run(t, 5*time.Minute)

		marks := degradedOf(statusesOf(windowA.deliveredWindow, busy.ViewID))
		require.Equal(t, []bool{false, true, false}, marks, "the window was over its budget while its changes waited: its view said so, and said when it was not")
		require.Equal(t, []bool{false}, degradedOf(statusesOf(windowB, other.ViewID)), "the other window's view says nothing of the first window's budget")
		require.False(t, d.degraded(b.Principal().Owner()))
		states := rig.events.EventsWithKey(EventSourceState)
		require.NotEmpty(t, states, "the sessions told every window their states")
		for _, emitted := range states {
			require.Len(t, emitted.Data, 1)
			state, ok := emitted.Data[0].(HostSourceStateEvent)
			require.True(t, ok)
			require.False(t, state.Status.Degraded, "the state of a session, which every window hears of, says nothing of any window's budget")
		}
		require.Zero(t, d.Stats().Dropped)
		require.Zero(t, d.Stats().Rebuilds, "no view was built again for the budget")
		require.Zero(t, d.timers())
	})
}

// A view that opens while its window is over its budget says so on the end of its first snapshot, and one that is built again does.
func TestAViewThatOpensWhileItsWindowIsOverItsBudgetSaysSoFromItsFirstStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		a, actx := rig.window(t)
		d := newDeliveryUnderTest()
		d.resync, d.announce = rig.ctrl.sources.resyncOwner, rig.ctrl.sources.announceOwner
		rig.ctrl.sources.delivery = d.Delivery
		window := newDeliveredWindow()
		owner := a.Principal().Owner()
		d.windows.reach(owner, window)

		d.exhaustBudget(t, owner)

		view := rig.open(actx, t)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "r0")
		synctest.Wait()
		d.run(t, time.Second)
		require.Equal(t, []bool{true}, degradedOf(statusesOf(window, view.ViewID)), "the first status that the view tells its window says that the window is over its budget")
		d.run(t, 2*time.Second)
		require.Equal(t, []bool{true, false}, degradedOf(statusesOf(window, view.ViewID)), "and the next, when the budget is back, says that it is not")
	})
}
