package resource

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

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

// A connection that the listing drops has its client ended too: it is told as not found, which no page answers by connecting, and as
// disconnected once, when it is listed again.
func TestAConnectionThatIsDroppedAndReturnsIsToldToTheWindows(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("route", "A"))
	registerMockPlugin(ctrl, "plugin", provider)
	listed := []types.Connection{profileTestConnection("route", "A")}
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
	refresh := func() {
		t.Helper()
		_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
		require.NoError(t, err)
	}
	gone := "route " + string(types.ConnectionStatusNotFound)
	back := "route " + string(types.ConnectionStatusDisconnected)

	refresh()
	require.Empty(t, toldStatuses(t, emitter), "a connection that is listed for the first time")
	listed = nil
	refresh()
	require.Equal(t, []string{gone}, toldStatuses(t, emitter), "dropped")
	refresh()
	require.Equal(t, []string{gone}, toldStatuses(t, emitter), "still gone")
	listed = []types.Connection{profileTestConnection("route", "A")}
	refresh()
	require.Equal(t, []string{gone, back}, toldStatuses(t, emitter), "back")
	refresh()
	require.Equal(t, []string{gone, back}, toldStatuses(t, emitter), "listed as before")
}

// Every publication of a list, the one a profile change makes too, tells what it drops.
func TestAPublicationOfAProfileChangeTellsWhatItDrops(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	publish := func(listed ...types.Connection) {
		t.Helper()
		ctrl.profileLocks.plugin("plugin").Lock()
		defer ctrl.profileLocks.plugin("plugin").Unlock()
		require.NoError(t, ctrl.publishListedConnections(testInvocationContext(), "plugin", ctrl.plugins["plugin"], nil, listed))
	}

	publish(profileTestConnection("route", "A"), profileTestConnection("profile", "A"))
	publish(profileTestConnection("route", "A"))
	require.Equal(t, []string{"profile " + string(types.ConnectionStatusNotFound)}, toldStatuses(t, emitter))
}

func toldStatuses(t *testing.T, emitter *recordingEmitter) []string {
	t.Helper()
	var statuses []string
	for _, event := range emitter.EventsWithKey(EventConnectionStatus) {
		payload, ok := event.Data[0].(ConnectionStatusPayload)
		require.True(t, ok)
		statuses = append(statuses, payload.ConnectionID+" "+payload.Status)
	}
	return statuses
}

// A reload and a profile removal retire the route before they publish, which takes the connection out of the list the publication is compared
// with: the windows are told all the same.
func TestAConnectionThatALoadNoLongerListsIsToldToTheWindows(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("route", "A"))
	listed := []types.Connection{profileTestConnection("route", "A")}
	answer := func(context.Context) ([]types.Connection, error) { return slices.Clone(listed), nil }
	provider.ListConnectionsFunc, provider.NativeConnectionsFunc, provider.LoadConnectionsFunc = answer, answer, answer
	registerMockPlugin(ctrl, "plugin", provider)
	load := func() {
		t.Helper()
		_, err := ctrl.loadConfiguredConnections(testInvocationContext(), "plugin")
		require.NoError(t, err)
	}
	gone := "route " + string(types.ConnectionStatusNotFound)

	load()
	listed = nil
	load()
	require.Equal(t, []string{gone}, toldStatuses(t, emitter), "dropped")
	listed = []types.Connection{profileTestConnection("route", "A")}
	load()
	require.Equal(t, []string{gone, "route " + string(types.ConnectionStatusDisconnected)}, toldStatuses(t, emitter), "back")
}

func TestARemovedConnectionProfileIsToldToTheWindows(t *testing.T) {
	f := newAuthorityLifecycleFixture(t, nil)
	emitter, ok := f.ctrl.emitter.(*recordingEmitter)
	require.True(t, ok)
	added := types.Connection{ID: "added", Name: "added", Data: map[string]any{"endpoint": "B"}}
	_, err := f.ctrl.SaveConnectionProfile(testInvocationContext(), lifecyclePlugin, added, nil)
	require.NoError(t, err)

	require.NoError(t, f.ctrl.RemoveConnection(testInvocationContext(), lifecyclePlugin, "added"))

	require.Contains(t, toldStatuses(t, emitter), "added "+string(types.ConnectionStatusNotFound))
}

