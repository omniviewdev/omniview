package actions

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// requireNotSent holds what the caller is told of a refused send: the reason, and that nothing was changed.
func requireNotSent(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.False(t, OutcomeUnknown(err))
	told := apperror.ForResource(err, "")
	require.Equal(t, "FORBIDDEN", told.Code)
	require.Equal(t, writegatetest.Refusal, told.Detail)
}

func TestAProtectedConnectionTakesNoActionFromAnyCaller(t *testing.T) {
	for caller, scope := range map[string]*invocation.Scope{
		"a window":      invocation.NewScope(invocation.KindWindow),
		"an agent":      invocation.ForAgent("session-1"),
		"an automation": automationScope(pipelineGuardPlugin, automationConnection),
	} {
		for lane, how := range map[string]struct{ streaming, tracked bool }{"unary": {}, "stream": {streaming: true}, "tracked": {tracked: true}, "tracked stream": {streaming: true, tracked: true}} {
			if caller != "a window" && lane != "unary" {
				continue // Nobody else runs any other.
			}
			t.Run(caller+", "+lane, func(t *testing.T) {
				rig := newAutomationRig(t, func(d *sdkaction.Descriptor) { d.Streaming = how.streaming }, automationAuthorizer(), WithAutomation(&countedApprover{approved: true}))
				port := &writegatetest.Port{Owner: pipelineGuardPlugin, Connection: rig.request.Route.Connection}
				rig.hub.WriteGate().Use(port)

				_, err := runConsentLane(scope.Context(t.Context()), rig.hub, rig.request, how.streaming, how.tracked)

				// A window is answered as soon as a tracked run is on its way: its record says how it ended.
				if !how.tracked {
					requireNotSent(t, err)
				}
				require.Eventually(t, func() bool {
					records := rig.service.Snapshot().Records
					return len(records) == 1 && records[0].Task.State == string(sdkaction.OutcomeDenied)
				}, 10*time.Second, time.Millisecond)
				if caller == "a window" {
					// Of a tracked run the record is all that a person reads.
					require.Contains(t, rig.service.Snapshot().Records[0].Presentation.Message, writegatetest.Refusal)
				}
				require.Zero(t, rig.provider.dispatches.Load())
				require.Equal(t, []writegate.Ask{{Owner: pipelineGuardPlugin, Connection: "conn-1", Effect: writegate.Write}}, port.Asked())
			})
		}
	}
}

func TestAProtectedConnectionStillAnswersReads(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		rig := newAutomationRig(t, func(d *sdkaction.Descriptor) { d.Effect, d.Streaming = sdkaction.EffectRead, streaming }, nil)
		port := &writegatetest.Port{Owner: pipelineGuardPlugin, Connection: "conn-1"}
		rig.hub.WriteGate().Use(port)
		_, err := runConsentLane(invocation.NewScope(invocation.KindWindow).Context(t.Context()), rig.hub, rig.request, streaming, false)
		require.NoError(t, err)
		require.EqualValues(t, 1, rig.provider.dispatches.Load())
		require.Empty(t, port.Asked(), "a read needs no answer")
	}
}

// Neither a dry run nor the check of a cached read sends what the gate guards.
func TestADryRunAndACachedReadDoNotAskTheGate(t *testing.T) {
	r := newPinnedRig(t)
	port := &writegatetest.Port{Owner: pipelineGuardPlugin, Connection: "conn-1"}
	r.hub.WriteGate().Use(port)
	_, _, err := r.hub.Preview(r.window, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	require.Len(t, r.previews, 1)
	require.Empty(t, port.Asked())
}

// A borrowed action is on the owner's connection, whichever plugin runs it. The borrower has no connection of that name to protect.
func TestABorrowingPluginIsHeldToTheOwnersConnection(t *testing.T) {
	r := newWindowBorrowRig(t)
	port := &writegatetest.Port{Owner: borrowOwner, Connection: borrowedRoute1}
	r.hub.WriteGate().Use(port)
	done := r.press(t, "borrow-write")
	r.question(t, done)
	r.person.answer <- true

	requireNotSent(t, <-done)
	require.Zero(t, r.provider.dispatches.Load())
	require.Equal(t, r.delegator.begins.Load(), r.delegator.releases.Load(), "a grant outlived the refusal")
	require.Equal(t, []writegate.Ask{{Owner: borrowOwner, Connection: borrowedRoute1, Effect: writegate.Write}}, port.Asked())
}

// The connection is protected while a batch runs: what was sent stands, and each later member is refused.
func TestABatchStopsWhereItsConnectionBecomesProtected(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run("stream "+strconv.FormatBool(stream), func(t *testing.T) {
			f := newBulkTestFixture(t, 3, stream, nil)
			f.approve()
			sent := 0
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				sent++
				return resourcev2.Value{Kind: "null"}, nil
			}
			f.provider.stream = func(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
				sent++
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				out <- actionStreamEvent{Type: sdkaction.EventComplete}
				return nil
			}
			f.hub.WriteGate().Use(&writegatetest.Port{Owner: pipelineGuardPlugin, Connection: f.input.Requests[0].Route.Connection, After: 1})
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			require.NoError(t, err)
			ended := f.terminal(t, parent)
			require.Equal(t, 1, sent)
			require.NotEqual(t, string(sdkaction.OutcomeSucceeded), ended.Task.State)
			require.Contains(t, ended.Presentation.Message, writegatetest.Reason, "how many were denied does not say why")
			require.NotContains(t, f.childStates(parent.ID), string(sdkaction.OutcomeUnknown))
		})
	}
}

