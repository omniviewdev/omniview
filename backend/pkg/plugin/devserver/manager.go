package devserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/themepack"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// PluginRef is the minimal interface for reading plugin info.
// This avoids importing the plugin package (which would cause circular deps).
type PluginRef interface {
	GetDevPluginInfo(pluginID string) (devMode bool, devPath string, err error)
}

// PluginReloader is the interface for reloading plugins after Go rebuild.
type PluginReloader interface {
	ReloadPlugin(id string) error
}

// developable reports whether a source declares anything development serves:
// a UI (Vite), a backend (the Go watcher), or declarative data read by the host.
func developable(metadata *config.PluginMeta) bool {
	return metadata.HasUICapabilities() || metadata.HasBackendCapabilities() || metadata.IsDataOnly()
}

// DevServerManager manages dev server instances for plugins in development mode.
// It is exposed as a Wails binding. All public methods are callable from the frontend.
type DevServerManager struct {
	app       *application.App
	ctx       context.Context
	logger    logging.Logger
	mu        sync.RWMutex
	instances map[string]*DevServerInstance // pluginID -> instance
	// stop stops an instance (inst.Stop): a field so that a test can look at the manager while a stop is in progress.
	stop     func(*DevServerInstance) error
	stopping map[string]*DevServerInstance // pluginID -> an instance that StopDevServer is stopping: not in instances, its servers may still answer
	// retired is the last instance of each plugin that stopped or failed to
	// start: its output and the problems of a failed start stay readable, and
	// the plugin's next instance numbers its lines after its last.
	retired                   map[string]*DevServerInstance
	ports                     *PortAllocator
	pluginRef                 PluginRef
	pluginReloader            PluginReloader
	themeProblems             func(string) []Problem
	settingsProvider          pkgsettings.Provider
	pluginsRoot               *appstate.ScopedRoot // scoped to ~/.omniview/plugins
	stateRoot                 *appstate.ScopedRoot
	buildEnvironment          []string
	workspace                 *devcontract.ResolvedWorkspace
	disableDependencyWatching bool
	operations                sync.Map
	pnpmCommands              map[string]PNPMCommand
	processSupervisor         *devsession.ProcessBridgeClient

	// Log lines travel to the windows in batches (flushLogs): pendingLogs waits
	// for logTimer, and logEmitMu keeps the batches in the order they were taken.
	logMu       sync.Mutex
	logEmitMu   sync.Mutex
	pendingLogs []LogEntry
	logTimer    *time.Timer
}

const (
	// logBatchWindow is how long a log line waits for others to travel with.
	logBatchWindow = 50 * time.Millisecond
	// logBatchMax sends a batch at once when it holds this many lines.
	logBatchMax = 500
)

// NewDevServerManager creates a new DevServerManager. Call Initialize() with the Wails
// context before using any other methods.
func NewDevServerManager(
	logger logging.Logger,
	stateRoot *appstate.ScopedRoot,
	pluginsRoot *appstate.ScopedRoot,
	pluginRef PluginRef,
	pluginReloader PluginReloader,
	settingsProvider pkgsettings.Provider,
) *DevServerManager {
	return &DevServerManager{
		app:              nil,                  // set by ServiceStartup
		ctx:              context.Background(), // replaced by ServiceStartup
		logger:           logger.Named("DevServerManager"),
		mu:               sync.RWMutex{},
		instances:        make(map[string]*DevServerInstance),
		stopping:         make(map[string]*DevServerInstance),
		retired:          make(map[string]*DevServerInstance),
		stop:             (*DevServerInstance).Stop,
		ports:            NewPortAllocator(stateRoot),
		pluginRef:        pluginRef,
		pluginReloader:   pluginReloader,
		settingsProvider: settingsProvider,
		pluginsRoot:      pluginsRoot,
		stateRoot:        stateRoot,
	}
}

// ServiceStartup is called during Wails v3 service startup. It stores the
// application reference and starts the external plugin watcher.
func (m *DevServerManager) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	m.app = application.Get()
	m.ctx = ctx

	// Kill any stale Vite dev server processes left over from a previous
	// unclean shutdown (crash, SIGKILL, etc.). These zombie node processes
	// hold ports in our allocated range and prevent new dev servers from
	// starting.
	m.ports.CleanupStaleProcesses(m.ctx, m.logger)

	m.logger.Infow(ctx, "DevServerManager initialized")
	return nil
}

