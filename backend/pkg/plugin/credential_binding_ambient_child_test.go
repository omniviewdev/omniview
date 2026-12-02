package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The plugin of the tests of what a start does when the host cannot find out what its connection is bound to: a consumer of one
// slot, "api", as credentialModeSources is, whose client falls back to what it finds for itself (the credentials of the machine, a
// token file) when the slot has no source. That is a plugin that goes on, and a connection that is connected, whatever the host
// attached or did not: the only protection of the user's choice, for such a plugin, is that the host never starts it with the
// empty set because it could not read the set. The client says what it ran on when the host checks it: "ambient", or "ok", the
// revision and a digest of the material of the source.

// credentialAmbientEnv is what makes the child of this file the plugin; it does nothing when it is not set.
const credentialAmbientEnv = "OMNIVIEW_CREDENTIAL_TEST_AMBIENT"

type credentialAmbientClient struct{ source credential.Source }

// TestCredentialBindingAmbientChildProcess is the plugin of this file. It does nothing unless the parent test started it.
func TestCredentialBindingAmbientChildProcess(t *testing.T) {
	if os.Getenv(credentialAmbientEnv) == "" {
		return
	}
	id := os.Getenv("OMNIVIEW_PLUGIN_ID")
	if file := os.Getenv(credentialChildPIDEnv); file != "" {
		handle, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = fmt.Fprintf(handle, "%d\n", os.Getpid())
		require.NoError(t, err)
		require.NoError(t, handle.Close())
	}
	serveCredentialAmbient(t, id)
	os.Exit(0)
}

func serveCredentialAmbient(t *testing.T, id string) {
	t.Helper()
	token := id + ".token/v1"
	plugin := sdk.NewPlugin(sdk.PluginOpts{ID: id})
	require.NoError(t, credential.RegisterPlugin(plugin, credential.PluginOpts{
		Types: []credential.Type{{
			ID: token, Fields: []credential.Field{{Name: "token", Secret: true, Required: true}},
			Validate: func(context.Context, credential.Material) error { return nil },
		}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{token}}},
	}))
	controller, err := resourcev2.NewController(resourcev2.Config[credentialAmbientClient]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return resourcev2.Catalog{
				Provider: id, Revision: "r1", Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: []resourcev2.ResourceType{},
			}, nil
		},
		Lifecycle: &resourcev2.Lifecycle[credentialAmbientClient]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				var connections []types.Connection
				for _, id := range credentialConsumerConnections() {
					connections = append(connections, types.Connection{ID: id})
				}
				return connections, nil
			},
			CreateClient: func(ctx context.Context, connection types.Connection) (*credentialAmbientClient, error) {
				source, err := credential.SourceFor(ctx, "api")
				ran := "ok"
				if err != nil {
					source, ran = nil, "ambient"
				}
				if file := os.Getenv(credentialChildCreatedEnv); file != "" {
					if handle, openErr := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); openErr == nil {
						_, _ = fmt.Fprintf(handle, "%s=%s\n", connection.ID, ran)
						_ = handle.Close()
					}
				}
				return &credentialAmbientClient{source: source}, nil
			},
			CheckConnection: func(ctx context.Context, connection types.Connection, client *credentialAmbientClient) (types.ConnectionStatus, error) {
				details := "ambient"
				if client.source != nil {
					got, err := client.source.Get(ctx)
					if err != nil {
						details = credentialConsumerClass(err)
					} else {
						details = fmt.Sprintf("ok:%d:%s", got.Revision, credentialDigest(got.Material["token"]))
					}
				}
				return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected, Details: details}, nil
			},
			DestroyClient: func(context.Context, *credentialAmbientClient) error { return nil },
		},
	})
	require.NoError(t, err)
	sdk.RegisterResourcePlugin(plugin, resourcev2.Provider(controller))
	_, err = controller.LoadConnections(context.Background())
	require.NoError(t, err)
	plugin.Serve()
}

// installCredentialAmbientPlugin installs the plugin credentialPluginID as a process of the child of this file, whose manifest
// declares the credential and the resource capabilities, and returns the file the process writes its id to. A process that is left
// over is ended with the test.
func installCredentialAmbientPlugin(t *testing.T, pm *pluginManager) string {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	shortSocketRoot(t, "cr-")
	pids := filepath.Join(t.TempDir(), "pids")
	t.Setenv(credentialChildBinary, binary)
	t.Setenv(credentialAmbientEnv, "1")
	t.Setenv(credentialChildPIDEnv, pids)
	installPluginFixture(t, pm, credentialPluginID, []string{credential.PluginID, "resource"}, true)
	writePluginFixture(t, filepath.Join(pm.pluginsRoot.ResolvePath(credentialPluginID), "bin"),
		pluginFixtureRunsTestBinary(credentialChildBinary, "TestCredentialBindingAmbientChildProcess"))
	t.Cleanup(func() {
		for _, pid := range pidsIn(t, pids) {
			killProcess(pid)
		}
	})
	return pids
}
