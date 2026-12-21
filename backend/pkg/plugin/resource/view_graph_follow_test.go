package resource

import (
	"context"
	"sync"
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

// What an upstream follows, and what it does when the hub will not let it follow: a read of a fixed instant, a watch the hub refuses or lets go of, the connections that the links of an
// answer reach, a panel that stays hidden, and a reader that the host or the hub no longer lets read.

// viewOf is the view that the arm holds under the id.
func (r *graphArmRig) viewOf(opened viewdata.Opened) *graphView {
	r.t.Helper()
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	return r.arm.views[opened.ViewID]
}

// podNeighbourhood is the binding of the neighbourhood of the pod of a connection, as of the instant it names when it names one.
func (r *graphArmRig) podNeighbourhood(connection, incarnation, at string) string {
	r.t.Helper()
	target := r.podTarget(connection)
	if incarnation != "" {
		target.Reference.Incarnation = &incarnation
	}
	request := map[string]any{"target": target, "up": 1, "down": 1}
	if at != "" {
		request["at"] = at
	}
	return graphBindingText("neighbourhood", request)
}

// A read of an instant that it names is of what is already recorded, and nothing recorded later can change it: it is read once, with no watch, and its state says that nothing keeps it
// current. A change of the history that follows is no read of it.
func TestAReadOfAFixedInstantIsReadOnceAndFollowedByNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		at := string(rig.history.Clock())
		opened := rig.open(reader, rig.podNeighbourhood("busy", "uid-busy", at))
		up := rig.upstreamOf(reader)

		first := lastTold(reader, opened)
		require.Equal(t, viewdata.KindAnswer, first.Kind)
		assert.Equal(t, viewdata.PhaseReady, first.State.Phase)
		assert.Equal(t, viewdata.FreshnessStale, first.State.Freshness, "nothing keeps it current")
		assert.Empty(t, up.token(), "no watch follows it")
		assert.Zero(t, rig.reads(graphquery.OperationWatch), "and none was asked for")

		reads := rig.reads(graphquery.OperationNeighbourhood)
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Equal(t, reads, rig.reads(graphquery.OperationNeighbourhood), "a change of the history is no read of an answer of an instant that has passed")
		assert.Len(t, reader.window.told(opened.ViewID), 1)
	})
}

func TestGraphViewFixedAnswerRechecksTheFarConnectionOnLateSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		binding := rig.podNeighbourhood("busy", "", string(rig.history.Clock()))
		first := rig.open(reader, binding)
		require.Contains(t, viewAnswerOf(t, firstTold(reader, first)), "pod-quiet")
		require.Empty(t, rig.upstreamOf(reader).token(), "no watch can invalidate the held answer")

		rig.mu.Lock()
		rig.refusedConnection = "quiet"
		rig.mu.Unlock()
		late, err := rig.openOnly(reader, binding)
		require.NoError(t, err, "the reader may still open the root")
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(reader.ctx, late.ViewID)))
		synctest.Wait()
		told := reader.window.told(late.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told))
		assert.Equal(t, viewdata.PhaseDenied, told[0].State.Phase)
		assert.Nil(t, told[0].Graph)
	})
}

// Stop the worker at the delivery budget lookup. A withdrawal during this call must precede both the picture and its revision.
type graphBudgetGate struct {
	*viewdata.Delivery
	entered chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (g *graphBudgetGate) Degraded(owner string) bool {
	g.once.Do(func() {
		close(g.entered)
		<-g.resume
	})
	return g.Delivery.Degraded(owner)
}

func TestGraphViewRechecksTheFarConnectionAtHandOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		opened, err := rig.openOnly(reader, rig.podNeighbourhood("busy", "", string(rig.history.Clock())))
		require.NoError(t, err)
		synctest.Wait()
		require.Contains(t, string(rig.upstreamOf(reader).picture().answer), "pod-quiet")
		require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
		<-gate.entered // Sync and the worker admitted the reader. Only delivery can stop this answer now.
		rig.mu.Lock()
		rig.refusedConnection = "quiet"
		rig.mu.Unlock()
		close(gate.resume)
		synctest.Wait()

		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told))
		assert.Equal(t, "2", told[0].Sequence)
		assert.Equal(t, viewdata.PhaseDenied, told[0].State.Phase)
		assert.Nil(t, told[0].Graph)
		assert.Zero(t, rig.slotsHeld(reader.owner))
	})
}

