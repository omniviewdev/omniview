package resource

import (
	"context"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The end of an action run refreshes the sessions that read its target and send no updates (source_run_refresh.go). The run is the one the history of runs observes: the tests end
// runs through the observer that the history binds, as the recorder of the action hub does when a run's outcome is committed.

// listOfPodsWithoutUpdates is the catalog of the rig's pods with no capability to follow them: a session that reads them is told no change, and reads its source again to see one.
func listOfPodsWithoutUpdates(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return canonicalTestCatalog("p1", "native::Pod"), nil
}

// runStart is the start of an action run on a row, as a recorder hands it to the history of runs.
func (r *audienceRig) runStart(plugin, connection, id string) actions.RunStart {
	target := r.target.Target
	request := resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: connection},
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, Scope: []resourcev2.ScopeEntry{}, ID: id,
		}},
		Action: "scale",
	}
	return actions.RunStart{PluginID: plugin, Request: request, Dispatched: func() bool { return true }}
}

// runEnds is the end of an action run on a row, as the history that the resource service keeps of runs is told of it. The run is bound before it ends, as a recorder binds it before the
// run is dispatched.
func (r *audienceRig) runEnds(t *testing.T, plugin, connection, id string, outcome sdkaction.Outcome) {
	t.Helper()
	observer := r.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), r.runStart(plugin, connection, id))
	require.NotNil(t, observer, "a run on one resource is observed")
	observer.Finish(outcome)
}

// currentRows are the rows that a view holds in the generation it is in now: the snapshot of a new generation replaces what the view held, as the page's does.
func (r *audienceRig) currentRows(t *testing.T, view viewdata.Opened) []string {
	t.Helper()
	held, generation := map[string]bool{}, ""
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		switch event.Kind {
		case "reset":
			clear(held)
			generation = ""
		case "snapshot":
			if event.ViewGeneration != generation {
				clear(held)
				generation = event.ViewGeneration
			}
			for _, record := range event.Records {
				held[record.Record.Reference.Address.ID] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(held))
}

// awaitCurrentRows waits until the view holds exactly the rows in the generation it is in: the events it emits are what the wait is for.
func (r *audienceRig) awaitCurrentRows(t *testing.T, view viewdata.Opened, ids ...string) {
	t.Helper()
	for {
		emitted := r.events.CountEvents(view.ViewID)
		if slices.Equal(r.currentRows(t, view), ids) {
			return
		}
		r.events.WaitForNEvents(t, view.ViewID, emitted+1, time.Minute)
	}
}

// A person deletes a row through the action hub, which records the run and tells the history of runs when it ends: the list that shows the row, whose source sends no updates, shows it
// gone without a refresh. Nothing but the end of the run was asked of the host.
func TestDeletingARowThroughTheActionHubRefreshesTheListThatShowsIt(t *testing.T) {
	rig := newAudienceRig(t, listOfPodsWithoutUpdates)
	_, wctx := rig.window(t)
	view := rig.open(wctx, t)
	first := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(first, "web-1", "web-2")
	rig.awaitCurrentRows(t, view, "web-1", "web-2")

	activity := newTestActionRecorder(t, rig.ctrl)
	rig.ctrl.SetRecorder(actions.NewRecorder(activity, nil, actions.WithRunParamsKey(rig.ctrl.RefreshAfterRuns())))
	rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
	rig.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		address := request.Reference.Address
		return canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID), nil
	}
	get := admittedGetRequest(t, rig.ctrl, "p1", "conn-1", "native::Pod", "web-2")
	_, err := rig.ctrl.Mutate(wctx, "p1", resourcev2.MutationRequest{
		Route: get.Request.Route, Reference: get.Request.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
	})
	require.NoError(t, err)

	refresh := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(refresh, "web-1")
	rig.awaitCurrentRows(t, view, "web-1")
}

