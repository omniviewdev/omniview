package plugin

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const (
	healthCheckInterval = 30 * time.Second
	// unreachableProbeInterval is how soon a plugin that could not be reached at all is probed again.
	unreachableProbeInterval = 2 * time.Second
	maxProbeFailures         = 3
	maxCrashRetries          = 3
	initialCrashBackoff      = 2 * time.Second
	maxCrashBackoff          = 30 * time.Second

	// maxTotalCrashes is the hard limit on total crash-recovery cycles per
	// plugin within crashBudgetWindow. This prevents infinite recovery loops
	// when a plugin keeps crashing immediately after being reloaded.
	maxTotalCrashes   = 5
	crashBudgetWindow = 5 * time.Minute
)

// crashBudget tracks the total number of crash-recovery cycles for a plugin
// within a sliding time window to prevent infinite recovery loops.
type crashBudget struct {
	count       int
	windowStart time.Time
	quarantined bool
}

// HealthChecker periodically checks the health of running plugins
// and triggers crash recovery when issues are detected.
type HealthChecker struct {
	logger          logging.Logger
	pm              *pluginManager
	mu              sync.Mutex
	recoveryStates  map[string]*CrashRecoveryState
	recoveryCancels map[string]context.CancelFunc
	crashBudgets    map[string]*crashBudget
	probeFailures   map[string]probeStreak
	// probingAgain holds the plugins whose quick probes run; retryInterval is the wait between two of them.
	probingAgain  map[string]bool
	retryInterval time.Duration
}

type probeStreak struct {
	probedCrash
	count int
}

// NewHealthChecker creates a new HealthChecker.
func NewHealthChecker(logger logging.Logger, pm *pluginManager) *HealthChecker {
	return &HealthChecker{
		logger:          logger.Named("HealthChecker"),
		pm:              pm,
		mu:              sync.Mutex{},
		recoveryStates:  make(map[string]*CrashRecoveryState),
		recoveryCancels: make(map[string]context.CancelFunc),
		crashBudgets:    make(map[string]*crashBudget),
		probeFailures:   make(map[string]probeStreak),
		probingAgain:    make(map[string]bool),
		retryInterval:   unreachableProbeInterval,
	}
}

// Start begins the periodic health check loop.
func (hc *HealthChecker) Start(ctx context.Context) {
	ticker := time.NewTicker(healthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-hc.pm.quit.processContext().Done():
			return
		case <-ticker.C:
			hc.checkAll()
		}
	}
}

// checkAll iterates over all loaded plugins and checks their health.
func (hc *HealthChecker) checkAll() {
	// Collect candidate IDs under the records lock, then probe without holding
	// it: Healthy() can be an RPC to the plugin.
	var probes []string
	hc.pm.recordsMu.RLock()
	for id, record := range hc.pm.records {
		if record.Phase != lifecycle.PhaseRunning {
			continue
		}
		// UI-only plugins have no process to check.
		if record.Backend == nil && !record.Metadata.HasBackendCapabilities() {
			continue
		}
		probes = append(probes, id)
	}
	hc.pm.recordsMu.RUnlock()

	for _, id := range probes {
		if hc.pm.quit.started.Load() {
			return
		}
		// Skip if recovery is already in progress for this plugin.
		hc.mu.Lock()
		_, recovering := hc.recoveryStates[id]
		hc.mu.Unlock()
		if recovering {
			continue
		}
		// Reacquire the pair together so replacements made after collection are
		// probed now, while later replacements remain fenced from the result.
		hc.pm.recordsMu.RLock()
		record := hc.pm.records[id]
		if record == nil || record.Phase != lifecycle.PhaseRunning ||
			(record.Backend == nil && !record.Metadata.HasBackendCapabilities()) {
			hc.pm.recordsMu.RUnlock()
			continue
		}
		backend, source := record.Backend, record.DevPath
		hc.pm.recordsMu.RUnlock()

		if !hc.checkPlugin(id, source, record, backend) {
			hc.logger.Warnw(hc.pm.ctx, "plugin health check failed, triggering recovery",
				"pluginID", id)
			go hc.pm.handleProbedCrash(id, record, backend)
		}
	}
}

