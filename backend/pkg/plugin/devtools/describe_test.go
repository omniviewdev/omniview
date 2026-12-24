package devtools

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// devPlugin is the manager's record of a running plugin linked for development
// whose source builds the given capabilities ("ui" a Vite dev server,
// "resource" a Go backend).
func devPlugin(id, name string, capabilities ...string) plugintypes.PluginInfo {
	return plugintypes.PluginInfo{PluginInfo: sdktypes.PluginInfo{
		ID:       id,
		Metadata: config.PluginMeta{ID: id, Name: name, Version: "0.1.0", Capabilities: capabilities},
		Phase:    "Running",
		Enabled:  true,
		DevMode:  true,
		DevPath:  "/src/" + id,
	}}
}

// ready is the state of a dev server that runs every stage of a plugin.
func ready(id, generation string) devserver.DevServerState {
	return devserver.DevServerState{
		PluginID:          id,
		Mode:              devserver.DevServerModeManaged,
		DevPath:           "/src/" + id,
		VitePort:          15173,
		ViteURL:           "http://127.0.0.1:15173",
		ViteStatus:        devserver.DevProcessStatusReady,
		GoStatus:          devserver.DevProcessStatusReady,
		LastBuildDuration: 1500 * time.Millisecond,
		LastBuildTime:     "2026-12-08T10:00:00Z",
		Generation:        generation,
		GRPCConnected:     true,
		BuildStatus:       devserver.StageReady,
		RPCStatus:         devserver.StageReady,
		ControllerStatus:  devserver.StageReady,
		Ready:             true,
	}
}

// idle is the state of a plugin no dev server runs.
func idle(id string) devserver.DevServerState {
	return devserver.DevServerState{PluginID: id, Mode: devserver.DevServerModeIdle}
}

// disabled says why a plugin's action cannot run now; it fails the test when
// the plugin does not offer the action.
func disabled(t *testing.T, plugin Plugin, action Action) string {
	t.Helper()
	for _, offered := range plugin.Actions {
		if offered.Action == action {
			return offered.Disabled
		}
	}
	t.Fatalf("%s does not offer %s", plugin.ID, action)
	return ""
}

func actionOrder(plugin Plugin) []Action {
	out := make([]Action, 0, len(plugin.Actions))
	for _, action := range plugin.Actions {
		out = append(out, action.Action)
	}
	return out
}

func TestAReadyPluginOffersRestartFirstAndShowsEveryStage(t *testing.T) {
	plugin := describe(devPlugin("p", "Plugin", "ui", "resource"), ready("p", "g1"), nil, "", "")

	assert.Equal(t, PhaseReady, plugin.Phase)
	assert.Equal(t, []ActionState{{Action: ActionRestart}, {Action: ActionRebuild}, {Action: ActionReload}, {Action: ActionStop}}, plugin.Actions)
	assert.Equal(t, []Stage{{"build", "ready"}, {"ui", "ready"}, {"backend", "ready"}, {"controllers", "ready"}}, plugin.Stages)
	assert.Equal(t, "127.0.0.1:15173", plugin.DevServer)
	assert.Equal(t, &Build{At: "2026-12-08T10:00:00Z", DurationMs: 1500}, plugin.LastBuild)
	assert.Equal(t, "/src/p", plugin.Source)
	assert.Equal(t, "g1", plugin.Generation)
	assert.NotNil(t, plugin.Problems, "an empty list, not null, for every reader")
}

func TestAFailedBuildOffersRebuildFirstAndSaysTheCompilerError(t *testing.T) {
	state := ready("p", "g1")
	state.Ready = false
	state.BuildStatus = devserver.StageError
	state.GoStatus = devserver.DevProcessStatusError
	state.LastError = "# example.com/p/pkg\npkg/main.go:3:1: syntax error: non-declaration statement outside function body\n"
	problems := []devserver.Problem{
		{Source: "go-build", Severity: devserver.SeverityError, File: "/src/p/pkg/main.go", Location: "pkg/main.go:3:1", Line: 3, Column: 1, Message: "syntax error"},
		{Source: "vite", Severity: devserver.SeverityWarning, Message: "a warning"},
	}

	plugin := describe(devPlugin("p", "Plugin", "ui", "resource"), state, problems, "", "")

	assert.Equal(t, PhaseFailed, plugin.Phase)
	assert.Equal(t, "pkg/main.go:3:1: syntax error: non-declaration statement outside function body", plugin.Error)
	assert.Equal(t, []Action{ActionRebuild, ActionRestart, ActionReload, ActionStop}, actionOrder(plugin))
	assert.Equal(t, 1, plugin.Errors)
	assert.Equal(t, 1, plugin.Warnings)
}

