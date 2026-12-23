package resource

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// The orders in which a watch of the hub, a read and a window's documents can meet. Each test holds one step where the other has to come.

// heldStep is a step that waits, the first time it is reached, until the test lets it go.
type heldStep struct {
	once             sync.Once
	reached, release chan struct{}
}

func newHeldStep() *heldStep {
	return &heldStep{once: sync.Once{}, reached: make(chan struct{}), release: make(chan struct{})}
}

func (s *heldStep) wait() {
	s.once.Do(func() {
		close(s.reached)
		<-s.release
	})
}

// heldRead is a read whose answer the hub has given and the upstream has not yet been handed.
type heldRead struct {
	graphRead
	step *heldStep
}

func (r heldRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error) {
	answer, err := r.graphRead.read(ctx, q, principal, detail)
	r.step.wait()
	return answer, err
}

// heldTaps is the routing of the hub's nudges, held once after a watch is routed and before its taker goes on.
type heldTaps struct {
	graphNudgeTaps
	step *heldStep
}

func (h heldTaps) tap(owner, token string, tell func(graphquery.Nudge)) func() {
	stop := h.graphNudgeTaps.tap(owner, token, tell)
	h.step.wait()
	return stop
}

// lastSaid is the state the reader was last told of a view.
func lastSaid(reader *graphReader, opened viewdata.Opened) viewdata.DataState {
	var state viewdata.DataState
	for _, told := range reader.window.told(opened.ViewID) {
		if told.State != nil {
			state = *told.State
		}
	}
	return state
}

// The first open of a new document closes what the old one held. A second open of the new document that comes while that is still going on must find none of it: a view that joined an upstream of the old document reads through the old document's watch.
func TestNothingOfTheOldDocumentIsLeftToJoinWhileItIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		open := func(document, binding string) viewdata.Opened {
			decoded, err := viewdata.Decode([]byte(binding))
			require.NoError(t, err)
			opened, err := rig.arm.Open(reader.ctx, decoded, viewdata.Reader{Document: document})
			require.NoError(t, err)
			require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
			synctest.Wait()
			return opened
		}
		bindings := []string{
			graphBindingText("changes", map[string]any{"target": rig.podTarget("busy")}),
			graphBindingText("history", map[string]any{"target": rig.podTarget("busy")}),
		}
		for _, binding := range bindings {
			open("first", binding)
		}
		resume := rig.hold(operationUnwatch)
		done := make(chan struct{})
		go func() {
			defer close(done)
			open("second", rig.findPods("busy"))
		}()
		synctest.Wait()
		rig.mu.Lock()
		delete(rig.holds, operationUnwatch)
		rig.mu.Unlock()

		var opened []viewdata.Opened
		for _, binding := range bindings {
			opened = append(opened, open("second", binding))
		}
		for _, view := range opened {
			rig.arm.mu.Lock()
			held := rig.arm.views[view.ViewID]
			rig.arm.mu.Unlock()
			require.NotNil(t, held)
			assert.Equal(t, "second", held.up.document, "a view of the new document reads what the new document reads")
		}
		resume()
		<-done
		synctest.Wait()
		for _, view := range opened {
			require.NoError(t, rig.arm.Sync(reader.ctx, view.ViewID))
		}
		assert.Equal(t, 3, rig.slotsHeld(reader.owner))
	})
}

// A read that was answered before its resource was replaced says nothing of what holds now: it is read again, and not told as ready.
func TestAnAnswerReadBeforeTheReplacementIsNotKeptAfterIt(t *testing.T) {
	for _, read := range []string{"changes", "history"} {
		t.Run(read, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				own := rig.hostReader(host)
				binding := asPage(graphBindingText(read, map[string]any{"target": rig.podTarget("busy")}), "p1")
				opened := rig.open(own, binding)
				rig.settle()
				require.Equal(t, viewdata.PhaseReady, lastSaid(own, opened).Phase)
				up := rig.upstreamOf(own)
				step := newHeldStep()
				up.mu.Lock()
				up.current = heldRead{graphRead: up.current, step: step}
				up.needFirst, up.owed = true, true
				up.startLocked()
				up.mu.Unlock()
				<-step.reached

				rig.replacePod("busy", rig.busy, "pod-busy", "uid-new")
				rig.settle()
				close(step.release)
				rig.settle()
				rig.settle()

				assert.Equal(t, viewdata.PhaseNotFound, lastSaid(own, opened).Phase, "the incarnation the page names is gone")
			})
		})
	}
}