func TestGraphViewNeverStampsAWithdrawnAnswerWithANewRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		opened, err := rig.openOnly(reader, rig.podNeighbourhood("busy", "uid-busy", ""))
		require.NoError(t, err)
		synctest.Wait()
		require.NotNil(t, rig.upstreamOf(reader).picture().answer)

		require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
		<-gate.entered
		rig.replacePod("busy", rig.busy, "pod-busy", "uid-busy-2")
		rig.settle()
		assert.Nil(t, rig.upstreamOf(reader).picture().answer)
		close(gate.resume)
		synctest.Wait()

		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told))
		assert.Equal(t, viewdata.PhaseNotFound, told[0].State.Phase)
		assert.Nil(t, told[0].Graph)
	})
}

func TestGraphViewChangesFollowALinkOlderThanTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		binding := graphBindingText("changes", map[string]any{
			"target": rig.podTarget("busy"), "from": rig.history.Clock(), "up": 1, "down": 1, "relationships": []string{"uses"},
		})
		opened := rig.open(reader, binding)
		first := firstTold(reader, opened)
		require.NotContains(t, viewAnswerOf(t, first), "pod-quiet", "the link did not change in this window")

		rig.tick()
		rig.updateLinkedPod("quiet", "new")
		rig.settle()
		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta}, kindsOf(told))
		assert.Contains(t, string(told[1].Graph.Delta), "pod-quiet", "only the far end changed")

		rig.mu.Lock()
		rig.refusedConnection = "quiet"
		rig.mu.Unlock()
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(reader.ctx, opened.ViewID)))
		synctest.Wait()
		assert.Equal(t, viewdata.PhaseDenied, lastTold(reader, opened).State.Phase, "the delta also discloses the far end")
	})
}

// The changes of a window that has an end are read once as its first page, and no delta after the end is told: a feed of a fixed window has no watch.
func TestAFeedOfAFixedWindowIsToldItsFirstPageAndNoDeltaAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		target := rig.podTarget("busy")
		to := string(rig.history.Clock())
		opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": target, "up": 0, "down": 0, "to": to}))
		assert.Zero(t, rig.reads(graphquery.OperationWatch))

		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		assert.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)), "no delta of what changed after the window ended")
		assert.Equal(t, viewdata.FreshnessStale, lastTold(reader, opened).State.Freshness)
	})
}

// A watch that the hub refuses is no reason not to read: the read is made, and says that it is not live. A reader that asks again is given the chance of a watch, and a read that the hub
// followed says that it is live.
func TestAWatchTheHubRefusesDoesNotStopTheReadAndARefreshAsksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.refuseOperation(graphquery.OperationWatch, true)
		opened := rig.open(reader, rig.findPods("busy"))
		up := rig.upstreamOf(reader)

		first := firstTold(reader, opened)
		assert.Contains(t, viewAnswerOf(t, first), "pod-busy", "the read was made")
		assert.Equal(t, viewdata.PhaseReady, first.State.Phase)
		assert.Equal(t, viewdata.FreshnessStale, first.State.Freshness, "and says that nothing keeps it current")
		assert.Empty(t, up.token())

		rig.refuseOperation(graphquery.OperationWatch, false)
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.NotEmpty(t, up.token(), "a reader that asks again is given the watch")
		assert.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
	})
}

// A watch that the hub let go of to make room for another of the window's is not taken again, which would let go of that one in its turn: the read is made once more, says that it is not
// live, and a reader that asks again is given a watch.
func TestAWatchLetGoOfForRoomIsNotTakenAgainUntilAReaderAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.findPods("busy"))
		up := rig.upstreamOf(reader)
		watches, reads := rig.reads(graphquery.OperationWatch), rig.reads(graphquery.OperationFind)

		up.nudged(graphquery.Nudge{Token: up.token(), Ended: graphquery.EndRoom})
		synctest.Wait()
		assert.Empty(t, up.token())
		assert.Equal(t, watches, rig.reads(graphquery.OperationWatch), "no other watch was taken")
		assert.Equal(t, reads+1, rig.reads(graphquery.OperationFind), "the read was made once more")
		assert.Equal(t, viewdata.FreshnessStale, lastTold(reader, opened).State.Freshness)

		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.NotEmpty(t, up.token(), "a reader that asks again is given a watch")
		assert.Greater(t, rig.reads(graphquery.OperationWatch), watches)
		assert.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
	})
}

