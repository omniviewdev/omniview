package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the views of the coordinator do with the delivery of the events of views to the windows that own them (backend/pkg/viewdata, where who is told, when, in what order and what is
// let go are tested): the sizes of what a view makes, the pages that pull for it and what is held for them when access is revoked.

// deliveryClock is the time the delivery reads and waits on, which a test moves.
type deliveryClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*deliveryTimer
}

type deliveryTimer struct {
	at      time.Time
	call    func()
	stopped bool
}

func newDeliveryClock() *deliveryClock {
	return &deliveryClock{mu: sync.Mutex{}, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), timers: nil}
}

func (c *deliveryClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *deliveryClock) afterFunc(wait time.Duration, call func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &deliveryTimer{at: c.now.Add(wait), call: call, stopped: false}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		pending := !timer.stopped
		timer.stopped = true
		return pending
	}
}

// fireNext runs just one callback, even if it arms another timer at the same instant.
func (c *deliveryClock) fireNext(until time.Time) bool {
	c.mu.Lock()
	var next *deliveryTimer
	for _, timer := range c.timers {
		if !timer.stopped && !timer.at.After(until) && (next == nil || timer.at.Before(next.at)) {
			next = timer
		}
	}
	if next == nil {
		c.now = until
		c.mu.Unlock()
		return false
	}
	next.stopped = true
	c.now = next.at
	c.mu.Unlock()
	next.call()
	return true
}

// advance moves the time, and runs the timers that fall due on the way in the order they fall due.
func (c *deliveryClock) advance(by time.Duration) {
	until := c.Now().Add(by)
	for c.fireNext(until) {
	}
}

// deliveryWindows says which window serves each owner, as the realm of windows does: the owner that is not reached has the error the realm gives.
type deliveryWindows struct {
	mu      sync.Mutex
	windows map[string]application.Window
	failing map[string]error
}

func newDeliveryWindows() *deliveryWindows {
	return &deliveryWindows{mu: sync.Mutex{}, windows: make(map[string]application.Window), failing: make(map[string]error)}
}

func (w *deliveryWindows) WindowOf(owner string) (application.Window, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.failing[owner]; err != nil {
		return nil, err
	}
	if window, ok := w.windows[owner]; ok {
		return window, nil
	}
	return nil, invocation.ErrWindowUnavailable
}

func (w *deliveryWindows) reach(owner string, window application.Window) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.windows[owner] = window
	delete(w.failing, owner)
}

func (w *deliveryWindows) fail(owner string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failing[owner] = err
}

// deliveredWindow is a native window as Wails builds it, to the extent that a batch reaches it: through its own, and it records what it was told.
type deliveredWindow struct {
	application.Window

	mu      sync.Mutex
	batches [][]viewdata.Event
	named   []string
}

func newDeliveredWindow() *deliveredWindow {
	return &deliveredWindow{Window: nil, mu: sync.Mutex{}, batches: nil, named: nil}
}

func (w *deliveredWindow) DispatchWailsEvent(event *application.CustomEvent) {
	batch, _ := event.Data.(viewdata.Batch)
	w.mu.Lock()
	w.batches, w.named = append(w.batches, batch.Events), append(w.named, event.Name)
	w.mu.Unlock()
}

// told lists, for each batch the window was told, the ids of the views whose events it held, in order.
func (w *deliveredWindow) told() [][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	batches := make([][]string, len(w.batches))
	for i, events := range w.batches {
		for _, event := range events {
			batches[i] = append(batches[i], event.ViewID+"/"+event.Kind+"/"+event.Sequence)
		}
	}
	return batches
}

// deliveredPage is the page of a browser: Wails names it by a client, cannot address it, and sends what it emits to every page.
type deliveredPage struct {
	*deliveredWindow
	global [][]any
}

func (p *deliveredPage) ID() uint         { return 1 }
func (p *deliveredPage) ClientID() string { return "page" }

func (p *deliveredPage) EmitEvent(name string, data ...any) bool {
	batch, _ := data[0].(viewdata.Batch)
	p.mu.Lock()
	p.global = append(p.global, data)
	p.batches, p.named = append(p.batches, batch.Events), append(p.named, name)
	p.mu.Unlock()
	return true
}

