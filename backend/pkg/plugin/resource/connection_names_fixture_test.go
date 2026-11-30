package resource

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The process behind the seam's connections fixture (ui-next/plugins/fixture/connections-process) is a real plugin: this test builds it,
// installs it as the host does (<state>/plugins/<id>/bin/plugin beside its plugin.yaml) and runs the host's own start of a plugin over
// it, so that a name is given to a connection of a plugin that is another process, as the seam's step does through a window.
const (
	fixtureID    = "fixture-f-conn"
	fixtureNorth = "north-57a082bd74"
	fixtureSouth = "south-0c3d9e1f42"
)

func installConnectionsFixture(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	require.True(t, ok)
	directory := filepath.Join(t.TempDir(), "plugins", fixtureID)
	binary := filepath.Join(directory, "bin", "plugin")
	require.NoError(t, os.MkdirAll(filepath.Dir(binary), 0o700))
	build := exec.Command("go", "build", "-o", binary, "./ui-next/plugins/fixture/connections-process")
	build.Dir = filepath.Clean(filepath.Join(filepath.Dir(source), "../../../.."))
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	output, err := build.CombinedOutput()
	require.NoError(t, err, "build the connections fixture: %s", output)
	manifest := "id: " + fixtureID + "\nversion: 0.0.1\nname: Seam Connections\ndescription: Fixture plugin of the new UI seam\nlicense: Apache-2.0\n" +
		"author:\n  name: Omniview\ncapabilities:\n  - resource\n  - settings\n  - ui\n"
	require.NoError(t, os.WriteFile(filepath.Join(directory, "plugin.yaml"), []byte(manifest), 0o600))
	return directory
}

// startConnectionsFixture is a host controller on state, over a new process of the fixture.
func startConnectionsFixture(t *testing.T, state *appstate.Service, directory string) *controller {
	t.Helper()
	handshake := (&config.PluginMeta{ID: fixtureID}).GenerateHandshakeConfig()
	sockets, err := os.MkdirTemp("/tmp", "names-fixture-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	command := exec.Command(filepath.Join(directory, "bin", "plugin"))
	command.Env = []string{
		"HOME=" + sockets, "TMPDIR=" + sockets, "OMNIVIEW_STATE_DIR=" + filepath.Dir(filepath.Dir(directory)),
		"OMNIVIEW_TELEMETRY_ENABLED=false", "OMNIVIEW_TELEMETRY_PROFILING=false",
		handshake.MagicCookieKey + "=" + handshake.MagicCookieValue, "PLUGIN_PROTOCOL_VERSIONS=1",
	}
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: handshake, SkipHostEnv: true, Cmd: command, StartTimeout: 30 * time.Second,
		VersionedPlugins: map[int]goplugin.PluginSet{1: {"resource": &resourceplugin.GRPCPlugin{}}},
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
	})
	t.Cleanup(client.Kill)
	rpc, err := client.Client()
	require.NoError(t, err)
	capability, err := rpc.Dispense("resource")
	require.NoError(t, err)
	provider, ok := capability.(resourcev2.Provider)
	require.True(t, ok)

	ctrl, _ := newLastKnownController(t, state)
	ctrl.OnPluginInit(fixtureID, defaultMeta())
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect(fixtureID, defaultMeta(), backend))
	t.Cleanup(func() { _ = ctrl.OnPluginStop(fixtureID, defaultMeta()) })
	return ctrl
}

// The exit test of the host's display names: a name is given to a connection of the fixture's process, the fixture's own source then
// says other things of the connection (its description, then where it is), the list says what the source says under the name, and the
// name is still there when the host starts again.
func TestARenamedConnectionOfTheFixtureProcessKeepsItsNameWhileItsSourceChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: builds the connections fixture's plugin process and starts it twice")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's process is started over a unix socket, as the seam starts it")
	}
	directory := installConnectionsFixture(t)
	state := appstate.NewTestService(t)
	ctx := testInvocationContext()
	first := startConnectionsFixture(t, state, directory)
	wrapper := &ServiceWrapper{Ctrl: first}
	listed := func(wrapper *ServiceWrapper) map[string]types.Connection {
		connections, err := wrapper.ListConnections(ctx, fixtureID)
		require.NoError(t, err)
		byID := make(map[string]types.Connection, len(connections))
		for _, connection := range connections {
			byID[connection.ID] = connection
		}
		return byID
	}
	require.Equal(t, "north", listed(wrapper)[fixtureNorth].Name)
	status, err := wrapper.StartConnection(ctx, fixtureID, fixtureNorth)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)

	require.NoError(t, wrapper.RenameConnection(ctx, fixtureID, fixtureNorth, "North prod"))
	shown := listed(wrapper)
	require.Equal(t, "North prod", shown[fixtureNorth].Name)
	require.Equal(t, "south", shown[fixtureSouth].Name)
	require.Equal(t, "Fixture · region one", shown[fixtureNorth].Description)

	// The source says something else of the connection, in the file the fixture reads on every load: what it is described as first,
	// which no client depends on, and then where it is.
	source := func(description string, data map[string]any) {
		north := types.Connection{ID: fixtureNorth, Name: "north", Description: description, Data: data}
		south := types.Connection{ID: fixtureSouth, Name: "south", Description: "Fixture · region two"}
		encoded, marshalErr := json.Marshal([]types.Connection{north, south})
		require.NoError(t, marshalErr)
		require.NoError(t, os.WriteFile(filepath.Join(directory, "connections"), encoded, 0o600))
		_, loadErr := wrapper.LoadConnections(ctx, fixtureID)
		require.NoError(t, loadErr)
	}
	source("Fixture · moved", nil)
	shown = listed(wrapper)
	require.Equal(t, "North prod", shown[fixtureNorth].Name)
	require.Equal(t, "Fixture · moved", shown[fixtureNorth].Description)
	states, err := wrapper.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	north := slices.IndexFunc(states[fixtureID], func(state ConnectionState) bool { return state.Connection.ID == fixtureNorth })
	require.GreaterOrEqual(t, north, 0, "the renamed connection is still among the plugin's states")
	require.Equal(t, types.ConnectionStatusConnected, states[fixtureID][north].Readiness, "a name and a description are no change of the connection's client")
	source("Fixture · moved", map[string]any{"server": "https://moved.example.com"})
	shown = listed(wrapper)
	require.Equal(t, "North prod", shown[fixtureNorth].Name)
	require.Equal(t, "https://moved.example.com", shown[fixtureNorth].Data["server"])

	// What a window reads says the name, and the plugin's own context is given the source's.
	bound, err := wrapper.GetConnection(ctx, fixtureID, fixtureNorth)
	require.NoError(t, err)
	require.Equal(t, "North prod", bound.Name)
	sources, err := first.GetConnection(ctx, fixtureID, fixtureNorth)
	require.NoError(t, err)
	require.Equal(t, "north", sources.Name)

	// The host starts again, on a new process of the plugin and the same state.
	require.NoError(t, first.ServiceShutdown())
	restarted := listed(&ServiceWrapper{Ctrl: startConnectionsFixture(t, state, directory)})
	require.Equal(t, "North prod", restarted[fixtureNorth].Name)
	require.Equal(t, "https://moved.example.com", restarted[fixtureNorth].Data["server"])
	require.Equal(t, "south", restarted[fixtureSouth].Name)
}