// ServiceShutdown stops all owned managed dev server instances.
func (m *DevServerManager) ServiceShutdown() error {
	m.logger.Infow(context.Background(), "DevServerManager shutting down")

	m.mu.RLock()
	ids := make([]string, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()

	var shutdownErr error
	for _, id := range ids {
		if err := m.StopDevServer(id); err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
			telemetryutil.LogError(context.Background(), m.logger, logging.LevelError, "error stopping dev server during shutdown", err,
				"pluginID", id)
		}
	}

	// SavePIDs removes only records whose owned stop was confirmed; unresolved
	// ownership survives shutdown for the retained supervisor/recovery path.
	shutdownErr = errors.Join(shutdownErr, m.ports.SavePIDs())
	if m.processSupervisor != nil {
		m.processSupervisor.Close()
	}
	m.logger.Infow(context.Background(), "DevServerManager shutdown complete")
	return shutdownErr
}

// ============================================================================
// Wails-bound methods (callable from frontend)
// ============================================================================

// StartDevServer starts a managed dev server for the given plugin. This spawns
// a Vite dev server process and a Go file watcher. The plugin must already be
// loaded in dev mode (DevMode=true, DevPath set).
//
// Returns the initial DevServerState.
func (m *DevServerManager) StartDevServer(pluginID string) (DevServerState, error) {
	l := m.logger.With(logging.Any("method", "StartDevServer"), logging.Any("pluginID", pluginID))
	l.Infow(context.Background(), "starting dev server")

	// Look up the plugin to get DevPath.
	devMode, devPath, err := m.pluginRef.GetDevPluginInfo(pluginID)
	if err != nil {
		return DevServerState{}, apperror.PluginNotFound(pluginID)
	}
	if !devMode {
		return DevServerState{}, apperror.New(
			apperror.TypeValidation,
			http.StatusUnprocessableEntity,
			"Not in dev mode",
			fmt.Sprintf("Plugin '%s' is not in dev mode.", pluginID),
		)
	}
	if devPath == "" {
		return DevServerState{}, apperror.New(
			apperror.TypeValidation,
			http.StatusUnprocessableEntity,
			"Missing dev path",
			fmt.Sprintf("Plugin '%s' has no development path configured.", pluginID),
		)
	}

	return m.startDevServer(pluginID, devPath)
}

// StartDevServerForPath starts a managed dev server for a plugin using the
// provided devPath directly, without requiring the plugin to be loaded first.
// This is used during InstallInDevMode and Initialize where the plugin hasn't
// been loaded yet but we need the dev server (and its initial Go build) to run
// before LoadPlugin.
func (m *DevServerManager) StartDevServerForPath(pluginID, devPath string) (DevServerState, error) {
	l := m.logger.With(logging.Any("method", "StartDevServerForPath"), logging.Any("pluginID", pluginID))
	l.Debugw(context.Background(), "starting dev server for path", "devPath", devPath)

	if devPath == "" {
		return DevServerState{}, apperror.New(
			apperror.TypeValidation,
			http.StatusUnprocessableEntity,
			"Missing dev path",
			fmt.Sprintf("Plugin '%s' has no development path configured.", pluginID),
		)
	}

	return m.startDevServer(pluginID, devPath)
}

// errLinkedInstallationMissing is what a saved development link answers once its
// installation is gone: the source cannot stand in for it, so the plugin is linked again.
var errLinkedInstallationMissing = errors.New("the installation of this linked plugin is missing; link the plugin's source folder again")