func TestAnActionRunThatEndsRefreshesTheSessionThatReadsItsTargetOnceForEveryWindowThatReadsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "two windows read one session")
		require.Equal(t, resourcev2.SourceModeSnapshot, opens[0].request.Mode, "and the plugin sends it no updates")
		snapshot(opens[0], "web-1", "web-2")
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-2"}, rig.currentRows(t, viewA))

		// The run deleted web-2.
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Len(t, again, 1, "the session reads its source once, however many windows show it")
		snapshot(again[0], "web-1")
		synctest.Wait()
		require.Equal(t, []string{"web-1"}, rig.currentRows(t, viewA), "the window shows the row as the source has it now, with no refresh asked for")
		require.Equal(t, []string{"web-1"}, rig.currentRows(t, viewB))
	})
}

func TestAnActionRunDoesNotRefreshASessionThatIsToldItsChangesOrOneThatDoesNotHoldItsTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		following := newAudienceRig(t, nil)
		_, fctx := following.window(t)
		following.open(fctx, t)
		synctest.Wait()
		opens, _ := following.provider.drain()
		require.Len(t, opens, 1)
		require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, opens[0].request.Mode)
		snapshot(opens[0], "web-1")
		synctest.Wait()
		following.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ := following.provider.drain()
		require.Empty(t, again, "a session that follows its source is told of the change by it")

		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		first, _ := rig.provider.drain()
		snapshot(first[0], "web-1")
		synctest.Wait()
		for name, end := range map[string]func(){
			"another row":        func() { rig.runEnds(t, "p1", "conn-1", "db-1", sdkaction.OutcomeSucceeded) },
			"another connection": func() { rig.runEnds(t, "p1", "conn-2", "web-1", sdkaction.OutcomeSucceeded) },
			"another plugin":     func() { rig.runEnds(t, "p2", "conn-1", "web-1", sdkaction.OutcomeSucceeded) },
		} {
			end()
			synctest.Wait()
			again, _ = rig.provider.drain()
			require.Empty(t, again, "a run on %s does nothing", name)
		}
	})
}

func TestAnActionRunThatWasNeverDispatchedChangedNothingAndRefreshesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		snapshot(opens[0], "web-1")
		synctest.Wait()

		start := rig.runStart("p1", "conn-1", "web-1")
		start.Dispatched = func() bool { return false }
		for _, outcome := range []sdkaction.Outcome{sdkaction.OutcomeDenied, "skipped", sdkaction.OutcomeCancelled, sdkaction.OutcomeFailed, sdkaction.OutcomeUnknown} {
			rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start).Finish(outcome)
		}
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Empty(t, again, "a run that was refused before it was dispatched, or skipped, did not touch the row")

		// A run that was dispatched may have changed it, whatever it ended with.
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeUnknown)
		synctest.Wait()
		again, _ = rig.provider.drain()
		require.Len(t, again, 1)
	})
}

func TestASessionIsRefreshedForRunsAtMostOnceInFiveSecondsAndTheRunsOfTheWaitAreNotLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		snapshot(opens[0], "web-1", "web-2", "web-3")
		synctest.Wait()
		refreshes := func() int {
			synctest.Wait()
			again, _ := rig.provider.drain()
			for _, open := range again {
				snapshot(open, "web-1", "web-2", "web-3")
			}
			synctest.Wait()
			return len(again)
		}

		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		require.Equal(t, 1, refreshes(), "the first run refreshes the session at once")
		// Three more runs end inside the five seconds: they are one refresh, when the five seconds are over, and not one for each and not none.
		time.Sleep(2 * time.Second)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		time.Sleep(time.Second)
		rig.runEnds(t, "p1", "conn-1", "web-3", sdkaction.OutcomeSucceeded)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeFailed)
		require.Zero(t, refreshes(), "inside the five seconds there is no refresh")
		time.Sleep(2*time.Second - time.Millisecond)
		require.Zero(t, refreshes(), "the five seconds are measured from the refresh the first run made")
		time.Sleep(time.Millisecond)
		require.Equal(t, 1, refreshes(), "when they are over the runs that ended in them are read once")

		// A run that ends after another five seconds has passed is not held back, and one that ends inside the next five is owed again.
		time.Sleep(5 * time.Second)
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		require.Equal(t, 1, refreshes())
		time.Sleep(time.Second)
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		require.Zero(t, refreshes())
		time.Sleep(4 * time.Second)
		require.Equal(t, 1, refreshes())
		// Nothing is waiting once the refresh is made: a window that is quiet holds no timer, and the bubble ends with no goroutine that waits for time.
	})
}

func TestSourceRunRefreshSkipsOneShotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		read := acquireNativeRead(ctx, t, rig.ctrl, rig.target, "none")
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		key, err := resourcev2.AddressKey(rig.runStart("p1", "conn-1", "r1").Request.Reference.Address)
		require.NoError(t, err)
		nativeBaseline(ctx, t, read, key)
		rig.runEnds(t, "p1", "conn-1", "r1", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Empty(t, again, "a query must not be restarted by an unrelated run")
	})
}

func TestSourceRunRefreshConsumesOwedTimerAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		sc := rig.ctrl.sources
		var fire func()
		sc.runAfterFunc = func(_ time.Duration, call func()) func() bool {
			fire = call
			return func() bool { return false } // The callback already left the timer queue.
		}
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		check := func(n int) {
			t.Helper()
			synctest.Wait()
			opens, _ := rig.provider.drain()
			require.Len(t, opens, n)
			for _, open := range opens {
				snapshot(open, "web-1")
			}
			synctest.Wait()
		}
		check(1)
		end := func() { rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded) }
		end()
		check(1)
		end()
		check(0)
		require.NotNil(t, fire)
		time.Sleep(sourceRunRefreshInterval - time.Millisecond)
		fire()
		check(0)
		stale := fire
		time.Sleep(time.Millisecond)
		end()
		check(1)
		end()
		check(0)
		stale()
		check(0)
		time.Sleep(sourceRunRefreshInterval)
		fire()
		check(1)
	})
}

func TestSourceRunRefreshCoalescesBeforeAWorkerWaitsForAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		gate := rig.gate()
		a, actx := rig.window(t)
		_, bctx := rig.window(t)
		rig.open(actx, t)
		other := admittedReadTarget(t, rig.ctrl, "p1", "conn-2", "native::Pod")
		open, err := rig.ctrl.openView(bctx, "p1", HostSourceViewRequest{TargetID: other.TargetID, Target: other.Target, Updates: "none"})
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.syncView(bctx, "p1", open.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 2)
		for _, first := range opens {
			snapshot(first, "web-1")
		}
		synctest.Wait()
		park := gate.parkNext(a, observedWatchOperation, nil)
		defer close(park.release)
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		select {
		case <-park.reached:
		default:
			t.Fatal("refresh never reached the reader gate")
		}
		for range 500 {
			rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		}
		start := rig.runStart("p1", "conn-2", "web-1")
		start.Request.Reference.Address.Authority = other.Target.Authority
		rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start).Finish(sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Len(t, again, 1, "a slow admission must not block other sessions")
		require.Equal(t, "conn-2", again[0].request.Target.Route.Connection)
		sc := rig.ctrl.sources
		sc.mu.Lock()
		workers, waiting := sc.runWorkers, len(sc.runQueue)
		sc.mu.Unlock()
		require.Equal(t, 1, workers, "only the slow session owns a worker")
		require.Zero(t, waiting, "new completions coalesce with the active session")
	})
}

func TestDeliveryReadmitsRefreshRowsWithoutAnotherFrame(t *testing.T) {
	for _, sink := range []string{"native", "page", "replay"} {
		t.Run(sink, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkRefreshHandoff(t, sink) })
		})
	}
}