// checkPlugin checks the health of a single running plugin using its Backend.
// Returns false only when recovery should be triggered.
func (hc *HealthChecker) checkPlugin(id, source string, record *plugintypes.PluginRecord, backend plugintypes.PluginBackend) bool {
	started := time.Now()
	generation := hc.pm.managedRuntimeGeneration(id, source)
	healthy, reason, probeErr := probePlugin(id, generation, backend)
	hc.observeProbe(id, started, healthy, reason, probeErr)
	external, isExternal := backend.(*plugintypes.ExternalBackend)
	if healthy {
		if isExternal {
			hc.recordProbe(id, record, external, true)
		}
		return true
	}
	if probeErr == nil {
		return false
	}
	// Managed verification also checks identity, protocol and serving
	// status. Do not defer a definitive rejection.
	code := status.Code(probeErr)
	retryable := generation == "" || code == codes.DeadlineExceeded || code == codes.Unavailable
	if isExternal && retryable && !external.ProcessExited() && !hc.recordProbe(id, record, external, false) {
		if generation == "" && code == codes.Unavailable {
			hc.probeAgainSoon(id, record, external)
		}
		return true
	}
	if generation == "" {
		return false
	}
	crash := &probedCrash{record: record, backend: backend, reported: false}
	if unlock := hc.pm.lockProbedCrash(id, crash, lifecycle.PhaseRunning); unlock != nil {
		hc.pm.observeManagedLifecycle(id, source, generation, false, false, probeErr)
		unlock()
	}
	return false
}

// observeProbe counts a health probe, and says of a failed one why.
func (hc *HealthChecker) observeProbe(id string, started time.Time, healthy bool, reason string, probeErr error) {
	elapsed := time.Since(started)
	ctx := hc.pm.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	outcome := lifecycleSuccess
	if !healthy {
		outcome = lifecycleFailure
	}
	telemetry.RecordPluginHealthProbe(ctx, id, outcome, elapsed)
	if healthy {
		return
	}
	_, span := tracer.Start(ctx, "plugin.HealthCheck",
		trace.WithTimestamp(started),
		trace.WithAttributes(
			attribute.String("plugin_id", id),
			attribute.String("outcome", outcome),
			attribute.String("reason", reason),
		))
	if probeErr != nil {
		telemetryutil.RecordError(span, probeErr)
	}
	span.End()
	hc.logger.Debugw(ctx, "plugin health probe failed", "pluginID", id, "reason", reason,
		"errorClass", telemetryutil.ErrorClass(probeErr), "durationMs", elapsed.Milliseconds())
}

// probeAgainSoon probes a plugin that could not be reached again after retryInterval, and again, until it answers or
// its streak of failures is complete: a crash that the process's exit does not show is then noticed in seconds and not
// after maxProbeFailures periods. Only the failure to reach it counts here. A probe that times out, or that the plugin
// answers as not serving, ends these and leaves the plugin to the periodic probes, so a plugin that is only slow is
// recovered no sooner than by those.
func (hc *HealthChecker) probeAgainSoon(id string, record *plugintypes.PluginRecord, backend *plugintypes.ExternalBackend) {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if hc.probingAgain[id] {
		return
	}
	hc.probingAgain[id] = true
	stop := hc.pm.quit.processContext().Done()
	go func() {
		defer func() {
			hc.mu.Lock()
			defer hc.mu.Unlock()
			delete(hc.probingAgain, id)
		}()
		for {
			select {
			case <-stop:
				return
			case <-time.After(hc.retryInterval):
			}
			if !hc.probeAgain(id, record, backend) {
				return
			}
		}
	}()
}

