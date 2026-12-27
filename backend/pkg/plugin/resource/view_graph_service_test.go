package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Two views of one window that read one binding share one upstream: one read serves both, a view that joins later is told what the first holds with no read of its own, and the watch of
// the hub is let go of with the last of them.
func TestTwoViewsOfOneWindowAndKeyShareOneUpstreamAndOneWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		a := rig.open(reader, rig.findPods("busy"))
		b := rig.open(reader, rig.findPods("busy"))

		up := rig.upstreamOf(reader)
		assert.Equal(t, 1, rig.reads(graphquery.OperationFind), "one read serves both views")
		for _, opened := range []viewdata.Opened{a, b} {
			told := reader.window.told(opened.ViewID)
			require.NotEmpty(t, told)
			assert.Equal(t, viewdata.KindAnswer, told[0].Kind)
			assert.Contains(t, viewAnswerOf(t, told[0]), "pod-busy")
			assert.Equal(t, "1", told[0].Sequence)
			require.NotNil(t, told[0].State)
			assert.Equal(t, viewdata.PhaseReady, told[0].State.Phase)
			assert.Equal(t, viewdata.FreshnessLive, told[0].State.Freshness)
			assert.Equal(t, viewdata.CoverageComplete, told[0].State.Coverage)
		}

		token := up.token()
		require.NotEmpty(t, token)
		require.NoError(t, rig.arm.Close(reader.ctx, a.ViewID))
		require.Len(t, rig.upstreamsOf(reader), 1, "the other view still reads it")
		require.NoError(t, rig.arm.Close(reader.ctx, b.ViewID))
		synctest.Wait()
		assert.Empty(t, rig.upstreamsOf(reader), "the upstream goes with its last reader")

		admitted, err := rig.queries.boundary.Admit(reader.ctx, graphquery.OperationWatch, invocation.Target{})
		require.NoError(t, err)
		_, err = rig.hub.Next(admitted, reader.scope.Principal(), token, "", 0, graphquery.DetailTrimmed)
		require.Error(t, err, "the watch of the hub was let go of")
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	})
}

// Two windows that read one key never share an upstream: what the hub computes is the caller's, so each reads as itself, holds the watch that its own principal took, and is told what that
// principal reads. A nudge of one window's watch reads for that window and for no other, and a window's watch is not another's.
func TestTwoWindowsOfOneKeyEachReadAsTheirOwnAndNeverShareAnUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		first, second := rig.reader(11), rig.reader(12)
		a := rig.open(first, rig.findPods("busy"))
		b := rig.open(second, rig.findPods("busy"))

		upFirst, upSecond := rig.upstreamOf(first), rig.upstreamOf(second)
		assert.NotSame(t, upFirst, upSecond, "one upstream for each window")
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind), "each window makes its own read")
		assert.NotEqual(t, upFirst.token(), upSecond.token(), "and holds its own watch")
		assert.Contains(t, viewAnswerOf(t, firstTold(first, a)), "pod-busy")
		assert.Contains(t, viewAnswerOf(t, firstTold(second, b)), "pod-busy")

		admitted, err := rig.queries.boundary.Admit(first.ctx, graphquery.OperationWatch, invocation.Target{})
		require.NoError(t, err)
		_, err = rig.hub.Next(admitted, first.scope.Principal(), upSecond.token(), "", 0, graphquery.DetailTrimmed)
		require.Error(t, err, "the watch of a window is no other window's")
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))

		upFirst.nudge()
		synctest.Wait()
		assert.Equal(t, 3, rig.reads(graphquery.OperationFind), "the nudge of the first window's watch made the first window's read")
		assert.Len(t, second.window.told(b.ViewID), 1, "and told the other window nothing")
	})
}

// A nudge makes one read, and a read that says what the last said tells nobody. A different answer is told to every reader, in order.
func TestANudgeReadsAgainAndOnlyADifferentAnswerIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.findPods("busy"))
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)))
		require.Equal(t, 1, rig.reads(graphquery.OperationFind))

		rig.changePod(t, "busy", rig.busy)
		synctest.Wait()
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind), "the nudge made one read")
		assert.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)), "a pod that changed its labels is the same answer to a find of pods: nothing is told")

		rig.tick()
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(told))
		assert.Equal(t, []string{"1", "2"}, []string{told[0].Sequence, told[1].Sequence}, "in the order of the generation")
		assert.Equal(t, told[0].ViewGeneration, told[1].ViewGeneration)
		assert.Contains(t, viewAnswerOf(t, told[1]), "pod-busy-2")
		assert.NotContains(t, viewAnswerOf(t, told[0]), "pod-busy-2")
	})
}

