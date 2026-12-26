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
	service       *Service
	caller        context.Context
	otherCaller   context.Context
	replaceCaller func() context.Context
	replaceOther  func() context.Context
	activity      *hostactivity.Service
	prompt        chan struct{}
	hub           *Hub
	// last is the question last asked apart.
	last       atomic.Pointer[access.Confirmation]
	decision   chan bool
	rechecks   atomic.Int32
	dispatched atomic.Int32
	recheck    func(context.Context) error
	// now is what a recheck finds of the one target that the question did not show; nil is nothing.
	now *DeleteEvidence
	// reply is what the provider answers a delete with, once it was sent.
	reply error
	// reading runs while the targets are read for a question.
	reading func(context.Context) error
	// reads counts those reads.
	reads atomic.Int32
	// digest is the declaration of the type deleted.
	digest string
	// holds says that the type deleted is a container.
	holds bool
	// shows is what the question shows of each target; nil is nothing.
	shows          *DeleteEvidence
	beforeDispatch func(context.Context) error
	// onTheWire runs once a delete is past its last gate, as the plugin makes it.
	onTheWire func(context.Context) error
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
	f := &wailsDeleteFixture{prompt: make(chan struct{}, 1), decision: make(chan bool), activity: activity, hub: hub, digest: "descriptor"}
	hub.SetRecorder(NewRecorder(activity, nil, nil))
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, asked access.Confirmation) (bool, error) {
		f.last.Store(&asked)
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
				f.reads.Add(1)
				if f.reading != nil {
					if err := f.reading(ctx); err != nil {
						return NativeDeletePlan{}, err
					}
				}
				lifetime, release := context.WithCancel(t.Context())
				return NativeDeletePlan{
					Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: f.digest, Revision: 1, DeletesContents: f.holds, TypeName: func(typ string) string { return typ },
					Evidence: f.evidence(len(requests)), Release: release,
					Recheck: func(ctx context.Context) (DeleteRecheck, error) {
						f.rechecks.Add(1)
						if f.recheck != nil {
							if err := f.recheck(ctx); err != nil {
								return DeleteRecheck{}, err
							}
						}
						if f.now != nil {
							return DeleteRecheck{Evidence: []*DeleteEvidence{f.now}}, nil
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

// evidence is what the question shows of each target: nothing, but where a recheck is to find more than that.
func (f *wailsDeleteFixture) evidence(targets int) []*DeleteEvidence {
	evidence := make([]*DeleteEvidence, targets)
	if f.shows != nil {
		for i := range evidence {
			shown := *f.shows
			evidence[i] = &shown
		}
	}
	if f.now != nil {
		for i := range evidence {
			evidence[i] = new(DeleteEvidence)
		}
	}
	return evidence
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
	if err == nil && f.onTheWire != nil {
		err = f.onTheWire(child)
	}
	var reference resourcev2.ResourceReference
	if err == nil {
		f.dispatched.Add(1)
		reference = request.Reference
		if f.reply != nil {
			reference, err = resourcev2.ResourceReference{}, f.reply
		}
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

// A question asked again, of what changed since the yes, is not yet answered: the window takes it back as it takes the first one back.
func TestAQuestionAskedAgainIsTakenBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		// reading has the window leave while the host reads the target again, before the second question opens.
		reading bool
		window  func(*testing.T, *wailsDeleteFixture, string, context.CancelFunc)
	}{
		{name: "withdrawn", window: func(t *testing.T, f *wailsDeleteFixture, token string, _ context.CancelFunc) {
			t.Helper()
			f.withdraw(t, token)
		}},
		{name: "withdrawn during the read before it", reading: true, window: func(t *testing.T, f *wailsDeleteFixture, token string, _ context.CancelFunc) {
			t.Helper()
			f.withdraw(t, token)
		}},
		{name: "the window's call ends", window: func(_ *testing.T, _ *wailsDeleteFixture, _ string, leave context.CancelFunc) { leave() }},
		{name: "the window's call ended during the read before it", reading: true, window: func(_ *testing.T, _ *wailsDeleteFixture, _ string, leave context.CancelFunc) { leave() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newWailsDeleteFixture(t)
				f.now = &DeleteEvidence{Unrecorded: true}
				release := make(chan struct{})
				f.recheck = func(context.Context) error {
					<-release
					return nil
				}
				var leave context.CancelFunc
				f.caller, leave = context.WithCancel(f.caller)
				token := wailsTestDeleteToken()
				done := f.start(token)
				receiveConsentTest(t, f.prompt)
				f.decision <- true
				synctest.Wait()
				caller := f.caller
				f.caller = context.WithoutCancel(caller)
				if tc.reading {
					tc.window(t, f, token, leave)
					close(release)
				} else {
					close(release)
					receiveConsentTest(t, f.prompt)
					tc.window(t, f, token, leave)
				}
				synctest.Wait()

				select {
				case reply := <-done:
					requireWailsDeleteRefused(t, reply, "CANCELLED")
				default:
					t.Error("the second question stayed open")
					f.decision <- false
					<-done
				}
				require.Zero(t, f.dispatched.Load())
			})
		})
	}
}

// What was sent when the window closed runs to its end; the rest of the batch is not sent.
func TestADeleteSentBeforeItsWindowClosedRunsToItsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		sending, release := make(chan context.Context, 2), make(chan struct{})
		f.onTheWire = func(ctx context.Context) error {
			sending <- ctx
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		const first = `{"reference":{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"first"},"incarnation":"uid"}}`
		const second = `{"reference":{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"second"},"incarnation":"uid"}}`
		encoded := `{"route":{"connection":"conn-1"},"targets":[` + first + `,` + second + `],"token":"` + wailsTestDeleteToken() + `"}`
		done := make(chan wailsDeleteReceipt, 1)
		go func() {
			result, err := f.service.Run(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
			done <- wailsDeleteReceipt{result: result, err: err}
		}()
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		sent := <-sending

		f.replaceCaller()
		synctest.Wait()

		require.NoError(t, sent.Err(), "the window's close cut what was sent")
		close(release)
		reply := <-done
		require.NoError(t, reply.err)
		require.Len(t, reply.result.Delete.Outcomes, 2)
		require.Equal(t, "accepted", reply.result.Delete.Outcomes[0].Status)
		require.Equal(t, "skipped", reply.result.Delete.Outcomes[1].Status)
		require.EqualValues(t, 1, f.dispatched.Load())
	})
}

// A yes to the question asked again is no yes where the window's call had ended by then, though what follows the call has not heard of it yet.
func TestASecondYesToACallThatHasEndedDeletesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		f.now = &DeleteEvidence{Unrecorded: true}
		call := &unheardCall{Context: f.caller, ended: new(atomic.Bool), done: make(chan struct{})}
		defer close(call.done)
		f.caller = call
		done := f.start(wailsTestDeleteToken())
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		receiveConsentTest(t, f.prompt)
		call.ended.Store(true)
		f.decision <- true

		requireWailsDeleteRefused(t, receiveConsentTest(t, done), "CANCELLED")
		require.Zero(t, f.dispatched.Load())
	})
}
