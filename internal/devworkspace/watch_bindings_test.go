package devworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWatchBindingsPropagation(t *testing.T) {
	t.Parallel()
	g, _, hooks, _ := feedbackWatchFixture(t, graphFixtureOptions{NoUI: true})
	ctx := context.Background()
	host := filepath.Join(g.workspace.Root, "host")
	backend := filepath.Join(host, "internal/service.go")
	sdk := filepath.Join(sdkDirectory(t, g), "api.go")
	var builds []string
	var mu sync.Mutex
	producer := g.runProducer
	var failRuntime bool
	refused := errors.New("runtime build failed")
	g.runProducer = func(ctx context.Context, directory string, env []string, program string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "build" {
			for _, n := range g.Nodes {
				if n.Kind == "javascript" && n.Directory == directory {
					mu.Lock()
					builds = append(builds, n.ID)
					mu.Unlock()
					if failRuntime && n.ID == "runtime" {
						return nil, refused
					}
				}
			}
		}
		return producer(ctx, directory, env, program, args...)
	}
	var bindings, hosts, ready int
	api := "export const version = 1;\n"
	g.options.Bindings = func(_ context.Context, _, output string) error {
		bindings++
		return os.WriteFile(filepath.Join(output, "index.ts"), []byte(api), 0600)
	}
	hooks.HostRebuildAndWait = func(context.Context, HostBuildRequest) (map[string]bool, error) {
		hosts++
		return map[string]bool{"plugin": true}, nil
	}
	hooks.WaitPluginReady = func(context.Context, string, string) error {
		ready++
		return nil
	}
	check := func(paths []string, want ...string) {
		t.Helper()
		builds = nil
		beforeBindings, beforeHosts := bindings, hosts
		require.NoError(t, g.rebuildChange(ctx, paths, hooks))
		t.Logf("%v: JS builds %v", paths, builds)
		require.Equal(t, beforeBindings+1, bindings)
		require.Equal(t, beforeHosts+1, hosts)
		require.ElementsMatch(t, want, builds)
	}
	closure := []string{"runtime", "vite-plugin", "plugin-ui:plugin", "host-frontend"}
	check([]string{backend}, closure...)
	check([]string{backend})
	check([]string{sdk})
	require.Equal(t, 1, ready)
	check([]string{backend, filepath.Join(host, "ui/component.tsx")}, "host-frontend")
	check([]string{backend, filepath.Join(host, "packages/omniviewdev-runtime/src/api.ts")}, closure...)
	api = "export const version = 2;\n"
	check([]string{backend}, closure...)
	check([]string{backend})
	api = "export const version = 3;\n"
	failRuntime = true
	require.ErrorIs(t, g.rebuildChange(ctx, []string{backend}, hooks), refused)
	failRuntime = false
	check([]string{backend}, closure...)

	// A foreign edit to an ignored output must still stop publication.
	shim := filepath.Join(host, "packages/omniviewdev-vite-plugin/shims/runtime.mjs")
	require.NoError(t, os.WriteFile(shim, []byte("foreign"), 0600))
	before := hosts
	require.Error(t, g.rebuildChange(ctx, []string{backend}, hooks))
	require.Equal(t, before, hosts)
}