// probeAgain makes one quick probe, starts the recovery where it is the last one needed, and tells whether another is to
// follow.
func (hc *HealthChecker) probeAgain(
	id string, record *plugintypes.PluginRecord, backend *plugintypes.ExternalBackend,
) bool {
	hc.pm.recordsMu.RLock()
	current := hc.pm.records[id] == record && record.Backend == backend && record.Phase == lifecycle.PhaseRunning
	hc.pm.recordsMu.RUnlock()
	if !current || hc.pm.quit.started.Load() {
		return false
	}
	started := time.Now()
	healthy, reason, err := probePlugin(id, "", backend)
	hc.observeProbe(id, started, healthy, reason, err)
	if healthy {
		hc.recordProbe(id, record, backend, true)
		return false
	}
	// A process that has been reaped meanwhile is gone for certain: it needs no further failure.
	if !backend.ProcessExited() {
		if status.Code(err) != codes.Unavailable {
			return false
		}
		if !hc.recordProbe(id, record, backend, false) {
			return true
		}
	}
	hc.logger.Warnw(hc.pm.ctx, "plugin cannot be reached, triggering recovery", "pluginID", id)
	go hc.pm.handleProbedCrash(id, record, backend)
	return false
}

// Only periodic and quick probes count. A late failure must not displace the streak of
// a replacement, even when the manager reused the record.
func (hc *HealthChecker) recordProbe(id string, record *plugintypes.PluginRecord, backend *plugintypes.ExternalBackend, healthy bool) bool {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	hc.pm.recordsMu.RLock()
	defer hc.pm.recordsMu.RUnlock()
	if hc.pm.records[id] != record || record.Backend != backend || record.Phase != lifecycle.PhaseRunning {
		return false
	}
	if healthy {
		delete(hc.probeFailures, id)
		return false
	}
	pair := probedCrash{record: record, backend: backend}
	streak := hc.probeFailures[id]
	if streak.probedCrash != pair {
		streak = probeStreak{probedCrash: pair, count: 0}
	}
	streak.count++
	hc.probeFailures[id] = streak
	return streak.count == maxProbeFailures
}

// probePlugin runs the health probe. On failure, reason is one of no_backend,
// lifecycle_rpc or unhealthy.
func probePlugin(id, generation string, backend plugintypes.PluginBackend) (bool, string, error) {
	if generation != "" && backend != nil {
		if err := verifyLifecycleRPC(backend, id); err != nil {
			return false, "lifecycle_rpc", err
		}
		return true, "", nil
	}

	if backend == nil {
		// No record or no backend — cannot verify health, assume unhealthy.
		return false, "no_backend", nil
	}

	if external, ok := backend.(*plugintypes.ExternalBackend); ok {
		healthy, err := external.ProbeHealth()
		if err != nil {
			return false, "lifecycle_rpc", err
		}
		if !healthy {
			return false, "unhealthy", nil
		}
		return true, "", nil
	}
	if !backend.Healthy() {
		return false, "unhealthy", nil
	}
	return true, "", nil
}

// CrashRecoveryState tracks exponential backoff for a single plugin.
type CrashRecoveryState struct {
	Attempts    int
	NextBackoff time.Duration
	LastAttempt time.Time
	owner       context.Context
	// owned is the record that the recovery reloads: the one a failed reload left, whoever made it. The plugin's lifecycle lock guards it.
	owned *recoveryRecord
}

// CancelRecovery cancels any in-progress crash recovery goroutine for the given plugin.
// This should be called when a plugin is uninstalled to prevent recovery loops.
func (hc *HealthChecker) CancelRecovery(pluginID string) bool {
	hc.mu.Lock()
	defer hc.mu.Unlock()

	cancel, running := hc.recoveryCancels[pluginID]
	if running {
		cancel()
		delete(hc.recoveryCancels, pluginID)
	}
	delete(hc.recoveryStates, pluginID)
	delete(hc.crashBudgets, pluginID)
	delete(hc.probeFailures, pluginID)
	return running
}

