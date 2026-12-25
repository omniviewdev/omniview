package resource

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type blockingSourceViewEmitter struct {
	entered chan struct{}
	release chan struct{}
	ended   chan struct{}
}

func (e *blockingSourceViewEmitter) Emit(_ string, data ...any) {
	event, ok := data[0].(viewdata.Event)
	if !ok {
		return
	}
	if event.Kind == "snapshot" {
		close(e.entered)
		<-e.release
	} else if event.Kind == "snapshotEnd" {
		close(e.ended)
	}
}

func waitSourceViewTransient(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for source view event")
	}
}

func TestSourceViewBacklogCannotConsumeAnotherWindowsScratch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		d := newDeliveryUnderTest()
		rig.ctrl.sources.delivery = d.Delivery
		window := newDeliveredWindow()
		d.windows.reach(a.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
		d.windows.reach(b.Principal().Owner(), window)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "row")
		synctest.Wait()
		d.run(t, viewdata.BatchInterval)
		s := rig.sessionOf(viewA)
		// A does not pull and B keeps up. Model the scratch that A's backlog and each change take without allocating the corresponding bodies.
		change := func(views ...viewdata.Opened) {
			t.Helper()
			require.True(t, s.lockAdmitted(true, false))
			defer s.unlockAdmitted()
			for _, member := range s.members {
				member.transient = 100 << 20
				for _, view := range views {
					s.views[view.ViewID].changesLocked([]sourceMember{member}, nil)
				}
			}
		}
		held := func() int {
			s.viewTransientLedger.mu.Lock()
			defer s.viewTransientLedger.mu.Unlock()
			return s.viewTransientLedger.used
		}
		change(viewA)
		synctest.Wait()
		d.run(t, viewdata.BatchInterval)
		require.Positive(t, held(), "what waits for A's page still counts against the session cap")
		require.Less(t, held(), 1<<20, "and is charged as what it is, once it is encoded")
		backlog := s.views[viewA.ViewID].transientLedger
		require.True(t, backlog.reserve(100<<20))
		defer backlog.release(100 << 20)
		before := len(window.batches)
		change(viewA, viewB)
		synctest.Wait()
		d.run(t, viewdata.BatchInterval)
		require.Len(t, window.batches, before+1)
		require.Len(t, window.batches[before], 1)
		got := window.batches[before][0]
		require.Equal(t, viewdata.KindChanges, got.Kind, "the backlogged window, not its neighbor, must absorb the overflow")
		require.Len(t, got.Upserts, 1)
	})
}

func TestSourceViewTransientReservationReleasedAfterSizing(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	v.syncLocked("")
	require.True(t, v.synced)
	available := maxSourceTransientBytes - v.snapshotArrayBytes
	require.True(t, v.transientLedger.reserve(available))
	v.transientLedger.release(available)
	v.close()
}

func TestSourceViewTransientContentionAndRelease(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	emitter := &blockingSourceViewEmitter{entered: make(chan struct{}), release: make(chan struct{}), ended: make(chan struct{})}
	v.ctrl.emitter = emitter
	tellViewsTo(v.session.coordinator, emitter)
	v.syncLocked("")
	require.True(t, v.synced)
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(emitter.release) })
		v.close()
	})
	go v.emitLoop()
	waitSourceViewTransient(t, emitter.entered)

	other := newSourceView(v.session, "other", "owner", "target")
	var cost int
	for _, member := range v.session.members {
		cost, _ = v.snapshotMemberTransient(member)
	}
	require.Greater(t, cost, 0)
	available := maxSourceTransientBytes - cost - v.snapshotArrayBytes
	require.True(t, v.transientLedger.reserve(available))
	other.syncLocked("")
	require.False(t, other.synced)
	require.NotNil(t, other.retryCancel)
	require.Nil(t, other.snapshotStatus)
	require.True(t, v.session.transientLedger.reserve(maxSourceTransientBytes))
	v.session.transientLedger.release(maxSourceTransientBytes)
	v.session.staging = make(map[string]sourceMember)
	observation := accountingObservation()
	observation.Record.Representation = v.session.ctx.Value(sourceBindingKey{}).(sourceBinding).Representation
	_, err := v.session.applyLocked(resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}})
	require.NoError(t, err, "a stalled view must not exhaust source admission")
	v.transientLedger.release(available)
	require.Eventually(t, func() bool {
		other.mu.Lock()
		defer other.mu.Unlock()
		return other.synced
	}, time.Second, time.Millisecond)
	other.close()

	release.Do(func() { close(emitter.release) })
	waitSourceViewTransient(t, emitter.ended)
	require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
	v.transientLedger.release(maxSourceTransientBytes)
	v.close()
	other.close()
}

