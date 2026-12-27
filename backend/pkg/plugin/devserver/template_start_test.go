package devserver

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devsdk"
	logging "github.com/omniviewdev/plugin-sdk/log"
	ovplugin "github.com/omniviewdev/plugin-sdk/pkg/pack/cli"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
)

// What `ov plugin new --kind resource` writes is what an author starts from: the SDK that the host pins makes it, the app's own build of a linked folder builds it,
// and the host's side of the protocol starts it and reads its list. A new SDK whose template this host cannot run fails here, before an author meets it.
func TestTheSDKsResourceTemplateStartsAndListsItsType(t *testing.T) {
	if os.Getenv("SDK_SOURCE") != "" {
		t.Skip("SDK_SOURCE: the template would be the checkout's and its build the pinned release's")
	}
	// A shell inside a managed workspace would take the build another way.
	t.Setenv("OMNIVIEW_WORKSPACE_ID", "")
	// The build is in it, and on a cold cache (a -race run cannot reuse its packages) that takes minutes. Below the ten minutes of the package, so that a stuck build fails this test alone.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	folder := filepath.Join(t.TempDir(), "notes")
	command := ovplugin.NewCommand()
	var said bytes.Buffer
	command.SetOut(&said)
	command.SetErr(&said)
	command.SetArgs([]string{"new", "notes", "--kind", "resource", "--no-install", "--dir", folder})
	require.NoError(t, command.ExecuteContext(ctx), said.String())
	requireHostVersions(t, folder)

	// The build of a linked folder, from the module cache alone.
	root := appstate.NewTestService(t).Plugins()
	watcher := newGoWatcherProcess(ctx, logging.NewNop(), "notes", folder,
		BuildOpts{Environment: append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")},
		nil, root, func(LogEntry) {}, func(DevProcessStatus) {}, func(time.Duration, string) {}, func(string, []Problem) {})
	t.Cleanup(watcher.cancel)
	require.NoError(t, watcher.runGoBuild())

	// go-plugin's socket must have a short path, and the plugin gets nothing of the person's environment.
	home, err := os.MkdirTemp("", "ov-tpl-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(home)) })
	// What the app has installed of a plugin before it starts one: its manifest, in the plugin's folder of the app's state, which the plugin's SDK reads as it starts.
	installed := filepath.Join(home, ".omniview", "plugins", "notes")
	require.NoError(t, os.MkdirAll(installed, 0o700))
	manifest, err := os.ReadFile(filepath.Join(folder, "plugin.yaml"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(installed, "plugin.yaml"), manifest, 0o600))
	process := exec.CommandContext(ctx, root.ResolvePath(watcher.buildRelativePath))
	process.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + home, "TMP=" + home, "TEMP=" + home}
	var stderr bytes.Buffer
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  sdk.HandshakeConfig("notes"),
		VersionedPlugins: map[int]goplugin.PluginSet{1: {"resource": &resourceplugin.GRPCPlugin{}}},
		GRPCDialOptions:  sdk.GRPCDialOptions(), Cmd: process, SkipHostEnv: true, AutoMTLS: true, Stderr: &stderr,
		StartTimeout: 20 * time.Second, AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC}, Logger: hclog.NewNullLogger(),
	})
	t.Cleanup(client.Kill)
	rpc, err := client.Client()
	require.NoError(t, err, "the plugin said: %s", &stderr)
	dispensed, err := rpc.Dispense("resource")
	require.NoError(t, err)
	resources, ok := dispensed.(*resourceplugin.Client)
	require.True(t, ok, "%T", dispensed)

	connections, err := resources.LoadConnections(ctx)
	require.NoError(t, err)
	require.Len(t, connections, 1)
	route := resourcev2.AccessRoute{Connection: connections[0].ID}
	_, err = resources.StartConnection(ctx, route.Connection)
	require.NoError(t, err)
	catalog, err := resources.Catalog(ctx, resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.Len(t, catalog.Types, 1)
	// The names that the template's page and sidebar are written against.
	require.Equal(t, "notes", catalog.Provider)
	require.Equal(t, "note", catalog.Types[0].Type)
	// A read names the catalog that the host accepted.
	page, err := resources.Enumerate(resourcev2.WithCatalogRevision(ctx, catalog.Revision), resourcev2.EnumerateRequest{PageSize: 100, Target: resourcev2.ReadTarget{
		Route: route, Provider: catalog.Provider, Authority: "authority", Type: catalog.Types[0].Type,
		Scope:          catalog.Types[0].Capabilities[0].Scope,
		Representation: catalog.Types[0].DefaultRepresentation,
	}})
	require.NoError(t, err)
	require.NotEmpty(t, page.Records)
}