// ResetBudget clears the crash budget and recovery state for a plugin.
// This should be called when the user manually triggers a reload so that
// the plugin gets fresh retry attempts instead of being immediately
// rejected by an exhausted budget from a prior crash cycle.
func (hc *HealthChecker) ResetBudget(pluginID string) {
	hc.mu.Lock()
	defer hc.mu.Unlock()

	delete(hc.crashBudgets, pluginID)
	delete(hc.probeFailures, pluginID)
	delete(hc.recoveryStates, pluginID)
}

// IsInCrashCycle returns true if the plugin has already crashed at least once
// within the current budget window. Used by HandlePluginCrash to suppress
// repeated "plugin/crash" notifications during crash-recover-crash loops.
func (hc *HealthChecker) IsInCrashCycle(pluginID string) bool {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	cb := hc.crashBudgets[pluginID]
	if cb == nil {
		return false
	}
	if time.Since(cb.windowStart) > crashBudgetWindow {
		return false
	}
	return cb.count > 0
}

// crashBackoff is the wait before the first reload after the nth crash within crashBudgetWindow. A crash is noticed at
// once, so the wait grows across crashes, not only across failed reloads: the budget lasts minutes, and a short outage
// that makes a plugin crash does not spend it.
func crashBackoff(n int) time.Duration {
	wait := initialCrashBackoff
	for ; n > 1 && wait < maxCrashBackoff; n-- {
		wait *= 4
	}
	return min(wait, maxCrashBackoff)
}

// beginRecoveryAttempt records a new recovery attempt in state and returns the
// backoff to wait and the attempt number. When the maximum number of attempts
// has been reached it marks the plugin as failed and returns the notice to
// deliver after the caller releases the lifecycle lock.
func (hc *HealthChecker) beginRecoveryAttempt(
	pluginID string,
	state *CrashRecoveryState,
) (time.Duration, int, bool, lifecycle.TransitionNotice) {
	hc.mu.Lock()
	if state.Attempts >= maxCrashRetries {
		hc.logger.Errorw(hc.pm.ctx, "max crash recovery attempts reached",
			"pluginID", pluginID, "attempts", state.Attempts)

		// Mark the plugin record as failed if we have one.
		notice := hc.markFailedLocked(pluginID, "max crash recovery attempts reached", "max retries exhausted")
		hc.mu.Unlock()
		return 0, 0, false, notice
	}

	backoff := state.NextBackoff
	state.Attempts++
	state.LastAttempt = time.Now()
	state.NextBackoff *= 2
	if state.NextBackoff > maxCrashBackoff {
		state.NextBackoff = maxCrashBackoff
	}
	attempt := state.Attempts
	hc.mu.Unlock()
	return backoff, attempt, true, lifecycle.TransitionNotice{}
}

// consumeCrashBudgetLocked counts a crash against the plugin's crash budget and
// reports whether the budget is now exhausted. Must be called with hc.mu held.
func (hc *HealthChecker) consumeCrashBudgetLocked(pluginID string) bool {
	cb := hc.crashBudgets[pluginID]
	if cb == nil {
		cb = &crashBudget{count: 0, windowStart: time.Now()}
		hc.crashBudgets[pluginID] = cb
	}
	// Reset the window if enough time has passed since first crash.
	if time.Since(cb.windowStart) > crashBudgetWindow {
		cb.count = 0
		cb.windowStart = time.Now()
		cb.quarantined = false
	}
	cb.count++
	if cb.count <= maxTotalCrashes {
		return false
	}
	hc.logger.Errorw(hc.pm.ctx, "crash budget exhausted — plugin keeps crashing, giving up",
		"pluginID", pluginID, "totalCrashes", cb.count, "window", crashBudgetWindow)
	return true
}

