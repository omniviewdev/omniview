// Package devtools is the host's one service for the plugins a developer links
// from a checkout: what each is doing, what can be done to it now, its build
// output and its problems, and the actions themselves (start, stop, restart,
// rebuild, reload). The window's developer page and the agent tools of the MCP
// relay read and drive the same service, so both say the same thing and every
// rule (what an action needs, which plugin comes first) is decided here once.
package devtools

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// Phase is where a development plugin stands.
type Phase string

const (
	// PhaseReady: every stage the source needs (build, dev server, backend) is ready.
	PhaseReady Phase = "ready"
	// PhaseStarting: its dev server or its backend is starting.
	PhaseStarting Phase = "starting"
	// PhaseBuilding: a build of its backend is running.
	PhaseBuilding Phase = "building"
	// PhaseFailed: its last build, its dev server or its load failed.
	PhaseFailed Phase = "failed"
	// PhaseStopped: it is linked and not running.
	PhaseStopped Phase = "stopped"
)

// Action is something a developer can do to a development plugin.
type Action string

const (
	// ActionStart starts its dev server and its build, and loads it.
	ActionStart Action = "start"
	// ActionStop stops it and keeps it linked.
	ActionStop Action = "stop"
	// ActionRestart stops it and starts it again: a new dev server and a new build.
	ActionRestart Action = "restart"
	// ActionRebuild builds its backend again and reloads it, the dev server kept.
	ActionRebuild Action = "rebuild"
	// ActionReload loads it again from what is built, with no build.
	ActionReload Action = "reload"
)

// ActionState is an action and whether it can run now.
type ActionState struct {
	Action Action `json:"action"`
	// Disabled says why the action cannot run now; empty when it can.
	Disabled string `json:"disabled,omitempty"`
}

// Stage is one part of a plugin's development lifecycle and how it stands:
// the build of its backend, its dev server, its backend's process, its
// controllers. A stage the source does not need is left out.
type Stage struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// Build is the last Go build of a plugin's backend.
type Build struct {
	// At is when it ended, RFC 3339.
	At         string `json:"at"`
	DurationMs int64  `json:"durationMs"`
}

// Plugin is one plugin linked for development.
type Plugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Source is the checkout it is linked from.
	Source string `json:"source"`
	Phase  Phase  `json:"phase"`
	// Busy is the action the host is running for it now; empty when none.
	Busy Action `json:"busy,omitempty"`
	// UI and Backend say what its source builds: a Vite dev server, a Go backend.
	UI      bool `json:"ui"`
	Backend bool `json:"backend"`
	// DevServer is the address of its Vite dev server while it answers.
	DevServer string `json:"devServer,omitempty"`
	// Generation names its current development session; a rebuild keeps it, a restart replaces it.
	Generation string  `json:"generation,omitempty"`
	Stages     []Stage `json:"stages"`
	// LastBuild is absent until its backend was built once.
	LastBuild *Build `json:"lastBuild,omitempty"`
	// Error is why it failed, in the host's words: its build, its dev server or its load.
	Error    string              `json:"error,omitempty"`
	Problems []devserver.Problem `json:"problems"`
	Errors   int                 `json:"errors"`
	Warnings int                 `json:"warnings"`
	// Actions are the actions it offers, the one to offer first first.
	Actions []ActionState `json:"actions"`
}

// Snapshot is every development plugin, in the order they are shown: by name.
type Snapshot struct {
	// Revision goes up by one each time the snapshot changes: a reader that holds a later one keeps it.
	Revision uint64   `json:"revision"`
	Plugins  []Plugin `json:"plugins"`
	// Worst is the phase of the plugin that most needs attention, for a summary; empty with no plugin.
	Worst Phase `json:"worst,omitempty"`
}

// The ranks of the phases, the one that most needs attention first.
const (
	rankFailed = iota
	rankBuilding
	rankStarting
	rankStopped
	rankReady
	rankUnknown
)

// rank orders phases by how much they need attention, the most first.
func rank(phase Phase) int {
	switch phase {
	case PhaseFailed:
		return rankFailed
	case PhaseBuilding:
		return rankBuilding
	case PhaseStarting:
		return rankStarting
	case PhaseStopped:
		return rankStopped
	case PhaseReady:
		return rankReady
	}
	return rankUnknown
}

// failedStage reports whether a lifecycle stage failed.
func failedStage(stages ...devserver.LifecycleStage) bool {
	return slices.Contains(stages, devserver.StageError)
}

// describe is one plugin as every reader shows it: what the plugin manager
// holds of it (its record), what its dev server reports, the action the host
// is running for it and why the last one failed. A running dev server is the
// authority on a plugin it runs; the failure explains one it does not run.
func describe(info plugintypes.PluginInfo, state devserver.DevServerState, problems []devserver.Problem, busy Action, failure string) Plugin {
	managed := state.Mode == devserver.DevServerModeManaged
	plugin := Plugin{
		ID:         info.ID,
		Name:       cmp.Or(info.Metadata.Name, info.ID),
		Version:    info.Metadata.Version,
		Source:     cmp.Or(state.DevPath, info.DevPath),
		Phase:      PhaseStopped,
		Busy:       busy,
		UI:         info.Metadata.HasUICapabilities(),
		Backend:    info.Metadata.HasBackendCapabilities(),
		DevServer:  "",
		Generation: "",
		Stages:     []Stage{},
		LastBuild:  nil,
		Error:      "",
		Problems:   problems,
		Errors:     0,
		Warnings:   0,
		Actions:    nil,
	}
	if plugin.Problems == nil {
		plugin.Problems = []devserver.Problem{}
	}
	for _, problem := range plugin.Problems {
		if problem.Severity == devserver.SeverityWarning {
			plugin.Warnings++
		} else {
			plugin.Errors++
		}
	}
	if managed {
		plugin.Generation = state.Generation
		plugin.Error = summary(state.LastError)
		if state.ViteURL != "" {
			plugin.DevServer = strings.TrimPrefix(state.ViteURL, "http://")
		}
		plugin.Stages = stagesOf(plugin, state)
		if built, err := time.Parse(time.RFC3339, state.LastBuildTime); err == nil && !built.IsZero() && plugin.Backend {
			plugin.LastBuild = &Build{At: state.LastBuildTime, DurationMs: state.LastBuildDuration.Milliseconds()}
		}
	} else {
		plugin.Error = cmp.Or(failure, failedRecord(info))
	}
	plugin.Phase = phaseOf(managed, plugin.Error != "", state, busy)
	plugin.Actions = actionsOf(plugin, managed)
	return plugin
}