// Pin theme links and all data-only links to their installed declarations.
// Edits to source data must not grant permission to start a producer.
func (m *DevServerManager) startupMetadata(id, source string) (config.PluginMeta, error) {
	root, err := m.pluginsRoot.OpenRoot(id)
	if err == nil {
		defer root.Close()
		manifest, loadErr := themepack.ReadInstalled(root)
		if loadErr != nil {
			return config.PluginMeta{}, loadErr
		}
		installed := manifest.Meta
		if installed.DeclaresThemes() || installed.IsDataOnly() {
			return installed, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return config.PluginMeta{}, err
	} else if m.pluginRef != nil {
		// A saved link whose installation disappeared is not a new source.
		if linked, _, _ := m.pluginRef.GetDevPluginInfo(id); linked {
			return config.PluginMeta{}, errLinkedInstallationMissing
		}
	}
	return themepack.LoadPluginMetadata(source)
}

// errFolderNameTaken is the refusal of an ID that differs from an installed plugin's only in letter case. On a file system that ignores case the two share one folder, and the watcher would overwrite the installed
// plugin's manifest and remove its binary.
var errFolderNameTaken = apperror.New(apperror.TypeValidation, http.StatusConflict,
	"Plugin folder name is taken", "Another installed plugin uses this folder name. Uninstall it first.")

// guardCaseAlias refuses an ID that is another installed plugin's up to letter case, before anything is read, built or written.
func (m *DevServerManager) guardCaseAlias(pluginID string) error {
	entries, err := os.ReadDir(m.pluginsRoot.ResolvePath(""))
	if err != nil {
		return nil //nolint:nilerr // No plugin directory yet: no other installation to alias.
	}
	for _, entry := range entries {
		if entry.Name() != pluginID && strings.EqualFold(entry.Name(), pluginID) {
			return errFolderNameTaken
		}
	}
	return nil
}

// startDevServer is the shared implementation for StartDevServer and StartDevServerForPath.
func (m *DevServerManager) startDevServer(pluginID, devPath string) (DevServerState, error) {
	// Every start meets the plugin ID rule here, before the source is read or anything is built or started: a plugin that the rule refuses is linked, listed and removable, and never run.
	if err := ident.CheckPluginID(pluginID); err != nil {
		return DevServerState{}, err
	}
	if err := m.guardCaseAlias(pluginID); err != nil {
		return DevServerState{}, err
	}
	lock := m.operationLock(pluginID)
	lock.Lock()
	defer lock.Unlock()
	l := m.logger.With(logging.Any("method", "startDevServer"), logging.Any("pluginID", pluginID))

	canonical, err := filepath.EvalSymlinks(devPath)
	if err != nil {
		return DevServerState{}, err
	}
	devPath, err = filepath.Abs(canonical)
	if err != nil {
		return DevServerState{}, err
	}
	// A running dev server reports its state whatever became of its installation.
	m.mu.Lock()
	if inst, exists := m.instances[pluginID]; exists {
		m.mu.Unlock()
		if inst.devPath != devPath {
			return DevServerState{}, fmt.Errorf("plugin %q is still managed from %s; stop/unload before rebinding source", pluginID, inst.devPath)
		}
		return inst.State(), nil
	}
	m.mu.Unlock()
	metadata, err := m.startupMetadata(pluginID, devPath)
	if err != nil {
		return DevServerState{}, fmt.Errorf("load development metadata: %w", err)
	}
	if metadata.ID != pluginID {
		return DevServerState{}, fmt.Errorf("source plugin ID %q does not match %q", metadata.ID, pluginID)
	}
	if !developable(&metadata) {
		return DevServerState{}, fmt.Errorf("plugin has no supported development capabilities")
	}
	if _, err = m.ValidateManagedSource(pluginID, devPath); err != nil {
		return DevServerState{}, err
	}
	m.mu.Lock()
	if inst, exists := m.instances[pluginID]; exists {
		// A stop that failed put its instance back while the source was validated.
		m.mu.Unlock()
		if inst.devPath != devPath {
			return DevServerState{}, fmt.Errorf("plugin %q is still managed from %s; stop/unload before rebinding source", pluginID, inst.devPath)
		}
		return inst.State(), nil
	}
	port := 0
	if metadata.HasUICapabilities() {
		port, err = m.ports.Allocate(pluginID)
		if err != nil {
			m.mu.Unlock()
			return DevServerState{}, err
		}
		m.ports.mu.Lock()
		m.ports.sources[pluginID] = devPath
		m.ports.mu.Unlock()
	}
	buildOpts := m.resolveBuildOpts()
	if metadata.HasUICapabilities() {
		if err = m.applyPNPMCommand(pluginID, devPath, &buildOpts); err != nil {
			m.mu.Unlock()
			m.ports.Release(port)
			return DevServerState{}, err
		}
	}
	buildOpts.Environment, err = instance.PluginEnvironment(buildOpts.StateRoot, pluginID, buildOpts.Environment)
	if err != nil {
		m.mu.Unlock()
		m.ports.Release(port)
		return DevServerState{}, err
	}
	if os.Getenv(devcontract.WorkspaceEnvironment) != "" && m.ports.registry == nil {
		m.mu.Unlock()
		m.ports.Release(port)
		return DevServerState{}, fmt.Errorf("workspace managed lifecycle not configured")
	}
	buildOpts.ViteOwner = devsession.ProcessOwner{WorkspaceID: m.ports.owner.WorkspaceID, Generation: m.ports.owner.Generation, Role: "plugin-vite", Source: devPath}
	buildOpts.ViteStarted = func(identity devcontract.ProcessIdentity) error {
		if err := m.ports.RecordProcess(port, identity); err != nil {
			return err
		}
		return m.ports.SavePIDs()
	}

	// Create the instance.
	inst := NewDevServerInstance(
		m.ctx,
		m.logger,
		pluginID,
		devPath,
		port,
		buildOpts,
		m.pluginReloader,
		m.pluginsRoot,
		m.emitStatus,
		m.emitLogs,
		m.emitProblems,
	)
	inst.hasUI, inst.hasBackend = metadata.HasUICapabilities(), metadata.HasBackendCapabilities()
	inst.buildOpts.Generation = inst.generation
	inst.buildOpts.DisableDependencyWatching = m.disableDependencyWatching

	if previous := m.retired[pluginID]; previous != nil {
		inst.seq = previous.lastSeq()
		delete(m.retired, pluginID)
	}
	m.instances[pluginID] = inst
	m.mu.Unlock()

	// Initial compilation is synchronous; Vite is probed before a successful
	// start result, while backend readiness awaits the actual loader callback.
	if err = inst.start(metadata); err != nil {
		stopErr := inst.Stop()
		failure := &StartupError{Err: errors.Join(err, stopErr), Logs: inst.GetLogs(200)}
		if stopErr != nil {
			inst.setLastError(failure.Error())
			return inst.State(), failure
		}
		m.mu.Lock()
		delete(m.instances, pluginID)
		m.retired[pluginID] = inst
		m.mu.Unlock()
		m.ports.Release(port)
		return DevServerState{}, apperror.Wrap(
			failure, apperror.TypePluginBuildFailed, http.StatusInternalServerError, "Failed to start dev server",
		)
	}

	if inst.vite != nil {
		if err = inst.vite.WaitReady(); err == nil {
			err = m.ports.ConfirmBound(pluginID)
		}
		if err != nil {
			_ = m.ports.BindFailed(pluginID)
			inst.setLastError(err.Error())
			inst.setViteStatus(DevProcessStatusError)
			return inst.State(), err
		}
	}

	state := inst.State()
	m.emitStatus(pluginID, state)
	if state.LastError != "" {
		return state, fmt.Errorf("managed plugin startup: %s", state.LastError)
	}

	l.Infow(context.Background(), "dev server started", "port", port)
	return state, nil
}

// StopDevServer stops the managed dev server for the given plugin.
func (m *DevServerManager) StopDevServer(pluginID string) error {
	l := m.logger.With(logging.Any("method", "StopDevServer"), logging.Any("pluginID", pluginID))
	lock := m.operationLock(pluginID)
	lock.Lock()
	defer lock.Unlock()
	l.Infow(context.Background(), "stopping dev server")

	m.mu.Lock()
	inst, exists := m.instances[pluginID]
	if !exists {
		m.mu.Unlock()
		return apperror.New(
			apperror.TypeValidation,
			http.StatusUnprocessableEntity,
			"No dev server running",
			fmt.Sprintf("No dev server is running for plugin '%s'.", pluginID),
		)
	}
	delete(m.instances, pluginID)
	m.stopping[pluginID] = inst // its servers may answer until Stop returns
	m.mu.Unlock()

	if err := m.stop(inst); err != nil {
		m.mu.Lock()
		m.instances[pluginID] = inst
		delete(m.stopping, pluginID)
		m.mu.Unlock()
		m.emitStatus(pluginID, inst.State())
		return err
	}
	inst.clearProblems()
	m.mu.Lock()
	delete(m.stopping, pluginID)
	m.retired[pluginID] = inst
	m.mu.Unlock()
	m.ports.ReleaseByPlugin(pluginID)
	m.ports.SavePIDs()

	state := DevServerState{
		PluginID:          pluginID,
		Mode:              DevServerModeIdle,
		DevPath:           "",
		VitePort:          0,
		ViteURL:           "",
		ViteStatus:        DevProcessStatusStopped,
		GoStatus:          DevProcessStatusStopped,
		LastBuildDuration: 0,
		LastBuildTime:     "",
		LastError:         "",
		GRPCConnected:     false,
	}
	m.emitStatus(pluginID, state)
	// A stopped source has no tool to say what is wrong with it.
	m.emitProblems(pluginID, nil)

	l.Infow(context.Background(), "dev server stopped")
	return nil
}

// RestartDevServer stops and then starts the dev server for the given plugin.
func (m *DevServerManager) RestartDevServer(pluginID string) (DevServerState, error) {
	m.logger.Infow(context.Background(), "restarting dev server", "pluginID", pluginID)
	_ = m.StopDevServer(pluginID)
	return m.StartDevServer(pluginID)
}

// RebuildPlugin triggers a Go rebuild, transfers the binary, and reloads the plugin
// without restarting the Vite dev server.
func (m *DevServerManager) RebuildPlugin(pluginID string) error {
	m.mu.RLock()
	inst, exists := m.instances[pluginID]
	m.mu.RUnlock()

	if !exists {
		return apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"No dev server running",
			fmt.Sprintf("No dev server is running for plugin '%s'.", pluginID))
	}

	return inst.TriggerRebuild(nil)
}