func viewEventOf(view, kind, sequence string) viewdata.Event {
	var event viewdata.Event
	event.ViewID, event.Kind, event.Sequence = view, kind, sequence
	return event
}

// deliveryUnderTest is a delivery on a clock that a test moves, with the windows a test gives it. resynced lists the owners whose views it asked to be built again. The delivery
// itself is tested in package viewdata; what is tested here is what the views of the coordinator do with it.
type deliveryUnderTest struct {
	*viewdata.Delivery
	clock    *deliveryClock
	windows  *deliveryWindows
	mu       sync.Mutex
	resynced []string
	// announced lists the owners whose views the delivery asked to tell their window their status again, in order: each time what the budget of their window says of them changed.
	announced []string
	views     map[string]*sourceView
	// interval is the least time between two batches of a window, which the clock is moved by. resync and announce are what the delivery runs: a test replaces them.
	interval         time.Duration
	resync, announce func(owner string)
}

func newDeliveryUnderTest(options ...viewdata.Option) *deliveryUnderTest {
	d := &deliveryUnderTest{clock: newDeliveryClock(), windows: newDeliveryWindows(), views: make(map[string]*sourceView), interval: viewdata.BatchInterval}
	d.resync = func(owner string) {
		d.mu.Lock()
		d.resynced = append(d.resynced, owner)
		d.mu.Unlock()
	}
	d.announce = func(owner string) {
		d.mu.Lock()
		d.announced = append(d.announced, owner)
		d.mu.Unlock()
	}
	options = append([]viewdata.Option{viewdata.WithClock(d.clock.Now, d.clock.afterFunc)}, options...)
	d.Delivery = viewdata.NewDelivery(func(owner string) { d.resync(owner) }, func(owner string) { d.announce(owner) }, options...)
	d.SetWindows(d.windows)
	return d
}

// The test names of what the delivery does, which the tests were written in.
func (d *deliveryUnderTest) timers() int                { return d.Timers() }
func (d *deliveryUnderTest) retire(owner string)        { d.Retire(owner) }
func (d *deliveryUnderTest) degraded(owner string) bool { return d.Degraded(owner) }
func (d *deliveryUnderTest) pull(owner string, ids []string, since map[string]string) viewdata.Batch {
	return d.Pull(owner, ids, since)
}

// Synthetic views start with a known cursor. Tests of the binding use real opens.
func (d *deliveryUnderTest) add(owner string, event viewdata.Event, bytes int, done func()) {
	d.mu.Lock()
	v := d.views[event.ViewID]
	if v == nil {
		v = &sourceView{id: event.ViewID, owner: owner, cursors: viewdata.Cursors{Current: "initial"}}
		d.views[event.ViewID] = v
	}
	d.mu.Unlock()
	d.Add(viewdata.Item{View: v, Event: event, Bytes: bytes, Done: done})
}

func (d *deliveryUnderTest) pageBatch(owner, id, cursor string) viewdata.Batch {
	return d.pull(owner, []string{id}, map[string]string{id: cursor})
}

func (d *deliveryUnderTest) resyncs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.resynced)
}

func noCharge() {}

// timedWindow is a native window that notes when it was told each batch, on the clock that a test moves.
type timedWindow struct {
	*deliveredWindow
	clock *deliveryClock
	times []time.Time
}

func newTimedWindow(clock *deliveryClock) *timedWindow {
	return &timedWindow{deliveredWindow: newDeliveredWindow(), clock: clock, times: nil}
}

func (w *timedWindow) DispatchWailsEvent(event *application.CustomEvent) {
	at := w.clock.Now()
	w.mu.Lock()
	w.times = append(w.times, at)
	w.mu.Unlock()
	w.deliveredWindow.DispatchWailsEvent(event)
}

// run moves the clock on by the time, one timer at a time, and lets every goroutine that a timer woke finish before the next one falls due: what a test sees does not depend on how the
// scheduler orders the worker of a view and a timer.
func (d *deliveryUnderTest) run(t *testing.T, by time.Duration) {
	t.Helper()
	end := d.clock.Now().Add(by)
	for ticks := 0; d.clock.fireNext(end); ticks++ {
		if ticks >= 1000 {
			t.Fatalf("delivery timers did not settle by %s (clock stuck at %s)", end, d.clock.Now())
		}
		synctest.Wait()
	}
	synctest.Wait()
}

