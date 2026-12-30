package devserver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

type orderedReloader struct{ steps *[]string }

func (r orderedReloader) ReloadPlugin(string) error {
	*r.steps = append(*r.steps, "reload")
	return nil
}

// A rebuild a person asked for asks them before it ends the running plugin, once there is something to put in its place: a build that fails ends
// nothing and asks nothing, and a no leaves the plugin running.
func TestARebuildAsksBetweenItsBuildAndItsReload(t *testing.T) {
	goPath, err := exec.LookPath("go")
	require.NoError(t, err)
	const id = "gated"
	source := managedSourceFixture(t, id)
	require.NoError(t, os.Mkdir(filepath.Join(source, "pkg"), 0700))
	write := func(relative, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(source, relative), []byte(content), 0600))
	}
	write("go.mod", "module example.invalid/gated\n\ngo 1.22\n")
	write("pkg/main.go", "package main\nfunc main() {}\n")
	write("plugin.yaml", "id: gated\nname: Gated\nversion: 1.0.0\ncapabilities: [resource]\n")
	environment := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOFLAGS=") && !strings.HasPrefix(entry, "OMNIVIEW_WORKSPACE_ID=") {
			environment = append(environment, entry)
		}
	}
	manager := newTestManager(t)
	options := BuildOpts{GoPath: goPath, Environment: environment, DisableDependencyWatching: true}
	var steps []string
	reloader := orderedReloader{steps: &steps}
	inst := NewDevServerInstance(context.Background(), logging.NewNop(), id, source, 0, options,
		reloader, manager.pluginsRoot, func(string, DevServerState) {},
		func(string, []LogEntry) {}, func(string, []Problem) {})
	inst.hasBackend = true
	inst.initializeStages()
	inst.goWatcher = newGoWatcherProcess(inst.ctx, logging.NewNop(), id, source, options, reloader,
		manager.pluginsRoot, inst.appendLog, inst.setGoStatus, inst.setBuildResult, inst.onProblems)
	manager.instances[id] = inst
	t.Cleanup(func() { _ = inst.Stop() })

	kept := errors.New("kept")
	answer := kept
	ctx := WithReloadGate(t.Context(), func() (func(), error) {
		steps = append(steps, "ask")
		if answer != nil {
			return nil, answer
		}
		return func() { steps = append(steps, "released") }, nil
	})
	rebuild := func() error { return manager.RebuildPluginGeneration(ctx, id, inst.generation) }

	require.ErrorIs(t, rebuild(), kept)
	require.Equal(t, []string{"ask"}, steps)

	steps, answer = nil, nil
	require.NoError(t, rebuild())
	require.Equal(t, []string{"ask", "reload", "released"}, steps)

	// The call of the Plugins page asks too.
	steps, answer = nil, kept
	service := &ServiceWrapper{Mgr: manager, PrepareEnd: func(_ context.Context, pluginID, verb, _ string) (func(), error) {
		steps = append(steps, verb+" "+pluginID)
		return nil, answer
	}}
	require.ErrorIs(t, service.RebuildPlugin(t.Context(), id), kept)
	require.Equal(t, []string{"Rebuild plugin " + id}, steps)

	steps = nil
	write("pkg/main.go", "package main\nfunc main() { broken }\n")
	require.Error(t, rebuild())
	require.Empty(t, steps)
}
