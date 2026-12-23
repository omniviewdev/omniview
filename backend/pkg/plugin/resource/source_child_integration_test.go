package resource

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Share only the executable. Each launch still gets its own process, state and sockets.
//
//nolint:gochecknoglobals // the fixture outlives individual tests and is removed by TestMain
var sdkChildBuild struct {
	once   sync.Once
	dir    string
	binary string
	err    error
	output []byte
}

func TestMain(m *testing.M) {
	code := m.Run()
	if sdkChildBuild.dir != "" {
		_ = os.RemoveAll(sdkChildBuild.dir)
	}
	os.Exit(code)
}

func compileSourceChild(t *testing.T) string {
	t.Helper()
	sdkChildBuild.once.Do(buildSourceChild)
	require.NoError(t, sdkChildBuild.err, "build SDK source fixture: %s", sdkChildBuild.output)
	return sdkChildBuild.binary
}

func buildSourceChild() {
	sdkRoot := os.Getenv("SDK_SOURCE")
	if sdkRoot == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, module := range info.Deps {
				if module.Path == "github.com/omniviewdev/plugin-sdk" && module.Replace != nil && filepath.IsAbs(module.Replace.Path) {
					sdkRoot = module.Replace.Path
					break
				}
			}
		}
	}
	if sdkRoot == "" {
		args := []string{"list", "-m", "-f", "{{if .Replace}}{{.Replace.Dir}}{{else}}{{.Dir}}{{end}}", "github.com/omniviewdev/plugin-sdk"}
		command := exec.Command("go", args...)
		command.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		sdkChildBuild.output, sdkChildBuild.err = command.CombinedOutput()
		if sdkChildBuild.err != nil {
			return
		}
		sdkRoot = strings.TrimSpace(string(sdkChildBuild.output))
	}
	sdkChildBuild.dir, sdkChildBuild.err = os.MkdirTemp("", "sdk-child-*")
	if sdkChildBuild.err != nil {
		return
	}
	binary := filepath.Join(sdkChildBuild.dir, "source-session-fixture")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	command := exec.Command("go", "test", "-c", "-ldflags=-s -w", "-o", binary, "./internal/resourceconformance")
	command.Dir = sdkRoot
	command.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	sdkChildBuild.output, sdkChildBuild.err = command.CombinedOutput()
	sdkChildBuild.binary = binary
}

// waitSourceView observes the emitted protocol rather than the coordinator's internals.
func waitSourceView(t *testing.T, emitter *recordingEmitter, topic string, predicate func(viewdata.Event) bool) viewdata.Event {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	seen := 0
	for {
		emitter.mu.Lock()
		for ; seen < len(emitter.events); seen++ {
			event := emitter.events[seen]
			if event.Key == topic && len(event.Data) == 1 {
				if view, ok := event.Data[0].(viewdata.Event); ok && predicate(view) {
					emitter.mu.Unlock()
					return view
				}
			}
		}
		changed := emitter.changed
		emitter.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			t.Fatalf("timed out waiting for source view event on %s", topic)
			return viewdata.Event{}
		}
	}
}

func TestSourceChildRealSDKView(t *testing.T) {
	binary := compileSourceChild(t)
	for _, tc := range []struct {
		name, profile, connection, mode, state string
		count                                  string
	}{
		{"empty", "source-sessions-empty", "cloud-absent-schema", resourcev2.SourceModeSnapshot, "finished", "0"},
		{"paginated cloud", "source-sessions", "cloud-bundled-pages", resourcev2.SourceModeSnapshot, "finished", "3"},
		{"hypervisor", "source-sessions", "hypervisor-bundled-vms", resourcev2.SourceModeSnapshot, "finished", "2"},
		{"container", "source-sessions", "container-bundled-events", resourcev2.SourceModeSnapshotAndUpdates, "following", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, receipts, stop := startNativeChild(t, binary, tc.profile)
			defer stop()
			ctrl, emitter := newTestControllerWithEmitter(t)
			registerMockPlugin(ctrl, nativeChildPluginID, provider)
			ctx := testInvocationContext()
			_, err := ctrl.StartConnection(ctx, nativeChildPluginID, tc.connection)
			require.NoError(t, err)
			route := resourcev2.AccessRoute{Connection: tc.connection}
			catalog, err := ctrl.Catalog(ctx, nativeChildPluginID, resourcev2.CatalogRequest{Route: route})
			require.NoError(t, err)
			require.Len(t, catalog.Types, 1)
			desc := catalog.Types[0]
			var scope resourcev2.QueryScope
			for _, capability := range desc.Capabilities {
				if capability.Operation == resourcev2.OperationEnumerate {
					scope = capability.Scope
					break
				}
			}
			resolved, err := ctrl.ResolveTarget(ctx, nativeChildPluginID, ResolveTargetRequest{Route: route, Type: desc.Type, Representation: "native", Scope: scope})
			require.NoError(t, err)
			opened, err := ctrl.openView(ctx, nativeChildPluginID, HostSourceViewRequest{TargetID: resolved.TargetID, Target: resolved.Target, Updates: "ifSupported"})
			require.NoError(t, err)
			require.Equal(t, tc.mode, opened.Mode)
			require.NoError(t, ctrl.syncView(ctx, nativeChildPluginID, opened.ViewID))
			end := waitSourceView(t, emitter, opened.ViewID, func(event viewdata.Event) bool {
				return event.Kind == "snapshotEnd" && event.Status != nil && event.Status.State == tc.state
			})
			require.Equal(t, "exact", end.Status.Count.Kind)
			require.NotNil(t, end.Status.Count.Value)
			require.Equal(t, tc.count, *end.Status.Count.Value)
			if tc.name == "container" {
				waitSourceView(t, emitter, opened.ViewID, func(event viewdata.Event) bool {
					for _, record := range append(event.Records, event.Upserts...) {
						if viewdatatest.Exact(record.Record).Map["state"].String == "paused" {
							return true
						}
					}
					return false
				})
			}
			require.NoError(t, ctrl.closeView(ctx, nativeChildPluginID, opened.ViewID))
			keepNoneIdle(ctrl)
			if tc.name == "container" {
				require.Eventually(t, func() bool {
					_, err := os.Stat(filepath.Join(receipts, tc.connection+".source-cancelled"))
					return err == nil
				}, 5*time.Second, 10*time.Millisecond)
			}
			_, err = ctrl.StopConnection(ctx, nativeChildPluginID, tc.connection)
			require.NoError(t, err)
		})
	}
}