// markFailedLocked marks the plugin record (if any) as failed with lastError,
// forcing its state machine to PhaseFailed with reason. Must be called with hc.mu
// held; it takes pm.recordsMu itself (lock order: hc.mu, then pm.recordsMu).
func (hc *HealthChecker) markFailedLocked(pluginID, lastError, reason string) lifecycle.TransitionNotice {
	hc.pm.recordsMu.Lock()
	defer hc.pm.recordsMu.Unlock()
	if record, ok := hc.pm.records[pluginID]; ok {
		budget := hc.crashBudgets[pluginID]
		if budget == nil {
			budget = &crashBudget{windowStart: time.Now()}
			hc.crashBudgets[pluginID] = budget
		}
		if !budget.quarantined {
			budget.quarantined = true
			telemetry.RecordPluginQuarantine(telemetry.WithPlugin(context.Background(), pluginID))
		}
		record.Phase = lifecycle.PhaseFailed
		record.LastError = lastError
		if record.StateMachine != nil {
			return record.StateMachine.CollectForcedPhase(lifecycle.PhaseFailed, reason)
		}
	}
	return lifecycle.TransitionNotice{}
}

// handleCrashWithBackoff recovers the generation that crashed, with exponential backoff.
// Uses an iterative loop instead of recursion to avoid stack growth.
func (hc *HealthChecker) handleCrashWithBackoff(pluginID string, expected *probedCrash) {
	unlock := hc.pm.lockProbedCrash(pluginID, expected, lifecycle.PhaseRecovering)
	if unlock == nil {
		return
	}
	hc.pm.recordsMu.RLock()
	record := expected.record
	recoveryOptions := new(LoadPluginOptions)
	recoveryOptions.ExistingState = &plugintypes.PluginStateRecord{ //nolint:exhaustruct // The load reads the rest from the plugin's files.
		ID: record.ID, Enabled: record.Enabled, DevMode: record.DevMode, DevPath: record.DevPath,
		ReleaseChannel: record.ReleaseChannel, InstalledAt: record.InstalledAt,
		ArchiveProvenance: record.ArchiveProvenance,
	}
	hc.pm.recordsMu.RUnlock()
	hc.mu.Lock()
	if hc.pm.quit.started.Load() {
		hc.mu.Unlock()
		unlock()
		return
	}

	// Enforce a global crash budget to prevent infinite recovery cycles.
	// If a plugin keeps crashing immediately after recovery, the per-cycle
	// maxCrashRetries would reset each time. The budget tracks total crashes
	// across all cycles within a time window.
	if hc.consumeCrashBudgetLocked(pluginID) {
		notice := hc.markFailedLocked(pluginID, "plugin keeps crashing (crash budget exhausted)", "crash budget exhausted")
		hc.mu.Unlock()
		unlock()
		notice.Notify()
		hc.pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{
			PluginID: pluginID,
			Error:    "crash budget exhausted — too many crashes in a short time",
		})
		return
	}

	state, ok := hc.recoveryStates[pluginID]
	if !ok {
		state = &CrashRecoveryState{
			Attempts:    0,
			LastAttempt: time.Time{},
			NextBackoff: crashBackoff(hc.crashBudgets[pluginID].count),
		}
		hc.recoveryStates[pluginID] = state
	}

	// Guard against nil manager context.
	if hc.pm.ctx == nil {
		hc.logger.Errorw(context.Background(), "cannot start crash recovery: manager context is nil", "pluginID", pluginID)
		delete(hc.recoveryStates, pluginID)
		hc.mu.Unlock()
		unlock()
		return
	}

	// Create a cancellable context for this recovery loop.
	// CancelRecovery() will cancel it if the plugin is uninstalled.
	ctx, cancel := context.WithCancel(hc.pm.ctx)
	// Cancel any previous recovery goroutine for this plugin.
	if prevCancel, exists := hc.recoveryCancels[pluginID]; exists {
		prevCancel()
	}
	state.owner = ctx
	state.owned = &recoveryRecord{record: expected.record, backend: expected.backend, phase: lifecycle.PhaseRecovering}
	hc.recoveryCancels[pluginID] = cancel
	hc.mu.Unlock()
	unlock()

	defer func() {
		hc.mu.Lock()
		// A newer recovery may have reused the state.
		if hc.recoveryStates[pluginID] == state && state.owner == ctx {
			delete(hc.recoveryStates, pluginID)
			delete(hc.recoveryCancels, pluginID)
		}
		hc.mu.Unlock()
		cancel()
	}()

	for {
		// Check if cancelled (plugin uninstalled).
		select {
		case <-ctx.Done():
			hc.logger.Infow(ctx, "crash recovery cancelled", "pluginID", pluginID)
			return
		default:
		}

		unlock = hc.lockRecoveryRecord(pluginID, state)
		if unlock == nil {
			return
		}
		if ctx.Err() != nil {
			unlock()
			return
		}
		backoff, attempt, proceed, notice := hc.beginRecoveryAttempt(pluginID, state)
		unlock()
		if !proceed {
			notice.Notify()
			hc.pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{
				PluginID: pluginID,
				Error:    "max crash recovery attempts reached",
			})
			return
		}

		hc.mu.Lock()
		budgetRemaining := maxTotalCrashes
		if cb := hc.crashBudgets[pluginID]; cb != nil {
			budgetRemaining = max(0, maxTotalCrashes-cb.count)
		}
		hc.mu.Unlock()
		attemptCtx, attemptSpan := hc.pm.lifecycleStart("plugin.RecoveryAttempt", pluginID,
			attribute.Int("attempt", attempt),
			attribute.Int64("backoff_ms", backoff.Milliseconds()),
			attribute.Int("budget_remaining", budgetRemaining))
		endAttempt := func(err error) { lifecycleEnd(attemptSpan, err) }

		hc.logger.Infow(hc.pm.ctx, "waiting before crash recovery attempt",
			"pluginID", pluginID,
			"attempt", attempt,
			"backoff", backoff,
		)

		// Context-aware sleep: cancel recovery if the plugin is uninstalled
		// or the manager is shutting down.
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			hc.logger.Infow(ctx, "crash recovery cancelled during backoff", "pluginID", pluginID)
			endAttempt(ctx.Err())
			return
		}

		unbindAttempt := hc.pm.lifecycleBind(attemptCtx, pluginID)
		var err error
		unlock = hc.lockRecoveryRecord(pluginID, state)
		if unlock == nil {
			attemptSpan.AddEvent("recovery.superseded")
			unbindAttempt()
			endAttempt(context.Canceled)
			return
		}
		if ctx.Err() != nil {
			unlock()
			unbindAttempt()
			endAttempt(ctx.Err())
			return
		}
		if state.owned.record == nil {
			if err = hc.pm.guardArchiveRecovery(pluginID); err == nil {
				_, err = hc.pm.loadPluginLocked(pluginID, recoveryOptions)
			}
		} else {
			_, err = hc.pm.recoveryReload(pluginID, expected)
		}
		if err != nil {
			state.owned = hc.recordNow(pluginID)
		}
		unlock()
		unbindAttempt()
		endAttempt(err)
		if err != nil {
			telemetryutil.LogError(hc.pm.ctx, hc.logger, logging.LevelError, "crash recovery attempt failed", err,
				"pluginID", pluginID, "attempt", attempt, "errorClass", telemetryutil.ErrorClass(err))
			hc.pm.loadWaiting() // The attempt may have started an owner on its way.
			if hc.refusedForGood(pluginID, err) {
				return
			}
			continue
		}

		// Success — the deferred cleanup resets the state.
		hc.logger.Infow(hc.pm.ctx, "plugin recovered after crash",
			"pluginID", pluginID, "attempts", attempt)

		hc.pm.emitter.Emit(EventRecovered, PluginErrorPayload{PluginID: pluginID})
		hc.pm.loadWaiting(pluginID)
		return
	}
}

