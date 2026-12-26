package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk/sdktest"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

const installedNativeChildEnv = "OMNIVIEW_INSTALLED_NATIVE_TEST_CHILD"

type installedNativeReceipt struct {
	PID     int    `json:"pid"`
	Version uint32 `json:"version"`
}

// The installed executable launches this test binary, like the existing activity
// broker fixture. Compatible mode uses the real SDK controller and transport.
// Wire3 mode freezes only the previous resource wire gate, not old payloads
// or a shipping plugin binary. Public archive acceptance remains a separate gate.
func TestInstalledNativeUpgradeChildProcess(t *testing.T) {
	mode := os.Getenv(installedNativeChildEnv)
	if mode == "" {
		return
	}
	id := os.Getenv("OMNIVIEW_PLUGIN_ID")
	nativePath := filepath.Join(os.Getenv("OMNIVIEW_INSTALLED_NATIVE_TEST_DATA"), id+".json")
	provider, err := resource.NewController(resource.Config[struct{}]{
		Catalog: func(ctx context.Context, _ resource.CatalogRequest) (resource.Catalog, error) {
			if err := ctx.Err(); err != nil {
				return resource.Catalog{}, err
			}
			data, err := os.ReadFile(nativePath)
			if err != nil {
				return resource.Catalog{}, err
			}
			var catalog resource.Catalog
			err = json.Unmarshal(data, &catalog)
			return catalog, err
		},
	})
	require.NoError(t, err)
	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: sdk.HandshakeConfig(id),
		Plugins: goplugin.PluginSet{
			"resource": &resourceplugin.GRPCPlugin{Impl: provider},
			"lifecycle": &lc.Plugin{Impl: &lc.Server{
				PluginID: id, SDKProtocolVersion: 1, Capabilities: []string{"resource"},
			}},
		},
		GRPCServer: func(options []grpc.ServerOption) *grpc.Server {
			options = append(options, resourceplugin.ServerOptions()...)
			options = append(options, grpc.UnaryInterceptor(func(ctx context.Context, request any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				if request, ok := request.(*resourcepb.Request); ok && mode == "wire3" && request.GetVersion() != 3 {
					receipt, err := json.Marshal(installedNativeReceipt{PID: os.Getpid(), Version: request.GetVersion()})
					if err != nil {
						return nil, err
					}
					path := filepath.Join(os.Getenv("OMNIVIEW_INSTALLED_NATIVE_TEST_RECEIPTS"), id+"."+mode+".json")
					if err := os.WriteFile(path, receipt, 0600); err != nil {
						return nil, err
					}
					return nil, resourceplugin.ResourceRPCError(resource.NewError("UNSUPPORTED", "unsupported resource wire version"))
				}
				return handler(ctx, request)
			}))
			return grpc.NewServer(options...)
		},
	})
	_ = provider.Close()
	os.Exit(0)
}

// installedNativeBehaviour is what the installed executable does: run this test
// binary as the plugin, in the given mode.
func installedNativeBehaviour(mode string) *pluginFixtureBehaviour {
	behaviour := pluginFixtureRunsTestBinary("OMNIVIEW_INSTALLED_NATIVE_TEST_BINARY", "TestInstalledNativeUpgradeChildProcess")
	behaviour.Env = map[string]*string{installedNativeChildEnv: &mode}
	return behaviour
}

func installedNativeMetadata(id, version string) string {
	return fmt.Sprintf("id: %s\nversion: %s\ncapabilities: [resource]\n", id, version)
}

func newInstalledNativeManager(t *testing.T) (*pluginManager, hostresource.Controller) {
	t.Helper()
	// One state service for the manager and the controller, as in the application: it lets go of the store roots the controller
	// holds while the manager moves a plugin's directory, which Windows refuses to do with anything open beneath it.
	pm, service := newTestManagerWithState(t)
	pm.ctx = context.Background()
	controller := hostresource.NewController(pm.logger, nil, service.PluginStore, invocation.NewBoundary(nil))
	controller.Run(context.Background())
	pm.connfullControllers[capability.Resource] = controller
	t.Cleanup(pm.Shutdown)

	binary, err := os.Executable()
	require.NoError(t, err)
	t.Setenv("OMNIVIEW_INSTALLED_NATIVE_TEST_BINARY", binary)
	t.Setenv("OMNIVIEW_INSTALLED_NATIVE_TEST_DATA", t.TempDir())
	t.Setenv("OMNIVIEW_INSTALLED_NATIVE_TEST_RECEIPTS", t.TempDir())
	t.Setenv(devcontract.WorkspaceEnvironment, "")
	t.Setenv("OMNIVIEW_WORKSPACE_ID", "")
	t.Setenv("OMNIVIEW_INSTANCE_ID", "")
	t.Setenv("OMNIVIEW_GENERATION", "")
	home := sdktest.Home(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	shortSocketRoot(t, "ov-upgrade-")
	pm.telemetryConfigFn = func(string) (TelemetryEnvConfig, error) { return TelemetryEnvConfig{}, nil }
	return pm, controller
}

func writeInstalledNativeCatalog(t *testing.T, id, resourceType string) {
	t.Helper()
	catalog := resource.Catalog{
		Provider: id, Revision: "native-r1", Coverage: resource.Coverage{Kind: "complete", Paths: []string{}},
		Types: []resource.ResourceType{{
			Type: resourceType, DisplayName: "Native fixture object",
			IdentityDimensions: []resource.Dimension{}, QueryDimensions: []resource.Dimension{},
			Representations:       []resource.Representation{{ID: "native", Revision: "r1"}},
			DefaultRepresentation: "native", Capabilities: []resource.Capability{},
		}},
	}
	data, err := json.Marshal(catalog)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("OMNIVIEW_INSTALLED_NATIVE_TEST_DATA"), id+".json"), data, 0600))
}