// However many nudges come while a read is in flight, one more read is owed: 20 nudges make two reads, the one that was in flight and one more, and never a pile.
func TestManyNudgesWhileAReadIsInFlightMakeOneMoreRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.open(reader, rig.findPods("busy"))
		up := rig.upstreamOf(reader)
		require.Equal(t, 1, rig.reads(graphquery.OperationFind))

		open := rig.hold(graphquery.OperationFind)
		up.nudge()
		synctest.Wait()
		require.Equal(t, 2, rig.reads(graphquery.OperationFind), "the read that the first nudge made is in flight")
		for range 19 {
			up.nudge()
		}
		synctest.Wait()
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind), "the others only owe one more")
		open()
		synctest.Wait()
		assert.Equal(t, 3, rig.reads(graphquery.OperationFind), "20 nudges: the one in flight, and one more")
		up.nudge()
		synctest.Wait()
		assert.Equal(t, 4, rig.reads(graphquery.OperationFind), "a nudge after the reads ended makes a read")
	})
}

// Closing the view that opened a binding first keeps the other view of its window: the upstream is the window's and ends with its last reader, not its first, and the reader that is
// left is told what changes. A window that was retired opens nothing.
func TestClosingTheOpenerFirstKeepsTheOtherReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opener := rig.open(reader, rig.findPods("busy"))
		kept := rig.open(reader, rig.findPods("busy"))
		require.NoError(t, rig.arm.Close(reader.ctx, opener.ViewID))
		synctest.Wait()
		require.Len(t, rig.upstreamsOf(reader), 1, "the upstream stays for the view that is left")

		rig.tick()
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		told := reader.window.told(kept.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(told), "the view that stayed follows on")
		assert.Contains(t, viewAnswerOf(t, told[1]), "pod-busy-2")

		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		assert.Empty(t, rig.upstreamsOf(reader))
		_, err := rig.openOnly(reader, rig.findPods("busy"))
		require.Error(t, err, "a window that was retired opens nothing")
	})
}

// A caller that is not a window is refused, as the service that reads the graph refuses it, and never joins what a window reads. A reader that the host refuses is refused before it
// holds anything.
func TestOnlyWindowsReadTheGraphAndARefusedReaderHoldsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		window := rig.reader(11)
		rig.open(window, rig.findPods("busy"))
		require.Len(t, rig.arm.upstreams, 1)
		binding, err := viewdata.Decode([]byte(rig.findPods("busy")))
		require.NoError(t, err)
		for name, scope := range map[string]*invocation.Scope{
			"an agent": invocation.ForAgent("session-1"), "a plugin": invocation.ForPlugin("p1"), "the host": invocation.NewScope(invocation.KindHost),
		} {
			_, err = rig.arm.Open(scope.Context(context.Background()), binding, viewdata.Reader{})
			require.Error(t, err, name)
			assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), name)
		}
		require.Len(t, rig.arm.upstreams, 1, "none of them joined the upstream of the window, or made one")

		refused := rig.reader(12)
		rig.refuse(refused.owner, true)
		_, err = rig.openOnly(refused, rig.findPods("quiet"))
		require.Error(t, err)
		assert.Len(t, rig.arm.upstreams, 1, "a reader that the host refuses makes no upstream")
		assert.Len(t, rig.arm.views, 1)
		assert.Equal(t, 1, rig.slotsHeld(window.owner)+rig.slotsHeld(refused.owner), "and takes no place in its window")
	})
}

// A reader whose access lapses is retired with its views, and told that it was denied: the one status that outlives its view, which carries no data and is told once. What other windows read
// is theirs: they are told what changes, and nothing of it is the lapsed reader's.
func TestAReaderWhoseAccessLapsesIsRetiredAndTheOtherWindowsAreNotTouched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		kept, lapsing := rig.reader(11), rig.reader(12)
		stays := rig.open(kept, rig.findPods("busy"))
		goes := rig.open(lapsing, rig.findPods("busy"))
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(lapsing.window.told(goes.ViewID)))

		rig.refuse(lapsing.owner, true)
		rig.tick()
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()

		told := lapsing.window.told(goes.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindStatus}, kindsOf(told), "it is told that it was denied, and nothing of the new answer")
		require.NotNil(t, told[1].State)
		assert.Equal(t, viewdata.PhaseDenied, told[1].State.Phase)
		assert.Equal(t, viewdata.CoverageUnknown, told[1].State.Coverage, "a denial tells nothing of what it withholds")
		assert.True(t, told[1].State.AsOf.IsZero())
		assert.Nil(t, told[1].Graph)
		assert.Len(t, rig.arm.views, 1, "only the reader that lapsed went")
		assert.Empty(t, rig.upstreamsOf(lapsing))
		require.Len(t, rig.upstreamsOf(kept), 1, "the other window's upstream is its own")
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(kept.window.told(stays.ViewID)))
		assert.Contains(t, viewAnswerOf(t, kept.window.told(stays.ViewID)[1]), "pod-busy-2")
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(lapsing.ctx, goes.ViewID)), "its view is gone")
		assert.Zero(t, rig.slotsHeld(lapsing.owner), "and its place in its window is given back")
	})
}