func TestDeliverySnapshotFitsBeforeAssigningSequences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Two observations of about 2.25 MiB each under the estimate that splits a snapshot, so that each has its own batch.
		v := boundedSourceViewFixture(t, 384<<10, 2)
		defer v.close()
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.Delivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		v.syncLocked("")
		v.statusLocked()
		go v.emitLoop()
		synctest.Wait()
		require.Equal(t, [][]string{{"view/snapshot/1"}, {"view/snapshot/2", "view/snapshotEnd/3"}}, window.told(), "the end of a snapshot, which its rows wait for, is not paced")
		d.clock.advance(d.interval)
		require.Equal(t, [][]string{{"view/snapshot/1"}, {"view/snapshot/2", "view/snapshotEnd/3"}, {"view/status/4"}}, window.told())
		require.Len(t, window.batches[0][0].Records, 1)
		require.Len(t, window.batches[1][0].Records, 1)
	})
}

// A window pays for what it is sent. The estimate that reserves memory before a row is encoded takes a character for six bytes, and is no price.
func TestDeliveryChargesASnapshotTheBytesItEncodes(t *testing.T) {
	for name, fields := range map[string][]string{"whole rows": nil, "named fields": {"/large"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := boundedSourceViewFixture(t, 4<<10, 300)
				defer v.close()
				v.projection = viewdata.Projection{Fields: fields}
				v.fields = sourceFields(v.projection)
				d := newDeliveryUnderTest()
				v.session.coordinator.delivery = d.Delivery
				window := newDeliveredWindow()
				d.windows.reach(v.owner, window)
				v.syncLocked("")
				go v.emitLoop()
				synctest.Wait()
				encoded, rows := 0, 0
				for _, batch := range window.batches {
					for _, event := range batch {
						size, err := sourceJSONSize(event)
						require.NoError(t, err)
						encoded += size
						rows += len(event.Records)
					}
				}
				require.InEpsilon(t, encoded, d.Stats().Used, 0.1)
				require.Equal(t, 300, rows)
			})
		})
	}
}

// An encoded chunk holds its own bytes and no more, so the next one does not wait until the window was told it.
func TestDeliverySnapshotDoesNotWaitForAnEarlierChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, 0, 3*sourceViewChunkRecords)
		defer v.close()
		for id, member := range v.session.members {
			member.transient = 140 << 20
			v.session.members[id] = member
		}
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.Delivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		d.add(v.owner, viewEventOf("other", "status", "1"), viewdata.ControlBytes, noCharge)
		v.syncLocked("")
		require.Len(t, v.snapshotChunks, 3, "one record is decoded at a time, so a chunk takes as many as it may hold")
		generation := v.generation
		go v.emitLoop()
		synctest.Wait()
		d.clock.advance(d.interval)
		synctest.Wait()
		require.Equal(t, [][]string{{"other/status/1"}, {"view/snapshot/1", "view/snapshot/2", "view/snapshot/3", "view/snapshotEnd/4"}}, window.told())
		require.Equal(t, generation, window.batches[1][0].ViewGeneration)
		require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
		v.transientLedger.release(maxSourceTransientBytes)
	})
}

func TestDeliverySnapshotCannotWaitOnItsOwnQueuedChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, 0, 1)
		defer v.close()
		m := v.session.members["0"]
		m.transient = 140 << 20
		v.session.members["0"] = m
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.Delivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)

		v.syncLocked("")
		// Before the worker starts, another frame queues a charge that only
		// this worker can release, and only after finishing the snapshot.
		v.changesLocked([]sourceMember{m}, nil)
		go v.emitLoop()
		synctest.Wait()
		for range 3 {
			d.clock.advance(d.interval)
			synctest.Wait()
		}
		var ended bool
		for _, batch := range window.batches {
			for _, event := range batch {
				if event.Kind == "snapshotEnd" {
					require.False(t, event.ViewSyncFailed)
					ended = true
				}
			}
		}
		require.True(t, ended, "the later change cannot prevent its own snapshot from finishing")
		require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
		v.transientLedger.release(maxSourceTransientBytes)
	})
}

