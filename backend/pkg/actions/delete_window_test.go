package actions

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const wailsTestDeletePlugin = "p1"

type wailsDeleteWindow struct {
	wailsTestNativePage
	id uint
}

func (w *wailsDeleteWindow) ID() uint { return w.id }

type wailsDeleteFixture struct {
	service        *Service
	caller         context.Context
	otherCaller    context.Context
	replaceCaller  func() context.Context
	replaceOther   func() context.Context
	activity       *hostactivity.Service
	prompt         chan struct{}
	decision       chan bool
	rechecks       atomic.Int32
	dispatched     atomic.Int32
	recheck        func(context.Context) error
	beforeDispatch func(context.Context) error
}

func newWailsDeleteFixture(t *testing.T) *wailsDeleteFixture {
	t.Helper()
	activity, activityErr := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, activityErr)
	host := diagnosticHost{boundary: invocation.NewBoundary(nil)}
	hub := New(host, nil)
	t.Cleanup(func() {
		stopBulkTestHub(hub)
		require.NoError(t, activity.Shutdown())
	})
	f := &wailsDeleteFixture{prompt: make(chan struct{}, 1), decision: make(chan bool), activity: activity}
	hub.SetRecorder(NewRecorder(activity, nil, nil))
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		f.prompt <- struct{}{}
		select {
		case approved := <-f.decision:
			return approved, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})))
	controller := &wailsLaneController{
		Hub: hub, withdrawDelete: hub.WithdrawDelete,
		delete: func(ctx context.Context, plugin string, input DeleteBatchRequest) (DeleteBatchResult, error) {
			return hub.RunNativeDeleteBatch(ctx, plugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
				lifetime, release := context.WithCancel(t.Context())
				return NativeDeletePlan{
					Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1,
					Evidence: make([]*DeleteEvidence, len(requests)), Release: release,
					Recheck: func(ctx context.Context) (DeleteRecheck, error) {
						f.rechecks.Add(1)
						if f.recheck != nil {
							return DeleteRecheck{}, f.recheck(ctx)
						}
						return recheckUnchanged(ctx)
					},
					Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
						return f.dispatch(ctx, host, plugin, request, gate)
					},
				}, nil
			})
		},
	}
	first, other := &wailsDeleteWindow{id: 1}, &wailsDeleteWindow{id: 2}
	var registerNative func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
		registerNative = register
		register(first)
		register(other)
	}))
	call := func(window application.Window) context.Context {
		return invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	}
	f.service = NewService(controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
	f.caller, f.otherCaller = call(first), call(other)
	f.replaceCaller = func() context.Context {
		replacement := &wailsDeleteWindow{id: first.ID()}
		registerNative(replacement)
		return call(replacement)
	}
	f.replaceOther = func() context.Context {
		replacement := &wailsDeleteWindow{id: other.ID()}
		registerNative(replacement)
		return call(replacement)
	}
	return f
}

func (f *wailsDeleteFixture) dispatch(ctx context.Context, host diagnosticHost, plugin string, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
	target := referenceInvocation(plugin, request.Route, request.Reference)
	target.Action = request.Operation
	child, err := host.Admit(ctx, "resource.Mutate", target)
	if err != nil {
		return resourcev2.ResourceReference{}, err
	}
	if f.beforeDispatch != nil {
		err = f.beforeDispatch(child)
	}
	if err == nil {
		err = gate(child, func() error { return invocation.Recheck(child) })
	}
	var reference resourcev2.ResourceReference
	if err == nil {
		f.dispatched.Add(1)
		reference = request.Reference
	}
	host.Finish(child, &err)
	return reference, err
}

type wailsDeleteReceipt struct {
	result RunResult
	err    error
}