// GetDevServerState returns the current state of the dev server for a single plugin.
func (m *DevServerManager) GetDevServerState(pluginID string) DevServerState {
	m.mu.RLock()
	defer m.mu.RUnlock()

	inst, exists := m.instances[pluginID]
	if !exists {
		return idleState(pluginID)
	}
	return inst.State()
}

// ListDevServerStates returns the state of all running dev server instances,
// including externally-managed plugins.
func (m *DevServerManager) ListDevServerStates() []DevServerState {
	m.mu.RLock()
	states := make([]DevServerState, 0, len(m.instances))
	for _, inst := range m.instances {
		states = append(states, inst.State())
	}
	m.mu.RUnlock()

	return states
}

// readable is the instance whose output and problems a reader sees: the live
// one, else the last that stopped or failed to start.
func (m *DevServerManager) readable(pluginID string) *DevServerInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if inst, exists := m.instances[pluginID]; exists {
		return inst
	}
	return m.retired[pluginID]
}

// GetDevServerLogs returns the most recent log entries for a plugin's dev server.
func (m *DevServerManager) GetDevServerLogs(pluginID string, count int) []LogEntry {
	inst := m.readable(pluginID)
	if inst == nil {
		return nil
	}
	return inst.GetLogs(count)
}

// GetDevServerLogsAfter returns at most limit log entries written after the
// line numbered after (0: from the oldest kept), and whether more remain.
func (m *DevServerManager) GetDevServerLogsAfter(pluginID string, after uint64, limit int) ([]LogEntry, bool) {
	inst := m.readable(pluginID)
	if inst == nil {
		return nil, false
	}
	return inst.LogsAfter(after, limit)
}

