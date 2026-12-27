package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"os"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/instance"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// Optional interface keeps transactional fake boundaries narrow. Production's
// managed devserver implements this; no callback is inferred from build success.
type managedLifecycleObserver interface {
	LifecycleGeneration(id, source string) string
	RuntimeGeneration(id, source string) string
	NotifyPluginLifecycle(id, source, generation string, rpc, controllers bool, err error) bool
}

func (pm *pluginManager) managedGeneration(id, source string) string {
	if observer, ok := pm.devServerMgr.(managedLifecycleObserver); ok {
		return observer.LifecycleGeneration(id, source)
	}
	return ""
}

func (pm *pluginManager) managedRuntimeGeneration(id, source string) string {
	if observer, ok := pm.devServerMgr.(managedLifecycleObserver); ok {
		return observer.RuntimeGeneration(id, source)
	}
	return ""
}
func (pm *pluginManager) observeManagedLifecycle(id, source, generation string, rpc, controllers bool, err error) {
	if observer, ok := pm.devServerMgr.(managedLifecycleObserver); ok {
		observer.NotifyPluginLifecycle(id, source, generation, rpc, controllers, err)
	}
}

func verifyLifecycleRPC(backend plugintypes.PluginBackend, id string) error {
	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return fmt.Errorf("lifecycle RPC unavailable: %w", err)
	}
	client, ok := raw.(*lc.Client)
	if !ok {
		return fmt.Errorf("lifecycle client has unexpected type %T", raw)
	}
	return verifyLifecycleClient(client, id, backend.NegotiatedVersion())
}

func verifyLifecycleClient(client *lc.Client, id string, protocol int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := client.GetInfo(ctx)
	if err != nil {
		return fmt.Errorf("lifecycle GetInfo: %w", err)
	}
	if info.GetPluginId() != id {
		return fmt.Errorf("lifecycle plugin ID %q does not match %q", info.GetPluginId(), id)
	}
	if protocol != plugintypes.CurrentProtocolVersion || int(info.GetSdkProtocolVersion()) != protocol {
		return fmt.Errorf("lifecycle SDK protocol %d / negotiated %d does not match required %d", info.GetSdkProtocolVersion(), protocol, plugintypes.CurrentProtocolVersion)
	}
	health, err := client.HealthCheck(ctx)
	if err != nil {
		return fmt.Errorf("lifecycle HealthCheck: %w", err)
	}
	if health.GetStatus() != lifecyclepb.ServingStatus_SERVING_STATUS_SERVING {
		return fmt.Errorf("lifecycle backend not serving: %s", health.GetStatus())
	}
	_, err = client.GetCapabilities(ctx)
	if err != nil {
		return fmt.Errorf("lifecycle GetCapabilities: %w", err)
	}
	return nil
}

// ReloadManagedPlugin revalidates cancellation and exact managed source after
// acquiring the lifecycle lock; a queued old watcher cannot reload a rebound ID.
func (pm *pluginManager) ReloadManagedPlugin(ctx context.Context, id, source, generation string) (resultErr error) {
	// Deferred before the lock is taken, so it runs after the lock is released.
	defer func() {
		if resultErr == nil {
			pm.loadWaiting(id)
		} else {
			pm.loadWaiting()
		}
	}()
	lock := pm.pluginOpsLock(id)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if generation == "" || pm.managedGeneration(id, source) != generation {
		return fmt.Errorf("managed plugin source/generation changed")
	}
	pm.recordsMu.RLock()
	record := pm.records[id]
	pm.recordsMu.RUnlock()
	if record != nil && record.DevPath != source {
		return fmt.Errorf("installed plugin source changed")
	}
	waited := pm.endWaitingRecovery(id)
	_, err := pm.reloadPluginLocked(id)
	if err != nil && waited {
		pm.recoveryAbandoned(id, "the reload that took the recovery's place failed")
	}
	return err
}