// recovering reports whether a recovery loop owns the plugin now.
func (hc *HealthChecker) recovering(pluginID string) bool {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	_, running := hc.recoveryCancels[pluginID]
	return running
}

// refusedForGood reports whether a failed recovery attempt ends the recovery, and says so: a plugin the host refused by protocol number (a typed IncompatibleError) speaks a protocol this host does not run, and the next
// attempt would read the same number from the same process, so no attempt, backoff or timer follows. The plugin keeps the failed record the refused load stored, with its facts; EventCrashRecoveryFailed carries the host's
// own sentence for the refusal, which is composed from two numbers and holds no word of the plugin's or go-plugin's.
func (hc *HealthChecker) refusedForGood(pluginID string, err error) bool {
	if errors.Is(err, errUnknownDetectedCapability) {
		// The process will report the same name again. The plugin keeps the failed record the refused load stored, with its reason.
		hc.logger.Errorw(hc.pm.ctx, "crash recovery stopped: the plugin reports a capability this host does not know",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
		hc.pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{PluginID: pluginID, Error: errUnknownDetectedCapability.Error()})
		return true
	}
	facts, refused := plugintypes.IncompatibilityOf(err)
	if !refused {
		return false
	}
	sentence := facts.String()
	var typed *plugintypes.IncompatibleError
	if errors.As(err, &typed) {
		sentence = typed.Error()
	}
	hc.logger.Errorw(hc.pm.ctx, "crash recovery stopped: the plugin is not compatible with this host",
		"pluginID", pluginID, "pluginProtocol", facts.PluginProtocol, "byContract", facts.Contract)
	hc.pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{PluginID: pluginID, Error: sentence})
	return true
}

