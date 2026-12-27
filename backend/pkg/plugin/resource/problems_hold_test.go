package resource_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/sources"
)

// Only a person's Disconnect leaves a connection off for the list of problems: over the controller, what a window calls
// and the source that reads the connections.
func TestOnlyADisconnectLeavesAConnectionWithoutALine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wrapper := resource.HeldFixture(t)
		ctrl := wrapper.Ctrl
		list := problems.New(nil)
		defer list.Close()
		source := sources.NewConnections(sources.ConnectionsConfig{
			Registry: list, PluginName: func(id string) string { return id }, Read: nil, TurnedOff: nil,
			Listed: func() map[string][]string { return resource.ListedConnections(ctrl) },
			States: func(ctx context.Context, plugin string) ([]resource.ConnectionState, error) {
				return resource.PluginConnectionStates(invocation.HostContext(ctx), ctrl, plugin)
			},
		})
		defer source.Close()
		ctx := context.Background()
		lines := func() []problems.Gap {
			time.Sleep(2 * time.Minute)
			source.Changed()
			synctest.Wait()
			return list.Lines(time.Time{})[problems.Connection{Plugin: "p1", ID: "p1-native"}]
		}

		_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		require.Empty(t, lines())
		_, err = wrapper.StopConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		lost := lines()
		require.Len(t, lost, 1, "a stop that is no Disconnect is a loss")
		assert.Equal(t, problems.NotConnected, lost[0].Why)

		_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		require.Len(t, lines(), 1)
		_, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
		require.NoError(t, err)
		require.Len(t, lines(), 1, "the Disconnect adds none")

		_, err = wrapper.ConnectConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		require.Len(t, lines(), 1)
		_, err = wrapper.StopConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		require.Len(t, lines(), 2, "a loss after a Disconnect is one again")
	})
}