// stageCount is how many stages a plugin has at most: build, ui, backend and controllers.
const stageCount = 4

// stagesOf are the stages a plugin's source needs, in the order they run.
func stagesOf(plugin Plugin, state devserver.DevServerState) []Stage {
	stages := make([]Stage, 0, stageCount)
	if plugin.Backend {
		stages = append(stages, Stage{Name: "build", State: string(state.BuildStatus)})
	}
	if plugin.UI {
		stages = append(stages, Stage{Name: "ui", State: string(state.ViteStatus)})
	}
	if plugin.Backend {
		stages = append(stages,
			Stage{Name: "backend", State: string(state.RPCStatus)},
			Stage{Name: "controllers", State: string(state.ControllerStatus)},
		)
	}
	return stages
}

// failedRecord is the error of a plugin the manager failed to load; empty for one it did not.
func failedRecord(info plugintypes.PluginInfo) string {
	if info.Phase == "Failed" || info.Phase == "BuildFailed" {
		return cmp.Or(info.LastError, "The plugin failed to load.")
	}
	return ""
}

func phaseOf(managed, failed bool, state devserver.DevServerState, busy Action) Phase {
	switch {
	case !managed && (busy == ActionStart || busy == ActionRestart):
		return PhaseStarting
	case !managed && failed:
		return PhaseFailed
	case !managed:
		return PhaseStopped
	case state.GoStatus == devserver.DevProcessStatusBuilding || state.BuildStatus == devserver.StageBuilding:
		return PhaseBuilding
	case state.LastError != "" || state.GoStatus == devserver.DevProcessStatusError ||
		state.ViteStatus == devserver.DevProcessStatusError ||
		failedStage(state.BuildStatus, state.RPCStatus, state.ControllerStatus):
		return PhaseFailed
	case state.Ready:
		return PhaseReady
	default:
		return PhaseStarting
	}
}

// busyWord says what the host is doing while an action runs: the reason every
// other action waits.
func busyWord(action Action) string {
	switch action {
	case ActionStart:
		return "The plugin is starting."
	case ActionStop:
		return "The plugin is stopping."
	case ActionRestart:
		return "The plugin is restarting."
	case ActionRebuild:
		return "A build is running."
	case ActionReload:
		return "The plugin is reloading."
	}
	return "Another action is running."
}

// actionsOf is what a plugin offers in its state, the one it needs most first:
// start a plugin that no dev server runs (stopped, starting, or whose start
// failed: nothing runs to rebuild or reload), rebuild a failed backend, else
// restart.
func actionsOf(plugin Plugin, managed bool) []ActionState {
	order := []Action{ActionRestart, ActionRebuild, ActionReload, ActionStop}
	switch {
	case plugin.Phase == PhaseStopped:
		order = []Action{ActionStart}
	case !managed:
		order = []Action{ActionStart, ActionStop}
	case plugin.Phase == PhaseFailed && plugin.Backend:
		order = []Action{ActionRebuild, ActionRestart, ActionReload, ActionStop}
	}
	actions := make([]ActionState, 0, len(order))
	for _, action := range order {
		actions = append(actions, ActionState{Action: action, Disabled: disabledReason(plugin, action)})
	}
	return actions
}

// disabledReason says why an action cannot run now; empty when it can. While
// an action of the service runs, none can: the service runs one at a time for
// a plugin, so offering stop then would offer what it refuses.
func disabledReason(plugin Plugin, action Action) string {
	if plugin.Busy != "" {
		return busyWord(plugin.Busy)
	}
	switch action {
	case ActionRebuild:
		if !plugin.Backend {
			return "It has no backend to build: its interface reloads as its files change."
		}
		if plugin.Phase == PhaseBuilding {
			return busyWord(ActionRebuild)
		}
		if plugin.Phase == PhaseStarting {
			return busyWord(ActionStart)
		}
	case ActionReload:
		if plugin.Phase == PhaseBuilding {
			return busyWord(ActionRebuild)
		}
		if plugin.Phase == PhaseStarting {
			return busyWord(ActionStart)
		}
	case ActionStart, ActionStop, ActionRestart:
	}
	return ""
}

// order sorts plugins by name, then ID, and says the phase that most needs attention.
func order(plugins []Plugin) Phase {
	slices.SortFunc(plugins, func(a, b Plugin) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	worst := Phase("")
	for _, plugin := range plugins {
		if worst == "" || rank(plugin.Phase) < rank(worst) {
			worst = plugin.Phase
		}
	}
	return worst
}
