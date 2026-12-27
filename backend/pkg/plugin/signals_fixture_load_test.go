package plugin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/testexec"
	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

const (
	signalsFixtureID         = "fixture-h-signals"
	signalsFixtureConnection = "station-1f0c3a9b72"
)

// countedLines is a sink that says when a session has sent the lines that are waited for.
type countedLines struct {
	mu     sync.Mutex
	rows   int
	wanted int
	got    chan struct{}
}

func (*countedLines) Next() signals.Stream {
	return signals.Stream{Seq: 1, FirstSubject: 1, FirstSource: 1}
}

func (s *countedLines) Send(_ context.Context, frame signals.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.rows
	s.rows += frame.Rows
	if before < s.wanted && s.rows >= s.wanted {
		close(s.got)
	}
	return nil
}

func (*countedLines) Report(context.Context, signals.SessionEvent) error { return nil }

// The signals fixture's process is admitted and started as a workspace's host starts a plugin's: the record that a verified build leaves, the private snapshot of it that is run, and the signals hub asking it for its
// catalog. The process runs from that snapshot, so what it reads of its installation is read through the SDK's plugin root.
func TestTheSignalsFixtureIsAdmittedStartedAndDescribedThroughTheHub(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a plugin process")
	}
	repository, err := filepath.Abs("../../..")
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), plugintypes.BinaryName())
	goEnvironment := append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-o", binary, "./ui-next/plugins/fixture/signals-process")
	build.Dir, build.Env = repository, goEnvironment
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	identity, err := devsdk.NewVerifier(devsdk.ReleasePolicy())(t.Context(), devsdk.Request{
		Selection: devsdk.PublishedSelection(),
		Consumer:  devsdk.Consumer{Name: "fixture", Directory: repository},
		Run: func(ctx context.Context, directory string, extra []string, args ...string) ([]byte, error) {
			command := exec.CommandContext(ctx, "go", args...)
			command.Dir, command.Env = directory, append(append([]string(nil), goEnvironment...), extra...)
			return command.Output()
		},
	})
	require.NoError(t, err)

	// A workspace of its own, in a home of its own.
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	manifest := filepath.Join(t.TempDir(), "workspace.json")
	encoded, err := json.Marshal(devcontract.WorkspaceManifest{
		SchemaVersion: 1, WorkspaceID: "11111111-1111-4111-8111-111111111111", Slug: "fixture", DisplayName: "Fixture",
		Profile: devcontract.Profile{Kind: "development"}, Ports: devcontract.PortPolicy{Policy: "sticky"},
		Repositories: []devcontract.Repository{{ID: "omniview", Directory: "omniview", BaseRef: "main", BaseCommit: strings.Repeat("a", 40), Branch: "feature/fixture"}},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(manifest, encoded, 0o600))
	workspace, err := devcontract.ResolveWorkspace(devcontract.ResolveOptions{Explicit: manifest, Home: home})
	require.NoError(t, err)

	require.NoError(t, devcontract.EnsureDefaultProfileOwnership(home, workspace.Manifest.WorkspaceID))
	shortSocketRoot(t, "sg-")
	pm := newTestManager(t)
	state, err := appstate.New(appstate.WithRoot(workspace.StateRoot), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, state.Close()) })
	pm.stateRoot, pm.pluginsRoot, pm.pidTracker = state.RootDir(), state.Plugins(), NewPIDTracker(state.RootDir())
	providers := signalsprovider.NewController(testLogger(t))
	pm.connlessControllers[capability.Signals] = providers

	directory := pm.pluginsRoot.ResolvePath(signalsFixtureID)
	require.NoError(t, os.MkdirAll(filepath.Join(directory, "bin"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "plugin.yaml"),
		[]byte("id: "+signalsFixtureID+"\nname: Seam Signals\nversion: 1.0.0\ncapabilities:\n  - resource\n  - signals\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "line-rate"), []byte("1\n"), 0o600))
	program, err := os.ReadFile(binary)
	require.NoError(t, err)
	installed := filepath.Join(directory, "bin", plugintypes.BinaryName())
	require.NoError(t, testexec.WriteFile(installed, program, 0o700))
	t.Setenv(devcontract.WorkspaceEnvironment, manifest)

	// Without the record of a verified build the workspace's host refuses the process.
	_, err = pm.LoadPlugin(signalsFixtureID, nil)
	require.Error(t, err)
	require.NoError(t, instance.RecordBuiltArtifact(workspace, signalsFixtureID, installed, identity))
	_, err = pm.LoadPlugin(signalsFixtureID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pm.UnloadPlugin(signalsFixtureID)) })

	key := access.Key{Plugin: signalsFixtureID, Connection: signalsFixtureConnection}
	hub, err := hubsignals.New(hubsignals.Config{Providers: providers, Policy: hubtest.Policy([]access.Key{key})})
	require.NoError(t, err)
	t.Cleanup(hub.Close)
	station := hubtest.Subject(signalsFixtureID, signalsFixtureConnection, "fixture::v1::Station", "alpha")
	catalog, err := hub.Catalog(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), hubsignals.CatalogRequest{Subject: station})
	require.NoError(t, err)
	require.Empty(t, catalog.Failures)
	require.Len(t, catalog.Descriptors, 4)

	// The line rate is the installed plugin's as it stands when a source is opened: at one a second, as it was when the process started, these lines would take half an hour.
	require.NoError(t, os.WriteFile(filepath.Join(directory, "line-rate"), []byte("100000\n"), 0o600))
	provider, found := providers.Provider(signalsFixtureID)
	require.True(t, found)
	streamer, ok := provider.(signals.Streamer)
	require.True(t, ok)
	lines := &countedLines{wanted: 2000, got: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	session, err := streamer.Open(ctx, signals.OpenRequest{
		Connection: signalsFixtureConnection, Origin: station, Signals: []string{"fixture.logs"},
		Selection: signals.DefaultSelection(), Follow: true,
	}, lines)
	require.NoError(t, err)
	select {
	case <-lines.got:
	case <-ctx.Done():
		t.Fatal("the lines of the installed rate did not come")
	}
	require.NoError(t, session.Close(ctx))
}
