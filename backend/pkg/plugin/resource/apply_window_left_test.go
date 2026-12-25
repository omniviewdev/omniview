package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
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
