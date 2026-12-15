package actions

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// scriptedApprover is the person: it is shown each question once, in the order the broker offers them, and answers when the test says so.
type scriptedApprover struct {
	asked  chan access.Confirmation
	answer chan bool
}

func newScriptedApprover() *scriptedApprover {
	return &scriptedApprover{asked: make(chan access.Confirmation, 4), answer: make(chan bool, 1)}
}

func (s *scriptedApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	select {
	case s.asked <- req:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case approved := <-s.answer:
		return approved, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// approverRig drives one path that asks a person before the hub acts, through that path's own entry point.
type approverRig struct {
	// ask starts one request of the path, made from the person's window, and yields how it ended.
	ask func() <-chan string
	// settle runs after the person approved, for a path whose window must also echo what it was asked (nil for the others).
	settle func()
	// closeWindow ends the window the requests are made from.
	closeWindow func()
	// foreign makes one request of the path from a caller that is not the person's window, and says how it ended.
	foreign func() string
	// stage and effect are what the person is shown of the request.
	stage, effect string
}

// approverOutcomes is what a path ends with in each case, in the code the host reports it with. A refusal of the person is DECLINED; "ran"
// is a request that was approved and carried out.
type approverOutcomes struct {
	approved, refused, windowGone, foreign string
	// timedOut lists every way the two minutes end. A path that also bounds its own wait by two minutes (bulk, deletion batch, extension command) holds
	// two deadlines of the same instant under a fake clock, and which of them is seen first decides between TIMEOUT and CANCELLED; the
	// request is refused either way.
	timedOut []string
	// first and second are how two requests end when the second is made while the first stands unanswered and the person approves
	// each one that is shown. secondShown says whether the second was put to the person at all: a path that refuses it at once never is.
	first, second string
	secondShown   bool
}

func goOutcome(run func() string) <-chan string {
	done := make(chan string, 1)
	go func() { done <- run() }()
	return done
}

func outcomeOf(err error) string {
	var problem *apperror.AppError
	var refusal *resourcev2.ResourceOperationError
	switch {
	case err == nil:
		return "ran"
	case errors.As(err, &problem):
		return problem.Code
	case errors.As(err, &refusal):
		return refusal.Code
	case errors.Is(err, context.Canceled):
		return "CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	default:
		return resourcev2.ErrorCode(err)
	}
}

func openActionRig(t *testing.T, person *scriptedApprover) approverRig {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	hub, _, base := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(person))
	window, closeWindow := context.WithCancel(base)
	request := pipelineGuardRequest(fixture)
	run := func(ctx context.Context) string {
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		return outcomeOf(err)
	}
	return approverRig{
		ask:         func() <-chan string { return goOutcome(func() string { return run(window) }) },
		closeWindow: closeWindow,
		foreign:     func() string { return run(invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())) },
		stage:       "exact", effect: string(sdkaction.EffectWrite),
	}
}

func openBulkRig(t *testing.T, person *scriptedApprover) approverRig {
	f := newBulkTestFixture(t, 2, false, nil)
	f.hub.SetBroker(NewBroker(person))
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "null"}, nil
	}
	window, closeWindow := context.WithCancel(f.ctx)
	run := func(ctx context.Context) string {
		_, err := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
		return outcomeOf(err)
	}
	return approverRig{
		ask:         func() <-chan string { return goOutcome(func() string { return run(window) }) },
		closeWindow: closeWindow,
		foreign:     func() string { return run(invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())) },
		stage:       "action-batch", effect: string(sdkaction.EffectWrite),
	}
}