func TestABuildingPluginWaitsForItsBuild(t *testing.T) {
	state := ready("p", "g1")
	state.Ready = false
	state.BuildStatus = devserver.StageBuilding

	plugin := describe(devPlugin("p", "Plugin", "resource"), state, nil, "", "")

	assert.Equal(t, PhaseBuilding, plugin.Phase)
	assert.Equal(t, []ActionState{
		{Action: ActionRestart}, {Action: ActionRebuild, Disabled: "A build is running."},
		{Action: ActionReload, Disabled: "A build is running."}, {Action: ActionStop},
	}, plugin.Actions)
}

func TestAPluginWithoutABackendHasNothingToRebuild(t *testing.T) {
	state := ready("p", "g1")
	state.GoStatus = devserver.DevProcessStatusNotApplicable
	state.BuildStatus = devserver.StageNotApplicable
	state.RPCStatus = devserver.StageNotApplicable
	state.ControllerStatus = devserver.StageNotApplicable

	plugin := describe(devPlugin("p", "Plugin", "ui"), state, nil, "", "")

	assert.Equal(t, PhaseReady, plugin.Phase)
	assert.Equal(t, []Stage{{"ui", "ready"}}, plugin.Stages)
	assert.Nil(t, plugin.LastBuild)
	assert.Equal(t, "It has no backend to build: its interface reloads as its files change.", disabled(t, plugin, ActionRebuild))

	state.ViteStatus = devserver.DevProcessStatusError
	failed := describe(devPlugin("p", "Plugin", "ui"), state, nil, "", "")
	assert.Equal(t, PhaseFailed, failed.Phase)
	assert.Equal(t, ActionRestart, failed.Actions[0].Action, "a failed interface is restarted, not rebuilt")
}

func TestAStoppedPluginOffersOnlyStart(t *testing.T) {
	info := devPlugin("p", "Plugin", "ui", "resource")
	info.Phase = "Stopped"

	plugin := describe(info, idle("p"), nil, "", "")

	assert.Equal(t, PhaseStopped, plugin.Phase)
	assert.Equal(t, []ActionState{{Action: ActionStart, Disabled: ""}}, plugin.Actions)
	assert.Empty(t, plugin.Stages)
	assert.Empty(t, plugin.Generation)

	stopping := describe(info, idle("p"), nil, ActionStop, "")
	assert.Equal(t, []ActionState{{Action: ActionStart, Disabled: "The plugin is stopping."}}, stopping.Actions,
		"its dev server is gone before the stop ends: it cannot start meanwhile")
}

// A start that failed leaves no dev server: there is nothing to rebuild or
// reload, so the plugin offers start again, and stop.
func TestAPluginWhoseStartFailedOffersStartAgain(t *testing.T) {
	plugin := describe(devPlugin("p", "Plugin", "ui", "resource"), idle("p"), nil, "", "pkg/main.go:3:1: syntax error")

	assert.Equal(t, PhaseFailed, plugin.Phase)
	assert.Equal(t, "pkg/main.go:3:1: syntax error", plugin.Error)
	assert.Equal(t, []ActionState{{Action: ActionStart, Disabled: ""}, {Action: ActionStop, Disabled: ""}}, plugin.Actions)
	assert.Equal(t, "No dev server runs for the plugin: start it first.", unavailable(plugin, ActionRebuild))

	info := devPlugin("p", "Plugin", "resource")
	info.Phase = "BuildFailed"
	info.LastError = "build failed"
	record := describe(info, idle("p"), nil, "", "")
	assert.Equal(t, PhaseFailed, record.Phase)
	assert.Equal(t, "build failed", record.Error, "the manager's record says why when no action did")
	assert.Equal(t, []Action{ActionStart, ActionStop}, actionOrder(record))

	starting := describe(devPlugin("p", "Plugin", "resource"), idle("p"), nil, ActionStart, "")
	assert.Equal(t, PhaseStarting, starting.Phase)
	assert.Equal(t, []ActionState{{Action: ActionStart, Disabled: "The plugin is starting."}, {Action: ActionStop, Disabled: "The plugin is starting."}}, starting.Actions)
}