func checkRefreshHandoff(t *testing.T, sink string) {
	t.Helper()
	rig := newAudienceRig(t, listOfPodsWithoutUpdates)
	gate := rig.gate()
	a, actx := rig.window(t)
	b, bctx := rig.window(t)
	d := newDeliveryUnderTest()
	rig.ctrl.sources.delivery = d.Delivery
	wa, wb := newDeliveredWindow(), newDeliveredWindow()
	d.windows.reach(a.Principal().Owner(), wa)
	if sink == "native" {
		d.windows.reach(b.Principal().Owner(), wb)
	} else {
		d.windows.reach(b.Principal().Owner(), &deliveredPage{deliveredWindow: wb})
	}
	viewA := rig.open(actx, t)
	viewB, secondB := rig.open(bctx, t), rig.open(bctx, t)
	synctest.Wait()
	opens, _ := rig.provider.drain()
	require.Len(t, opens, 1)
	snapshot(opens[0], "old")
	synctest.Wait()
	d.run(t, viewdata.BatchInterval)
	ids := []string{viewB.ViewID, secondB.ViewID}
	since := map[string]string{viewB.ViewID: viewB.PullCursor, secondB.ViewID: secondB.PullCursor}
	pull := func() viewdata.Batch {
		reply, err := rig.ctrl.pullViewEvents(bctx, ids, since)
		require.NoError(t, err)
		return reply
	}
	if sink != "native" {
		first := pull()
		require.Len(t, first.Cursors, 2)
		since = first.Cursors
		require.Empty(t, pull())
	} else {
		// The window has spent its budget, so the refresh is still to be told when the host refuses the reader.
		d.exhaustBudget(t, b.Principal().Owner())
	}
	rig.runEnds(t, "p1", "conn-1", "old", sdkaction.OutcomeSucceeded)
	synctest.Wait()
	again, _ := rig.provider.drain()
	require.Len(t, again, 1)
	snapshot(again[0], "private")
	synctest.Wait()
	if sink != "native" {
		d.run(t, viewdata.BatchInterval)
		if sink == "replay" {
			require.Len(t, pull().Cursors, 2)
		}
	}
	asked := len(gate.authoritiesAsked(b, observedWatchOperation))
	gate.refuseType(b, rig.target.Target.Type)
	var events []viewdata.Event
	if sink == "native" {
		before := len(wb.batches)
		d.run(t, time.Second)
		events = slices.Concat(wb.batches[before:]...)
	} else {
		events = pull().Events
	}
	synctest.Wait()
	for _, event := range events {
		require.Empty(t, event.Records)
		require.Empty(t, event.Upserts)
		require.Empty(t, event.Removes)
		require.Empty(t, event.MemberRevisions)
	}
	require.Len(t, gate.authoritiesAsked(b, observedWatchOperation), asked+1, "one ticket for both views")
	require.False(t, rig.hasView(viewB))
	require.False(t, rig.hasView(secondB))
	require.True(t, rig.hasView(viewA))
	require.True(t, slices.ContainsFunc(slices.Concat(wa.batches...), func(event viewdata.Event) bool {
		return len(event.Records) == 1 && event.Records[0].Record.Reference.Address.ID == "private"
	}))
}

func TestARefreshForARunIsAdmittedLikeAnyReadAndRetiresTheReaderTheHostRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1", "web-2")
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-2"}, rig.currentRows(t, viewB))

		// The host stops admitting the second window to the list before the run ends: the refresh gives it nothing, and gives the first window the rows the source has now.
		gate.refuse(b)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Len(t, again, 1, "the session still has a reader, so it is refreshed")
		snapshot(again[0], "web-1", "web-9")
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-9"}, rig.currentRows(t, viewA))
		require.NotContains(t, rig.delivered(t, viewB), "web-9", "the reader that the host refuses is given no row of the refresh")
		require.False(t, rig.hasView(viewB), "and its view is retired, alone")
		require.True(t, rig.hasView(viewA))
	})
}