// requireHostVersions makes the new folder's go.mod require what this host does: see withHostVersions.
func requireHostVersions(t *testing.T, folder string) {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repository := filepath.Join(filepath.Dir(here), "../../../..")
	host, err := os.ReadFile(filepath.Join(repository, "go.mod"))
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(folder, "go.mod"))
	require.NoError(t, err)
	require.Contains(t, string(data), devsdk.Module)
	data, err = withHostVersions(data, host)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "go.mod"), data, 0o600))
	sums, err := os.ReadFile(filepath.Join(repository, "go.sum"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "go.sum"), sums, 0o600))
}

// withHostVersions is the template's go.mod with what the host requires, the plugin-sdk among it. An author's `go mod tidy` asks a proxy; a test has the module cache of the host's own build, and with its versions what
// that build compiled is not compiled again. The template keeps its own replace lines, so that a fork that is missing or wrong fails the build; only the version of a fork that the host replaces with too is the host's,
// which may be ahead of the SDK's and is the one the cache holds.
func withHostVersions(template, host []byte) ([]byte, error) {
	required, err := modfile.Parse("go.mod", host, nil)
	if err != nil {
		return nil, err
	}
	module, err := modfile.Parse("go.mod", template, nil)
	if err != nil {
		return nil, err
	}
	for _, one := range required.Require {
		if err = module.AddRequire(one.Mod.Path, one.Mod.Version); err != nil {
			return nil, err
		}
	}
	for _, theirs := range slices.Clone(module.Replace) {
		for _, ours := range required.Replace {
			if ours.Old == theirs.Old && ours.New.Path == theirs.New.Path {
				if err = module.AddReplace(theirs.Old.Path, theirs.Old.Version, ours.New.Path, ours.New.Version); err != nil {
					return nil, err
				}
			}
		}
	}
	return module.Format()
}

func TestTheTemplateTakesTheHostsVersionOfAForkThatBothUse(t *testing.T) {
	data, err := withHostVersions([]byte(`module omniview.local/notes

go 1.27.0

require example.com/sdk v1.0.0

replace example.com/a => example.com/fork-a v1.0.0

replace example.com/b => example.com/fork-b v1.0.0

replace example.com/c => example.com/fork-c v1.0.0
`), []byte(`module example.com/host

go 1.27.0

require example.com/sdk v1.1.0

replace example.com/a => example.com/fork-a v1.2.0

replace example.com/b => example.com/another v1.2.0

replace example.com/d => example.com/fork-d v1.0.0
`))
	require.NoError(t, err)
	got, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	replaced := map[string]string{}
	for _, one := range got.Replace {
		replaced[one.Old.Path] = one.New.String()
	}
	require.Equal(t, map[string]string{
		"example.com/a": "example.com/fork-a@v1.2.0",
		// Another fork than the host's, or one the host has not: the template's own, which the build then judges.
		"example.com/b": "example.com/fork-b@v1.0.0",
		"example.com/c": "example.com/fork-c@v1.0.0",
	}, replaced)
	require.Equal(t, "v1.1.0", got.Require[0].Mod.Version)
}