// A plugin that proves it did not make a write has it sent once more: that send asks the gate again.
func TestASecondSendOfAnActionAsksTheGateAgain(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	for _, stream := range []bool{false, true} {
		t.Run("stream "+strconv.FormatBool(stream), func(t *testing.T) {
			f := newBulkTestFixture(t, 1, stream, nil)
			f.approve()
			calls := refusesAsItsCatalogMoves(f, func(*registryFixture) {}, stale, false)
			port := &writegatetest.Port{Owner: pipelineGuardPlugin, Connection: f.input.Requests[0].Route.Connection, After: 1}
			f.hub.WriteGate().Use(port)

			_, err := runConsentLane(f.ctx, f.hub, f.input.Requests[0], stream, false)

			requireNotSent(t, err)
			require.EqualValues(t, 1, calls.Load())
			require.Len(t, port.Asked(), 2)
			for _, record := range f.activity.Snapshot().Records {
				require.NotEqual(t, string(sdkaction.OutcomeUnknown), record.Task.State)
				require.NotEqual(t, string(sdkaction.OutcomeSucceeded), record.Task.State)
			}
		})
	}
}

// Each object of a plan is a write of its own on the owner's connection.
func TestAPlanStopsWhereTheOwnersConnectionBecomesProtected(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	port := &writegatetest.Port{Owner: borrowOwner, Connection: borrowedRoute1, After: 1}
	r.hub.WriteGate().Use(port)
	done := r.choose(t, "a", "b")
	r.asks(t, done)
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Len(t, end.outcome.Sent, 1, "only of what was sent")
	require.Contains(t, end.outcome.Record.Presentation.Message+end.outcome.Record.Presentation.Details, writegatetest.Reason)
	for _, ask := range port.Asked() {
		require.Equal(t, writegate.Ask{Owner: borrowOwner, Connection: borrowedRoute1, Effect: writegate.Write}, ask)
	}
}

// The caller gives up while the gate is asked: nothing is sent, and nobody reads that the outcome is not known.
func TestAnActionGivenUpWhileTheGateIsAskedIsNotSent(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for caller, scope := range map[string]*invocation.Scope{"a window": invocation.NewScope(invocation.KindWindow), "an agent": invocation.ForAgent("session-1")} {
			t.Run(caller+", stream "+strconv.FormatBool(streaming), func(t *testing.T) {
				rig := newAutomationRig(t, func(d *sdkaction.Descriptor) { d.Streaming = streaming }, automationAuthorizer(), WithAutomation(&countedApprover{approved: true}))
				ctx, cancel := context.WithCancel(scope.Context(t.Context()))
				defer cancel()
				call, left := FollowCaller(ctx) // As the service of a window does.
				defer left()
				rig.hub.WriteGate().Use(&writegatetest.Port{During: func() {
					cancel()
					time.Sleep(20 * time.Millisecond) // Whatever hears of the end has heard of it.
				}})

				_, err := runConsentLane(call, rig.hub, rig.request, streaming, false)

				require.Error(t, err)
				require.False(t, OutcomeUnknown(err), "%v", err)
				require.Zero(t, rig.provider.dispatches.Load())
				require.Eventually(t, func() bool {
					for _, record := range rig.service.Snapshot().Records {
						if record.Task.State != string(sdkaction.OutcomeCancelled) {
							return false
						}
					}
					return true
				}, 5*time.Second, time.Millisecond)
			})
		}
	}
}

