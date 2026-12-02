package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	settingspb "github.com/omniviewdev/plugin-sdk/proto/v1/settings"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// pluginClient is the host's SDK client of an in-process plugin that declares image and count overridable.
func pluginClient(t *testing.T) *sdksettings.Client {
	t.Helper()
	declared := map[string]settings.Setting{"image": overridable()["image"], "count": overridable()["count"]}
	provider := settings.NewProvider(settings.ProviderOpts{PluginID: "flux", PluginSettings: []settings.Category{{ID: "plugin", Settings: declared}}})
	listener, server := bufconn.Listen(1<<20), grpc.NewServer()
	settingspb.RegisterSettingsPluginServer(server, &sdksettings.SettingsPluginServer{Impl: sdksettings.NewProviderWrapper(provider)})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///flux", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop() })
	raw, err := (&sdksettings.SettingsPlugin{}).GRPCClient(t.Context(), nil, conn)
	require.NoError(t, err)
	client, ok := raw.(*sdksettings.Client)
	require.True(t, ok)
	return client
}

// The plugin refuses a table over settings.MaxOverridesBytes on the wire. For each shape, the real plugin must accept the largest table
// encodeOverrides lets the host build (found to 1%), and refuse one with values 10% bigger: the host's limit is the plugin's, give or take.
func TestTheHostNeverBuildsATableThePluginRefusesForSize(t *testing.T) {
	client, s := pluginClient(t), openPatchStore(t)
	for _, connections := range []int{1, settings.MaxOverrideConnections} {
		table := func(valueBytes int) settings.Overrides {
			table := make(settings.Overrides, connections)
			for i := range connections {
				table[strings.Repeat("c", settings.MaxConnectionIDBytes-4)+fmt.Sprintf("%04d", i)] = map[string]any{
					"image": strings.Repeat("x", valueBytes), "count": json.Number("9007199254740993"),
				}
			}
			return table
		}
		unit := settings.MaxOverridesBytes / connections / 100
		largest := (sort.Search(120, func(step int) bool { _, err := encodeOverrides(table(step * unit)); return err != nil }) - 1) * unit

		var echo settings.Overrides
		_, err := client.CommitOverrides(t.Context(), table(largest), func(prepared settings.Overrides) error { echo = prepared; return nil })
		require.NoError(t, err, "the plugin accepts the largest table the host builds")
		stored, err := s.ReplaceOverrides("flux", echo)
		require.NoError(t, err)
		assert.Equal(t, table(largest), stored, "the plugin's echo is stored as it is: 2^53+1 included")

		persisted := false
		_, err = client.CommitOverrides(t.Context(), table(largest+largest/10), func(settings.Overrides) error { persisted = true; return nil })
		require.Error(t, err, "the plugin refuses a table a little over the host's limit")
		assert.False(t, persisted)
	}
}