func TestDeliveryCloseCancelsBlockedViews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		d.windows.reach("owner", &deliveredPage{deliveredWindow: newDeliveredWindow()})
		d.add("owner", viewEventOf("held", "snapshot", "1"), viewdata.BatchBytes, noCharge)
		d.add("owner", viewEventOf("held", "snapshot", "2"), viewdata.BatchBytes, noCharge)
		d.clock.advance(d.interval)
		defer d.retire("owner")
		for range 3 {
			v := boundedSourceViewFixture(t, 0, 1)
			v.session.coordinator.delivery = d.Delivery
			v.syncLocked("")
			stopped := make(chan struct{})
			go func() {
				v.emitLoop()
				close(stopped)
			}()
			synctest.Wait()
			v.close()
			synctest.Wait()
			select {
			case <-stopped:
			default:
				t.Fatal("closing a view left its worker blocked on a page that stopped pulling")
			}
			require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
			v.transientLedger.release(maxSourceTransientBytes)
		}
	})
}

func TestDeliveryRejectsSingleOversizedRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, viewdata.BatchBytes+1, 1)
		defer v.close()
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.Delivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		v.syncLocked("")
		go v.emitLoop()
		synctest.Wait()
		d.clock.advance(d.interval)
		var failed bool
		for _, batch := range window.batches {
			for _, event := range batch {
				require.Empty(t, event.Records)
				if event.ViewSyncFailed {
					require.Equal(t, "RESOURCE_LIMIT", event.Status.Error.Code)
					failed = true
				}
			}
		}
		require.True(t, failed, "an indivisible row that exceeds the batch bound fails the view")
	})
}

func eventsOf(events []viewdata.Event) []string {
	told := make([]string, len(events))
	for i, event := range events {
		told[i] = event.ViewID + "/" + event.Kind + "/" + event.Sequence
	}
	return told
}

func TestDeliveryPageCannotReplayRetiredSourceViewRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, 0, 1)
		defer v.close()
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.Delivery
		d.windows.reach(v.owner, &deliveredPage{deliveredWindow: newDeliveredWindow()})
		v.cursors.Current = "initial"
		v.session.updateCount()
		v.syncLocked("")
		go v.emitLoop()
		synctest.Wait()
		d.run(t, d.interval)

		offered := d.pageBatch(v.owner, v.id, "initial")
		require.Equal(t, []string{"view/snapshot/1", "view/snapshotEnd/2"}, eventsOf(offered.Events))
		require.Equal(t, "1", *offered.Events[1].Status.Count.Value)
		// Lose the reply and retire the revision without purging the outbox.
		v.mu.Lock()
		v.retireDeliveryLocked()
		v.mu.Unlock()
		require.Empty(t, d.pageBatch(v.owner, v.id, "initial"))
		require.Zero(t, d.Stats().Held)
	})
}