func installNativeProcessFixture(t *testing.T, pm *pluginManager, id, version, mode string) {
	t.Helper()
	installPluginFixture(t, pm, id, []string{"resource"}, true)
	require.NoError(t, pm.pluginsRoot.WriteFile(id+"/plugin.yaml", []byte(installedNativeMetadata(id, version)), 0644))
	writePluginFixture(t, filepath.Join(pm.pluginsRoot.ResolvePath(id), "bin"), installedNativeBehaviour(mode))
	writeInstalledNativeCatalog(t, id, "native/object")
}

func installedNativeArchive(t *testing.T, id, version, mode string) string {
	t.Helper()
	return writeTestTarball(t, append([]tarEntry{
		{name: "plugin.yaml", mode: 0644, body: installedNativeMetadata(id, version)},
	}, pluginFixtureArchiveEntries(t, installedNativeBehaviour(mode))...))
}

func assertInstalledNativeServing(t *testing.T, pm *pluginManager, controller hostresource.Controller, id, resourceType string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(invocation.HostContext(context.Background()), 5*time.Second)
	defer cancel()
	catalog, err := controller.Catalog(ctx, id, resource.CatalogRequest{Route: resource.AccessRoute{Connection: "fixture"}})
	require.NoError(t, err)
	require.Equal(t, id, catalog.Provider)
	require.Len(t, catalog.Types, 1)
	require.Equal(t, resourceType, catalog.Types[0].Type, "the host must receive the child's native file catalog")
	require.Equal(t, 1, pm.records[id].Backend.NegotiatedVersion(), "the resource wire bump does not change the process protocol")
	backend, ok := pm.records[id].Backend.(*plugintypes.ExternalBackend)
	require.True(t, ok, "installed acceptance must cross the real process boundary")
	pid := backend.ReattachConfig().Pid
	require.Positive(t, pid)
	require.NotEqual(t, os.Getpid(), pid)
	return pid
}

func assertInstalledWire3Receipt(t *testing.T, id string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("OMNIVIEW_INSTALLED_NATIVE_TEST_RECEIPTS"), id+".wire3.json"))
	require.NoError(t, err, "rejection must reach the native wire-version gate")
	var receipt installedNativeReceipt
	require.NoError(t, json.Unmarshal(data, &receipt))
	require.Equal(t, contract.ResourceWire, receipt.Version)
	require.Positive(t, receipt.PID)
	require.NotEqual(t, os.Getpid(), receipt.PID)
}

func TestInstalledNativeWire3RejectsAndRecovers(t *testing.T) {
	pm, controller := newInstalledNativeManager(t)
	const id = "installed-native"
	const other = "unrelated-native"
	installNativeProcessFixture(t, pm, other, "1.0.0", "current")
	_, err := pm.LoadPlugin(other, nil)
	require.NoError(t, err)
	otherPID := assertInstalledNativeServing(t, pm, controller, other, "native/object")
	installNativeProcessFixture(t, pm, id, "1.0.0", "wire3")

	_, loadErr := pm.LoadPlugin(id, nil)
	require.Error(t, loadErr)
	assertInstalledWire3Receipt(t, id)
	var public apperror.AppError
	require.NoError(t, json.Unmarshal([]byte(loadErr.Error()), &public), "load failure must remain a frontend-safe problem")
	assert.Equal(t, id, public.Instance)
	assert.Equal(t, http.StatusUnprocessableEntity, public.Status)
	assert.Equal(t, plugintypes.IncompatibleSentence, public.Detail)
	facts, refused := plugintypes.IncompatibilityOf(loadErr)
	require.True(t, refused, "a refused wire is a plugin that needs an update")
	assert.True(t, facts.Wire)
	failed, err := pm.GetPlugin(id)
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseFailed), failed.Phase)
	assert.Equal(t, plugintypes.IncompatibleSentence, failed.LastError)
	require.NotNil(t, failed.Incompatible)
	assert.True(t, failed.Incompatible.Wire)
	require.Nil(t, pm.records[id].Backend, "rejected native process must not remain an owned runtime")
	present, err := controller.HasPlugin(invocation.HostContext(context.Background()), id)
	require.NoError(t, err)
	assert.False(t, present, "failed feature negotiation must not expose a resource provider")
	assert.Equal(t, otherPID, assertInstalledNativeServing(t, pm, controller, other, "native/object"))
	require.NoError(t, pm.writePluginStateJSON())

	archive := installedNativeArchive(t, id, "2.0.0", "current")
	_, err = pm.InstallPluginFromPath(archive)
	require.NoError(t, err, "a compatible real subprocess must replace the failed installed generation")
	writeInstalledNativeCatalog(t, id, "recovered/object")
	assertInstalledNativeServing(t, pm, controller, id, "recovered/object")
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.Equal(t, "2.0.0", info.Metadata.Version)
	assert.Empty(t, info.LastError)
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	var recovered *plugintypes.PluginStateRecord
	for i := range states {
		if states[i].ID == id {
			recovered = &states[i]
		}
	}
	require.NotNil(t, recovered)
	assert.Equal(t, "2.0.0", recovered.Metadata.Version)
	assert.Equal(t, lifecycle.PhaseRunning, recovered.Phase)
	assert.Empty(t, recovered.LastError)
	assert.Equal(t, otherPID, assertInstalledNativeServing(t, pm, controller, other, "native/object"))
	assert.FileExists(t, archive, "a successful local install must not consume its caller's archive")
}

