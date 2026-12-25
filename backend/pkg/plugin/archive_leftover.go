package plugin

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// A host that is opened again right after it died can find the plugin process it left still ending. The start does not move anything while that process is there, and does not hold its plugin back on it at once
// either: it waits for that process, apart from the rest of the start, and ends the installation when the process has ended. Only a process that outlasts the wait leaves its plugin held back.

// leftoverProcessGrace is how long that wait lasts.
const leftoverProcessGrace = 5 * time.Second

// awaitLeftovers lists as starting each held plugin whose installation stopped at a process, and ends its installation once that process has ended. It is called when the start has listed and loaded the rest.
func (pm *pluginManager) awaitLeftovers(ctx context.Context, left map[string]*processStillThereError) {
	for id, stopped := range left {
		pm.recordsMu.RLock()
		held := pm.records[id]
		pm.recordsMu.RUnlock()
		// A marker that can no longer be read leaves nothing that is held on it, and nothing to end.
		if held == nil || held.Interrupted == "" {
			continue
		}
		process, waitable := pm.processToWaitFor(id, stopped)
		if !waitable {
			continue
		}
		waiting := *held
		waiting.Phase, waiting.LastError, waiting.Interrupted, waiting.InterruptedProcess = lifecycle.PhaseStarting, "", "", nil
		pm.recordsMu.Lock()
		pm.records[id] = &waiting
		pm.recordsMu.Unlock()
		if waiting.StateMachine != nil {
			waiting.StateMachine.ForcePhase(waiting.Phase, "waiting for a plugin process that was left to end")
		}
		// The wait begins now, before the start goes on.
		waitCtx, cancel := pm.leftoverContext(ctx)
		pm.leftoverWaits.Go(func() {
			defer cancel()
			pm.recoverOnceGone(ctx, waitCtx, id, process, held)
		})
	}
}

// processToWaitFor is the running process to wait for before the installation of id is ended, or none where no process runs by now. One that could not be looked at is asked after once more; where it still
// cannot be, there is nothing to wait for and the plugin stays held.
func (pm *pluginManager) processToWaitFor(id string, stopped *processStillThereError) (*devcontract.ProcessIdentity, bool) {
	if stopped.cause != nil {
		err := pm.processMayRun(id)
		if err == nil {
			return nil, true
		}
		if !errors.As(err, &stopped) || stopped.cause != nil {
			return nil, false
		}
	}
	return &stopped.record, true
}

// awaitProcesses waits, within ctx, for process to end, and then for every other process that the plugin left.
func (pm *pluginManager) awaitProcesses(ctx context.Context, id string, process *devcontract.ProcessIdentity) error {
	await := devsession.AwaitProcessEnd
	if pm.leftoverEnd != nil {
		await = pm.leftoverEnd
	}
	for process != nil {
		if err := await(ctx, *process); err != nil {
			return err
		}
		// The system's word that this very process ended is proof: its process table can list it a moment longer.
		if err := pm.pidTracker.Ended(*process); err != nil {
			return err
		}
		process = pm.runningLeftover(id)
	}
	return nil
}

// runningLeftover is a process of the plugin that is running, or none. One that cannot be looked at cannot be waited for.
func (pm *pluginManager) runningLeftover(id string) *devcontract.ProcessIdentity {
	var there *processStillThereError
	if !errors.As(pm.processMayRun(id), &there) || there.cause != nil {
		return nil
	}
	return &there.record
}

// leftoverContext bounds one wait.
func (pm *pluginManager) leftoverContext(parent context.Context) (context.Context, context.CancelFunc) {
	if pm.leftoverBound != nil {
		return pm.leftoverBound(parent)
	}
	return context.WithTimeout(parent, leftoverProcessGrace)
}

// recoverOnceGone ends the installation of id once process, and any other that the plugin left, have ended within waitCtx. held is the plugin as the start held it back, which it goes back to being where the installation cannot be ended.
func (pm *pluginManager) recoverOnceGone(ctx, waitCtx context.Context, id string, process *devcontract.ProcessIdentity, held *plugintypes.PluginRecord) {
	waitErr := pm.awaitProcesses(waitCtx, id, process)
	// A host that is quitting leaves the installation to the next start.
	if ctx.Err() != nil || pm.quit.started.Load() {
		return
	}
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	recovery, err := pm.readArchiveRecovery(id)
	if err == nil && recovery == nil {
		return // A person ended it meanwhile.
	}
	// The recovery looks at the process itself. A wait that ended in an error says nothing of it, and the process may have ended just then.
	if err == nil {
		err = pm.finishArchiveRecovery(recovery)
	}
	if err != nil {
		telemetryutil.LogError(ctx, pm.logger, logging.LevelWarn, "interrupted installation was not recovered", errors.Join(waitErr, err), "pluginID", id)
		pm.holdAgain(recovery, held)
		return
	}
	if state := pm.releaseHeld(id); state != nil {
		pm.startRecovered(ctx, *state)
	}
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: id})
}

// holdAgain lists the plugin as held back, with what a person can do now.
func (pm *pluginManager) holdAgain(recovery *archiveRecovery, held *plugintypes.PluginRecord) {
	again := *held
	if recovery != nil {
		pm.describeHeld(&again, recovery)
	} else if runningErr := pm.processMayRun(held.ID); runningErr != nil {
		again.InterruptedProcess = interruptedProcess(runningErr)
	}
	pm.recordsMu.Lock()
	pm.records[held.ID] = &again
	pm.recordsMu.Unlock()
	if again.StateMachine != nil {
		again.StateMachine.ForcePhase(again.Phase, again.LastError)
	}
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: held.ID})
}
