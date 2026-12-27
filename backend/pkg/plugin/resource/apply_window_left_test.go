package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A save that the person approved is written to its end, though the window's call ends meanwhile: the page was left, or the window.
func TestAnApprovedApplyOutlivesTheCallThatAskedForIt(t *testing.T) {
	f := newApplyFixture(t)
	windows := newHostWindowRealm()
	service := actions.NewService(f.ctrl, windows.AuthenticatedWindows, nil, actions.NewHostCatalog())
	call, leave := context.WithCancel(windows.Context(t.Context()))
	defer leave()
	// The window leaves between the yes and the write, while the host reads the object again, and again as the write is made.
	var approved bool
	f.onAsk = func() { approved = true }
	get, mutate := f.provider.GetFunc, f.provider.MutateFunc
	f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		if approved {
			leave()
		}
		if err := ctx.Err(); err != nil {
			return resourcev2.Record{}, err
		}
		return get(ctx, request)
	}
	f.provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		leave()
		if err := ctx.Err(); err != nil {
			return resourcev2.Record{}, err
		}
		return mutate(ctx, request)
	}
	encoded, err := json.Marshal(f.request(t, "r1", nil))
	require.NoError(t, err)

	result, err := service.Run(call, "p1", "apply", string(encoded))

	require.NoError(t, err)
	require.Len(t, f.mutations, 1)
	require.Equal(t, "succeeded", result.Record.Task.State)
}

// The same of a mutation that goes by the resource service itself: once approved, or sent, the window's call ends it no more, and the
// host bounds it in the call's place.
func TestAMutationOutlivesTheCallThatAskedForIt(t *testing.T) {
	for _, operation := range []string{"delete", "update"} {
		t.Run(operation, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := finiteTestProvider("native")
			registerMockPlugin(ctrl, "p1", provider)
			newTestActionRecorder(t, ctrl)
			ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
			get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")
			windows := newHostWindowRealm()
			service := &ServiceWrapper{Ctrl: ctrl, MutationWindows: windows.AuthenticatedWindows}
			call, leave := context.WithCancel(invocation.WithNativeWindowID(
				context.WithValue(t.Context(), application.WindowKey, windows.window), windows.window.ID()))
			defer leave()
			provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				leave()
				if err := ctx.Err(); err != nil {
					return resourcev2.Record{}, err
				}
				_, bounded := ctx.Deadline()
				require.True(t, bounded, "nothing ends a write the server never answers")
				record := canonicalTestRecord(request.Reference.Address.Provider, request.Reference.Address.Authority,
					request.Reference.Address.Type, request.Reference.Address.ID)
				record.Reference = request.Reference
				return record, nil
			}
			encoded, err := json.Marshal(resourcev2.MutationRequest{
				Route: get.Request.Route, Reference: get.Request.Reference, Operation: operation, Input: resourcev2.Value{Kind: "null"},
			})
			require.NoError(t, err)

			_, err = service.Mutate(call, "p1", string(encoded))

			require.NoError(t, err)
		})
	}
}

// Closing the window lets the delete that was sent finish, through the plugin's own call, and sends no further one.
func TestADeleteSentBeforeItsWindowClosedReachesTheServer(t *testing.T) {
	// Eight go at once; the two after them had not been read when the window closed, and are not sent.
	for _, ids := range [][]string{{"one"}, {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}} {
		t.Run(strconv.Itoa(len(ids)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				newTestActionRecorder(t, ctrl)
				provider := finiteTestProvider("native")
				provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
					return batchDeleteRecord(request), nil
				}
				var create func(application.Window)
				realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) { create = add }))
				window := &estatePerfWindow{id: 1}
				create(window)
				var sending sync.Mutex
				var sent []string
				answer := make(chan struct{})
				provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
					sending.Lock()
					sent = append(sent, request.Reference.Address.ID)
					sending.Unlock()
					<-answer
					if err := ctx.Err(); err != nil {
						return resourcev2.Record{}, err
					}
					return batchDeleteRecord(resourcev2.GetRequest{Route: request.Route, Reference: request.Reference, Representation: "native"}), nil
				}
				registerMockPlugin(ctrl, "p1", provider)
				input := nativeDeleteBatchRequest(t, ctrl, ids...)
				ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
				service := actions.NewService(ctrl, invocation.NewAuthenticatedWindows(realm), nil, actions.NewHostCatalog())
				encoded, err := json.Marshal(map[string]any{
					"route": input.Route, "targets": input.Targets, "token": strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString(),
				})
				require.NoError(t, err)

				var result actions.RunResult
				done := make(chan struct{})
				go func() {
					defer close(done)
					result, err = service.Run(invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID()),
						"p1", "delete", string(encoded))
				}()
				synctest.Wait()
				window.closing(nil)
				synctest.Wait() // What the close would cut is cut by now.
				close(answer)
				<-done

				require.NoError(t, err)
				atOnce := min(len(ids), 8)
				require.ElementsMatch(t, ids[:atOnce], sent)
				for i, outcome := range result.Delete.Outcomes {
					want := "accepted"
					if i >= atOnce {
						want = "skipped"
					}
					require.Equal(t, want, outcome.Status, ids[i])
				}
			})
		})
	}
}

// unheardCall is a call that has ended and whose followers have not been told: its error says so at once, and what context.AfterFunc was set to do on it
// runs later, as it may with any call.
type unheardCall struct {
	context.Context
	ended *atomic.Bool
	done  chan struct{}
}

func (c unheardCall) Done() <-chan struct{} { return c.done }

func (c unheardCall) Err() error {
	if c.ended.Load() {
		return context.Canceled
	}
	return c.Context.Err()
}

// A call that had ended by the yes, or by the send of what is not asked, sends nothing.
func TestAMutationWhoseCallEndedByTheYesSendsNothing(t *testing.T) {
	for _, operation := range []string{"delete", "update"} {
		t.Run(operation, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := finiteTestProvider("native")
			registerMockPlugin(ctrl, "p1", provider)
			newTestActionRecorder(t, ctrl)
			get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")
			windows := newHostWindowRealm()
			call := unheardCall{
				Context: invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, windows.window), windows.window.ID()),
				ended:   new(atomic.Bool), done: make(chan struct{}),
			}
			t.Cleanup(func() { close(call.done) })
			ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				call.ended.Store(true)
				return true, nil
			})))
			if operation == "update" {
				ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
					call.ended.Store(true)
					return nil
				}))
			}
			sent := 0
			provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				sent++
				return resourcev2.Record{}, nil
			}
			encoded, err := json.Marshal(resourcev2.MutationRequest{
				Route: get.Request.Route, Reference: get.Request.Reference, Operation: operation, Input: resourcev2.Value{Kind: "null"},
			})
			require.NoError(t, err)

			_, err = (&ServiceWrapper{Ctrl: ctrl, MutationWindows: windows.AuthenticatedWindows}).Mutate(call, "p1", string(encoded))

			require.Error(t, err)
			require.Zero(t, sent)
		})
	}
}