func (f *wailsDeleteFixture) start(token string) <-chan wailsDeleteReceipt {
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + token + `"}`
	done := make(chan wailsDeleteReceipt, 1)
	go func() {
		result, err := f.service.Run(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
		done <- wailsDeleteReceipt{result: result, err: err}
	}()
	return done
}

func (f *wailsDeleteFixture) withdraw(t *testing.T, token string) {
	t.Helper()
	result, err := f.service.Run(f.caller, wailsTestDeletePlugin, laneDeleteWithdraw, `{"token":"`+token+`"}`)
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.True(t, result.Value.Bool)
}

func requireWailsDeleteAccepted(t *testing.T, done <-chan wailsDeleteReceipt) {
	t.Helper()
	reply := receiveConsentTest(t, done)
	require.NoError(t, reply.err)
	require.NotNil(t, reply.result.Delete)
	require.Len(t, reply.result.Delete.Outcomes, 1)
	require.Equal(t, "accepted", reply.result.Delete.Outcomes[0].Status)
}

func requireWailsDeleteRefused(t *testing.T, reply wailsDeleteReceipt, code string) {
	t.Helper()
	problem := requireActionBindingFailure(t, reply.err)
	require.Equal(t, code, problem.Code)
	require.True(t, problem.NotDispatched)
}

// What the window does after the yes, when the page changed or its call ended, takes nothing back.
func TestAnApprovedDeleteGoesOn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window func(*testing.T, *wailsDeleteFixture, string, context.CancelFunc)
	}{
		{name: "the window says nothing more", window: func(*testing.T, *wailsDeleteFixture, string, context.CancelFunc) {}},
		{name: "the window withdraws it", window: func(t *testing.T, f *wailsDeleteFixture, token string, _ context.CancelFunc) {
			t.Helper()
			f.withdraw(t, token)
		}},
		{name: "the window's call ends", window: func(_ *testing.T, _ *wailsDeleteFixture, _ string, leave context.CancelFunc) { leave() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newWailsDeleteFixture(t)
				rechecking, release := make(chan struct{}), make(chan struct{})
				f.recheck = func(ctx context.Context) error {
					close(rechecking)
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				var leave context.CancelFunc
				f.caller, leave = context.WithCancel(f.caller)
				token := wailsTestDeleteToken()
				done := f.start(token)
				receiveConsentTest(t, f.prompt)
				f.decision <- true
				receiveConsentTest(t, rechecking)
				tc.window(t, f, token, leave)
				synctest.Wait()
				close(release)

				requireWailsDeleteAccepted(t, done)
				require.EqualValues(t, 1, f.dispatched.Load())
			})
		})
	}
}

func TestAWithdrawnDeleteQuestionDeletesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.withdraw(t, token)

		requireWailsDeleteRefused(t, receiveConsentTest(t, done), "CANCELLED")
		require.Zero(t, f.rechecks.Load())
		require.Zero(t, f.dispatched.Load())
	})
}

func TestADeclinedDeleteDeletesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.decision <- false

		requireWailsDeleteRefused(t, receiveConsentTest(t, done), "DECLINED")
		require.Zero(t, f.rechecks.Load())
		require.Zero(t, f.dispatched.Load())
	})
}

// A person may take nearly all of the question's time. The read after the yes is not charged it.
func TestALateYesToADeleteStillGetsItsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		f.recheck = func(ctx context.Context) error {
			select {
			case <-time.After(5 * time.Second):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		<-time.After(confirmationTimeout - time.Second)
		f.decision <- true
		<-time.After(6 * time.Second)

		requireWailsDeleteAccepted(t, done)
		require.EqualValues(t, 1, f.dispatched.Load())
	})
}

func TestAWindowThatClosedAfterTheYesDeletesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		rechecking, release := make(chan struct{}), make(chan struct{})
		f.recheck = func(context.Context) error {
			close(rechecking)
			<-release
			return nil
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		receiveConsentTest(t, rechecking)
		f.replaceCaller()
		close(release)

		requireWailsDeleteRefused(t, receiveConsentTest(t, done), "CANCELLED")
		require.Zero(t, f.dispatched.Load())
	})
}

func TestADeleteTheRecheckRefusesDeletesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		f.recheck = func(context.Context) error {
			return resourcev2.NewError("CONFLICT", "The approved target changed.")
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.decision <- true

		requireWailsDeleteRefused(t, receiveConsentTest(t, done), "CONFLICT")
		require.Zero(t, f.dispatched.Load())
	})
}