// recoveryRecord identifies the exact lifecycle state left by a failed reload.
// A nil record is also tracked, so a later replacement is never adopted.
type recoveryRecord struct {
	record  *plugintypes.PluginRecord
	backend plugintypes.PluginBackend
	phase   lifecycle.PluginPhase
}

// recordNow is the record of the plugin as it is. The caller holds the plugin's lifecycle lock.
func (hc *HealthChecker) recordNow(id string) *recoveryRecord {
	hc.pm.recordsMu.RLock()
	defer hc.pm.recordsMu.RUnlock()
	now := &recoveryRecord{record: hc.pm.records[id], backend: nil, phase: ""}
	if now.record != nil {
		now.backend, now.phase = now.record.Backend, now.record.Phase
	}
	return now
}

// waiting is the recovery that waits to reload the plugin as it is now, nil if there is none. The caller holds the plugin's lifecycle lock.
func (hc *HealthChecker) waiting(id string) *CrashRecoveryState {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	state := hc.recoveryStates[id]
	if state == nil || state.owned == nil || hc.recoveryCancels[id] == nil || !hc.owns(id, state.owned) {
		return nil
	}
	return state
}

// lockRecoveryRecord takes the plugin's lifecycle lock for the recovery that state is of, while the record is still the one it owns.
func (hc *HealthChecker) lockRecoveryRecord(id string, state *CrashRecoveryState) func() {
	lock := hc.pm.pluginOpsLock(id)
	lock.Lock()
	if !hc.owns(id, state.owned) {
		lock.Unlock()
		return nil
	}
	return lock.Unlock
}

func (hc *HealthChecker) owns(id string, expected *recoveryRecord) bool {
	if expected.backend != nil && !reflect.TypeOf(expected.backend).Comparable() {
		return false
	}
	hc.pm.recordsMu.RLock()
	defer hc.pm.recordsMu.RUnlock()
	record := hc.pm.records[id]
	// A record that a failed reload removed stays removed; one that is there is matched by its load.
	current := record == expected.record || sameLoad(record, expected.record)
	if current && record != nil {
		current = record.Backend == expected.backend && record.Phase == expected.phase
	}
	return current
}