func TestSourceViewChangeTransientContentionAndRelease(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	v.syncLocked("")
	require.True(t, v.synced)
	member := v.session.members["0"]
	v.changesLocked([]sourceMember{member}, nil)
	require.Len(t, v.queue, 1)
	available := maxSourceTransientBytes - v.snapshotArrayBytes - v.queue[0].transient
	require.True(t, v.transientLedger.reserve(available))
	v.changesLocked([]sourceMember{member}, nil)
	require.NotNil(t, v.control)
	require.Equal(t, "overflow", v.control.Reset.Reason)
	v.transientLedger.release(available)
	require.Eventually(t, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.synced
	}, time.Second, time.Millisecond)
	v.close()
}

func TestSourceViewSnapshotArrayContention(t *testing.T) {
	first := boundedSourceViewFixture(t, 0, 1)
	first.syncLocked("")
	require.True(t, first.synced)
	arrayCost := first.snapshotArrayBytes
	var recordCost int
	for _, member := range first.session.members {
		recordCost, _ = first.snapshotMemberTransient(member)
	}
	available := maxSourceTransientBytes - 4*arrayCost - recordCost
	require.Positive(t, available)
	require.True(t, first.transientLedger.reserve(available))
	views := []*sourceView{first}
	for range 3 {
		v := newSourceView(first.session, "view", "owner", "target")
		v.syncLocked("")
		require.True(t, v.synced)
		views = append(views, v)
	}
	last := newSourceView(first.session, "last", "owner", "target")
	last.syncLocked("")
	require.False(t, last.synced)
	require.NotNil(t, last.retryCancel)
	first.transientLedger.release(available)
	require.Eventually(t, func() bool {
		last.mu.Lock()
		defer last.mu.Unlock()
		return last.synced
	}, time.Second, time.Millisecond)
	for _, v := range views {
		v.close()
	}
	last.close()
	require.True(t, first.transientLedger.reserve(maxSourceTransientBytes))
	first.transientLedger.release(maxSourceTransientBytes)
}

type blockingChangeEmitter struct {
	entered chan struct{}
	release chan struct{}
	status  chan struct{}
}

func (e *blockingChangeEmitter) Emit(_ string, data ...any) {
	event, ok := data[0].(viewdata.Event)
	if !ok {
		return
	}
	switch event.Kind {
	case "changes":
		close(e.entered)
		<-e.release
	case "status":
		close(e.status)
	}
}

func TestSourceViewChangeEmissionReservationReleased(t *testing.T) {
	v := boundedSourceViewFixture(t, 0, 1)
	emitter := &blockingChangeEmitter{entered: make(chan struct{}), release: make(chan struct{}), status: make(chan struct{})}
	v.ctrl.emitter = emitter
	tellViewsTo(v.session.coordinator, emitter)
	v.syncLocked("")
	v.changesLocked([]sourceMember{v.session.members["0"]}, nil)
	require.Len(t, v.queue, 1)
	cost := v.queue[0].transient
	require.Positive(t, cost)
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(emitter.release) })
		v.close()
	})
	go v.emitLoop()
	waitSourceViewTransient(t, emitter.entered)
	available := maxSourceTransientBytes - cost
	require.True(t, v.transientLedger.reserve(available))
	v.transientLedger.release(available)
	v.statusLocked()
	release.Do(func() { close(emitter.release) })
	waitSourceViewTransient(t, emitter.status)
	require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
	v.transientLedger.release(maxSourceTransientBytes)
}

func TestSourceViewQueuedChangeReservationLifetime(t *testing.T) {
	first := boundedSourceViewFixture(t, 0, 1)
	first.syncLocked("")
	member := first.session.members["0"]
	first.changesLocked([]sourceMember{member}, nil)
	require.Len(t, first.queue, 1)
	cost := first.queue[0].transient
	require.Positive(t, cost)

	other := newSourceView(first.session, "other", "owner", "target")
	other.syncLocked("")
	available := maxSourceTransientBytes - first.snapshotArrayBytes - other.snapshotArrayBytes - cost - (cost - 1)
	require.Positive(t, available)
	require.True(t, first.transientLedger.reserve(available))
	other.changesLocked([]sourceMember{member}, nil)
	require.NotNil(t, other.control)
	require.Equal(t, "overflow", other.control.Reset.Reason)
	require.Len(t, first.queue, 1)
	first.transientLedger.release(available)
	other.close()

	first.resetLocked("resync", "reset")
	require.Empty(t, first.queue)
	require.True(t, first.transientLedger.reserve(maxSourceTransientBytes))
	first.transientLedger.release(maxSourceTransientBytes)
	first.synced = true
	first.changesLocked([]sourceMember{member}, nil)
	require.Len(t, first.queue, 1)
	first.close()
	other.close()
	require.True(t, first.transientLedger.reserve(maxSourceTransientBytes))
	first.transientLedger.release(maxSourceTransientBytes)
}