// ConnectThemeProblems supplies the source watcher's current problems and returns
// its change notifier. Connect it before the development service starts.
func (m *DevServerManager) ConnectThemeProblems(read func(string) []Problem) func(string) {
	m.themeProblems = read
	return func(pluginID string) { m.emitProblems(pluginID, m.serverProblems(pluginID)) }
}

// GetDevServerProblems returns the source problems from the dev server and
// from the linked theme watcher. None for a plugin that was stopped.
func (m *DevServerManager) GetDevServerProblems(pluginID string) []Problem {
	return m.withThemeProblems(pluginID, m.serverProblems(pluginID))
}

func (m *DevServerManager) serverProblems(pluginID string) []Problem {
	inst := m.readable(pluginID)
	if inst == nil {
		return nil
	}
	return inst.Problems()
}

// IsManaged returns true if the plugin's dev server is currently managed by this manager,
// either via IDE-managed mode or external mode.
func (m *DevServerManager) IsManaged(pluginID string) bool {
	m.mu.RLock()
	_, exists := m.instances[pluginID]
	m.mu.RUnlock()
	return exists
}

// ============================================================================
// Internal helpers
// ============================================================================

// idleState is the state of a plugin with no dev server.
func idleState(pluginID string) DevServerState {
	return DevServerState{
		PluginID:          pluginID,
		Mode:              DevServerModeIdle,
		DevPath:           "",
		VitePort:          0,
		ViteURL:           "",
		ViteStatus:        "",
		GoStatus:          "",
		LastBuildDuration: 0,
		LastBuildTime:     "",
		LastError:         "",
		GRPCConnected:     false,
	}
}

