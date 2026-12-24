package devworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLiveBrowserPackageFeedbackDefersOnlyProductionBundle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g, s, hooks, _ := feedbackWatchFixture(t, graphFixtureOptions{NoUI: true})
	g.liveBrowser = true
	var frontend BuildEvent
	g.options.OnEvent = func(event BuildEvent) {
		if event.Node == "host-frontend" {
			frontend = event
		}
	}
	host := outputGraphNode(t, g, "host-frontend").Directory
	kit := filepath.Join(host, "packages/kit/src/index.ts")
	var builds, checks, refreshes int
	var checkErr error
	producer := g.runProducer
	g.runProducer = func(ctx context.Context, dir string, env []string, program string, args ...string) ([]byte, error) {
		if dir == host && len(args) >= 2 {
			switch args[1] {
			case "build":
				builds++
			case "typecheck:live":
				checks++
				if len(args) != 5 || args[2] != "--incremental" || args[3] != "--tsBuildInfoFile" || !slices.Contains(env, "OMNIVIEW_VITE_CACHE_DIRECTORY="+filepath.Dir(args[4])) {
					return nil, errors.New("host typecheck did not use its owned cache")
				}
				assertFeedbackHeld(t, s, true, "checking host against published packages")
				return nil, checkErr
			}
		}
		return producer(ctx, dir, env, program, args...)
	}
	hooks.RefreshConsumers = func(_ context.Context, change WatchChange) error {
		if change.RestartHostVite {
			require.True(t, change.RestartPlugins["plugin"])
			assertFeedbackHeld(t, s, true, "refreshing managed consumers")
			refreshes++
		}
		return nil
	}
	rebuild := func(paths ...string) {
		t.Helper()
		require.NoError(t, g.rebuildChange(ctx, paths, hooks))
		assertFeedbackHeld(t, s, false, "completed feedback")
	}
	rebuild(kit)
	require.Equal(t, 1, builds, "no verified host publication yet")
	rebuild(kit)
	require.Equal(t, 1, builds)
	require.Equal(t, 1, checks)
	require.Equal(t, 2, refreshes)
	hooks.HostRebuildAndWait = func(context.Context, HostBuildRequest) (map[string]bool, error) {
		require.Equal(t, 2, builds, "refresh deferred dist before Go embeds it")
		return nil, nil
	}
	rebuild(filepath.Join(host, "native.c"))
	rebuild(kit, filepath.Join(host, "scripts/bundle-yaml-worker.mjs"))
	require.Equal(t, 3, builds)
	checkErr = errors.New("host type error")
	require.ErrorIs(t, g.rebuildChange(ctx, []string{kit}, hooks), checkErr)
	assertFeedbackHeld(t, s, true, "failed host typecheck")
	require.Equal(t, "error", frontend.Phase)
	require.ErrorIs(t, frontend.cause, checkErr)
	require.Equal(t, 3, refreshes)
	checkErr = nil
	rebuild(kit)
	require.Equal(t, "ready", frontend.Phase)
	require.Empty(t, frontend.OutputDigest, "a live check did not publish a new bundle")
	require.Equal(t, 4, refreshes)
	writeGraphFixture(t, filepath.Join(host, "dist/index.html"), "foreign")
	require.Error(t, g.rebuildChange(ctx, []string{kit}, hooks))
	assertFeedbackHeld(t, s, true, "foreign host output")
	require.Equal(t, 4, refreshes)
}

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
