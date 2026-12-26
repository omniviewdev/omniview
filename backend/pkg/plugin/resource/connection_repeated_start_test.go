package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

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
			statuses = append(statuses, payload.ConnectionID+" "+payload.Status)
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