func (m *DevServerManager) resolveBuildOpts() BuildOpts {
	var opts BuildOpts
	opts.StateRoot = m.stateRoot.ResolvePath("")
	opts.Environment = m.buildEnvironment
	opts.Workspace = m.workspace
	opts.ProcessSupervisor = m.processSupervisor
	opts.SDKPolicy = devsdk.ReleasePolicy()
	if m.settingsProvider != nil {
		opts.GoPath, _ = m.settingsProvider.GetString("developer.gopath")
		opts.PnpmPath, _ = m.settingsProvider.GetString("developer.pnpmpath")
		opts.NodePath, _ = m.settingsProvider.GetString("developer.nodepath")
		opts.ExplicitPnpmPath = opts.PnpmPath
		opts.ExplicitNodePath = opts.NodePath
	}
	if opts.GoPath == "" {
		opts.GoPath, _ = exec.LookPath("go")
	}
	if opts.PnpmPath == "" {
		opts.PnpmPath, _ = exec.LookPath("pnpm")
	}
	if opts.NodePath == "" {
		opts.NodePath, _ = exec.LookPath("node")
	}
	if opts.Environment == nil {
		opts.Environment = os.Environ()
	}
	return opts
}

func (m *DevServerManager) emitStatus(pluginID string, state DevServerState) {
	if state.Generation != "" {
		m.mu.RLock()
		inst := m.instances[pluginID]
		current := inst != nil && inst.generation == state.Generation
		m.mu.RUnlock()
		if !current {
			return
		}
	}
	if m.app == nil {
		return
	}
	m.app.Event.Emit(EventDevServerStatus, state)
}

// emitLogs queues lines for the windows: they travel in one event with the
// lines written in the same window of time (a build or a Vite start writes
// hundreds in a burst), and at once when the batch is full.
func (m *DevServerManager) emitLogs(_ string, entries []LogEntry) {
	if m.app == nil || len(entries) == 0 {
		return
	}
	m.logMu.Lock()
	m.pendingLogs = append(m.pendingLogs, entries...)
	full := len(m.pendingLogs) >= logBatchMax
	if !full && m.logTimer == nil {
		m.logTimer = time.AfterFunc(logBatchWindow, m.flushLogs)
	}
	m.logMu.Unlock()
	if full {
		m.flushLogs()
	}
}

// flushLogs sends the queued lines. Taking a batch and sending it happen under
// logEmitMu, so batches reach the windows in the order the lines were written.
func (m *DevServerManager) flushLogs() {
	m.logEmitMu.Lock()
	defer m.logEmitMu.Unlock()
	m.logMu.Lock()
	batch := m.pendingLogs
	m.pendingLogs = nil
	if m.logTimer != nil {
		m.logTimer.Stop()
		m.logTimer = nil
	}
	m.logMu.Unlock()
	if len(batch) > 0 {
		m.app.Event.Emit(EventDevServerLog, batch)
	}
}

func (m *DevServerManager) emitProblems(pluginID string, problems []Problem) {
	if m.app == nil {
		return
	}
	problems = m.withThemeProblems(pluginID, problems)
	if problems == nil {
		problems = []Problem{}
	}
	m.app.Event.Emit(EventDevServerProblems, DevServerProblemsPayload{PluginID: pluginID, Problems: problems})
}

func (m *DevServerManager) withThemeProblems(pluginID string, problems []Problem) []Problem {
	if m.themeProblems == nil {
		return problems
	}
	themes := m.themeProblems(pluginID)
	if len(themes) == 0 {
		return problems
	}
	for i := range themes {
		themes[i].Message = clipProblem(themes[i].Message)
	}
	if len(problems) == 0 {
		problems = themes
	} else {
		problems = append(problems, themes...)
	}
	sortProblems(problems)
	return problems
}

// ListenAddresses are the addresses of the Vite servers of the instances, as host:port: servers of this machine that the host started.
func (m *DevServerManager) ListenAddresses() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.instances)+len(m.stopping))
	for _, group := range []map[string]*DevServerInstance{m.instances, m.stopping} {
		for _, inst := range group {
			if inst.vitePort > 0 {
				out = append(out, net.JoinHostPort("127.0.0.1", strconv.Itoa(inst.vitePort)))
			}
		}
	}
	return out
}
