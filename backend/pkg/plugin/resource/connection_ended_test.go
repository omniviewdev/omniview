package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A plugin ends the client of a connection whose configuration it changed itself, and says nothing of it: the windows are told what it answers,
// so that they stop reading a client that is gone and offer to connect again.
func TestAWatchedChangeThatEndedTheClientIsToldToTheWindows(t *testing.T) {
	for name, test := range map[string]struct {
		after  types.Connection
		status types.ConnectionStatusCode
		told   int
	}{
		"changed, and the client ended": {after: profileTestConnection("route", "B"), status: types.ConnectionStatusDisconnected, told: 1},
		"changed, and still connected":  {after: profileTestConnection("route", "B"), status: types.ConnectionStatusConnected, told: 0},
		"listed as before":              {after: profileTestConnection("route", "A"), status: types.ConnectionStatusDisconnected, told: 0},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, emitter := newTestControllerWithEmitter(t)
			provider := &readinessTestProvider{
				mockProvider: connectionOverlayTestProvider(profileTestConnection("route", "A")),
				status:       types.ConnectionStatus{Status: test.status}, statusFunc: nil,
			}
			registerMockPlugin(ctrl, "plugin", provider)
			listed := profileTestConnection("route", "A")
			provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{listed}, nil }
			refresh := func() {
				t.Helper()
				_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
				require.NoError(t, err)
			}
			refresh()
			listed = test.after
			refresh()

			events := emitter.EventsWithKey(EventConnectionStatus)
			require.Len(t, events, test.told)
			for _, event := range events {
				payload, ok := event.Data[0].(ConnectionStatusPayload)
				require.True(t, ok)
				require.Equal(t, "route", payload.ConnectionID)
				require.Equal(t, string(types.ConnectionStatusDisconnected), payload.Status)
			}
		})
	}
}

// A connection that the listing drops has its client ended too, and one that comes back is another listing of it: both are told, so that a page
// that reads it offers to connect again, and connects once it is back.
func TestAConnectionThatIsDroppedAndReturnsIsToldToTheWindows(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := &readinessTestProvider{
		mockProvider: connectionOverlayTestProvider(profileTestConnection("route", "A")),
		status:       types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, statusFunc: nil,
	}
	registerMockPlugin(ctrl, "plugin", provider)
	listed := []types.Connection{profileTestConnection("route", "A")}
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
	told := func() []string {
		t.Helper()
		_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
		require.NoError(t, err)
		var statuses []string
		for _, event := range emitter.EventsWithKey(EventConnectionStatus) {
			payload, ok := event.Data[0].(ConnectionStatusPayload)
			require.True(t, ok)
			statuses = append(statuses, payload.ConnectionID+" "+payload.Status)
		}
		return statuses
	}
	gone := "route " + string(types.ConnectionStatusDisconnected)

	require.Empty(t, told(), "a connection that is listed for the first time")
	listed = nil
	require.Equal(t, []string{gone}, told(), "dropped")
	listed = []types.Connection{profileTestConnection("route", "A")}
	require.Equal(t, []string{gone, gone}, told(), "back")
	require.Equal(t, []string{gone, gone}, told(), "listed as before")
}
