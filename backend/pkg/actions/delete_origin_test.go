package actions

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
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

const (
	wailsTestDeleteCurrentLane = "delete-current"
	wailsTestDeletePlugin      = "p1"
	wailsTestForgedEcho        = "cd7a4fbd-3a6f-4679-8104-0224137abf5c"
)

type wailsDeleteOriginWindow struct {
	wailsTestNativePage
	id uint
}

func (w *wailsDeleteOriginWindow) ID() uint { return w.id }

type wailsDeleteOriginFixture struct {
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

func newWailsDeleteOriginFixture(t *testing.T) *wailsDeleteOriginFixture {
	t.Helper()
	activity, activityErr := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, activityErr)
	host := diagnosticHost{boundary: invocation.NewBoundary(nil)}
	hub := New(host, nil)
	t.Cleanup(func() {
		stopBulkTestHub(hub)
		require.NoError(t, activity.Shutdown())
	})
	f := &wailsDeleteOriginFixture{prompt: make(chan struct{}, 1), decision: make(chan bool), activity: activity}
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
	first, other := &wailsDeleteOriginWindow{id: 1}, &wailsDeleteOriginWindow{id: 2}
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
		replacement := &wailsDeleteOriginWindow{id: first.ID()}
		registerNative(replacement)
		return call(replacement)
	}
	f.replaceOther = func() context.Context {
		replacement := &wailsDeleteOriginWindow{id: other.ID()}
		registerNative(replacement)
		return call(replacement)
	}
	return f
}

func (f *wailsDeleteOriginFixture) dispatch(ctx context.Context, host diagnosticHost, plugin string, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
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

type wailsDeleteOriginReceipt struct {
	result RunResult
	err    error
}

func (f *wailsDeleteOriginFixture) start(token string) <-chan wailsDeleteOriginReceipt {
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + token + `"}`
	done := make(chan wailsDeleteOriginReceipt, 1)
	go func() {
		result, err := f.service.Run(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
		done <- wailsDeleteOriginReceipt{result: result, err: err}
	}()
	return done
}

func (f *wailsDeleteOriginFixture) origin(caller context.Context, t *testing.T, plugin, token, echo string) (RunResult, error) {
	t.Helper()
	encoded, err := json.Marshal(map[string]string{"token": token, "challenge": echo})
	require.NoError(t, err)
	return f.service.Run(caller, plugin, wailsTestDeleteCurrentLane, string(encoded))
}

func (f *wailsDeleteOriginFixture) current(caller context.Context, t *testing.T, plugin, token, echo string) string {
	t.Helper()
	result, err := f.origin(caller, t, plugin, token, echo)
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.Equal(t, "string", result.Value.Kind)
	return result.Value.String
}

func (f *wailsDeleteOriginFixture) approve(t *testing.T, token string) string {
	t.Helper()
	f.decision <- true
	synctest.Wait()
	challenge := f.current(f.caller, t, wailsTestDeletePlugin, token, "")
	require.NotEmpty(t, challenge)
	return challenge
}

func (f *wailsDeleteOriginFixture) withdraw(t *testing.T, token string) {
	t.Helper()
	result, err := f.service.Run(f.caller, wailsTestDeletePlugin, laneDeleteWithdraw, `{"token":"`+token+`"}`)
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.True(t, result.Value.Bool)
}

func requireWailsDeleteOriginAccepted(t *testing.T, done <-chan wailsDeleteOriginReceipt) {
	t.Helper()
	reply := receiveConsentTest(t, done)
	require.NoError(t, reply.err)
	require.NotNil(t, reply.result.Delete)
	require.Len(t, reply.result.Delete.Outcomes, 1)
	require.Equal(t, "accepted", reply.result.Delete.Outcomes[0].Status)
}

func requireWailsDeleteOriginRefused(t *testing.T, reply wailsDeleteOriginReceipt, code string) {
	t.Helper()
	problem := requireActionBindingFailure(t, reply.err)
	require.Equal(t, code, problem.Code)
	require.True(t, problem.NotDispatched)
}

func TestWailsDeleteOriginRequiresFreshEchoFromExactFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, ""))
		challenge := f.approve(t, token)

		// Retain the UUID to check that the timestamp is part of the token binding.
		_, nonce, _ := strings.Cut(token, ".")
		otherToken := strconv.FormatInt(time.Now().UnixMilli()-1, 10) + "." + nonce
		for _, bad := range []struct {
			caller context.Context
			plugin string
			token  string
		}{
			{caller: f.otherCaller, plugin: wailsTestDeletePlugin, token: token},
			{caller: f.caller, plugin: "other-plugin", token: token},
			{caller: f.caller, plugin: wailsTestDeletePlugin, token: otherToken},
		} {
			require.Empty(t, f.current(bad.caller, t, bad.plugin, bad.token, ""))
			require.Empty(t, f.current(bad.caller, t, bad.plugin, bad.token, challenge))
		}
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, wailsTestForgedEcho))
		synctest.Wait()
		require.Zero(t, f.dispatched.Load(), "foreign or forged proof must not dispatch the native plan")
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, challenge))
		requireWailsDeleteOriginAccepted(t, done)

		// A real echo from a previous approved flight must not carry over.
		next := f.start(otherToken)
		receiveConsentTest(t, f.prompt)
		fresh := f.approve(t, otherToken)
		require.NotEqual(t, challenge, fresh)
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, otherToken, challenge))
		synctest.Wait()
		require.EqualValues(t, 1, f.dispatched.Load())
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, otherToken, fresh))
		requireWailsDeleteOriginAccepted(t, next)
		require.EqualValues(t, 2, f.dispatched.Load())
	})
}