// A watch that the hub lets go of while it is being taken is not the upstream's: nothing would ever come of it.
func TestAWatchThatEndsWhileItIsTakenIsNotHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		step := newHeldStep()
		rig.arm.taps = heldTaps{graphNudgeTaps: rig.arm.taps, step: step}
		decoded, err := viewdata.Decode([]byte(asPage(graphBindingText("changes", map[string]any{"target": rig.podTarget("busy")}), "p1")))
		require.NoError(t, err)
		_, err = rig.arm.Open(own.ctx, decoded, viewdata.Reader{})
		require.NoError(t, err)
		<-step.reached

		rig.replacePod("busy", rig.busy, "pod-busy", "uid-new")
		rig.settle()
		close(step.release)
		synctest.Wait()

		up := rig.upstreamOf(own)
		up.mu.Lock()
		defer up.mu.Unlock()
		assert.False(t, up.watch.follows(), "the hub ended the watch %q", up.watch.token)
	})
}

// A page's resource that the history does not hold is followed through its connection's type, by one watch for as long as that lasts: the hub's interval holds what the connection says to one read, another type says nothing, and a resource that the
// history shows replaced is not asked for again.
func TestAStandbyWatchIsKeptNarrowAndEnds(t *testing.T) {
	missing := func(rig *graphArmRig, incarnation string) string {
		target := rig.podTarget("busy")
		reference := *target.Reference
		reference.Incarnation = &incarnation
		target.Reference = &reference
		return asPage(graphBindingText("history", map[string]any{"target": target}), "p1")
	}
	t.Run("many commits in one interval are one read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			host := newHostWindowRealm()
			rig := newGraphArmRigOver(t, &host)
			own := rig.hostReader(host)
			rig.open(own, missing(rig, "uid-unrecorded"))
			rig.settle()
			rig.settle()
			before := rig.reads(graphquery.OperationHistory)

			for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
				rig.addPod("busy", rig.busy, "pod-"+name)
				synctest.Wait()
			}
			rig.settle()
			rig.settle()

			assert.LessOrEqual(t, rig.reads(graphquery.OperationHistory)-before, 4, "ten commits are told once an interval, and each telling asks for the resource once")
		})
	})
	t.Run("another type of the connection asks nothing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			host := newHostWindowRealm()
			rig := newGraphArmRigOver(t, &host)
			own := rig.hostReader(host)
			rig.open(own, missing(rig, "uid-unrecorded"))
			rig.settle()
			rig.settle()
			before := rig.reads(graphquery.OperationHistory)

			rig.history.Advance(time.Second)
			run := historyActionRun("")
			run.RunID, run.Environment, run.PluginID = "7f1c5e6a-0000-4000-8000-00000000000a", rig.busy, "p1"
			run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
			run.Links[0].Node = graphhistory.Ref{Environment: rig.busy, Type: "nodes", Name: "node-1"}
			require.NoError(t, rig.history.RecordActionRun(context.Background(), run))
			rig.settle()
			rig.settle()

			assert.Equal(t, before, rig.reads(graphquery.OperationHistory))
		})
	})
	t.Run("a resource the history shows replaced is let go of", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			host := newHostWindowRealm()
			rig := newGraphArmRigOver(t, &host)
			own := rig.hostReader(host)
			before := *rig.podTarget("busy").Reference.Incarnation
			rig.replacePod("busy", rig.busy, "pod-busy", "uid-new")
			opened := rig.open(own, missing(rig, before))
			rig.settle()
			rig.settle()
			require.Equal(t, viewdata.PhaseNotFound, lastSaid(own, opened).Phase)
			asked := rig.reads(graphquery.OperationHistory)

			rig.addPod("busy", rig.busy, "pod-a")
			rig.settle()
			rig.settle()

			assert.Equal(t, asked, rig.reads(graphquery.OperationHistory), "nothing the connection says will bring it back")
			up := rig.upstreamOf(own)
			up.mu.Lock()
			defer up.mu.Unlock()
			assert.Empty(t, up.watch.token, "and no watch is held for it")
		})
	})
}

