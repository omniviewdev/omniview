package plugin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// checkPacks uses the same ordered bundle reader as visuals. An owner is one
// runtime, not a plugin ID or package revision: a reload can reuse both.
type checkPacks struct {
	engine *checks.Engine
	// changed is told that the checks of a plugin were loaded or unloaded. It may be nil, and does not block.
	changed func(pluginID string)
	owners  map[string]*checkPackOwner // recordsMu
}

type checkPackOwner struct {
	machine *lifecycle.PluginStateMachine
	loaded  chan struct{}
	retire  sync.Once
	report  CheckPackReport // recordsMu
}

func (p *checkPacks) tell(pluginID string) {
	if p.changed != nil {
		p.changed(pluginID)
	}
}

// SetCheckPacks connects declared packs to the checks engine before plugin
// operations begin. Native composition only; the caller owns the engine.
func (pm *pluginManager) SetCheckPacks(engine *checks.Engine, changed func(pluginID string)) {
	if engine == nil {
		pm.checkPacks = nil
		return
	}
	pm.checkPacks = &checkPacks{engine: engine, changed: changed, owners: make(map[string]*checkPackOwner)}
}

// CheckPackReport answers what loading the check packs of a plugin left besides its checks: nothing once they are
// unloaded.
func (pm *pluginManager) CheckPackReport(id string) CheckPackReport {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if pm.checkPacks == nil || pm.checkPacks.owners[id] == nil {
		var none CheckPackReport
		return none
	}
	return pm.checkPacks.owners[id].report
}

func runningCheckSource(record *plugintypes.PluginRecord) bool {
	return record != nil && record.Enabled && record.Origin != builtinPluginOrigin &&
		record.Phase == lifecycle.PhaseRunning && record.StateMachine != nil && record.StateMachine.Phase() == lifecycle.PhaseRunning &&
		record.Metadata.Checks != nil && slices.Contains(record.Metadata.Capabilities, capability.Checks.String())
}

// Only the installed declaration can select files. A development link reads
// those files from its admitted source. As with the installed README, wait for
// any install, rollback or rebind before opening the bundle, and close it before
// the next transaction can replace it. No record lock is held across I/O.
// A pack that would take the plugin past maxChecksPerPlugin checks is refused
// whole, like one that fails to parse, and the packs after it that fit are kept.
func (pm *pluginManager) readCheckPacks(id string) (*lifecycle.PluginStateMachine, []check.Pack, CheckPackReport) {
	var report CheckPackReport
	install := pm.installOpsLock(id)
	install.Lock()
	defer install.Unlock()

	pm.recordsMu.RLock()
	record := pm.records[id]
	if !runningCheckSource(record) || len(record.Metadata.Checks.Packs) > config.MaxCheckPacks {
		pm.recordsMu.RUnlock()
		return nil, nil, report
	}
	machine := record.StateMachine
	files := slices.Clone(record.Metadata.Checks.Packs)
	source, linked := record.DevPath, devLinked(record.DevMode, record.DevPath)
	pm.recordsMu.RUnlock()

	root, err := pm.openPluginBundleRoot(id, source, linked)
	if err != nil {
		// Nothing is kept, so that the next read of this runtime tries again.
		pm.warnCheckPacks(id, len(files), 0)
		return nil, nil, report
	}
	defer root.Close()
	packs := make([]check.Pack, 0, len(files))
	docs := checkDocs{bundle: root, read: nil, used: 0}
	held := 0
	for i, file := range files {
		pack, parseErr := parseCheckPack(id, root, file)
		var undecoded checkPackDecodeError
		switch {
		case errors.As(parseErr, &undecoded):
			report.refuse("", fmt.Sprintf("packs[%d]", i), checkPackDecodeWords)
		case parseErr != nil:
			report.refuse("", fmt.Sprintf("packs[%d]", i), parseErr.Error())
		case held+len(pack.Checks) > maxChecksPerPlugin:
			report.refuse("", fmt.Sprintf("packs[%d]", i), fmt.Sprintf("a plugin declares at most %d checks", maxChecksPerPlugin))
		default:
			held += len(pack.Checks)
			packs = append(packs, pack)
			docs.add(pack, &report)
		}
	}
	if len(packs) != len(files) {
		pm.warnCheckPacks(id, len(files)-len(packs), 0)
	}
	return machine, packs, report
}

// Claim publication against stop only after reading. A stop that won the race
// invalidates the read; a stop that follows waits for this one publication and
// withdraws it. Compilation and engine callbacks hold no manager locks.
func (pm *pluginManager) publishCheckPacks(id string, machine *lifecycle.PluginStateMachine, packs []check.Pack, report CheckPackReport) {
	if len(packs) == 0 && len(report.Refusals) == 0 {
		return
	}
	ops := pm.pluginOpsLock(id)
	ops.Lock()
	pm.recordsMu.Lock()
	record := pm.records[id]
	if !runningCheckSource(record) || record.StateMachine != machine || pm.checkPacks.owners[id] != nil {
		pm.recordsMu.Unlock()
		ops.Unlock()
		return
	}
	//nolint:exhaustruct // The report is what the load answers.
	owner := &checkPackOwner{machine: machine, loaded: make(chan struct{})}
	pm.checkPacks.owners[id] = owner
	pm.recordsMu.Unlock()
	ops.Unlock()

	var issues []check.Issue
	if len(packs) != 0 {
		issues = pm.checkPacks.engine.LoadPacks(id, packs)
	}
	// Advice about a check that was loaded is for its author, not a refusal.
	refusals := 0
	for _, issue := range issues {
		if !issue.AuthorOnly {
			refusals++
			report.refuse(issue.Check, issue.Field, issue.Message)
		}
	}
	pm.recordsMu.Lock()
	owner.report = report
	pm.recordsMu.Unlock()
	close(owner.loaded)
	if refusals != 0 {
		pm.warnCheckPacks(id, 0, refusals)
	}
	pm.checkPacks.tell(id)
}

// Retire before controller teardown, or on a failure transition without a
// teardown. A delayed notification cannot withdraw a successor's checks. Only
// registration of a new runtime, under the operations lock, passes nil to drain
// a predecessor whose failure notice has not yet arrived.
func (pm *pluginManager) retireCheckPacks(id string, machine *lifecycle.PluginStateMachine) {
	if pm.checkPacks == nil {
		return
	}
	pm.recordsMu.RLock()
	owner := pm.checkPacks.owners[id]
	pm.recordsMu.RUnlock()
	if owner == nil || (machine != nil && owner.machine != machine) {
		return
	}
	owner.retire.Do(func() {
		<-owner.loaded
		pm.checkPacks.engine.LoadPacks(id, nil)
		pm.recordsMu.Lock()
		delete(pm.checkPacks.owners, id)
		pm.recordsMu.Unlock()
		pm.checkPacks.tell(id)
	})
}

// Neither bundle paths nor YAML and CEL diagnostics are safe log fields.
func (pm *pluginManager) warnCheckPacks(id string, files, issues int) {
	if pm.logger != nil {
		pm.logger.Warnw(context.Background(), "check pack admission rejected declarations",
			"pluginID", id, "rejectedFiles", files, "checkIssues", issues)
	}
}
