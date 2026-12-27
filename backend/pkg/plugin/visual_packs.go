package plugin

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// visualPacks loads the declarative visual packs (plugin.yaml visuals.packs) of
// running plugins into the derived store and removes them when a plugin stops.
// A plugin may ship packs and nothing else: it loads with no binary and no UI.
type visualPacks struct {
	engine *derived.Engine
	logger logging.Logger
	read   func(id string) (location string, packs []string, running bool)
}

// packQueue reconciles declarative packs and view files off the lifecycle
// goroutine. A change during a read schedules another pass for that plugin.
type packQueue struct {
	mu      sync.Mutex
	pending []string
	queued  map[string]bool
	running bool
}

// SetVisualPacks connects plugin packs to the derived store. Native composition only.
func (pm *pluginManager) SetVisualPacks(engine *derived.Engine) {
	pm.visualPacks = &visualPacks{engine: engine, logger: pm.logger, read: pm.visualPackSource}
}

// visualPackSource reads a plugin's bundle location and declared packs while
// it runs. A development plugin's packs are read from its source, so the next
// reload shows a pack's edits.
func (pm *pluginManager) visualPackSource(id string) (string, []string, bool) {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[id]
	if record == nil || !record.Enabled || record.Metadata.Visuals == nil || record.StateMachine == nil ||
		record.StateMachine.Phase() != lifecycle.PhaseRunning {
		return "", nil, false
	}
	location := pm.pluginsRoot.ResolvePath(id)
	if record.DevPath != "" {
		location = record.DevPath
	}
	return location, append([]string(nil), record.Metadata.Visuals.Packs...), true
}

// observePacks queues reconciliation when a plugin enters or leaves Running.
func (pm *pluginManager) observePacks(id string, machine *lifecycle.PluginStateMachine, transition lifecycle.Transition) {
	if transition.From == transition.To {
		return
	}
	if transition.From == lifecycle.PhaseRunning {
		pm.retireDeclared(id, machine)
	}
	if transition.To == lifecycle.PhaseRunning {
		pm.awaitViewFiles(id, machine)
	}
	if transition.To == lifecycle.PhaseRunning || (transition.From == lifecycle.PhaseRunning && pm.visualPacks != nil) {
		pm.queuePacks(id)
	}
}

// retireDeclared withdraws the checks and the views of one runtime of a plugin, or of any where machine is nil.
func (pm *pluginManager) retireDeclared(id string, machine *lifecycle.PluginStateMachine) {
	pm.retireViewFiles(id, machine)
	pm.retireCheckPacks(id, machine)
}

func (pm *pluginManager) queuePacks(id string) {
	if pm.visualPacks == nil && pm.checkPacks == nil && pm.viewFiles == nil {
		return
	}
	q := &pm.packs
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.queued[id] {
		return
	}
	if q.queued == nil {
		q.queued = make(map[string]bool)
	}
	q.queued[id] = true
	q.pending = append(q.pending, id)
	if !q.running {
		q.running = true
		go pm.runPacks()
	}
}

func (pm *pluginManager) runPacks() {
	q := &pm.packs
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		id := q.pending[0]
		q.pending = q.pending[1:]
		delete(q.queued, id)
		q.mu.Unlock()
		if pm.checkPacks != nil {
			machine, packs, report := pm.readCheckPacks(id)
			pm.publishCheckPacks(id, machine, packs, report)
		}
		if pm.visualPacks != nil {
			pm.visualPacks.load(id)
		}
		if pm.viewFiles != nil {
			pm.publishViewFiles(id, pm.readViewFiles(id))
		}
	}
}

// load replaces a plugin's packs with what its bundle declares now: none when
// it does not run. Pack and asset files are read through a root confined to
// the bundle, so neither a path nor a symlink reaches outside it.
func (v *visualPacks) load(id string) {
	location, files, running := v.read(id)
	if !running || len(files) == 0 {
		v.engine.SetPluginPacks(context.Background(), id, nil, nil)
		return
	}
	var failures []derived.PackFailure
	if len(files) > visuals.MaxPluginPacks {
		message := fmt.Sprintf("A plugin ships at most %d visual packs; this one is not loaded.", visuals.MaxPluginPacks)
		for _, file := range files[visuals.MaxPluginPacks:] {
			failures = append(failures, derived.PackFailure{File: file, Message: message})
		}
		files = files[:visuals.MaxPluginPacks]
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		for _, file := range files {
			failures = append(failures, derived.PackFailure{File: file, Message: "The plugin bundle cannot be read."})
		}
		v.warn(id, "", err)
		v.engine.SetPluginPacks(context.Background(), id, nil, failures)
		return
	}
	defer root.Close()
	// One load holds what an install's archive may hold.
	packs := derived.ParsePacks(id, derived.BundleFS(root), files, derived.MaxDataPackArchiveBytes, func(file string, err error) {
		failures = append(failures, derived.PackFailure{File: file, Message: err.Error()})
		v.warn(id, file, err)
	})
	v.engine.SetPluginPacks(context.Background(), id, packs, failures)
}

func (v *visualPacks) warn(id, file string, err error) {
	if v.logger != nil {
		telemetryutil.LogError(context.Background(), v.logger, logging.LevelWarn, "visual pack not loaded", err, "pluginID", id, "pack", file)
	}
}