// A view belongs to the window that opened it: another window's id, and an id that does not exist, are answered alike, and a close of either has no effect.
func TestAForeignViewIdAnswersAsAnAbsentOneDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		owner, stranger := rig.reader(11), rig.reader(12)
		opened := rig.open(owner, rig.findPods("busy"))
		for name, call := range map[string]func(*graphReader, string) error{
			"sync":    func(r *graphReader, id string) error { return rig.arm.Sync(r.ctx, id) },
			"refresh": func(r *graphReader, id string) error { return rig.arm.Refresh(r.ctx, id) },
			"visible": func(r *graphReader, id string) error { return rig.arm.Visible(r.ctx, id, false) },
		} {
			foreign, absent := call(stranger, opened.ViewID), call(stranger, "no-such-view")
			require.Error(t, foreign, name)
			assert.Equal(t, absent, foreign, "%s: the same answer", name)
			assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(foreign), name)
		}
		require.NoError(t, rig.arm.Close(stranger.ctx, opened.ViewID), "a close of another window's view is no error")
		assert.Len(t, rig.arm.views, 1, "and has no effect")
	})
}

// A refresh reads the upstream again, once for every reader of it, and at most once in graphRefreshInterval for an upstream, whoever asks.
func TestARefreshReadsTheUpstreamAgainAtMostOnceInTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		a := rig.open(reader, rig.findPods("busy"))
		b := rig.open(reader, rig.findPods("busy"))
		require.Equal(t, 1, rig.reads(graphquery.OperationFind))
		require.NoError(t, rig.arm.Refresh(reader.ctx, a.ViewID))
		synctest.Wait()
		require.NoError(t, rig.arm.Refresh(reader.ctx, b.ViewID))
		synctest.Wait()
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind), "two views asked within the interval: one read")
		time.Sleep(graphRefreshInterval)
		require.NoError(t, rig.arm.Refresh(reader.ctx, b.ViewID))
		synctest.Wait()
		assert.Equal(t, 3, rig.reads(graphquery.OperationFind), "a refresh after the interval reads again")
		assert.Len(t, reader.window.told(a.ViewID), 1, "the same answer is told to nobody")
	})
}

// A binding that names an incarnation that is not the one at the address answers not-found, as a resource that was never recorded does.
func TestABindingThatNamesAnotherIncarnationAnswersNotFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		target := rig.podTarget("busy")
		held := "uid-busy"
		target.Reference.Incarnation = &held
		current := rig.open(reader, graphBindingText("neighbourhood", map[string]any{"target": target, "up": 1, "down": 1}))
		require.NotEmpty(t, reader.window.told(current.ViewID))
		assert.Equal(t, viewdata.PhaseReady, reader.window.told(current.ViewID)[0].State.Phase)

		other := "uid-of-another-object"
		target.Reference.Incarnation = &other
		replaced := rig.open(reader, graphBindingText("neighbourhood", map[string]any{"target": target, "up": 1, "down": 1}))
		told := reader.window.told(replaced.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told), "no answer about another object is told")
		assert.Equal(t, viewdata.PhaseNotFound, told[0].State.Phase)
		assert.Nil(t, told[0].State.Error, "an object that is gone is no failure")
	})
}

