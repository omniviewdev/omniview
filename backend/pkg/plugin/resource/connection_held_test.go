package resource

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func disconnectFixture(t *testing.T) (*controller, *ServiceWrapper, *atomic.Int32) {
	t.Helper()
	ctrl, _, provider := lifecycleCallFixture(t)
	starts := &atomic.Int32{}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts.Add(1)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	return ctrl, &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}, starts
}

func listedState(t *testing.T, ctrl *controller, id string) ConnectionState {
	t.Helper()
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	for _, state := range states["p1"] {
		if state.Connection.ID == id {
			return state
		}
	}
	t.Fatalf("connection %q is not listed", id)
	return ConnectionState{}
}

// A person's Disconnect holds: a page of any window that finds the connection stopped asks for a start, and gets none.
func TestDisconnectedConnectionIsStartedForNoOneUntilConnected(t *testing.T) {
	ctrl, wrapper, starts := disconnectFixture(t)
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	_, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
	require.NoError(t, err)

	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.ErrorContains(t, err, "The connection is disconnected.")
	require.EqualValues(t, 1, starts.Load(), "a page's start reached the plugin")
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "p1-native")
	require.ErrorContains(t, err, "The connection is disconnected.", "nor does the host's own start")
	require.True(t, listedState(t, ctrl, "p1-native").Held)

	_, err = wrapper.ConnectConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.EqualValues(t, 2, starts.Load())
	require.False(t, listedState(t, ctrl, "p1-native").Held)
	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err, "after the person's Connect pages ask as before")
}

// Disconnecting one connection holds no other, and a stop that is not a person's holds nothing.
func TestOnlyThePersonsDisconnectHolds(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	_, err = wrapper.StopConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.False(t, listedState(t, ctrl, "p1-native").Held)
	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
}

// A disconnect of a connection in use that finds nothing running does nothing, so it holds nothing; one that asked and stopped holds.
func TestDisconnectInUseHoldsOnlyWhatItStopped(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	ctx := context.Background()
	ran := false
	wrapper.PrepareEnd = func(context.Context, string, string, string, string) (func(), bool, error) {
		return func() {}, ran, nil
	}
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	stopped, err := wrapper.DisconnectConnection(ctx, "p1", "p1-native", true)
	require.NoError(t, err)
	require.False(t, stopped)
	require.False(t, listedState(t, ctrl, "p1-native").Held)

	ran = true
	stopped, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", true)
	require.NoError(t, err)
	require.True(t, stopped)
	require.True(t, listedState(t, ctrl, "p1-native").Held)
}

// Windows hear of the hold before the stop begins, so that they hide the connection's pages before anything they read ends.
func TestTheHoldIsSaidBeforeAnythingOfTheConnectionStops(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	emitter := newRecordingEmitter()
	ctrl.emitter = emitter
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	_, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
	require.NoError(t, err)

	var said []string
	for _, event := range emitter.Events() {
		switch payload := event.Data[0].(type) {
		case ConnectionHeldPayload:
			said = append(said, fmt.Sprintf("held %t %s", payload.Held, payload.ConnectionID))
		case ConnectionStatusPayload:
			if payload.Status == "DISCONNECTED" {
				said = append(said, "disconnected "+payload.ConnectionID)
			}
		}
	}
	require.Equal(t, []string{"held true p1-native", "disconnected p1-native"}, said)
}