// The window's call ends while the gate is asked for the second object.
func TestAPlanGivenUpWhileTheGateIsAskedSendsNoMore(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	window, cancel := context.WithCancel(r.windows.caller(1))
	defer cancel()
	call, left := FollowCaller(window)
	defer left()
	asked := 0
	r.hub.WriteGate().Use(&writegatetest.Port{During: func() {
		if asked++; asked == 2 {
			cancel()
		}
	}})
	done := r.chooseAs(call, t, "a", "b")
	r.asks(t, done)
	r.person.answer <- true
	end := <-done
	require.Len(t, r.store.writes(), 1)
	require.Len(t, end.outcome.Sent, 1)
}

// movesWhileAsked has the connection of the gate move while its port is asked, from the ask after the first `after` on.
func movesWhileAsked(gate *writegate.Gate, after int) {
	moved := ""
	gate.Follow(func(string, string) (any, string) { return nil, moved })
	gate.Use(&writegatetest.Port{During: func() {
		if after == 0 {
			moved = movedWords
		}
		after--
	}})
}

const (
	movedWords   = "North now points at another cluster."
	movedRefusal = movedWords + " Nothing was changed."
)

func TestAnActionWhoseConnectionMovedWhileTheGateWasAskedIsNotSent(t *testing.T) {
	for lane, how := range map[string]struct{ streaming, tracked bool }{"unary": {}, "stream": {streaming: true}, "tracked": {tracked: true}, "tracked stream": {streaming: true, tracked: true}} {
		t.Run(lane, func(t *testing.T) {
			rig := newAutomationRig(t, func(d *sdkaction.Descriptor) { d.Streaming = how.streaming }, automationAuthorizer(), WithAutomation(&countedApprover{approved: true}))
			movesWhileAsked(rig.hub.WriteGate(), 0)

			_, err := runConsentLane(invocation.NewScope(invocation.KindWindow).Context(t.Context()), rig.hub, rig.request, how.streaming, how.tracked)

			if !how.tracked {
				require.Error(t, err)
				require.False(t, OutcomeUnknown(err))
				require.Equal(t, movedRefusal, apperror.ForResource(err, "").Detail)
			}
			require.Eventually(t, func() bool {
				records := rig.service.Snapshot().Records
				return len(records) == 1 && records[0].Task.State != string(sdkaction.OutcomeUnknown) &&
					strings.Contains(records[0].Presentation.Message, movedRefusal)
			}, 10*time.Second, time.Millisecond)
			require.Zero(t, rig.provider.dispatches.Load())
		})
	}
}

func TestASecondSendOfAnActionIsNotMadeOnAConnectionThatMovedWhileTheGateWasAsked(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	for _, stream := range []bool{false, true} {
		t.Run("stream "+strconv.FormatBool(stream), func(t *testing.T) {
			f := newBulkTestFixture(t, 1, stream, nil)
			f.approve()
			calls := refusesAsItsCatalogMoves(f, func(*registryFixture) {}, stale, false)
			movesWhileAsked(f.hub.WriteGate(), 1)

			_, err := runConsentLane(f.ctx, f.hub, f.input.Requests[0], stream, false)

			require.Error(t, err)
			require.False(t, OutcomeUnknown(err))
			require.Equal(t, movedRefusal, apperror.ForResource(err, "").Detail)
			require.EqualValues(t, 1, calls.Load())
			records := f.activity.Snapshot().Records
			require.Len(t, records, 1)
			require.NotEqual(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
			require.Contains(t, records[0].Presentation.Message, movedRefusal)
		})
	}
}

// The plan's own write asks the gate for itself.
func TestAPlanIsNotWrittenOnAConnectionThatMovedWhileTheGateWasAsked(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	movesWhileAsked(r.hub.WriteGate(), 1)
	done := r.choose(t, "a", "b")
	r.asks(t, done)
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Len(t, end.outcome.Sent, 1)
	require.Contains(t, end.outcome.Record.Presentation.Message+end.outcome.Record.Presentation.Details, movedWords)
}

// A move that is undone at once is a refusal all the same: the plan is not made again and sent.
func TestAPlanDoesNotPlanAgainOverAConnectionThatMoved(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	asked, moved := 0, ""
	r.hub.WriteGate().Follow(func(string, string) (any, string) {
		now := moved
		moved = ""
		return nil, now
	})
	r.hub.WriteGate().Use(&writegatetest.Port{During: func() {
		if asked++; asked == 2 {
			moved = movedWords
		}
	}})
	done := r.choose(t, "a", "b")
	r.asks(t, done)
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Len(t, end.outcome.Sent, 1)
	require.Equal(t, 2, asked)
}