// A window holds at most viewdata.MaxWindowViews views, in every arm together: the places that the other arms took count against it, and a view that is closed gives its place back
// (TestAGraphOpenThatIsRefusedHoldsNoSlot reads the slots that are held through each of these paths).
func TestAWindowHoldsAtMostMaxWindowViewsInEveryArm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		for range viewdata.MaxWindowViews - 1 {
			require.NoError(t, rig.delivery.TakeView(reader.owner), "the places that the source sessions' views hold")
		}
		last := rig.open(reader, rig.findPods("busy"))
		_, err := rig.openOnly(reader, rig.findPods("quiet"))
		require.Error(t, err)
		assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "the window holds as many as it may, whichever arm made them")
		assert.Len(t, rig.upstreamsOf(reader), 1, "the view that was refused made no upstream")

		require.NoError(t, rig.arm.Close(reader.ctx, last.ViewID))
		again, err := rig.openOnly(reader, rig.findPods("quiet"))
		require.NoError(t, err, "a view that is closed gives its place back")
		require.NoError(t, rig.arm.Close(reader.ctx, again.ViewID))
		assert.Equal(t, viewdata.MaxWindowViews-1, rig.slotsHeld(reader.owner))
	})
}

// A window that reloads never closes what its old document opened. The first view of the new document retires them, with their watches and their places.
func TestAViewOfANewDocumentRetiresTheViewsOfTheOldOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, other := rig.reader(11), rig.reader(12)
		open := func(by *graphReader, document, binding string) viewdata.Opened {
			decoded, err := viewdata.Decode([]byte(binding))
			require.NoError(t, err)
			opened, err := rig.arm.Open(by.ctx, decoded, viewdata.Reader{Document: document})
			require.NoError(t, err)
			require.NoError(t, rig.arm.Sync(by.ctx, opened.ViewID))
			synctest.Wait()
			return opened
		}
		old := open(reader, "first", rig.findPods("busy"))
		feed := open(reader, "first", graphBindingText("changes", map[string]any{"target": rig.podTarget("busy")}))
		kept := open(other, "first", rig.findPods("busy"))

		open(reader, "second", rig.findPods("busy"))

		for _, gone := range []viewdata.Opened{old, feed} {
			assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(reader.ctx, gone.ViewID)))
		}
		require.NoError(t, rig.arm.Sync(other.ctx, kept.ViewID), "another window's views are its own")
		assert.Len(t, rig.upstreamsOf(reader), 1)
		assert.Equal(t, 1, rig.slotsHeld(reader.owner))
	})
}

func TestThePageOfAWindowThatIsOverLeavesNoGraphViewAndTheNextOpensItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, other := rig.reader(11), rig.reader(12)
		open := func(by *graphReader, document string) viewdata.Opened {
			decoded, err := viewdata.Decode([]byte(rig.findPods("busy")))
			require.NoError(t, err)
			opened, err := rig.arm.Open(by.ctx, decoded, viewdata.Reader{Document: document})
			require.NoError(t, err)
			synctest.Wait()
			return opened
		}
		old, kept := open(reader, "first"), open(other, "first")

		for _, end := range rig.arm.ViewsOf(reader.owner) {
			end()
		}

		assert.Zero(t, rig.slotsHeld(reader.owner))
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(reader.ctx, old.ViewID)))
		require.NoError(t, rig.arm.Sync(other.ctx, kept.ViewID), "the page of another window lives")
		next := open(reader, "second")
		require.NoError(t, rig.arm.Sync(reader.ctx, next.ViewID))
		assert.Equal(t, 1, rig.slotsHeld(reader.owner))
	})
}

// An open that the old document sent can still be waiting for its admission when the new one opens. It must not come back and evict what the new document holds.
func TestADelayedOpenOfADocumentTheWindowLeftEvictsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		open := func(document, binding string) (viewdata.Opened, error) {
			decoded, err := viewdata.Decode([]byte(binding))
			require.NoError(t, err)
			return rig.arm.Open(reader.ctx, decoded, viewdata.Reader{Document: document})
		}
		resume := rig.hold(viewdata.OperationOpen)
		var late viewdata.Opened
		var lateErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			late, lateErr = open("first", rig.findPods("busy"))
		}()
		synctest.Wait()
		rig.mu.Lock()
		delete(rig.holds, viewdata.OperationOpen)
		rig.mu.Unlock()
		current, err := open("second", rig.findPods("busy"))
		require.NoError(t, err)

		resume()
		<-done
		synctest.Wait()

		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(lateErr), "the old document is gone: %v", late)
		require.NoError(t, rig.arm.Sync(reader.ctx, current.ViewID), "the current document's view stays")
		_, err = open("first", rig.findPods("busy"))
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "and stays gone")
		assert.Equal(t, 1, rig.slotsHeld(reader.owner))

		rig.arm.RetireOwner(reader.owner)
		rig.arm.mu.Lock()
		defer rig.arm.mu.Unlock()
		assert.Empty(t, rig.arm.documents, "nothing is kept of a window that is gone")
	})
}