func openDeleteLaneRig(t *testing.T, person *scriptedApprover) approverRig {
	f := newWailsDeleteOriginFixture(t)
	controller, ok := f.service.controller.(*wailsLaneController)
	require.True(t, ok)
	controller.SetBroker(NewBroker(person))
	var awaiting []string
	return approverRig{
		ask: func() <-chan string {
			token := wailsTestDeleteToken()
			awaiting = append(awaiting, token)
			receipt := f.start(token)
			return goOutcome(func() string {
				reply := <-receipt
				if reply.err != nil {
					return outcomeOf(reply.err)
				}
				if reply.result.Delete == nil || len(reply.result.Delete.Outcomes) != 1 || reply.result.Delete.Outcomes[0].Status != "accepted" {
					return "not accepted"
				}
				return "ran"
			})
		},
		settle: func() {
			token := awaiting[0]
			awaiting = awaiting[1:]
			synctest.Wait()
			challenge := f.current(f.caller, t, wailsTestDeletePlugin, token, "")
			require.NotEmpty(t, challenge)
			require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, challenge))
		},
		closeWindow: func() { f.replaceCaller() },
		foreign: func() string {
			_, err := f.service.Run(invocation.HostContext(t.Context()), wailsTestDeletePlugin, laneDelete, `{"route":{"connection":"conn-1"},"targets":[{"reference":{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"},"expectedRevision":"v1"}],"token":"`+wailsTestDeleteToken()+`"}`)
			return outcomeOf(err)
		},
		stage: "resource-delete", effect: string(sdkaction.EffectDestructive),
	}
}

func openRawDeleteRig(t *testing.T, person *scriptedApprover) approverRig {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, _ := newPipelineGuardHub(t, fixture, nil)
	native := recorderInstanceRequest(fixture, "object", new("delete-uid"))
	hub.SetRecorder(NewRecorder(newRecorderTestService(t), nil, nil))
	hub.SetBroker(NewBroker(person))
	target := referenceTarget(pipelineGuardPlugin, native.Route, native.Reference)
	target.Action = "delete"
	input := resourcev2.MutationRequest{
		Route: native.Route, Reference: native.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
	}
	admit := func(ctx context.Context) context.Context {
		admitted, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Mutate", target)
		require.NoError(t, err)
		return admitted
	}
	run := func(ctx context.Context) <-chan string {
		return goOutcome(func() string {
			_, attempt, err := hub.ConfirmDelete(ctx, t.Context(), "generation", "digest", 1, input)
			if err != nil {
				return outcomeOf(err)
			}
			defer attempt.Finish(nil, true)
			return outcomeOf(attempt.Commit())
		})
	}
	window, closeWindow := context.WithCancel(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
	return approverRig{
		ask:         func() <-chan string { return run(admit(window)) },
		closeWindow: closeWindow,
		foreign:     func() string { return <-run(admit(invocation.HostContext(t.Context()))) },
		stage:       "exact", effect: string(sdkaction.EffectDestructive),
	}
}

func openCommandRig(t *testing.T, person *scriptedApprover) approverRig {
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx, window := commandWindow(t, windows, 1)
	request := testCommandRequest()
	contract := testCommandContract(t.Context(), t.Context())
	resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, true })
	hub.SetBroker(NewBroker(person))
	run := func(ctx context.Context) string {
		approved, err := hub.ConfirmExtensionCommand(ctx, windows, resolver, "peer", request)
		switch {
		case err != nil:
			return outcomeOf(err)
		case approved:
			return "ran"
		default:
			return "refused"
		}
	}
	return approverRig{
		ask:         func() <-chan string { return goOutcome(func() string { return run(ctx) }) },
		closeWindow: func() { window.closing(nil) },
		foreign:     func() string { return run(invocation.HostContext(t.Context())) },
		stage:       "command", effect: string(sdkaction.EffectDestructive),
	}
}