// linkingRead is a read of the pods of a connection whose answer says that its links reach another connection, as a neighbourhood says it when keys join its resources to those of another:
// the one place where an answer names a connection beyond its own, so it proves what the arm does with it.
type linkingRead struct {
	connection, far string
	follows         *[][]graphquery.WatchConnection
	mu              *sync.Mutex
}

func (r linkingRead) target() graphquery.Target {
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: r.connection}, Reference: nil}
}
func (r linkingRead) targets() []graphquery.Target { return []graphquery.Target{r.target()} }
func (r linkingRead) validate() error              { return nil }
func (r linkingRead) feed() bool                   { return false }
func (r linkingRead) fixed() bool                  { return false }
func (r linkingRead) smaller() (graphRead, bool)   { return nil, false }

func (r linkingRead) follow(extra []graphquery.WatchConnection) graphquery.WatchRequest {
	r.mu.Lock()
	*r.follows = append(*r.follows, extra)
	r.mu.Unlock()
	return watchConnections("p1", r.connection, nil, extra, false)
}

func (r linkingRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	found, err := q.hub.Find(ctx, principal, graphquery.FindRequest{Target: r.target(), Type: "pods"})
	if err != nil {
		return graphAnswer{}, err
	}
	answer := pagedAnswer(found, func(m *graphquery.Matches) *graphquery.Page { return &m.Page })
	answer.linked = []graphquery.WatchConnection{{PluginID: "p1", Connection: r.far, Types: nil}}
	return answer, nil
}

// The connections that the links of an answer reach are named in the watch once it is read: a change of a connection that a link reaches, and of no other, makes the read again. The watch
// is taken again with them, new before old, and let go of with the upstream.
func TestTheConnectionsTheLinksOfAnAnswerReachAreFollowedAndReadAgainWhenTheyChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		var follows [][]graphquery.WatchConnection
		read := linkingRead{connection: "busy", far: "quiet", follows: &follows, mu: new(sync.Mutex)}
		rig.attachRead(reader, read, graphquery.DetailTrimmed)
		up := rig.upstreamOf(reader)

		read.mu.Lock()
		asked := append([][]graphquery.WatchConnection(nil), follows...)
		read.mu.Unlock()
		require.Len(t, asked, 2, "the watch was taken for the connection, and again with what its links reach")
		assert.Empty(t, asked[0])
		assert.Equal(t, []graphquery.WatchConnection{{PluginID: "p1", Connection: "quiet", Types: nil}}, asked[1])
		up.mu.Lock()
		extra := up.watch.extra
		up.mu.Unlock()
		require.Len(t, extra, 1)
		assert.Equal(t, "quiet", extra[0].Connection)

		reads := rig.reads(graphquery.OperationFind)
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "a change of the connection that a link reaches makes the read again")

		reads = rig.reads(graphquery.OperationFind)
		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "and so does a change of the connection that the read is of")
		read.mu.Lock()
		defer read.mu.Unlock()
		assert.Len(t, follows, 2, "the watch is not taken again for the same connections")
	})
}

// viewsHeld is how many views the arm holds, and upstreamsHeld how many upstreams: asked under the arm's lock, because the pause of a panel closes a view from a timer.
func (r *graphArmRig) viewsHeld() int {
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	return len(r.arm.views)
}

func (r *graphArmRig) upstreamsHeld() int {
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	return len(r.arm.upstreams)
}

func (r *graphArmRig) holdsView(id string) bool {
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	_, held := r.arm.views[id]
	return held
}

