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

// awaitLeftovers lists as starting each held plugin whose installation waits only for a process, and ends its installation once that process has ended. It is called when the start has listed and loaded the rest.
func (pm *pluginManager) awaitLeftovers(ctx context.Context, blocked map[string]bool) {
	for id := range blocked {
		pm.recordsMu.RLock()
		held := pm.records[id]
		pm.recordsMu.RUnlock()
		if held == nil || held.InterruptedProcess == nil {
			continue
		}
		var there *processStillThereError
		var process *devcontract.ProcessIdentity
		if err := pm.processMayRun(id); errors.As(err, &there) && there.cause == nil {
			process = &there.record
		} else if err != nil {
			continue // What cannot be looked at cannot be waited for.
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

// leftoverContext bounds one wait.
func (pm *pluginManager) leftoverContext(parent context.Context) (context.Context, context.CancelFunc) {
	if pm.leftoverBound != nil {
		return pm.leftoverBound(parent)
	}
	return context.WithTimeout(parent, leftoverProcessGrace)
}

// recoverOnceGone ends the installation of id once process, when there is one, has ended within waitCtx. held is the plugin as the start held it back, which it goes back to being where the installation cannot be ended.
func (pm *pluginManager) recoverOnceGone(ctx, waitCtx context.Context, id string, process *devcontract.ProcessIdentity, held *plugintypes.PluginRecord) {
	var waitErr error
	if process != nil {
		await := devsession.AwaitProcessEnd
		if pm.leftoverEnd != nil {
			await = pm.leftoverEnd
		}
		// The system's word that this very process ended is proof: its process table can list it a moment longer.
		if waitErr = await(waitCtx, *process); waitErr == nil {
			waitErr = pm.pidTracker.Ended(*process)
		}
	}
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