// TestEveryPathThatAsksAPersonPutsItToOneApprover holds each path that asks a person before the hub acts: a single action, a bulk, a deletion
// batch (through the window's lane), a raw deletion and an extension command. Each is run as the person's window over one broker whose
// approver the test scripts, and must end as it has always ended when the person approves, refuses, does not answer in time, loses the window,
// is asked a second question while the first stands, or is not the person's window at all. Whoever asks, only the approver's yes lets a
// request through, and a window that is gone, a clock that has run out and a caller that is not the window never do.
func TestEveryPathThatAsksAPersonPutsItToOneApprover(t *testing.T) {
	paths := []struct {
		name string
		open func(*testing.T, *scriptedApprover) approverRig
		want approverOutcomes
	}{
		{"action", openActionRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", timedOut: []string{"TIMEOUT"}, windowGone: "CANCELLED", foreign: "FORBIDDEN",
			first: "ran", second: "ran", secondShown: true,
		}},
		{"bulk", openBulkRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", timedOut: []string{"TIMEOUT", "CANCELLED"}, windowGone: "CANCELLED", foreign: "FORBIDDEN",
			first: "ran", second: "ran", secondShown: true,
		}},
		{"deletion batch", openDeleteLaneRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", timedOut: []string{"TIMEOUT", "CANCELLED"}, windowGone: "CANCELLED", foreign: "FORBIDDEN",
			first: "ran", second: "CONFLICT", secondShown: false,
		}},
		{"raw deletion", openRawDeleteRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", timedOut: []string{"TIMEOUT"}, windowGone: "CANCELLED", foreign: "FORBIDDEN",
			first: "ran", second: "ran", secondShown: true,
		}},
		{"extension command", openCommandRig, approverOutcomes{
			approved: "ran", refused: "refused", timedOut: []string{"TIMEOUT", "CANCELLED"}, windowGone: "CANCELLED", foreign: "FORBIDDEN",
			first: "ran", second: "ran", secondShown: true,
		}},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			scenario := func(name string, body func(*testing.T, *scriptedApprover, approverRig)) {
				t.Run(name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						person := newScriptedApprover()
						rig := path.open(t, person)
						if rig.settle == nil {
							rig.settle = func() {}
						}
						body(t, person, rig)
						synctest.Wait()
						require.Empty(t, person.asked, "a question was put to the person and not taken")
					})
				})
			}
			scenario("approved", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				done := rig.ask()
				question := <-person.asked
				require.Equal(t, string(invocation.KindWindow), question.Kind)
				require.Equal(t, rig.stage, question.Stage)
				require.Equal(t, rig.effect, question.Effect)
				require.NotEmpty(t, question.SessionID)
				require.NotEmpty(t, question.InvocationID)
				person.answer <- true
				rig.settle()
				require.Equal(t, path.want.approved, <-done)
			})
			scenario("refused", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				done := rig.ask()
				<-person.asked
				person.answer <- false
				require.Equal(t, path.want.refused, <-done)
			})
			scenario("timed out", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				done := rig.ask()
				<-person.asked
				time.Sleep(confirmationTimeout)
				require.Contains(t, path.want.timedOut, <-done)
			})
			scenario("window gone", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				done := rig.ask()
				<-person.asked
				rig.closeWindow()
				require.Equal(t, path.want.windowGone, <-done)
			})
			scenario("second request while one is pending", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				first := rig.ask()
				<-person.asked
				second := rig.ask()
				synctest.Wait()
				require.Empty(t, person.asked, "the person is asked one question at a time")
				if !path.want.secondShown {
					require.Equal(t, path.want.second, <-second)
					person.answer <- true
					rig.settle()
					require.Equal(t, path.want.first, <-first)
					return
				}
				person.answer <- true
				rig.settle()
				require.Equal(t, path.want.first, <-first)
				<-person.asked
				person.answer <- true
				rig.settle()
				require.Equal(t, path.want.second, <-second)
			})
			scenario("a caller that is not the person's window", func(t *testing.T, person *scriptedApprover, rig approverRig) {
				require.Equal(t, path.want.foreign, rig.foreign())
				synctest.Wait()
				require.Empty(t, person.asked, "a caller that is not the window was put to the person")
			})
		})
	}
}