func TestWailsDeleteOriginCannotBypassNativeDenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, wailsTestForgedEcho))
		f.decision <- false
		requireWailsDeleteOriginRefused(t, receiveConsentTest(t, done), "DECLINED")
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, ""))
		require.Zero(t, f.rechecks.Load())
		require.Zero(t, f.dispatched.Load())
	})
}

// A person may take nearly all of the question's time. The read after the yes is not charged it.
func TestWailsDeleteOriginLateYesStillGetsItsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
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
		synctest.Wait()
		challenge := f.current(f.caller, t, wailsTestDeletePlugin, token, "")
		require.NotEmpty(t, challenge, "the read ran past the question's time, and the window is asked for its echo")
		f.current(f.caller, t, wailsTestDeletePlugin, token, challenge)

		require.NoError(t, receiveConsentTest(t, done).err)
		require.EqualValues(t, 1, f.dispatched.Load())
	})
}

func TestWailsDeleteOriginTimesOutWithoutEcho(t *testing.T) {
	for _, tc := range []struct {
		name       string
		promptOpen time.Duration
		budget     time.Duration
	}{
		{name: "transport loss", budget: 8 * time.Second},
		{name: "a late yes", promptOpen: confirmationTimeout - time.Second, budget: deleteOriginTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newWailsDeleteOriginFixture(t)
				token := wailsTestDeleteToken()
				done := f.start(token)
				receiveConsentTest(t, f.prompt)
				if tc.promptOpen > 0 {
					<-time.After(tc.promptOpen)
				}
				approvedAt := time.Now()
				challenge := f.approve(t, token)

				// The native request remains live, but the echo and withdrawal never arrive.
				select {
				case reply := <-done:
					requireWailsDeleteOriginRefused(t, reply, "TIMEOUT")
					require.LessOrEqual(t, time.Since(approvedAt), tc.budget)
				case <-time.After(tc.budget + time.Millisecond):
					t.Fatal("delete kept waiting past the origin proof deadline")
				}
				require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, challenge))
				require.Zero(t, f.dispatched.Load())
			})
		})
	}
}

func TestWailsDeleteOriginRequiresFreshEvidenceAfterSlowRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		rechecking, release := make(chan struct{}), make(chan struct{})
		f.recheck = func(ctx context.Context) error {
			close(rechecking)
			select {
			case <-release:
				return invocation.Recheck(ctx)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		synctest.Wait()
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, ""), "provider recheck is still pending")
		receiveConsentTest(t, rechecking)

		// The displayed evidence becomes stale. No further poll, echo, or
		// withdrawal reaches native, and the original receipt stays live.
		close(release)
		select {
		case reply := <-done:
			requireWailsDeleteOriginRefused(t, reply, "TIMEOUT")
		case <-time.After(deleteOriginTimeout + time.Millisecond):
			t.Fatal("delete kept waiting for the retired origin")
		}
		require.Zero(t, f.dispatched.Load())
	})
}

func TestWailsDeleteOriginCannotOutliveItsWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		challenge := f.approve(t, token)

		replacement := f.replaceCaller()
		_, err := f.origin(f.caller, t, wailsTestDeletePlugin, token, challenge)
		requireActionBindingCode(t, err, "FORBIDDEN")
		require.Empty(t, f.current(replacement, t, wailsTestDeletePlugin, token, challenge))
		requireWailsDeleteOriginRefused(t, receiveConsentTest(t, done), "CANCELLED")
		require.Zero(t, f.dispatched.Load())
	})
}

func TestWailsDeleteOriginDoesNotOverrideRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		f.recheck = func(context.Context) error {
			return resourcev2.NewError("CONFLICT", "The approved target changed.")
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		requireWailsDeleteOriginRefused(t, receiveConsentTest(t, done), "CONFLICT")
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, ""))
		require.Zero(t, f.dispatched.Load())
	})
}

func TestWailsDeleteOriginWithdrawalWinsBeforeCommit(t *testing.T) {
	for _, tc := range []struct {
		name          string
		duringRecheck bool
	}{
		{name: "before echo"},
		{name: "during recheck", duringRecheck: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newWailsDeleteOriginFixture(t)
				var rechecking <-chan struct{}
				if tc.duringRecheck {
					started := make(chan struct{})
					rechecking = started
					f.recheck = func(ctx context.Context) error {
						close(started)
						<-ctx.Done()
						return ctx.Err()
					}
				}
				token := wailsTestDeleteToken()
				done := f.start(token)
				receiveConsentTest(t, f.prompt)
				var challenge string
				if tc.duringRecheck {
					f.decision <- true
					receiveConsentTest(t, rechecking)
				} else {
					challenge = f.approve(t, token)
				}
				f.withdraw(t, token)
				require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, challenge))
				requireWailsDeleteOriginRefused(t, receiveConsentTest(t, done), "CANCELLED")
				require.Zero(t, f.dispatched.Load())
			})
		})
	}
}

func TestWailsDeleteOriginCommitWinnerRetainsReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteOriginFixture(t)
		committed, release := make(chan struct{}), make(chan struct{})
		f.beforeDispatch = func(ctx context.Context) error {
			close(committed)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		token := wailsTestDeleteToken()
		done := f.start(token)
		receiveConsentTest(t, f.prompt)
		challenge := f.approve(t, token)
		require.Empty(t, f.current(f.caller, t, wailsTestDeletePlugin, token, challenge))
		receiveConsentTest(t, committed)
		f.withdraw(t, token)
		close(release)
		requireWailsDeleteOriginAccepted(t, done)
		require.EqualValues(t, 1, f.dispatched.Load())
	})
}
