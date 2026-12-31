package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A person who opened a page or pressed Refresh and got no answer does not wait for the check's turn. A call that the server answered brings nothing forward.
func TestHealthAWindowsCallThatGetsNoAnswerIsCheckedAtOnce(t *testing.T) {
	h := newHealthHarness(t)
	admitted, err := h.ctrl.admit(newWindow().Context(t.Context()), "resource.Get", invocation.Target{Provider: failurePlugin, Connection: "c1"})
	require.NoError(t, err)
	ctx := sdkresource.WithSession(admitted, sdkresource.Session{PluginID: failurePlugin, Connection: &types.Connection{ID: "c1"}})
	ctx = context.WithValue(ctx, failedCallObserverKey{}, h.ctrl)
	fails := func(code string) {
		failure := sdkresource.NewError(code, "")
		finishResource(ctx, &failure)
	}

	fails("NOT_FOUND")
	require.Equal(t, healthInterval, h.timers.live()[0].d)

	fails("TIMEOUT")
	require.Equal(t, time.Duration(0), h.timers.fire(t))
	require.Equal(t, 1, h.checks)
}