func TestInstalledNativeWire3ReplacementRollsBack(t *testing.T) {
	pm, controller := newInstalledNativeManager(t)
	const id = "installed-native"
	installNativeProcessFixture(t, pm, id, "2.0.0", "current")
	require.NoError(t, pm.pluginsRoot.MkdirAll(id+"/store", 0700))
	require.NoError(t, pm.pluginsRoot.WriteFile(id+"/store/survivor", []byte("original user data"), 0600))
	_, err := pm.LoadPlugin(id, nil)
	require.NoError(t, err)
	assertInstalledNativeServing(t, pm, controller, id, "native/object")
	require.NoError(t, pm.writePluginStateJSON())
	beforeState, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	beforeIdentity, err := pm.pluginsRoot.DirectoryIdentity(id)
	require.NoError(t, err)
	archive := installedNativeArchive(t, id, "3.0.0", "wire3")
	beforeArchive, err := os.ReadFile(archive)
	require.NoError(t, err)
	emitter := &testRecordingEmitter{}
	pm.emitter = emitter

	_, err = pm.InstallPluginFromPath(archive)
	require.Error(t, err)
	assertInstalledWire3Receipt(t, id)
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.Equal(t, "2.0.0", info.Metadata.Version)
	assertInstalledNativeServing(t, pm, controller, id, "native/object")
	afterIdentity, err := pm.pluginsRoot.DirectoryIdentity(id)
	require.NoError(t, err)
	assert.Equal(t, beforeIdentity, afterIdentity, "restore the original installation, not a reconstruction")
	afterState, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	assert.Equal(t, beforeState, afterState)
	data, err := pm.pluginsRoot.ReadFile(id + "/store/survivor")
	require.NoError(t, err)
	assert.Equal(t, "original user data", string(data))
	afterArchive, err := os.ReadFile(archive)
	require.NoError(t, err)
	assert.Equal(t, beforeArchive, afterArchive)
	for _, event := range emitter.getEvents() {
		assert.NotEqual(t, EventInventoryChanged, event.event)
		assert.NotEqual(t, EventInstallFinished, event.event)
	}
}

// Windows refuses to move a directory with a file open beneath it, as another program may hold one of a plugin for a moment.
// An update that meets that changes nothing: the installed version goes on serving, and the same update succeeds afterwards.
func TestInstalledNativeUpdateRefusedByAnOpenFileKeepsTheInstalledVersion(t *testing.T) {
	if runtime.GOOS != goosWindows {
		t.Skip("only Windows refuses to move a directory with a file open beneath it")
	}
	pm, controller := newInstalledNativeManager(t)
	const id = "installed-native"
	installNativeProcessFixture(t, pm, id, "2.0.0", "current")
	require.NoError(t, pm.pluginsRoot.WriteFile(id+"/held", nil, 0600))
	_, err := pm.LoadPlugin(id, nil)
	require.NoError(t, err)
	assertInstalledNativeServing(t, pm, controller, id, "native/object")
	require.NoError(t, pm.writePluginStateJSON())
	held, err := os.Open(filepath.Join(pm.pluginsRoot.ResolvePath(""), id, "held"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Close() })
	archive := installedNativeArchive(t, id, "3.0.0", "current")

	_, err = pm.InstallPluginFromPath(archive)
	require.Error(t, err)
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.Equal(t, "2.0.0", info.Metadata.Version)
	assertInstalledNativeServing(t, pm, controller, id, "native/object")

	require.NoError(t, held.Close())
	_, err = pm.InstallPluginFromPath(archive)
	require.NoError(t, err)
	info, err = pm.GetPlugin(id)
	require.NoError(t, err)
	assert.Equal(t, "3.0.0", info.Metadata.Version)
	assertInstalledNativeServing(t, pm, controller, id, "native/object")
}
