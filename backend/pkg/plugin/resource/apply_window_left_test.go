package resource

import (
	"context"
	"encoding/json"
	"testing"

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