// lostTaps is the routing of the hub's nudges, held once after the hub has given a watch and before its notices are routed: what the hub says of the watch until then reaches nobody.
type lostTaps struct {
	graphNudgeTaps
	step  *heldStep
	token *string
}

func (l lostTaps) tap(owner, token string, tell func(graphquery.Nudge)) func() {
	l.step.once.Do(func() {
		*l.token = token
		close(l.step.reached)
		<-l.step.release
	})
	return l.graphNudgeTaps.tap(owner, token, tell)
}

// A watch that the hub let go of before its notices were routed is dead though nothing says so: held, the feed would stay ready and live and never be told another change.
func TestAWatchTheHubLetGoUnheardIsNotHeld(t *testing.T) {
	for _, read := range []string{"changes", "history"} {
		t.Run(read, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				own := rig.hostReader(host)
				step, token := newHeldStep(), ""
				rig.arm.taps = lostTaps{graphNudgeTaps: rig.arm.taps, step: step, token: &token}
				incarnation := *rig.podTarget("busy").Reference.Incarnation
				decoded, err := viewdata.Decode([]byte(asPage(graphBindingText(read, map[string]any{"target": rig.podTarget("busy")}), "p1")))
				require.NoError(t, err)
				opened, err := rig.arm.Open(own.ctx, decoded, viewdata.Reader{})
				require.NoError(t, err)
				<-step.reached

				up := rig.upstreamOf(own)
				dead := noWatch()
				dead.token = token
				up.release(dead)
				close(step.release)
				require.NoError(t, rig.arm.Sync(own.ctx, opened.ViewID))
				rig.settle()
				require.Equal(t, viewdata.PhaseReady, lastSaid(own, opened).Phase)
				require.Equal(t, viewdata.FreshnessLive, lastSaid(own, opened).Freshness)
				told := len(own.window.told(opened.ViewID))

				rig.replacePod("busy", rig.busy, "pod-busy", incarnation)
				rig.settle()
				rig.settle()

				assert.Greater(t, len(own.window.told(opened.ViewID)), told, "a change of the resource is told")
				assert.NotEqual(t, token, up.token(), "by a watch the hub holds")
			})
		})
	}
}

// swollenRead is a read whose answer no window is told, and whose smaller page is held once after the hub answered it.
type swollenRead struct {
	graphRead
	step *heldStep
}

func (r swollenRead) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, detail graphquery.Detail) (graphAnswer, error) {
	answer, err := r.graphRead.read(ctx, q, principal, detail)
	answer.value = strings.Repeat("x", maxGraphAnswerBytes)
	return answer, err
}

func (r swollenRead) smaller() (graphRead, bool) { return heldRead(r), true }

// A reader that asks again is given the page its binding asks for. A read that was cut to a smaller page and is still out when the reader asks does not take that back.
func TestAReadCutToASmallerPageDoesNotUndoARefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		rig.open(own, asPage(graphBindingText("history", map[string]any{"target": rig.podTarget("busy")}), "p1"))
		rig.settle()
		up := rig.upstreamOf(own)
		step := newHeldStep()
		up.mu.Lock()
		up.current = swollenRead{graphRead: up.current, step: step}
		up.needFirst, up.owed = true, true
		up.startLocked()
		up.mu.Unlock()
		<-step.reached

		up.refresh()
		close(step.release)
		rig.settle()

		up.mu.Lock()
		defer up.mu.Unlock()
		assert.IsType(t, up.read, up.current, "the next read is of the binding's own page")
	})
}