// A connection that comes back to the list and is started before the host has read the list goes on running: that read tells no window that it
// ended, and it stays watched, so that a loss of it is told.
func TestAConnectionThatWasStartedBeforeItsListWasReadIsNotToldAsEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "a", "b")
		m.lists("a")
		require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
		m.lists("a", "b")
		m.connect("b")
		require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
		synctest.Wait()

		require.Equal(t, types.ConnectionStatusConnected, m.state("b").Readiness)
		require.True(t, m.ctrl.windowsToldConnected(comebackPlugin, "b"))
		require.NotNil(t, m.ctrl.healthEntryOf(comebackPlugin, "b"))

		m.mu.Lock()
		m.checks = map[string]types.ConnectionStatusCode{"b": types.ConnectionStatusError}
		m.mu.Unlock()
		time.Sleep(10 * time.Minute)
		events := m.told.EventsWithKey(EventConnectionStatus)
		last, ok := events[len(events)-1].Data[0].(ConnectionStatusPayload)
		require.True(t, ok)
		require.Equal(t, "b", last.ConnectionID)
		require.Equal(t, string(types.ConnectionStatusFailed), last.Status)
	})
}

// Between that start and the read, the plugin can end the client of the start as well: it drops the connection and lists it once more, or a read
// that fails ends it. Then the windows are told.
func TestAConnectionWhoseNewClientEndedBeforeItsListWasReadIsToldAsEnded(t *testing.T) {
	for name, ends := range map[string]func(m *mortal, provider *mockProvider){
		"dropped and listed again": func(m *mortal, provider *mockProvider) {
			m.lists("a")
			_, err := provider.NativeConnections(context.Background())
			require.NoError(m.t, err)
		},
		"a read that fails": func(m *mortal, provider *mockProvider) {
			m.lists("a")
			read := provider.NativeConnectionsFunc
			provider.NativeConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
				_, err := read(ctx)
				return nil, cmp.Or(err, errors.New("the list could not be read"))
			}
			require.Error(m.t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
			provider.NativeConnectionsFunc = read
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "a", "b")
				provider, ok := m.ctrl.plugins[comebackPlugin].provider.(*readinessTestProvider)
				require.True(t, ok)
				m.lists("a")
				require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
				m.lists("a", "b")
				m.connect("b")
				ends(m, provider.mockProvider)
				m.lists("a", "b")
				require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
				synctest.Wait()

				told := toldStatuses(t, m.told)
				require.Equal(t, "b "+string(types.ConnectionStatusDisconnected), told[len(told)-1])
				require.False(t, m.ctrl.connectionStarted(comebackPlugin, "b"))
				require.Nil(t, m.ctrl.healthEntryOf(comebackPlugin, "b"))
			})
		})
	}
}

// Without an answer the client counts as ended: a page connects again, and none goes on reading a client that may be gone.
func TestAConnectionThatIsBackAndThatThePluginSaysNothingOfIsToldAsEnded(t *testing.T) {
	for name, answer := range map[string]func(ctx context.Context) error{
		"an error":          func(context.Context) error { return errors.New("no") },
		"no answer in time": func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "a", "b")
				provider, ok := m.ctrl.plugins[comebackPlugin].provider.(*readinessTestProvider)
				require.True(t, ok)
				m.lists("a")
				require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
				m.lists("a", "b")
				m.connect("b")
				provider.statusFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
					return types.ConnectionStatus{}, answer(ctx)
				}
				require.NoError(t, m.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
				synctest.Wait()
				require.Contains(t, toldStatuses(t, m.told), "b "+string(types.ConnectionStatusDisconnected))
				require.Nil(t, m.ctrl.healthEntryOf(comebackPlugin, "b"))
			})
		})
	}
}