// A panel that stays hidden for the hidden pause has its view closed and is told nothing of it: the upstream, and the watch of the hub that it holds, go with its last view, and the window gets back
// the place that the view took. Until the pause ends the panel is read for as any other is.
func TestAPanelThatStaysHiddenHasItsViewClosedAndTheUpstreamGoesWithItsLastView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.findPods("busy"))
		up := rig.upstreamOf(reader)
		require.Equal(t, 1, rig.reads(graphquery.OperationFind))
		require.Equal(t, 1, rig.slotsHeld(reader.owner))

		require.NoError(t, rig.arm.Visible(reader.ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind), "a panel that has been hidden for less than the pause is read for, as any other is")
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		assert.Zero(t, rig.viewsHeld(), "the pause ended: the view is closed")
		assert.Zero(t, rig.upstreamsHeld(), "and its upstream with it, which was its last view")
		up.mu.Lock()
		closed := up.closed
		up.mu.Unlock()
		assert.True(t, closed, "the watch of the hub is let go of, and nothing is read for the nudges that come")
		assert.Zero(t, rig.slotsHeld(reader.owner), "and the window gets back its place")

		told := len(reader.window.told(opened.ViewID))
		rig.addPod("busy", rig.busy, "pod-busy-3")
		rig.settle()
		assert.Equal(t, 2, rig.reads(graphquery.OperationFind))
		assert.Len(t, reader.window.told(opened.ViewID), told, "a view that was closed for its hidden panel is told nothing, and is told no word of its close")
		for name, err := range map[string]error{
			"visible": rig.arm.Visible(reader.ctx, opened.ViewID, true),
			"sync":    rig.arm.Sync(reader.ctx, opened.ViewID),
			"refresh": rig.arm.Refresh(reader.ctx, opened.ViewID),
		} {
			assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "%s finds no view, which tells the reader to ask for one again", name)
		}
		require.NoError(t, rig.arm.Close(reader.ctx, opened.ViewID), "and its close, which the reader may still ask for, closes nothing twice")
		assert.Zero(t, rig.slotsHeld(reader.owner))

		again := rig.open(reader, rig.findPods("busy"))
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, again)), "pod-busy-3", "a reader that is shown again asks for a view, and is told what the hub holds now")
	})
}

// A reader whose panel is shown keeps the upstream that a hidden one leaves: only the view of the hidden panel is closed.
func TestAHiddenReaderLeavesTheUpstreamToTheReadersThatAreShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		hidden := rig.open(reader, rig.findPods("busy"))
		shown := rig.open(reader, rig.findPods("busy"))

		require.NoError(t, rig.arm.Visible(reader.ctx, hidden.ViewID, false))
		time.Sleep(10 * viewdata.HiddenPause)
		synctest.Wait()
		assert.Equal(t, 1, rig.viewsHeld(), "the view of the hidden panel is closed")
		assert.True(t, rig.holdsView(shown.ViewID), "and the one that is shown is not")
		assert.Equal(t, 1, rig.upstreamsHeld())

		reads := rig.reads(graphquery.OperationFind)
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "the upstream reads what changes")
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, shown)), "pod-busy-2")
		assert.Equal(t, 1, rig.slotsHeld(reader.owner))
	})
}

// A panel that is shown again within the pause loses nothing, and the next time it is hidden the pause runs from the start.
func TestAPanelThatIsShownAgainWithinThePauseKeepsItsView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.findPods("busy"))

		require.NoError(t, rig.arm.Visible(reader.ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		require.NoError(t, rig.arm.Visible(reader.ctx, opened.ViewID, true))
		time.Sleep(10 * viewdata.HiddenPause)
		synctest.Wait()
		assert.Equal(t, 1, rig.viewsHeld(), "the pause that was ended by showing the panel closes nothing")

		require.NoError(t, rig.arm.Visible(reader.ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		synctest.Wait()
		assert.Equal(t, 1, rig.viewsHeld())
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		assert.Zero(t, rig.viewsHeld())
	})
}

// A route whose catalog or authority changed fails the read: the reader is told that it failed and asks again, and is no reader that the host refused. It keeps its place, and what it held.
func TestAChangeOfAuthorityFailsTheReadAndRetiresNoReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.podNeighbourhood("busy", "uid-busy", ""))
		up := rig.upstreamOf(reader)
		require.Equal(t, viewdata.PhaseReady, lastTold(reader, opened).State.Phase)

		rig.mu.Lock()
		rig.invalid = resourcev2.NewError("RESET_REQUIRED", "The authority of the route changed.")
		rig.mu.Unlock()
		up.nudge()
		synctest.Wait()
		failed := lastTold(reader, opened)
		assert.Equal(t, viewdata.PhaseFailed, failed.State.Phase)
		require.NotNil(t, failed.State.Error)
		assert.Equal(t, "RESET_REQUIRED", failed.State.Error.Code)
		assert.Len(t, rig.arm.views, 1, "the reader was not retired")
		require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID), "and is told what it holds, as it asked")
		synctest.Wait()

		rig.mu.Lock()
		rig.invalid = nil
		rig.mu.Unlock()
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID), "the reader asks again")
		synctest.Wait()
		assert.Equal(t, viewdata.PhaseReady, lastTold(reader, opened).State.Phase)
	})
}