// StopDevPlugin stops the canonical managed processes but retains the installed
// binding for list/get/start. The watcher is stopped before taking pluginOpsLock:
// a build callback may already be waiting for that lock.
func (pm *pluginManager) StopDevPlugin(id string) error {
	pm.recordsMu.RLock()
	expected := pm.records[id]
	pm.recordsMu.RUnlock()
	if expected == nil {
		return fmt.Errorf("plugin %q not found", id)
	}
	if !expected.DevMode {
		return fmt.Errorf("plugin %q is not a development plugin", id)
	}
	if expected.IDRefused != nil {
		// A plugin that the ID rule refuses never ran: there is nothing to stop, and it stays failed with the rule's sentence.
		return nil
	}
	if pm.devServerMgr != nil && pm.devServerMgr.IsManaged(id) {
		if err := pm.devServerMgr.StopDevServer(id); err != nil {
			return err
		}
	}
	lock := pm.pluginOpsLock(id)
	lock.Lock()
	defer lock.Unlock()
	pm.recordsMu.RLock()
	record := pm.records[id]
	pm.recordsMu.RUnlock()
	if record == nil || record.DevPath != expected.DevPath || !record.DevMode || (pm.devServerMgr != nil && pm.devServerMgr.IsManaged(id)) {
		return fmt.Errorf("plugin %q binding changed while stopping", id)
	}
	if record.Phase == lifecycle.PhaseStopped && record.Backend == nil {
		return nil
	}
	if pm.healthChecker != nil {
		pm.healthChecker.CancelRecovery(id)
	}
	pm.noteTurnedOff(id)
	var stopErr error
	if record.Phase == lifecycle.PhaseRunning {
		stopErr = pm.stopPlugin(record)
	}
	if err := errors.Join(stopErr, pm.shutdownPlugin(id, record)); err != nil {
		pm.storeFailedRecord(id, record, err)
		// The CLI of a development build maps the type of the first AppError of this error to its
		// exit code: it is the host's own failure to stop the plugin, whatever class the provider's
		// Close answered with, as it is for a reload (reloadPluginLocked).
		return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			fmt.Sprintf("Failed to stop plugin '%s'", id)).WithInstance(id)
	}
	stopped := *record
	stopped.Backend = nil
	stopped.Capabilities = nil
	stopped.UndeclaredCapabilities = nil
	stopped.ProtocolVersion = 0
	stopped.Phase = lifecycle.PhaseStopped
	stopped.LastError = ""
	pm.recordsMu.Lock()
	pm.records[id] = &stopped
	pm.recordsMu.Unlock()
	if stopped.StateMachine != nil {
		stopped.StateMachine.ForcePhase(lifecycle.PhaseStopped, "development plugin stopped")
	}
	return nil
}

// processMayRun says why a process of the plugin may still run, before anything of an interrupted installation is moved or erased (PIDTracker.MayRun).
func (pm *pluginManager) processMayRun(id string) error {
	if _, builtin := pm.builtin(id); builtin {
		return nil
	}
	if pm.pidTracker == nil {
		return errors.New("backend process ownership tracker unavailable")
	}
	return pm.pidTracker.MayRun(id)
}

func (pm *pluginManager) checkBackendRecovery(id string) error {
	if _, builtin := pm.builtin(id); builtin {
		return nil
	}
	if pm.pidTracker == nil {
		return fmt.Errorf("backend process ownership tracker unavailable")
	}
	env, err := instance.PluginEnvironment(pm.stateRoot.ResolvePath(""), id, os.Environ())
	if err != nil {
		return err
	}
	workspaceID := ""
	for _, entry := range env {
		if strings.HasPrefix(entry, "OMNIVIEW_WORKSPACE_ID=") {
			workspaceID = strings.TrimPrefix(entry, "OMNIVIEW_WORKSPACE_ID=")
		}
	}
	return pm.pidTracker.CheckAvailable(id, workspaceID)
}