func TestDeliveryPageRequiresAuthenticatedCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
		realm := invocation.NewWindowRealm(ctrl.RetireSourceOwner, invocation.WithPageSweep(func(client string) application.Window {
			if client == page.ClientID() {
				return page
			}
			return nil
		}, time.Second))
		arm := ctrl.ViewArm()
		service := viewdata.NewService(invocation.NewAuthenticatedWindows(realm), arm, arm)
		ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner)
		ctrl.SetViewWindows(realm)
		direct := context.WithValue(t.Context(), application.WindowKey, page)
		ctx := invocation.WithPage(direct, page.ClientID())
		binding, err := json.Marshal(viewdata.ResourcesBinding{Plugin: "p1", Connection: target.Target.Route.Connection, Type: target.Target.Type, Scope: target.Target.Scope, Representation: target.Target.Representation, Updates: viewdata.UpdatesIfSupported})
		require.NoError(t, err)
		request := viewdata.OpenRequest{Binding: string(binding), TargetID: target.TargetID}
		stale := "old"
		for _, outdated := range []viewdata.OpenRequest{
			{Binding: request.Binding, TargetID: request.TargetID, ExpectedProvider: &stale, ExpectedAuthority: &target.Target.Authority},
			{Binding: request.Binding, TargetID: request.TargetID, ExpectedProvider: &target.Target.Provider, ExpectedAuthority: &stale},
		} {
			got, openErr := service.Open(ctx, outdated)
			requireCode(t, "RESET_REQUIRED", openErr)
			require.Zero(t, got)
		}
		// A label is the label of a target the page holds: without the provider and authority it was resolved for, the host cannot say that it is still the route's.
		for _, unproven := range []viewdata.OpenRequest{
			{Binding: request.Binding, TargetID: request.TargetID},
			{Binding: request.Binding, TargetID: request.TargetID, ExpectedProvider: &target.Target.Provider},
			{Binding: request.Binding, TargetID: request.TargetID, ExpectedAuthority: &target.Target.Authority},
		} {
			got, openErr := service.Open(ctx, unproven)
			requireCode(t, "INVALID_REQUEST", openErr)
			require.Zero(t, got)
		}
		synctest.Wait()
		require.Empty(t, provider.opens)
		request.ExpectedProvider, request.ExpectedAuthority = &target.Target.Provider, &target.Target.Authority
		view, err := service.Open(ctx, request)
		require.NoError(t, err)
		require.Equal(t, target.Target, view.Target)
		defer ctrl.RetireSourceOwner(realm.ScopeForWindow(page).Principal().Owner())
		require.NoError(t, service.Sync(ctx, view.ViewID))
		snapshot(sourceNextOpen(t, provider), "private")
		synctest.Wait()

		require.Equal(t, [][]any{{viewdata.Batch{}}}, page.global, "the global emitter gets only a bare notice")
		ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
		_, err = service.Pull(direct, ids, since)
		require.Error(t, err, "a direct call that Wails resolved to the page is not that page")
		// Even with matching document headers, the caller needs the secret of this open.
		for _, wrong := range []map[string]string{nil, {view.ViewID: "wrong"}} {
			empty, pullErr := service.Pull(ctx, ids, wrong)
			require.NoError(t, pullErr)
			require.Empty(t, empty)
		}
		got, err := service.Pull(ctx, ids, since)
		require.NoError(t, err)
		require.Equal(t, []string{view.ViewID + "/snapshot/1", view.ViewID + "/snapshotEnd/2"}, eventsOf(got.Events))
		require.True(t, got.Cursors[view.ViewID] != "" && got.Cursors[view.ViewID] != view.PullCursor)
		require.NoError(t, service.Close(ctx, view.ViewID))
		synctest.Wait()
		time.Sleep(viewdata.BatchInterval)
		synctest.Wait()
		empty, err := service.Pull(ctx, ids, since)
		require.NoError(t, err)
		require.Empty(t, empty, "a page that explicitly closed a view will not acknowledge any more events")
	})
}

func TestDeliveryHiddenPageResumesAfterLostReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		owner, ctx := rig.window(t)
		d := newDeliveryUnderTest()
		d.resync = rig.ctrl.sources.resyncOwner
		rig.ctrl.sources.delivery = d.Delivery
		id := owner.Principal().Owner()
		d.windows.reach(id, &deliveredPage{deliveredWindow: newDeliveredWindow()})
		view := rig.open(ctx, t)
		session := retryTestSession(rig.ctrl, view.ViewID)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "first")
		synctest.Wait()
		d.clock.advance(d.interval)
		require.NotEmpty(t, d.pageBatch(id, view.ViewID, view.PullCursor).Events)

		d.clock.advance(30 * time.Second)
		upserted(open, observationsOf(open.request.Target, "next")[0])
		synctest.Wait()
		require.True(t, session.viewTransientLedger.reserve(maxSourceTransientBytes), "no page scratch remains while hidden")
		session.viewTransientLedger.release(maxSourceTransientBytes)
		require.Empty(t, d.pageBatch(id, view.ViewID, view.PullCursor).Events, "the old unacknowledged reply is gone")
		synctest.Wait()
		d.clock.advance(d.interval)
		replacement := d.pageBatch(id, view.ViewID, view.PullCursor)
		require.Len(t, replacement.Events, 3)
		require.Equal(t, "reset", replacement.Events[0].Kind)
		require.Equal(t, "snapshot", replacement.Events[1].Kind)
		require.Len(t, replacement.Events[1].Records, 2)
		require.Equal(t, "snapshotEnd", replacement.Events[2].Kind)
		require.Empty(t, d.pageBatch(id, view.ViewID, replacement.Cursors[view.ViewID]))
	})
}