// A subject that is gone, or that another incarnation took the address of, takes back what the readers hold: the answer and its deltas are withdrawn before the state is told, the views are
// built again, and a view that opens later is told the state and no answer.
func TestASubjectThatIsGoneTakesBackWhatTheReadersHoldAndALateViewIsToldNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		binding := rig.podNeighbourhood("busy", "uid-busy", "")
		opened := rig.open(reader, binding)
		up := rig.upstreamOf(reader)
		view := rig.viewOf(opened)
		before := view.Standing().Revision
		require.Equal(t, viewdata.KindAnswer, firstTold(reader, opened).Kind)

		rig.replacePod("busy", rig.busy, "pod-busy", "uid-busy-2")
		rig.settle()

		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindReset, viewdata.KindStatus}, kindsOf(told), "the view is built again, and told that the subject is gone")
		assert.Equal(t, viewdata.PhaseNotFound, told[2].State.Phase)
		assert.Nil(t, told[2].Graph, "no answer is told with it")
		assert.Equal(t, "1", told[2].Sequence)
		assert.NotEqual(t, told[0].ViewGeneration, told[2].ViewGeneration)
		assert.Greater(t, view.Standing().Revision, before, "what the view queued under the old delivery is stale")
		assert.Nil(t, up.picture().answer, "the upstream holds no answer")

		late := rig.open(reader, binding)
		lateTold := reader.window.told(late.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(lateTold), "a view that opens later is given no answer that was withdrawn")
		assert.Equal(t, viewdata.PhaseNotFound, lateTold[0].State.Phase)
	})
}

// A reader that the host refuses is refused before the hub is asked anything for it: a nudge that comes after is no read, so nothing is listed again for it.
func TestALapsedReaderIsNotReadForBeforeTheHostRefusesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.open(reader, rig.podNeighbourhood("busy", "uid-busy", ""))
		up := rig.upstreamOf(reader)
		reads := rig.reads(graphquery.OperationNeighbourhood)

		rig.refuse(reader.owner, true)
		up.nudge()
		synctest.Wait()
		assert.Equal(t, reads, rig.reads(graphquery.OperationNeighbourhood), "the host refused the reader, and the hub was asked nothing")
		assert.Empty(t, rig.arm.views, "and the reader was retired")
	})
}

// A view that the host retired is one whose page is still there, and is told why: it is not marked as one that will pull nothing more. A view that its reader closed is.
func TestAViewTheHostRetiredIsNotUnsubscribedAndOneItsReaderClosedIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		closing, lapsing := rig.reader(11), rig.reader(12)
		closed, retired := rig.open(closing, rig.findPods("busy")), rig.open(lapsing, rig.findPods("busy"))
		closedView, retiredView := rig.viewOf(closed), rig.viewOf(retired)

		require.NoError(t, rig.arm.Close(closing.ctx, closed.ViewID))
		assert.True(t, closedView.Standing().Closed)
		assert.True(t, closedView.Standing().Unsubscribed, "the reader asked for the close: it pulls no more")

		rig.refuse(lapsing.owner, true)
		rig.tick()
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		standing := retiredView.Standing()
		assert.True(t, standing.Closed)
		assert.False(t, standing.Unsubscribed, "the host retired the view: the page that is there is still told why")
		assert.Equal(t, viewdata.PhaseDenied, lastTold(lapsing, retired).State.Phase)
	})
}