func TestABusyPluginOffersNothingUntilItsActionEnds(t *testing.T) {
	plugin := describe(devPlugin("p", "Plugin", "ui", "resource"), ready("p", "g1"), nil, ActionReload, "")

	assert.Equal(t, ActionReload, plugin.Busy)
	assert.Equal(t, []ActionState{
		{Action: ActionRestart, Disabled: "The plugin is reloading."}, {Action: ActionRebuild, Disabled: "The plugin is reloading."},
		{Action: ActionReload, Disabled: "The plugin is reloading."}, {Action: ActionStop, Disabled: "The plugin is reloading."},
	}, plugin.Actions, "the service refuses every action while one runs, stop too, so none is offered")

	stopping := describe(devPlugin("p", "Plugin", "ui", "resource"), ready("p", "g1"), nil, ActionStop, "")
	assert.Equal(t, "The plugin is stopping.", disabled(t, stopping, ActionStop))

	building := describe(devPlugin("p", "Plugin", "ui", "resource"), devserver.DevServerState{
		Mode: devserver.DevServerModeManaged, GoStatus: devserver.DevProcessStatusBuilding, BuildStatus: devserver.StageBuilding,
	}, nil, "", "")
	assert.Equal(t, PhaseBuilding, building.Phase)
	assert.Empty(t, disabled(t, building, ActionStop), "a build the watcher runs is no action of the service: it can be stopped")
}

func TestTheRunningActionIsSaidBeforeAnythingElse(t *testing.T) {
	plugin := describe(devPlugin("p", "Plugin", "resource"), ready("p", "g1"), nil, "", "")

	assert.Empty(t, unavailable(plugin, ActionRebuild))
	assert.Equal(t, "The plugin is running: stop it first.", unavailable(plugin, ActionStart))

	info := devPlugin("p", "Plugin", "resource")
	info.Phase = "Stopped"
	stopped := describe(info, idle("p"), nil, "", "")
	assert.Equal(t, "The plugin is stopped: start it first.", unavailable(stopped, ActionReload))
}

func TestSummaryIsOneLineInTheHostsWords(t *testing.T) {
	inner := apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Build failed",
		"pkg/main.go:3:1: undefined: x\npkg/main.go:4:1: undefined: y")
	outer := apperror.Wrap(inner, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to reload plugin")

	assert.Equal(t, "Failed to reload plugin: pkg/main.go:3:1: undefined: x", summary(outer.Error()))
	assert.Equal(t, "Build failed: pkg/main.go:3:1: undefined: x", summary(inner.Error()))
	assert.Equal(t, "Plugin not found: No plugin with id 'p' was found.", summary(apperror.PluginNotFound("p").Error()))
	assert.Equal(t, "plain text", summary("\n# heading\nplain text\nmore"))
	assert.Empty(t, summary(""))
}

func TestPluginsAreShownByNameAndTheWorstPhaseIsSaid(t *testing.T) {
	plugins := []Plugin{
		{ID: "c", Name: "zeta", Phase: PhaseReady},
		{ID: "b", Name: "Alpha", Phase: PhaseBuilding},
		{ID: "a", Name: "alpha", Phase: PhaseStopped},
		{ID: "d", Name: "Beta", Phase: PhaseFailed},
	}

	require.Equal(t, PhaseFailed, order(plugins))
	ids := make([]string, 0, len(plugins))
	for _, plugin := range plugins {
		ids = append(ids, plugin.ID)
	}
	assert.Equal(t, []string{"a", "b", "d", "c"}, ids)
	assert.Equal(t, Phase(""), order(nil))
}
