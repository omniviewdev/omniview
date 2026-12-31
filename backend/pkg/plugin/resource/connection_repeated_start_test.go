package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A window takes a status as a change of the connection and drops all that it reads of it. A start that found the
// connection running changed nothing, and every call of an agent's makes one: told as a status, it blanked the open pages.
func TestAStartOfAConnectionThatRunsTellsNoStatus(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	var refused error
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return lockScopeConnected(id), refused
		},
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return resource.Catalog{Provider: "connections", Revision: "inventory", Types: []resource.ResourceType{}, Coverage: resource.Coverage{Kind: "complete", Paths: []string{}}}, nil
		},
	})
	start := func(connection string) {
		t.Helper()
		require.NoError(t, startCall(ctrl, "p1", connection)())
	}
	told := func() []string {
		var statuses []string
		for _, event := range emitter.EventsWithKey(EventConnectionStatus) {
			payload, ok := event.Data[0].(ConnectionStatusPayload)
			require.True(t, ok)
			if payload.Status != string(types.ConnectionStatusPending) { // That a start begins is said of its own (connection_life_held_test.go).
				statuses = append(statuses, payload.ConnectionID+" "+payload.Status)
			}
		}
		return statuses
	}

	start("a")
	require.Equal(t, []string{"a CONNECTED"}, told())

	// An agent's calls: one of the connection that is open, and one that starts another.
	listed := len(emitter.EventsWithKey("p1/connection/sync"))
	start("a")
	require.Equal(t, []string{"a CONNECTED"}, told())
	require.Len(t, emitter.EventsWithKey("p1/connection/sync"), listed+1, "the windows read the list again")
	start("b")
	start("a")
	require.Equal(t, []string{"a CONNECTED", "b CONNECTED"}, told())

	// After a stop the start makes another client.
	require.NoError(t, stopCall(ctrl, "p1", "a")())
	start("a")
	require.Equal(t, []string{"a CONNECTED", "b CONNECTED", "a DISCONNECTED", "a CONNECTED"}, told())

	// After a start that failed, the windows are told that the connection is back.
	refused = errors.New("refused")
	require.Error(t, startCall(ctrl, "p1", "a")())
	refused = nil
	start("a")
	require.Equal(t, []string{"a FAILED", "a CONNECTED"}, told()[4:])
}

// The change hook ends what is kept of a connection's client: the metric streams, the signal sources and the questions about
// it. A start that joins the client that runs is no start to them, and every call of an agent's makes such a start: run for
// it, the hook restarted the charts and the logs that a person looks at.
func TestAStartThatJoinsTheClientRunsNoHookOfANewClient(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var refused error
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return lockScopeConnected(id), refused
		},
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return resource.Catalog{Provider: "connections", Revision: "inventory", Types: []resource.ResourceType{}, Coverage: resource.Coverage{Kind: "complete", Paths: []string{}}}, nil
		},
	})
	var metrics, signals int
	ctrl.SetConnectionChangeHook(signalsprovider.RetiringConnection(
		func(string, string) func() { metrics++; return nil },
		func(string, string) { signals++ },
	))
	// The signal sources are retired when a change begins and again when it ends.
	changed := func(times int, what string) {
		t.Helper()
		require.Equal(t, times, metrics, "metric streams reset: %s", what)
		require.Equal(t, 2*times, signals, "signal sources retired: %s", what)
	}
	start := func() {
		t.Helper()
		require.NoError(t, startCall(ctrl, "p1", "a")())
	}

	start()
	changed(1, "the first start makes a client")
	start()
	start()
	changed(1, "a start that joins it changes nothing")

	require.NoError(t, stopCall(ctrl, "p1", "a")())
	changed(2, "a stop ends the client")
	start()
	changed(3, "the start after a stop makes a client")

	// The plugin ended the client by itself.
	ctrl.tellClientEnded("p1", "a", types.ConnectionStatusDisconnected)
	start()
	changed(4, "the start after that makes a client")

	// The client that a start was to join fails it.
	refused = errors.New("refused")
	require.Error(t, startCall(ctrl, "p1", "a")())
	changed(5, "a client that fails a start is taken to be gone")
	refused = nil
	start()
	changed(6, "and the next start makes one")
}

// A plugin that changes a connection by itself ends its client and says nothing: a start before the host read the new list
// makes another client, which the host has to see by what the start answers.
func TestAStartThatAnswersAnotherConfigurationMadeAClient(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	account := "first"
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			answer := lockScopeConnected(id)
			answer.Connection.Data = map[string]any{"account": account}
			return answer, nil
		},
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return resource.Catalog{Provider: "connections", Revision: "inventory", Types: []resource.ResourceType{}, Coverage: resource.Coverage{Kind: "complete", Paths: []string{}}}, nil
		},
	})
	var changes int
	ctrl.SetConnectionChangeHook(func(string, string) func() { changes++; return nil })
	start := func() {
		t.Helper()
		require.NoError(t, startCall(ctrl, "p1", "a")())
	}

	start()
	start()
	require.Equal(t, 1, changes)

	account = "second"
	// A list that a failed load emptied, or one that was read again already, says nothing of the client.
	start()
	require.Equal(t, 2, changes, "the start made a client of another configuration")
	require.Len(t, emitter.EventsWithKey(EventConnectionStatus), 3, "one start is told, and the windows drop what they read of the first")
	start()
	require.Equal(t, 2, changes, "and a start that joins that one changes nothing")
}

// What is kept of a client ends before an attach stops the client to replace its sources.
func TestWhatIsKeptOfAClientEndsBeforeItsSourcesAreReplaced(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.ctrl.SetConnectionChangeHook(func(_, id string) func() { h.log.add("change " + id); return nil })
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.takeLog()

	h.binds.bind("c1", "cred-2")
	require.NoError(t, h.startErr("c1"))

	require.Equal(t, []string{"change c1", "readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog())
}

// Where the plugin says that no client runs, a replacement of its sources stops nothing, and the start after one that
// failed is still no join: what was kept of the client has ended.
func TestAReplacementWithNoClientToStopLeavesNoneToJoin(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.ctrl.SetConnectionChangeHook(func(_, id string) func() { h.log.add("change " + id); return nil })
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusDisconnected)
	h.binds.bind("c1", "cred-2")
	h.failsAs(resource.NewError("TIMEOUT", ""))
	require.Error(t, h.startErr("c1"))
	h.takeLog()

	h.restoresStart()
	require.NoError(t, h.startErr("c1"))

	require.Contains(t, h.takeLog(), "change c1")
}
