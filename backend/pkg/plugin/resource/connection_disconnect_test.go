package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// failureWrapper is the window's service over the harness, whose plugin says that it has no client once it was asked to stop.
func failureWrapper(h *failureHarness, stops *int) *ServiceWrapper {
	h.base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		*stops++
		h.setReadiness(types.ConnectionStatusDisconnected)
		return h.connection(id), nil
	}
	return &ServiceWrapper{Ctrl: h.ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
}

func requireDisconnects(t *testing.T, h *failureHarness, w *ServiceWrapper, stops *int) {
	t.Helper()
	for asked := range 2 { // The second is of another window, or of one that pressed twice.
		_, err := w.DisconnectConnection(context.Background(), failurePlugin, "c1", false)
		require.NoError(t, err)
		require.Equal(t, asked+1, *stops)
		state := h.state("c1")
		require.Equal(t, types.ConnectionStatusDisconnected, state.Readiness)
		require.Nil(t, state.ReadinessError)
		require.True(t, state.Held)
	}
}

func TestALostConnectionCanBeDisconnectedTwice(t *testing.T) {
	for name, answer := range map[string]types.ConnectionStatusCode{"its server": types.ConnectionStatusUnavailable, "its login": types.ConnectionStatusUnauthorized} {
		t.Run(name, func(t *testing.T) {
			h := newHealthHarness(t)
			stops := 0
			w := failureWrapper(h.failureHarness, &stops)
			h.answers(answer, nil)
			for h.state("c1").Readiness != types.ConnectionStatusFailed {
				h.timers.fire(t)
			}
			// A window offers Disconnect by this (canDisconnect in ui-next/shell/connections/words.ts).
			require.NotNil(t, h.state("c1").ReadinessSince)
			requireDisconnects(t, h.failureHarness, w, &stops)
		})
	}
}

func TestADisconnectDuringAStartLeavesNoFailure(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "One", "e1"))
	stops := 0
	w := failureWrapper(h, &stops)
	begun := make(chan struct{})
	h.setStart(func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
		close(begun)
		<-ctx.Done()
		return types.ConnectionStatus{}, ctx.Err()
	})
	ended := make(chan error, 1)
	go func() { ended <- h.startErr("c1") }()
	<-begun
	state := h.state("c1")
	require.Equal(t, types.ConnectionStatusPending, state.Readiness)
	requireDisconnects(t, h, w, &stops)
	select {
	case err := <-ended:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the start goes on")
	}
}

// A connection whose plugin is gone cannot be stopped: the answer says so at once, and holds nothing.
func TestADisconnectOfAPluginThatIsGoneIsRefusedAndHoldsNothing(t *testing.T) {
	h := newHealthHarness(t)
	stops := 0
	w := failureWrapper(h.failureHarness, &stops)
	require.NoError(t, h.ctrl.OnPluginStop(failurePlugin, defaultMeta()))
	_, err := w.DisconnectConnection(context.Background(), failurePlugin, "c1", false)
	require.Error(t, err)
	require.Zero(t, stops)
	require.False(t, h.ctrl.connectionHeld(failurePlugin, "c1"))
	require.NotContains(t, h.states(), "c1")
}

// The host knows itself why the start failed: that the plugin does not say how the connection stands is no word of a client that runs.
func TestAFailedStartIsNoUnansweredConnection(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "One", "e1"))
	h.failWith(resourcev2.NewError("FORBIDDEN", ""))
	require.Error(t, h.startErr("c1"))
	h.provider.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError("PROVIDER_ERROR", "")
	}
	state := h.state("c1")
	require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
	require.Equal(t, "FORBIDDEN", state.ReadinessError.Code)
	require.False(t, state.Unanswered)
}