func TestDeliveryPagePendingRevocation(t *testing.T) {
	for _, reason := range []string{"denied", "refused"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				gate := rig.gate()
				owner, ctx := rig.window(t)
				d := newDeliveryUnderTest()
				rig.ctrl.sources.delivery = d.Delivery
				page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
				d.windows.reach(owner.Principal().Owner(), page)
				view := rig.open(ctx, t)
				session := retryTestSession(rig.ctrl, view.ViewID)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				snapshot(open, "private")
				synctest.Wait()
				ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
				if reason == "denied" {
					lost, pullErr := rig.ctrl.pullViewEvents(ctx, ids, since)
					require.NoError(t, pullErr)
					require.Len(t, lost.Events[0].Records, 1)
				}
				d.clock.advance(10 * time.Millisecond)
				upserted(open, observationsOf(open.request.Target, "queued")[0])
				synctest.Wait()
				d.clock.advance(10 * time.Millisecond)
				if reason == "denied" {
					sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
				} else {
					gate.refuseType(owner, rig.target.Target.Type)
					upserted(open, observationsOf(open.request.Target, "refused")[0])
				}
				synctest.Wait()
				require.True(t, session.viewTransientLedger.reserve(maxSourceTransientBytes), "revocation releases held and queued rows before flush or pull")
				session.viewTransientLedger.release(maxSourceTransientBytes)
				d.clock.advance(d.interval - 20*time.Millisecond)
				batch, err := rig.ctrl.pullViewEvents(ctx, ids, since)
				require.NoError(t, err)
				var reset bool
				for _, event := range batch.Events {
					require.Equal(t, view.ViewID, event.ViewID)
					require.Empty(t, event.Records)
					require.Empty(t, event.Upserts)
					require.Empty(t, event.Removes)
					require.Empty(t, event.MemberRevisions)
					require.True(t, event.Status == nil || sourceStatusDenied(event.Status), "ordinary status metadata must not survive revocation")
					reset = reset || event.Kind == "reset"
				}
				require.True(t, reset, "control events must still reach the page")
			})
		})
	}
}

func TestAPageIsGivenTheEventsOfItsOwnerAndOfNoOtherAndTheHostIsAskedAsItsOwnPrincipal(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	d := newDeliveryUnderTest()
	ctrl.sources.delivery = d.Delivery
	a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	d.windows.reach(a.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	d.windows.reach(b.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	d.add(a.Principal().Owner(), viewEventOf("view-a", "snapshot", "1"), 10, noCharge)
	d.add(a.Principal().Owner(), viewEventOf("view-a2", "snapshot", "1"), 10, noCharge)
	d.add(b.Principal().Owner(), viewEventOf("view-b", "snapshot", "1"), 10, noCharge)
	d.clock.advance(d.interval)

	ids := []string{"view-a2", "view-b"}
	since := map[string]string{"view-a": "initial", "view-a2": "initial", "view-b": "initial"}
	got, err := ctrl.pullViewEvents(a.Context(t.Context()), ids, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-a2/snapshot/1"}, eventsOf(got.Events))
	require.Len(t, got.Cursors, 1)
	got, err = ctrl.pullViewEvents(a.Context(t.Context()), ids, got.Cursors)
	require.NoError(t, err)
	require.Empty(t, got)
	got, err = ctrl.pullViewEvents(testInvocationContext(), ids, since)
	require.NoError(t, err)
	require.Empty(t, got, "the host holds no events of a window")
	got, err = ctrl.pullViewEvents(b.Context(t.Context()), ids, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-b/snapshot/1"}, eventsOf(got.Events))
	got, err = ctrl.pullViewEvents(a.Context(t.Context()), []string{"view-a"}, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-a/snapshot/1"}, eventsOf(got.Events), "the other listener's events were never taken")
}
