package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/perfemulate"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/omniview/internal/version"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// pluginProcessLogOutput is where go-plugin writes the log of a plugin process: the
// process's stderr, a line at a time, and the host's own account of starting and
// stopping it. The log goes to stdout, and to the plugin's log stream when there is a
// log manager. Both get redacted text. The stream redacts what it keeps; the copy for
// stdout is redacted here because stdout is not nowhere: a terminal keeps it, and so do
// the systemd journal (or ~/.xsession-errors) for an application started from a Linux
// desktop and the log of the development supervisor. A macOS application started from
// the Finder and a Windows GUI build have a stdout that keeps nothing.
func pluginProcessLogOutput(stdout io.Writer, logs *pluginlog.Manager, id string) io.Writer {
	out := pluginlog.RedactingWriter(stdout)
	if logs == nil {
		return out
	}
	return io.MultiWriter(out, logs.Stream(id))
}

// pluginLogFormatEnv asks a plugin whose SDK supports it to write its log as hclog JSON
// lines (with trace_id and span_id when a span is active). A plugin of an older SDK
// ignores it and writes text, which pluginlog still reads. The host sets it for every
// plugin and drops any value from its own environment.
const (
	pluginLogFormatEnv  = "OMNIVIEW_PLUGIN_LOG_FORMAT"
	pluginLogFormatJSON = "json"

	// The SDK reads these two for its build info, its profile tags and the diagnostics reply.
	pluginVersionEnv = "OMNIVIEW_PLUGIN_VERSION"
	hostVersionEnv   = "OMNIVIEW_HOST_VERSION"

	// The SDK's packager asks a binary to describe itself and exit with this one.
	pluginDescribeEnv = "OMNIVIEW_DESCRIBE"
)

// pluginVersionEntries are the environment entries that tell a plugin its own version (from its
// installed manifest) and the host's. An empty plugin version sets none.
func pluginVersionEntries(pluginVersion string) []string {
	if pluginVersion == "" {
		return []string{hostVersionEnv + "=" + version.Version}
	}
	return []string{pluginVersionEnv + "=" + pluginVersion, hostVersionEnv + "=" + version.Version}
}

// asksToDescribe reports whether an environment name, as the system of goos reads names, is the one that asks a plugin
// to describe itself. Windows reads a name without its case.
func asksToDescribe(goos, key string) bool {
	if goos == goosWindows {
		return strings.EqualFold(key, pluginDescribeEnv)
	}
	return key == pluginDescribeEnv
}

// pluginLaunchEnv is the base environment of a plugin process, with host-set entries added. It
// drops the OTLP credentials and exporter configuration, any log format, any plugin or host
// version and the request to describe of the host's own environment, so that none reaches a plugin,
// and then sets the log format.
func pluginLaunchEnv(base, hostSet []string) []string {
	filtered := make([]string, 0, len(base)+len(hostSet)+1)
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "OMNIVIEW_TELEMETRY_") || strings.HasPrefix(key, "OTEL_EXPORTER_OTLP_") ||
			key == pluginLogFormatEnv || key == pluginVersionEnv || key == hostVersionEnv ||
			asksToDescribe(runtime.GOOS, key) {
			continue
		}
		filtered = append(filtered, entry)
	}
	filtered = append(filtered, hostSet...)
	return append(filtered, pluginLogFormatEnv+"="+pluginLogFormatJSON)
}

// pluginStartTimeout bounds how long a plugin process may take to start, so
// broken plugins don't block startup (go-plugin's default is 60s).
const pluginStartTimeout = 15 * time.Second

// LoadPluginOptions configures how a plugin is loaded.
type LoadPluginOptions struct {
	DevMode         bool                           `json:"DevMode"`
	DevModePath     string                         `json:"DevModePath"`
	ExistingState   *plugintypes.PluginStateRecord `json:"-"` // Host inventory only; a binding caller cannot issue an install receipt.
	archive         *archiveRecovery
	archiveRestore  bool
	restoredThemes  *[]themepack.Family // rollback publishes only after recovery completes
	packageRevision string
	dependencyOwner bool
	waitingFor      string // Load only if the plugin still waits for this owner, or runs by now; the rest of the options is what its record says then.
}

// LoadPlugin loads a plugin from its installation directory.
// If the plugin is already loaded and running, this is a no-op.
func (pm *pluginManager) LoadPlugin(id string, opts *LoadPluginOptions) (_ plugintypes.PluginInfo, resultErr error) {
	devMode := opts != nil && (opts.DevMode || (opts.ExistingState != nil && opts.ExistingState.DevMode))
	// An owner that is started for a borrower is looked after by that borrower's own load, and an install starts the borrowers once it is committed.
	if opts == nil || (!opts.dependencyOwner && opts.archive == nil) {
		// Deferred before the lock is taken, so it runs after the lock is released: a borrower's load takes its owner's.
		defer func() {
			// A load that failed may have started an owner on its way all the same.
			if resultErr == nil {
				pm.loadWaiting(id)
			} else {
				pm.loadWaiting()
			}
		}()
	}
	end := pm.lifecycleOp("plugin.Load", id, attribute.Bool("dev_mode", devMode))
	started := time.Now()
	defer func() {
		end(resultErr)
		if resultErr != nil {
			pm.logger.Errorw(pm.lifecycleCtx(id), "plugin load failed", "pluginID", id,
				"errorClass", telemetryutil.ErrorClass(resultErr), "durationMs", time.Since(started).Milliseconds())
		}
	}()
	return pm.loadPluginLocked(id, opts)
}

func (pm *pluginManager) loadPluginLocked(id string, opts *LoadPluginOptions) (info plugintypes.PluginInfo, resultErr error) {
	if pm.quit.started.Load() {
		return plugintypes.PluginInfo{}, context.Canceled
	}
	loadStarted := time.Now()
	startedAgain := opts != nil && opts.waitingFor != ""
	if startedAgain {
		current, waits := pm.stillWaiting(id, opts.waitingFor)
		if !waits {
			var none plugintypes.PluginInfo
			return none, nil
		}
		opts = current
	}
	if entry, ok := pm.builtin(id); ok {
		return pm.loadBuiltinLocked(id, entry, opts)
	}
	pm.recordsMu.RLock()
	existing := pm.records[id]
	alreadyRunning := existing != nil && existing.Phase == lifecycle.PhaseRunning
	pm.recordsMu.RUnlock()
	if !alreadyRunning {
		op := telemetry.BeginOperation(telemetry.WithPlugin(context.Background(), id), "plugin", "load")
		defer func() { op.End(resultErr) }()
	}
	if err := pm.guardUninstallRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	if err := pm.checkArchiveLoad(id, opts); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	log := pm.logger.Named("LoadPlugin").With(logging.Any("id", id), logging.Any("opts", opts))
	// An existing dev binding remains dev inventory even when a caller omits
	// options; only the canonical unload/install transaction may replace it.
	var prior *plugintypes.PluginStateRecord
	pm.recordsMu.RLock()
	if existing := pm.records[id]; existing != nil && existing.DevMode {
		state := existing.ToStateRecord()
		prior = &state
	}
	pm.recordsMu.RUnlock()
	if prior != nil {
		if opts != nil && opts.DevMode {
			oldSource, oldErr := devcontract.CanonicalPath(prior.DevPath)
			newSource, newErr := devcontract.CanonicalPath(opts.DevModePath)
			if oldErr != nil {
				return plugintypes.PluginInfo{}, oldErr
			}
			if newErr != nil {
				return plugintypes.PluginInfo{}, newErr
			}
			if oldSource != newSource {
				return plugintypes.PluginInfo{}, fmt.Errorf("plugin %q is bound to another source; use the canonical workspace link/rebind transaction", id)
			}
		} else {
			inherited := LoadPluginOptions{}
			if opts != nil {
				inherited = *opts
			}
			inherited.ExistingState = prior
			opts = &inherited
		}
	}
	developmentSource := ""
	developmentLoad := false
	if opts != nil && opts.DevMode {
		developmentLoad = true
		developmentSource = opts.DevModePath
	} else if opts != nil && opts.ExistingState != nil && opts.ExistingState.DevMode {
		developmentLoad = true
		developmentSource = opts.ExistingState.DevPath
	}
	workspaceManaged := false
	if developmentLoad {
		var selectionErr error
		var archive *archiveRecovery
		if opts != nil {
			archive = opts.archive
		}
		workspaceManaged, selectionErr = pm.validateManagedSource(id, developmentSource, archive)
		if selectionErr != nil {
			return plugintypes.PluginInfo{}, selectionErr
		}
	}

	// Idempotent: if already loaded and running, return existing.
	pm.recordsMu.RLock()
	if existing, ok := pm.records[id]; ok {
		if existing.Phase == lifecycle.PhaseRunning {
			log.Debugw(pm.ctx, "plugin already loaded and running, skipping", "pluginID", id)
			info := existing.ToInfo()
			pm.recordsMu.RUnlock()
			if opts == nil || !opts.dependencyOwner {
				if ctrl, promotable := pm.connfullControllers[capability.Resource].(interface{ PromoteDependencyStart(string) }); promotable {
					ctrl.PromoteDependencyStart(id)
				}
			}
			return info, nil
		}
		if existing.Phase == lifecycle.PhaseStarting {
			pm.recordsMu.RUnlock()
			return plugintypes.PluginInfo{}, apperror.New(apperror.TypePluginLoadFailed, http.StatusConflict,
				"Plugin is starting", fmt.Sprintf("Plugin '%s' is currently starting.", id)).WithInstance(id)
		}
		// Starting a stopped archive (including after re-enabling it) does not
		// install new bytes. Carry its host-issued receipt and package revision.
		if existing.ArchiveProvenance.Kind != "" && (opts == nil || (!opts.DevMode && opts.ExistingState == nil && opts.archive == nil)) {
			var inherited LoadPluginOptions
			if opts != nil {
				inherited = *opts
			}
			state := existing.ToStateRecord()
			inherited.ExistingState, inherited.packageRevision = &state, existing.Revision
			opts = &inherited
		}
	}
	pm.recordsMu.RUnlock()

	// From here on the load is the plugin's own: a load that ends in an error leaves the plugin a failed record to retry and tells the window why, in a code (failedLoad, load_failed.go).
	var metadata config.PluginMeta
	var record *plugintypes.PluginRecord
	defer func() {
		if resultErr != nil {
			pm.failedLoad(id, opts, metadata, record, resultErr)
		}
	}()

	location := pm.pluginsRoot.ResolvePath(id)
	log.Debugw(pm.ctx, "loading plugin from location", "location", location, "pluginID", id)

	if _, err := os.Stat(location); os.IsNotExist(err) {
		return plugintypes.PluginInfo{}, apperror.PluginNotFound(id)
	}

	// The id is the name of the directory, so it is judged before the manifest is read: a refused plugin whose manifest is missing or malformed is refused all the same.
	if idErr := checkPluginID(id); idErr != nil {
		return plugintypes.PluginInfo{}, refusePluginID(id, idErr)
	}

	metadata, minimum, err := pm.installedMetadataForLoad(id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return plugintypes.PluginInfo{}, apperror.New(apperror.TypePluginLoadFailed, http.StatusNotFound,
				"Plugin metadata missing",
				fmt.Sprintf("Plugin '%s' is missing its metadata file (plugin.yaml).", id)).
				WithInstance(id)
		}
		// A development link is its author's to correct, and is told the line and the key: unless it says itself that it
		// needs a later release.
		linked := opts != nil && (opts.DevMode || (opts.ExistingState != nil && opts.ExistingState.DevMode))
		if refusal := pm.laterManifest(id); refusal != nil && (!linked || refusal.MinOmniview != nil) {
			return plugintypes.PluginInfo{}, incompatibleLoad(refusal, refusal.Incompatibility, id)
		}
		return plugintypes.PluginInfo{}, apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			fmt.Sprintf("Failed to load metadata for plugin '%s'", id)).
			WithInstance(id)
	}

	record = newLoadRecord(id, metadata, opts)

	// Validate based on mode.
	isDevMode := (opts != nil && opts.DevMode) ||
		(opts != nil && opts.ExistingState != nil && opts.ExistingState.DevMode)

	if err = validateForLoad(id, metadata, location, isDevMode); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	if workspaceManaged {
		if err = pm.requireManagedArtifactStage(id, developmentSource, metadata); err != nil {
			return plugintypes.PluginInfo{}, err
		}
	}

	if !record.Enabled {
		record.Phase = lifecycle.PhaseInstalled
		record.StateMachine.ForcePhase(record.Phase, "plugin disabled")
		pm.recordsMu.Lock()
		pm.records[id] = record
		pm.setExtensionLocked(record, nil)
		pm.recordsMu.Unlock()
		return record.ToInfo(), nil
	}
	if needed := neededHost(minimum); needed != nil {
		refusal := newerHostNeeded(needed)
		return plugintypes.PluginInfo{}, incompatibleLoad(refusal, refusal.Incompatibility, id)
	}
	// A development link has no contract.json of its own build. What a rollback puts back ran until now.
	if !isDevMode && !workspaceManaged && (opts == nil || !opts.archiveRestore) {
		unfit, fits := pm.judgeFolder(pm.lifecycleCtx(id), id, &metadata)
		if unfit != nil {
			refusal := unfitRefusal(unfit, "")
			return plugintypes.PluginInfo{}, incompatibleLoad(refusal, refusal.Incompatibility, id)
		}
		record.Fits = fits
	}
	// Archive candidates were validated in staging. Development links keep
	// declared family files in the source, not beside their metadata copy.
	var themes themepack.Pack
	var linkedThemes *linkedThemeWatch
	if opts == nil || opts.archive == nil || opts.archiveRestore {
		themes, linkedThemes, err = pm.readInitialThemes(id, developmentSource, metadata)
		if err != nil {
			return plugintypes.PluginInfo{}, fmt.Errorf("plugin %q themes: %w", id, err)
		}
	}
	if err := pm.startRequiredOwners(metadata); err != nil {
		if facts, refused := plugintypes.IncompatibilityOf(err); refused {
			return plugintypes.PluginInfo{}, incompatibleLoad(err, facts, id)
		}
		return plugintypes.PluginInfo{}, err
	}
	// An earlier entry stays until the load replaces it, so that the plugin does not leave the inventory, and with it the
	// state file and the list of updates, while it starts.
	pm.recordsMu.Lock()
	pm.replaceExtensionLocked(id, nil)
	pm.recordsMu.Unlock()

	pm.logger.Debugw(pm.ctx, "found metadata",
		"metadata", metadata,
		"hasBackendCapabilities", metadata.HasBackendCapabilities(),
		"hasUiCapabilities", metadata.HasUICapabilities(),
	)

	var backend plugintypes.PluginBackend

	if metadata.HasBackendCapabilities() {
		backend, err = pm.startBackend(id, record, metadata, location, opts != nil && opts.dependencyOwner)
		if err != nil {
			return plugintypes.PluginInfo{}, err
		}
	}

	record.Phase = lifecycle.PhaseRunning
	record.Backend = backend
	// What the dev server of a development link compiled is fetched here, for at most devExtensionFirstWait, outside recordsMu and inside the plugin's operations lock.
	linked := pm.devExtensionFor(record)
	pm.recordsMu.Lock()
	pm.records[id] = record
	pm.setExtensionLocked(record, linked)
	pm.recordsMu.Unlock()

	// Sync the state machine to Running.
	if record.StateMachine != nil {
		pm.registerStateObserver(id, record.StateMachine)
		record.StateMachine.ForcePhase(lifecycle.PhaseRunning, "plugin loaded successfully")
	}
	if opts != nil && opts.restoredThemes != nil {
		*opts.restoredThemes = themes.Documents
	}
	if len(themes.Documents) > 0 && (opts == nil || opts.archive == nil) {
		pm.recordsMu.Lock()
		var changed themeCatalogChange
		if pm.records[id] == record {
			changed = pm.publishRunningThemesLocked(id, themes.Documents, false)
		}
		pm.recordsMu.Unlock()
		pm.emitThemesChanged(id, changed)
	}
	if linkedThemes != nil {
		pm.startLinkedThemeWatch(record, linkedThemes)
	}

	pm.logger.Infow(pm.lifecycleCtx(id), "plugin started", "pluginID", id,
		"durationMs", time.Since(loadStarted).Milliseconds())
	return record.ToInfo(), nil
}

// newLoadRecord builds the record for a plugin being loaded, applying the
// existing persisted state and dev-mode options from opts.
func newLoadRecord(id string, metadata config.PluginMeta, opts *LoadPluginOptions) *plugintypes.PluginRecord {
	record := plugintypes.NewPluginRecord(id, metadata, lifecycle.PhaseStarting)
	record.Enabled = true

	// Apply existing state if present.
	if opts != nil && opts.ExistingState != nil {
		record.Enabled = opts.ExistingState.Enabled
		record.DevMode = opts.ExistingState.DevMode
		record.DevPath = opts.ExistingState.DevPath
		record.InstalledAt = opts.ExistingState.InstalledAt
		record.ReleaseChannel = opts.ExistingState.ReleaseChannel
		record.ArchiveProvenance = opts.ExistingState.ArchiveProvenance
		if opts.archive == nil || opts.archiveRestore {
			record.UnfitReleases = opts.ExistingState.UnfitReleases
		}
	}
	if opts != nil && opts.archive != nil && opts.archive.Previous != nil && !opts.archiveRestore {
		// Replacing package bytes does not change the user's enablement choice.
		record.Enabled = opts.archive.Previous.Enabled
	}
	if opts != nil && opts.packageRevision != "" {
		record.Revision = opts.packageRevision
	}

	if opts != nil && opts.DevMode {
		record.DevMode = true
		record.DevPath = opts.DevModePath
		var unverified plugintypes.ArchiveProvenance
		record.ArchiveProvenance = unverified
	}
	return record
}

// startBackend creates the plugin's backend process and initializes and starts
// its controllers. On failure the record is stored as failed and an AppError
// is returned.
func (pm *pluginManager) startBackend(
	id string,
	record *plugintypes.PluginRecord,
	metadata config.PluginMeta,
	location string,
	dependencyOwner bool,
) (result plugintypes.PluginBackend, resultErr error) {
	_, endStart := pm.lifecycleScope("plugin.Start", id, attribute.Bool("dev_mode", record.DevMode))
	defer func() { endStart(resultErr) }()
	generation := pm.managedRuntimeGeneration(id, record.DevPath)
	if err := pm.checkBackendRecovery(id); err != nil {
		pm.storeFailedRecord(id, record, err)
		pm.observeManagedLifecycle(id, record.DevPath, generation, false, false, err)
		return nil, err
	}
	handshakeSpan, endHandshake := pm.lifecycleScope("plugin.Handshake", id, attribute.Bool("dev_mode", record.DevMode))
	if generation != "" {
		handshakeSpan.SetAttributes(attribute.String("generation", generation))
	}
	backend, createErr := pm.createBackend(id, metadata, location)
	if createErr == nil && backend != nil {
		handshakeSpan.SetAttributes(attribute.Int("protocol_version", backend.NegotiatedVersion()))
	}
	endHandshake(createErr)
	if createErr != nil {
		pm.storeFailedRecord(id, record, createErr)
		pm.observeManagedLifecycle(id, record.DevPath, generation, false, false, createErr)
		if facts, refused := plugintypes.IncompatibilityOf(createErr); refused {
			return nil, incompatibleLoad(createErr, facts, id)
		}
		return nil, apperror.Wrap(
			createErr, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to initialize plugin RPC",
		).WithInstance(id)
	}
	succeeded := false
	record.Backend = backend
	defer func() {
		if !succeeded {
			cleanupErr := pm.shutdownPlugin(id, record)
			resultErr = errors.Join(resultErr, cleanupErr)
			pm.recordsMu.Lock()
			record.FailedBackend = backend
			pm.recordsMu.Unlock()
			pm.storeFailedRecord(id, record, resultErr)
		}
	}()
	// The plugin takes the host's telemetry level before any connection starts (plan 03 §2.4).
	pm.attachTelemetryConfig(id, backend)
	if err := pm.bindConnectionSharing(metadata, backend); err != nil {
		pm.storeFailedRecord(id, record, err)
		if facts, refused := plugintypes.IncompatibilityOf(err); refused {
			return nil, incompatibleLoad(err, facts, id)
		}
		return nil, err
	}
	if err := pm.bindActivities(id, backend); err != nil {
		pm.storeFailedRecord(id, record, err)
		return nil, err
	}
	if err := pm.bindHostGraph(id, backend); err != nil {
		pm.storeFailedRecord(id, record, err)
		return nil, err
	}
	if err := pm.bindCredential(id, metadata, backend); err != nil {
		pm.storeFailedRecord(id, record, err)
		return nil, err
	}
	defer func() {
		if !succeeded {
			pm.retireConnectionSharing(id)
		}
	}()
	if generation != "" {
		if err := verifyLifecycleRPC(backend, id); err != nil {
			pm.storeFailedRecord(id, record, err)
			pm.observeManagedLifecycle(id, record.DevPath, generation, false, false, err)
			return nil, err
		}
		pm.observeManagedLifecycle(id, record.DevPath, generation, true, false, nil)
	}

	if err := pm.initPlugin(record); err != nil {
		pm.storeFailedRecord(id, record, err)
		pm.observeManagedLifecycle(id, record.DevPath, generation, false, false, err)
		return nil, apperror.Wrap(
			err, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to initialize plugin",
		).WithInstance(id)
	}

	if err := pm.startPlugin(record, backend, dependencyOwner); err != nil {
		pm.storeFailedRecord(id, record, err)
		pm.observeManagedLifecycle(id, record.DevPath, generation, false, false, err)
		if facts, refused := plugintypes.IncompatibilityOf(err); refused {
			return nil, incompatibleLoad(err, facts, id)
		}
		return nil, apperror.Wrap(
			err, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to start plugin",
		).WithInstance(id)
	}
	succeeded = true
	pm.observeManagedLifecycle(id, record.DevPath, generation, true, true, nil)
	return backend, nil
}

// loadWaiting starts the plugins that could not start before an owner had an update, where that owner runs now: for the owners given, and for those noted in ownersToStartFor. A caller that held a plugin's lifecycle lock
// calls it once the lock is released. Each plugin is loaded on a goroutine of its own: its process is the plugin's code and may never answer, and nothing done to the owner waits for it. What each load ends in is that
// plugin's own state.
func (pm *pluginManager) loadWaiting(owners ...string) {
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	owners = append(owners, pm.ownersToStartFor...)
	pm.ownersToStartFor = nil
	// Under the lock that a shutdown takes after it has begun: every start is added before the shutdown waits for them, or is not made.
	if len(owners) == 0 || pm.quit.started.Load() {
		return
	}
	for id, other := range pm.records {
		if other.Incompatible == nil || !slices.Contains(owners, other.Incompatible.WaitsFor) || !pm.runsLocked(other.Incompatible.WaitsFor) {
			continue
		}
		owner := other.Incompatible.WaitsFor
		pm.borrowerStarts.Go(func() {
			var again LoadPluginOptions
			again.waitingFor = owner
			// The load logs its failure and leaves it on the record.
			_, _ = pm.LoadPlugin(id, &again)
		})
	}
}

// runsLocked reports whether the plugin runs; the caller holds recordsMu.
func (pm *pluginManager) runsLocked(id string) bool {
	record := pm.records[id]
	return record != nil && record.Phase == lifecycle.PhaseRunning
}

// stillWaiting reads the record of a plugin that waited for owner again, under that plugin's lifecycle lock, and answers the options of its load. A plugin that was unloaded or disabled meanwhile is left alone. One
// that runs by now was started for another plugin's sake, and this load promotes it.
func (pm *pluginManager) stillWaiting(id, owner string) (*LoadPluginOptions, bool) {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[id]
	if record == nil || !record.Enabled {
		return nil, false
	}
	if record.Phase != lifecycle.PhaseRunning && (record.Incompatible == nil || record.Incompatible.WaitsFor != owner) {
		return nil, false
	}
	state := record.ToStateRecord()
	var opts LoadPluginOptions
	opts.ExistingState, opts.packageRevision = &state, record.Revision
	return &opts, true
}

// validateForLoad validates the installed plugin at location before it is loaded.
// In dev mode only backend plugins need a binary (UI-only plugins are served by
// the Vite dev server); otherwise the full start validation runs.
func validateForLoad(id string, metadata config.PluginMeta, location string, isDevMode bool) error {
	if err := checkPluginID(id); err != nil {
		return refusePluginID(id, err)
	}
	if err := metadata.Validate(); err != nil {
		return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusBadRequest,
			fmt.Sprintf("Plugin '%s' has invalid connection declarations", id)).WithInstance(id)
	}
	if isDevMode {
		if !metadata.HasBackendCapabilities() {
			return nil
		}
		if err := validateHasBinary(location); err != nil {
			return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
				fmt.Sprintf("Plugin '%s' failed dev validation", id)).WithInstance(id)
		}
		return nil
	}
	if err := validateForStart(metadata, location); err != nil {
		return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			fmt.Sprintf("Plugin '%s' failed validation during loading", id)).WithInstance(id)
	}
	return nil
}

// incompatibleLoad is the error of a load that met a plugin built for another version of Omniview. Nothing is broken, and the detail is the host's own sentence and nothing of the way to the refusal.
func incompatibleLoad(cause error, facts plugintypes.Incompatibility, id string) error {
	detail := facts.String()
	var refused *plugintypes.IncompatibleError
	if errors.As(cause, &refused) {
		detail = refused.Error()
	}
	return apperror.WrapWithDetail(
		cause, apperror.TypePluginLoadFailed, http.StatusUnprocessableEntity, "Plugin is not compatible with this version of Omniview", detail,
	).WithInstance(id)
}

// storeFailedRecord marks record as failed with cause and stores it under id. A cause that is the host's refusal of the plugin's protocol or resource wire (a typed IncompatibleError, found by type) leaves the facts on the
// record, which the inventory lists and the window words, and the host's sentence as its last error; any other cause leaves its own text and no facts.
func (pm *pluginManager) storeFailedRecord(id string, record *plugintypes.PluginRecord, cause error) {
	pm.recordsMu.Lock()
	record.LastError = cause.Error()
	record.Phase = lifecycle.PhaseFailed
	record.Incompatible, record.Unfit = nil, nil
	var refused *plugintypes.IncompatibleError
	if errors.As(cause, &refused) {
		facts := refused.Incompatibility
		record.Incompatible, record.Unfit = &facts, refused.Unfit
		record.LastError = refused.Error()
		// The owner can have come to run, and have been looked after, between its refusal and this record: the release of this load's lock looks again.
		if pm.runsLocked(facts.WaitsFor) {
			pm.ownersToStartFor = append(pm.ownersToStartFor, facts.WaitsFor)
		}
	}
	pm.records[id] = record
	machine := record.StateMachine
	pm.recordsMu.Unlock()
	if machine != nil {
		machine.ForcePhase(lifecycle.PhaseFailed, cause.Error())
	}
}

// controllerFailure is an error a capability controller returned from its lifecycle call, as the
// load, the unload and the shutdown keep it. They keep its text as the cause the plugin's page
// shows and hand it to whoever asked (the install that failed on it, the crash recovery that
// reports it to a window), and a controller that failed on the plugin's own answer holds a typed
// provider error: the resource controller asks the provider for its features before it registers
// it, and closes it when it stops. The sentence in such an error is the plugin's to write, and it
// goes to a window as apperror.ForResource words it, as it does from every call the host makes.
// An error that is not a provider's keeps its own text.
func controllerFailure(err error) error {
	var typed *resourcev2.ResourceOperationError
	if errors.As(err, &typed) {
		return apperror.ForResource(err, "")
	}
	return err
}

// endedReapBound is the longest that a teardown waits for the end of a process whose provider is out of reach. One that has
// ended is reaped in a few milliseconds.
const endedReapBound = 500 * time.Millisecond

// teardownFailure is controllerFailure for a plugin that is stopped. A provider that cannot be reached because its process
// has ended is closed, so that is no failure: a crashed plugin can be reloaded, updated and turned off.
func (pm *pluginManager) teardownFailure(record *plugintypes.PluginRecord, err error) error {
	if err == nil {
		return nil
	}
	pm.recordsMu.RLock()
	backend := record.Backend
	pm.recordsMu.RUnlock()
	if backend == nil || telemetryutil.ErrorClass(err) != "UNAVAILABLE" {
		return controllerFailure(err)
	}
	// The connection of a process that ends is gone a moment before the host has reaped it. A quit does not wait for that.
	for deadline := time.Now().Add(endedReapBound); !backend.Exited(); time.Sleep(refusedReapPoll) {
		if pm.quit.retiring.Load() {
			return controllerFailure(err)
		}
		if time.Now().After(deadline) {
			// A process can be gone and not reaped yet. One that the host's own health probe does not find healthy
			// either has nothing left to close, and is killed next: refusing would keep a crashed plugin from being
			// turned off or loaded again.
			if backend.Healthy() {
				return controllerFailure(err)
			}
			return nil
		}
	}
	return nil
}

// startFailure is the error of a capability controller's failed start, as the load reports it.
func startFailure(capability string, err error) error {
	return fmt.Errorf("start %s controller: %w", capability, controllerFailure(err))
}

// processStart records a plugin's process as soon as it runs. go-plugin starts it and then waits for its handshake inside one call, and says to its logger in between that it has started, with the process id.
// It says to the same logger that the process exited, which is passed on through ended.
type processStart struct {
	record func(pid int)
	pid    int
	ended  chan struct{}
}

// Accept is the logger's sink, which the logger calls one at a time. The host's own words come before anything the plugin writes is logged, and only a number of the host's own type is taken for an id.
func (s *processStart) Accept(_ string, _ hclog.Level, message string, args ...interface{}) {
	if message == "plugin process exited" {
		select {
		case s.ended <- struct{}{}:
		default:
		}
		return
	}
	if s.pid != 0 || message != "plugin started" {
		return
	}
	for i := 0; i+1 < len(args); i += 2 {
		if pid, ok := args[i+1].(int); ok && args[i] == "pid" {
			s.pid = pid
			s.record(pid)
		}
	}
}

// recordBackendProcess keeps what identifies the plugin's process: the next start of a host that died leaves that process alone, and knows it. A release build records under its own id.
func (pm *pluginManager) recordBackendProcess(id, source string, pid int) error {
	if pm.pidTracker == nil {
		return nil
	}
	env, err := instance.PluginEnvironment(pm.stateRoot.ResolvePath(""), id, os.Environ())
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	owner := devsession.ProcessOwner{WorkspaceID: values["OMNIVIEW_WORKSPACE_ID"], Generation: values["OMNIVIEW_GENERATION"], Role: "plugin-backend", Source: source}
	if owner.WorkspaceID == "" {
		if owner.WorkspaceID, err = pm.pidTracker.releaseID(); err != nil {
			return err
		}
	}
	if err = pm.pidTracker.RecordOwned(id, pid, owner); err != nil {
		return err
	}
	return pm.pidTracker.Save()
}

// forgetBackendProcess drops the record of a process that was ended with the load that started it. One that is not confirmed to have ended keeps it.
func (pm *pluginManager) forgetBackendProcess(id string) {
	if pm.pidTracker == nil {
		return
	}
	pm.pidTracker.Remove(id)
	if err := pm.pidTracker.Save(); err != nil {
		telemetryutil.LogError(pm.lifecycleCtx(id), pm.logger, logging.LevelWarn, "the record of an ended plugin process was not removed", err, "pluginID", id)
	}
}

// createBackend creates a PluginBackend for the given plugin.
// Uses backendFactory if set (for testing), otherwise creates a real go-plugin client.
func (pm *pluginManager) createBackend(
	id string,
	metadata config.PluginMeta,
	location string,
) (plugintypes.PluginBackend, error) {
	if entry, ok := pm.builtin(id); ok {
		ctx := pm.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		build := entry.NewBackend
		if entry.Credentials != nil {
			port := pm.declareBuiltinCredentials(id, entry.Credentials.Declarations)
			build = func(ctx context.Context) (plugintypes.PluginBackend, error) {
				return entry.Credentials.NewBackend(ctx, port)
			}
		}
		backend, err := build(ctx)
		if entry.Credentials != nil && (err != nil || backend == nil) {
			// The activation that the port was made for does not come to be.
			pm.retireCredential(id)
		}
		if err != nil && backend != nil {
			err = errors.Join(err, backend.Stop())
			pm.killWithin(pm.ctx, id, backend.Kill)
			return nil, err
		}
		if err == nil && backend == nil {
			err = errors.New("built-in factory returned nil backend")
		}
		return backend, err
	}
	if pm.backendFactory != nil {
		return pm.backendFactory(metadata, location)
	}

	// Build the hclog writer: always write to stdout, and additionally
	// persist to the plugin's rotated log file when the log manager is available.
	// Both get redacted text; see pluginProcessLogOutput.
	logOutput := pluginProcessLogOutput(os.Stdout, pm.pluginLogMgr, id)

	binaryPath := filepath.Join(location, "bin", plugintypes.BinaryName())
	var snapshotCleanup func()
	defer func() {
		if snapshotCleanup != nil {
			snapshotCleanup()
		}
	}()
	// Installed metadata is untrusted input, not proof that a legacy executable
	// contains the fixed SDK. Only host-owned trusted build evidence can allow a
	// workspace backend to execute; verify a private snapshot before exec.
	if manifest := os.Getenv(devcontract.WorkspaceEnvironment); manifest != "" {
		workspace, err := devcontract.ResolveWorkspace(devcontract.ResolveOptions{
			EnvironmentManifest: manifest,
			StateRoot:           pm.stateRoot.ResolvePath(""),
		})
		if err != nil {
			return nil, err
		}
		prepared, cleanup, err := instance.PreparePluginArtifact(workspace, id, binaryPath)
		if err != nil {
			return nil, err
		}
		snapshotCleanup = cleanup
		binaryPath = prepared
	}
	//nolint:gosec // path selected from the verified installed artifact
	cmd := exec.CommandContext(pm.quit.processContext(), binaryPath)
	hideConsoleWindow(cmd)
	childEnv, err := instance.PluginBackendEnvironment(pm.stateRoot.ResolvePath(""), id, os.Environ())
	if err != nil {
		return nil, err
	}
	cmd.Env = perfemulate.WithPluginEnvironment(pm.pluginProfilingEnvironment(childEnv))

	cmd.Env = pluginLaunchEnv(cmd.Env, append(pm.pluginCrashEnv(id), pluginVersionEntries(metadata.Version)...))
	if pm.telemetryConfigFn != nil {
		cfg, configErr := pm.telemetryConfigFn(id)
		if configErr != nil {
			return nil, configErr
		}
		previousCleanup := snapshotCleanup
		snapshotCleanup = func() {
			if cfg.Cleanup != nil {
				cfg.Cleanup()
			}
			if previousCleanup != nil {
				previousCleanup()
			}
		}
		cmd.Env = append(cmd.Env, pluginTelemetryEnv(cfg)...)
	}

	// A plugin whose installed manifest declares the credential capability is launched with the transport of its
	// process (credentialLaunch); any other is launched, and spoken to, exactly as it was before the host could bind one.
	plugins, dialOptions := credentialLaunch(metadata, versionedPlugins(), sdk.GRPCDialOptions())
	processLogger := hclog.NewInterceptLogger(&hclog.LoggerOptions{
		Name:   id,
		Output: logOutput,
		Level:  hclog.Debug,
		// The host's own log of the plugin process is JSON as well, so that a plugin's
		// level and fields reach pluginlog as structure.
		JSONFormat: true,
	})
	process := &processStart{pid: 0, ended: make(chan struct{}, 1), record: func(pid int) {
		if recordErr := pm.recordBackendProcess(id, location, pid); recordErr != nil {
			// A process is not always readable while it starts; it is recorded again once it has answered, and the load fails if it cannot be then.
			telemetryutil.LogError(pm.lifecycleCtx(id), pm.logger, logging.LevelWarn, "the plugin's process could not be recorded as it started", recordErr, "pluginID", id)
		}
	}}
	processLogger.RegisterSink(process)
	pluginClient := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: sdk.HandshakeConfig(metadata.ID),
		// Every protocol number up to a ceiling, so that go-plugin names the protocol of any plugin instead of refusing it with a string, and the host decides from the number (protocol.go).
		VersionedPlugins: plugins,
		// Reuse the process listener for callback services. Separate broker
		// listeners use the host's TMPDIR, whose profile-scoped path can exceed
		// Unix socket limits even when the plugin has a verified short socket root.
		// Activity, host-connection and credential bindings complete sequentially before admission.
		GRPCBrokerMultiplex: true,
		// AutoMTLS makes go-plugin generate a throwaway certificate for this
		// launch, hand its public half to the child in PLUGIN_CLIENT_CERT, and
		// require the child to serve TLS that demands that exact client
		// certificate; the host pins the child's own certificate from the
		// handshake line. The plugin creates its listener (a Unix socket, or
		// loopback TCP on Windows) before the host connects; without AutoMTLS a
		// local process that connected in that window is served plaintext gRPC
		// as if it were the host, with it that process is refused. A local
		// process that connects before the host can still hold the plugin's only
		// accepted connection and make that plugin's start fail. The
		// environment carries only the host's public certificate; the private
		// keys never leave the memory of the process that made them, so the
		// limit is a process that can read the host's memory or run as the
		// host. This does not contain a hostile plugin. Brokered callback
		// connections use the same certificates.
		AutoMTLS:         true,
		GRPCDialOptions:  append(dialOptions, grpc.WithStatsHandler(newPluginRPCTrace()), grpc.WithChainUnaryInterceptor(pm.quit.interceptor(cmd.Cancel))),
		Cmd:              cmd,
		Stderr:           pm.newStderrRing(id),
		SkipHostEnv:      true,
		StartTimeout:     pm.loaderStartTimeout(),
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		Logger:           processLogger,
	})

	started := time.Now()
	rpcClient, err := handshake(pluginClient, cmd)
	if err != nil {
		if _, refused := plugintypes.IncompatibilityOf(err); refused {
			// The handshake ended the plugin's process without a word to it and awaited its reaping: there is nothing to Kill (go-plugin's Kill asks the plugin to stop, on a channel it would have to be dialled for), and
			// the refusal is the host's own decision, never a timeout, however long the plugin took to answer.
			pm.forgetBackendProcess(id)
			return nil, err
		}
		// A plugin that neither said it was ready nor ended within the start timeout is a timeout, whatever go-plugin calls it (startTimeoutError).
		overran := time.Since(started) >= pm.loaderStartTimeout()
		// Client errors do not imply process exit. Kill waits for go-plugin's
		// runner before deferred cleanup may remove a Windows executable.
		pm.killWithin(pm.ctx, id, pluginClient.Kill)
		pm.forgetBackendProcess(id)
		var refusedByGoPlugin handshakeError
		isHandshake := errors.As(err, &refusedByGoPlugin)
		switch {
		case overran && isHandshake:
			// go-plugin's own words for it ("timeout while waiting for plugin to start") are fixed, and the legacy page says them.
			err = startTimeoutError{err: refusedByGoPlugin.cause}
		case overran:
			err = startTimeoutError{err: err}
		case isHandshake:
			telemetryutil.LogError(pm.lifecycleCtx(id), pm.logger, logging.LevelWarn, "go-plugin refused the handshake of the plugin's process", refusedByGoPlugin.cause, "pluginID", id)
		}
		return nil, err
	}

	backend := plugintypes.NewExternalBackend(pluginClient, rpcClient)
	// Recorded again now that it has answered: what it runs is settled. A process that cannot be recorded is not left to run, because nothing would know it after a crash of the host.
	if process.pid != 0 {
		if recordErr := pm.recordBackendProcess(id, location, process.pid); recordErr != nil {
			pm.killWithin(pm.ctx, id, backend.Kill)
			pm.forgetBackendProcess(id)
			return nil, recordErr
		}
	}
	// Closing the channel releases pending requests even when the transport
	// cannot observe process exit. Do not retain retired generations until quit.
	client, ok := rpcClient.(*goplugin.GRPCClient)
	if !ok {
		pm.killWithin(pm.ctx, id, backend.Kill)
		return nil, fmt.Errorf("expected gRPC plugin client, got %T", rpcClient)
	}
	detach := context.AfterFunc(pm.quit.processContext(), func() { _ = client.Conn.Close() })
	cleanup := snapshotCleanup
	backend.SetProcessCleanup(func() {
		detach()
		if cleanup != nil {
			cleanup()
		}
	})
	snapshotCleanup = nil // lifecycle now owns cleanup until the process exits
	go pm.watchProcessExit(id, backend, process.ended)
	return backend, nil
}

// ReloadPlugin stops and re-loads a plugin. One that works takes the place of a crash recovery that waits to reload it
// (besideRecovery).
func (pm *pluginManager) ReloadPlugin(id string) (plugintypes.PluginInfo, error) {
	started := time.Now()
	end := pm.lifecycleOp("plugin.Reload", id)
	if refused := pm.readLinkedManifestAnew(id); refused != nil {
		end(refused)
		var none plugintypes.PluginInfo
		return none, refused
	}
	settle := pm.besideRecovery(id)
	info, err := pm.tracedReload(id, started, func(err error) { settle(err); end(err) }) // end releases the plugin's lock
	if err == nil {
		pm.loadWaiting(id)
	} else {
		pm.loadWaiting()
	}
	return info, err
}

// besideRecovery is asked before a reload that is no recovery's, and returns what is told how it ended. A reload that works
// ends the crash recovery that waits to reload the plugin, and its crash budget, so that a crash of the process it started
// is recovered as any other. One that fails leaves both: the recovery goes on from the record that the reload left, or
// whoever presses would be worse off than who waits. The caller holds the plugin's lifecycle lock until it was told, which a
// recovery holds while it makes an attempt.
func (pm *pluginManager) besideRecovery(id string) func(error) {
	if pm.healthChecker == nil {
		return func(error) {}
	}
	waits := pm.healthChecker.waiting(id)
	if waits == nil {
		// Nothing to go on with: a reload that is not refused gives new tries.
		ended := pm.holds(id) && pm.guardUninstallRecovery(id) == nil && pm.guardArchiveRecovery(id) == nil && pm.healthChecker.CancelRecovery(id)
		return func(err error) {
			if err != nil && ended {
				pm.recoveryAbandoned(id, "the reload that took the recovery's place failed")
			}
		}
	}
	return func(err error) {
		if err == nil {
			pm.healthChecker.CancelRecovery(id)
			return
		}
		waits.owned = pm.healthChecker.recordNow(id)
	}
}

// recoveryAbandoned tells that a crash recovery which was cancelled ended with the plugin failed. A window cannot tell
// this alone: each failed try of a recovery that goes on also reports Failed.
func (pm *pluginManager) recoveryAbandoned(id, sentence string) {
	pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{PluginID: id, Error: sentence})
}

// recoveryReload reloads a plugin whose crash is being recovered; the caller holds its lifecycle lock. The recovery of
// a controller's report is traced and logged as a reload.
func (pm *pluginManager) recoveryReload(id string, crashed *probedCrash) (plugintypes.PluginInfo, error) {
	if !crashed.reported {
		return pm.reloadPluginLocked(id)
	}
	started := time.Now()
	_, end := pm.lifecycleScope("plugin.Reload", id)
	return pm.tracedReload(id, started, end)
}

// tracedReload is reloadPluginLocked inside the reload's span, which end closes, with the log of its outcome.
func (pm *pluginManager) tracedReload(
	id string, started time.Time, end func(error),
) (_ plugintypes.PluginInfo, resultErr error) {
	defer func() {
		end(resultErr)
		if resultErr == nil {
			pm.logger.Infow(pm.lifecycleCtx(id), "plugin reloaded", "pluginID", id,
				"durationMs", time.Since(started).Milliseconds())
		} else {
			// The reload's own error is the host's, whatever it failed on.
			cause := resultErr
			if wrapped := new(apperror.AppError); errors.As(resultErr, &wrapped) && wrapped.Err != nil {
				cause = wrapped.Err
			}
			telemetryutil.LogError(pm.lifecycleCtx(id), pm.logger, logging.LevelError, "plugin reload failed", resultErr, "pluginID", id,
				"errorClass", telemetryutil.ErrorClass(resultErr), "causeClass", telemetryutil.ErrorClass(cause),
				"durationMs", time.Since(started).Milliseconds())
		}
	}()
	return pm.reloadPluginLocked(id)
}

func (pm *pluginManager) reloadPluginLocked(id string) (plugintypes.PluginInfo, error) {
	// Only the uninstall can go on with a plugin whose uninstall is not finished: it stays as it is, listed, so that it can be uninstalled again.
	if err := pm.guardUninstallRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	if err := pm.guardArchiveRecovery(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}

	pm.recordsMu.RLock()
	record, ok := pm.records[id]
	var existing plugintypes.PluginStateRecord
	revision := ""
	if ok {
		existing = record.ToStateRecord()
		revision = record.Revision
	}
	pm.recordsMu.RUnlock()
	if !ok {
		return plugintypes.PluginInfo{}, apperror.New(apperror.TypePluginNotLoaded, http.StatusNotFound,
			"Plugin not loaded",
			fmt.Sprintf("Plugin '%s' is not currently loaded.", id)).WithInstance(id)
	}

	opts := &LoadPluginOptions{
		DevMode:         false,
		DevModePath:     "",
		ExistingState:   &existing,
		packageRevision: revision,
	}

	pm.noteConnections(id, false)
	// Listed, stopped, until the load replaces it: what writes the state file meanwhile writes it too.
	if err := pm.unloadLocked(id, true); err != nil {
		return plugintypes.PluginInfo{}, apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Failed to unload plugin during reload").WithInstance(id)
	}
	pm.recordsMu.RLock()
	stopped := pm.records[id]
	pm.recordsMu.RUnlock()
	// The plugin is stopped and about to start again: the window is told it is gone before it is told it runs again (EventStateChange to Running, from the load below), so what it reads last is true.
	emitUnloaded(pm.emitter, id, UnloadReloaded)
	info, err := pm.loadPluginLocked(id, opts)
	if err != nil && pm.settleUnreplaced(id, stopped, err) {
		// The load was refused before it began (a recovery that is pending, a source the workspace does not select): it stored no failed record, and the window was just told the plugin starts again, so it is told that it will not.
		emitLoadFailed(pm.emitter, id, err)
	}
	return info, err
}

// settleUnreplaced settles the entry that a reload left for its load to replace, where the load was refused and did not, and says whether it did.
// The entry is dropped. Where an uninstall began meanwhile (it writes its marker without the lifecycle lock) it stays, failed: only a plugin that
// is listed can be uninstalled again. A built-in's entry is its own. The caller holds the plugin's lifecycle lock.
func (pm *pluginManager) settleUnreplaced(id string, stopped *plugintypes.PluginRecord, cause error) bool {
	uninstalling := pm.guardUninstallRecovery(id) != nil
	pm.recordsMu.Lock()
	record := pm.records[id]
	if record != nil && (record != stopped || record.Origin == builtinPluginOrigin) {
		pm.recordsMu.Unlock()
		return false
	}
	if record == nil || !uninstalling {
		delete(pm.records, id)
		pm.recordsMu.Unlock()
		return true
	}
	pm.recordsMu.Unlock()
	pm.storeFailedRecord(id, record, cause)
	return true
}

// RetryFailedPlugin reloads a plugin on a person's request (e.g. the UI "Retry Plugin" button): ReloadPlugin under the
// retry's span. A retry that works ends a waiting crash recovery and resets the crash budget, and one that fails
// leaves both (besideRecovery). Automated crash recovery uses recoveryReload, which keeps the budget.
func (pm *pluginManager) RetryFailedPlugin(id string) (_ plugintypes.PluginInfo, resultErr error) {
	_, endRetry := pm.lifecycleScope("plugin.Retry", id)
	defer func() { endRetry(resultErr) }()
	return pm.ReloadPlugin(id)
}

// UnloadPlugin unloads a plugin, stopping it if running.
// If the plugin is already unloaded, this is a no-op.
func (pm *pluginManager) UnloadPlugin(id string) error {
	return pm.unloadPlugin(id, false)
}

// unloadPlugin is UnloadPlugin. reloads says that a load of the plugin follows.
func (pm *pluginManager) unloadPlugin(id string, reloads bool) (resultErr error) {
	end := pm.lifecycleOp("plugin.Unload", id)
	defer func() { end(resultErr) }()
	if err := pm.guardArchiveRecovery(id); err != nil {
		return err
	}
	if reloads {
		pm.noteConnections(id, false)
	} else {
		pm.noteTurnedOff(id)
	}
	return pm.unloadPluginLocked(id)
}

func (pm *pluginManager) unloadPluginLocked(id string) error {
	return pm.unloadLocked(id, false)
}

// unloadLocked stops the plugin. keepListed leaves its entry, stopped, for a load that follows; a built-in's entry always stays.
func (pm *pluginManager) unloadLocked(id string, keepListed bool) error {
	pm.HasUnbackedUI()
	pm.recordsMu.RLock()
	record, ok := pm.records[id]
	if ok {
		snapshot := *record
		record = &snapshot
	}
	pm.recordsMu.RUnlock()
	if !ok {
		return nil // idempotent: not loaded = success
	}

	var cleanupErr error
	if record.Phase == lifecycle.PhaseRunning {
		cleanupErr = pm.stopPlugin(record)
	}
	cleanupErr = errors.Join(cleanupErr, pm.shutdownPlugin(id, record))
	if cleanupErr != nil {
		pm.storeFailedRecord(id, record, cleanupErr)
		return cleanupErr
	}
	pm.observeManagedLifecycle(id, record.DevPath, pm.managedRuntimeGeneration(id, record.DevPath), false, false, nil)

	pm.recordsMu.Lock()
	if record.Origin == "builtin" {
		record.Phase = lifecycle.PhaseStopped
		pm.records[id] = record
	} else {
		if keepListed {
			record.Phase = lifecycle.PhaseStopped
			pm.records[id] = record
		} else {
			delete(pm.records, id)
		}
		pm.replaceExtensionLocked(id, nil)
	}
	pm.recordsMu.Unlock()
	if record.Origin == "builtin" {
		record.StateMachine.ForcePhase(record.Phase, "built-in unloaded")
	}
	return nil
}

// initPlugin initializes all plugin controllers.
func (pm *pluginManager) initPlugin(record *plugintypes.PluginRecord) (resultErr error) {
	if record == nil {
		return errors.New("record is nil")
	}
	_, endInit := pm.lifecycleScope("plugin.Init", record.ID)
	defer func() { endInit(resultErr) }()
	ctx := context.Background()
	pluginID := record.ID

	for name, manager := range pm.managers {
		if err := manager.OnPluginInit(ctx, pluginID, record.Metadata); err != nil {
			return fmt.Errorf("initialize plugin manager %s: %w", name, err)
		}
	}

	if ctrl := pm.connlessControllers[capability.Settings]; ctrl != nil {
		ctrl.OnPluginInit(pluginID, record.Metadata)
	}

	for cap, ctrl := range pm.connfullControllers {
		if ctrl == nil || cap == capability.Settings {
			continue
		}
		ctrl.OnPluginInit(pluginID, record.Metadata)
	}
	for cap, ctrl := range pm.connlessControllers {
		if ctrl == nil || cap == capability.Settings {
			continue
		}
		ctrl.OnPluginInit(pluginID, record.Metadata)
	}

	return nil
}

// startPlugin starts all plugin controllers using lifecycle-based capability detection.
func (pm *pluginManager) startPlugin(record *plugintypes.PluginRecord, backend plugintypes.PluginBackend, dependencyOwner ...bool) (resultErr error) {
	if record == nil {
		return errors.New("record is nil")
	}
	startSpan, endStartSpan := pm.lifecycleScope("plugin.StartPlugin", record.ID)
	defer func() {
		startSpan.SetAttributes(attribute.String("capabilities", lifecycleCapabilityList(record.Capabilities)))
		endStartSpan(resultErr)
	}()

	ctx := context.Background()
	pluginID := record.ID
	var started []plugintypes.LifecycleController
	committed := false
	defer func() {
		if !committed {
			for i := len(started) - 1; i >= 0; i-- {
				resultErr = errors.Join(resultErr, controllerFailure(started[i].OnPluginStop(pluginID, record.Metadata)))
			}
		}
	}()

	// Record the negotiated SDK protocol version.
	version := backend.NegotiatedVersion()
	record.ProtocolVersion = version
	if version < plugintypes.CurrentProtocolVersion {
		pm.logger.Warnw(ctx, "plugin uses deprecated SDK protocol version",
			"pluginID", pluginID, "version", version,
			"current", plugintypes.CurrentProtocolVersion)
		pm.emitter.Emit(EventDeprecatedProtocol, DeprecatedProtocolPayload{
			PluginID:       pluginID,
			Version:        version,
			CurrentVersion: plugintypes.CurrentProtocolVersion,
		})
	}

	for name, manager := range pm.managers {
		if err := manager.OnPluginStart(ctx, pluginID, record.Metadata); err != nil {
			return fmt.Errorf("start plugin manager %s: %w", name, err)
		}
	}

	// Detect capabilities via the backend.
	var detectedCaps []capability.Capability
	record.UndeclaredCapabilities, record.UnservedCapabilities = nil, nil
	if detector, ok := backend.(plugintypes.CapabilityDetector); ok {
		capStrings, err := detector.DetectCapabilities()
		if err != nil {
			return fmt.Errorf("detect plugin capabilities: %w", err)
		}
		reported, err := capStringsToCapabilities(capStrings)
		if err != nil && slices.Contains(capStrings, retiredToolsCapability) {
			return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
				PluginProtocol: version, Accepted: plugintypes.AcceptedProtocols(), Wire: true, WaitsFor: "", MinOmniview: nil,
			}}
		}
		if err != nil {
			return fmt.Errorf("detect plugin capabilities: %w", err)
		}
		var undeclared, unserved []capability.Capability
		detectedCaps, undeclared, unserved = activeCapabilities(record.Metadata, reported)
		record.UndeclaredCapabilities, record.UnservedCapabilities = undeclared, unserved
		if len(undeclared) != 0 {
			pm.logger.Warnw(ctx, "plugin reports capabilities its manifest does not declare; they are not active",
				"pluginID", pluginID, "capabilities", undeclared)
		}
		if len(unserved) != 0 {
			pm.logger.Warnw(ctx, "plugin declares capabilities that this host does not serve; they are not active",
				"pluginID", pluginID, "capabilities", unserved)
		}
	}

	record.Capabilities = detectedCaps
	// Settings hydration must precede other declared providers, but settings is
	// optional like every other capability. Never dispense an undeclared provider.
	for _, detected := range detectedCaps {
		if detected != capability.Settings {
			continue
		}
		if ctrl := pm.connlessControllers[capability.Settings]; ctrl != nil {
			started = append(started, ctrl)
			if err := ctrl.OnPluginStart(pluginID, record.Metadata, backend); err != nil {
				return startFailure("settings", err)
			}
		}
		break
	}

	// Start controllers for detected capabilities.
	for _, cap := range detectedCaps {
		if cap == capability.Settings {
			continue
		}
		ctrl := pm.controllerFor(cap)
		if ctrl == nil {
			continue
		}
		started = append(started, ctrl)
		if cap == capability.Resource && len(dependencyOwner) != 0 && dependencyOwner[0] {
			if noAuto, ok := ctrl.(interface {
				OnPluginStartWithoutAutoConnect(string, config.PluginMeta, plugintypes.PluginBackend) error
			}); ok {
				if err := noAuto.OnPluginStartWithoutAutoConnect(pluginID, record.Metadata, backend); err != nil {
					return startFailure(cap.String(), err)
				}
				continue
			}
			return fmt.Errorf("resource controller cannot suppress dependency auto-connect")
		}
		if err := ctrl.OnPluginStart(pluginID, record.Metadata, backend); err != nil {
			return startFailure(cap.String(), err)
		}
	}

	pm.logger.Infow(ctx, "detected plugin capabilities",
		"pluginID", record.Metadata.ID,
		"capabilities", record.Capabilities,
	)

	committed = true
	return nil
}

// activeCapabilities is what the host activates of what a process reports: a capability that the manifest also
// declares. Two rules stay as they were. Settings is registered by the SDK for a plugin that has settings, and no
// manifest declares it, so a reported settings is active. Credential has no controller: its own path binds it from
// the manifest (declaresCredential), and it is listed here only when declared. What a process reports that the
// manifest does not declare is returned apart, in the order reported; a name in it is on the host's list. A declared
// capability that the host serves nothing for (plugintypes.HostServes) is the third list: it is not active, and it is no mismatch.
func activeCapabilities(
	meta config.PluginMeta, reported []capability.Capability,
) ([]capability.Capability, []capability.Capability, []capability.Capability) {
	var active, undeclared, unserved []capability.Capability
	for _, c := range reported {
		if c == capability.Settings || slices.Contains(meta.Capabilities, string(c)) {
			if plugintypes.HostServes(c) {
				active = append(active, c)
			} else {
				unserved = append(unserved, c)
			}
			continue
		}
		undeclared = append(undeclared, c)
	}
	return active, undeclared, unserved
}

// retiredToolsCapability is the capability of hosts up to v0.36 that this one does not have: a process that reports it was built for such a host.
const retiredToolsCapability = "tools"

// errUnknownDetectedCapability is the failure of a plugin that reports a capability this host does not
// know (a plugin built on a newer SDK than this host). The sentence names no capability: the name is the
// plugin's text, and the load log carries the error's class only.
var errUnknownDetectedCapability = errors.New("unknown capability reported by the plugin")

// capStringsToCapabilities converts the capability names a plugin reports to Capability values. A name
// that is not on the capability list fails the start; nothing drops it silently.
func capStringsToCapabilities(caps []string) ([]capability.Capability, error) {
	var result []capability.Capability
	for _, capStr := range caps {
		c, ok := capability.Parse(capStr)
		if !ok {
			return nil, errUnknownDetectedCapability
		}
		result = append(result, c)
	}
	return result, nil
}

// stopPlugin stops all plugin controllers.
func (pm *pluginManager) stopPlugin(record *plugintypes.PluginRecord) error {
	if record == nil {
		return errors.New("record is nil")
	}

	ctx := context.Background()
	pluginID := record.ID
	pm.retireDeclared(pluginID, record.StateMachine)
	pm.retireExtension(pluginID)
	pm.retireThemeFamilies(pluginID)
	pm.retireConnectionSharing(pluginID)
	pm.retireActivities(pluginID)
	pm.retireHostGraph(pluginID)
	pm.retireCredential(pluginID)
	pm.detachTelemetryConfig(pluginID)

	// The data-only load path never initializes runtime managers or controllers.
	if record.Origin != builtinPluginOrigin && record.Metadata.IsDataOnly() {
		return nil
	}
	var errs []error
	for name, manager := range pm.managers {
		if err := manager.OnPluginStop(ctx, pluginID, record.Metadata); err != nil {
			errs = append(errs, fmt.Errorf("stop plugin manager %s: %w", name, err))
		}
	}
	if ctrl := pm.connlessControllers[capability.Settings]; ctrl != nil {
		if err := pm.teardownFailure(record, ctrl.OnPluginStop(pluginID, record.Metadata)); err != nil {
			errs = append(errs, fmt.Errorf("stop settings: %w", err))
		}
	}
	for _, cap := range record.Capabilities {
		if cap == capability.Settings {
			continue
		}
		if ctrl := pm.controllerFor(cap); ctrl != nil {
			if err := pm.teardownFailure(record, ctrl.OnPluginStop(pluginID, record.Metadata)); err != nil {
				errs = append(errs, fmt.Errorf("stop %s: %w", cap, err))
			}
		}
	}

	return errors.Join(errs...)
}

// shutdownPlugin shuts down the plugin process and controllers.
func (pm *pluginManager) shutdownPlugin(pluginID string, record *plugintypes.PluginRecord) error {
	if record == nil {
		return errors.New("record is nil")
	}
	pm.retireDeclared(pluginID, record.StateMachine)
	pm.retireExtension(pluginID)
	pm.retireThemeFamilies(pluginID)
	// Revoke each generation now, but join the callback servers only after
	// reaping the child. gRPC Stop can wait for the peer to close its side of
	// a multiplexed stream, preventing us from ever sending that peer Shutdown.
	sharing := pm.detachConnectionSharing(pluginID)
	activities := pm.detachActivities(pluginID)
	graph := pm.detachHostGraph(pluginID)
	pm.retireCredential(pluginID)
	pm.detachTelemetryConfig(pluginID)

	ctx := context.Background()
	shutdownStarted := time.Now()
	_, endShutdown := pm.lifecycleScope("plugin.Shutdown", pluginID)

	var result error
	if record.Origin == builtinPluginOrigin || !record.Metadata.IsDataOnly() {
		result = pm.shutdownPluginRuntime(ctx, pluginID, record)
	}
	sharing.stop()
	activities.stop()
	graph.stop()
	phase := lifecycle.PhaseStopped
	detail := ""
	if result != nil {
		phase = lifecycle.PhaseFailed
		detail = result.Error()
	}
	pm.recordsMu.Lock()
	record.Phase = phase
	record.LastError = detail
	record.Backend = nil
	machine := record.StateMachine
	themesChanged := pm.retireThemeFamiliesLocked(pluginID)
	pm.recordsMu.Unlock()
	pm.emitThemesChanged(pluginID, themesChanged)
	if machine != nil {
		machine.ForcePhase(phase, detail)
	}
	endShutdown(result)
	if result != nil {
		telemetryutil.LogError(ctx, pm.logger, logging.LevelWarn, "plugin shutdown failed", result, "pluginID", pluginID,
			"errorClass", telemetryutil.ErrorClass(result), "durationMs", time.Since(shutdownStarted).Milliseconds())
	} else {
		pm.logger.Infow(ctx, "plugin stopped", "pluginID", pluginID,
			"durationMs", time.Since(shutdownStarted).Milliseconds())
	}
	return result
}

func (pm *pluginManager) shutdownPluginRuntime(ctx context.Context, pluginID string, record *plugintypes.PluginRecord) error {
	var errs []error
	for name, manager := range pm.managers {
		if err := manager.OnPluginShutdown(ctx, pluginID, record.Metadata); err != nil {
			errs = append(errs, fmt.Errorf("shutdown manager %s: %w", name, err))
		}
	}
	// Initialization registers every controller, even when startup fails before
	// capability negotiation. Retire all registrations, resource admission first.
	for cap, ctrl := range pm.connfullControllers {
		if ctrl == nil {
			continue
		}
		if err := pm.teardownFailure(record, ctrl.OnPluginShutdown(pluginID, record.Metadata)); err != nil {
			errs = append(errs, fmt.Errorf("shutdown %s: %w", cap, err))
		}
	}
	for cap, ctrl := range pm.connlessControllers {
		if cap == capability.Settings || ctrl == nil {
			continue
		}
		if err := pm.teardownFailure(record, ctrl.OnPluginShutdown(pluginID, record.Metadata)); err != nil {
			errs = append(errs, fmt.Errorf("shutdown %s: %w", cap, err))
		}
	}
	if ctrl := pm.connlessControllers[capability.Settings]; ctrl != nil {
		if err := pm.teardownFailure(record, ctrl.OnPluginShutdown(pluginID, record.Metadata)); err != nil {
			errs = append(errs, fmt.Errorf("shutdown settings: %w", err))
		}
	}
	return errors.Join(append(errs, pm.shutdownBackend(ctx, pluginID, record))...)
}

// shutdownBackend releases aggregate resources after capability retirement.
func (pm *pluginManager) shutdownBackend(ctx context.Context, pluginID string, record *plugintypes.PluginRecord) error {
	pm.recordsMu.RLock()
	backend := record.Backend
	pm.recordsMu.RUnlock()
	var stopErr error
	if backend != nil {
		// go-plugin's Kill already requests a graceful RPC close and waits
		// for exit. Closing twice makes even a healthy exit look like a
		// transport failure and forces a kill before the child can finish.
		if _, external := backend.(*plugintypes.ExternalBackend); !external || !pm.quit.retiring.Load() {
			stopErr = backend.Stop()
			if stopErr != nil {
				pm.logger.Debugw(ctx, "plugin backend stop reported an error", "pluginID", pluginID,
					"errorClass", telemetryutil.ErrorClass(stopErr))
			}
		}
		pm.killWithin(ctx, pluginID, backend.Kill)
		pm.discardPluginCrashSessions(pluginID)
	}
	if pm.pidTracker != nil {
		pm.pidTracker.Remove(pluginID)
		stopErr = errors.Join(stopErr, pm.pidTracker.Save())
	}
	return stopErr
}

// killBound is the longest the host waits for the end of a kill, here and after a load that failed. go-plugin's Kill gives the process 2 s to leave by
// itself, ends it, and then waits for its output to be closed, which something the plugin started can hold open for as
// long as it lives: that must not hold the plugin's lock, and with it the next Reload, turn off or update.
const killBound = 5 * time.Second

// killWithin kills a plugin's process and waits at most killBound for that to be done. Past it, the kill goes on by
// itself, and what follows the process's end (the removal of the private copy of its program) happens when it comes.
// Every go-plugin Kill of a plugin's process goes through here: it has no bound of its own.
func (pm *pluginManager) killWithin(ctx context.Context, pluginID string, kill func()) {
	killed := make(chan struct{})
	go func() {
		defer close(killed)
		kill()
	}()
	select {
	case <-killed:
	case <-time.After(killBound):
		pm.logger.Warnw(ctx, "plugin process is killed and its output is still held open; not waiting for it", "pluginID", pluginID)
	}
}

// controllerFor returns the controller registered for capability c, or nil.
// Resource controllers are connection-full; all others are connection-less.
func (pm *pluginManager) controllerFor(c capability.Capability) plugintypes.LifecycleController {
	if c == capability.Resource {
		return pm.connfullControllers[c]
	}
	return pm.connlessControllers[c]
}

// pluginTelemetryEnv returns the OMNIVIEW_TELEMETRY_* environment entries for a
// plugin process. The host environment cannot set them: createBackend drops every
// OMNIVIEW_TELEMETRY_* entry first. OMNIVIEW_TELEMETRY_LEVEL and OMNIVIEW_PLUGIN_LOG_LEVEL are
// added only when set.
func pluginTelemetryEnv(cfg TelemetryEnvConfig) []string {
	env := []string{
		"OMNIVIEW_TELEMETRY_ENABLED=" + strconv.FormatBool(cfg.Enabled),
		"OMNIVIEW_TELEMETRY_OTLP_ENDPOINT=" + cfg.OTLPEndpoint,
		"OMNIVIEW_TELEMETRY_AUTH_HEADER=Authorization",
		"OMNIVIEW_TELEMETRY_AUTH_VALUE=" + cfg.AuthToken,
		"OMNIVIEW_TELEMETRY_CLIENT_ID=" + cfg.ClientID,
		"OMNIVIEW_TELEMETRY_PROFILING=" + strconv.FormatBool(cfg.Profiling),
		"OMNIVIEW_TELEMETRY_PYROSCOPE_ENDPOINT=" + cfg.PyroscopeEndpoint,
		// Protocol 2: the host's receiver takes gzip traces and profile pushes. Plugins send
		// neither to an older host, which never sets this.
		"OMNIVIEW_TELEMETRY_PROTOCOL=2",
	}
	if cfg.Level != "" {
		env = append(env, "OMNIVIEW_TELEMETRY_LEVEL="+cfg.Level)
	}
	if cfg.LogLevel != "" {
		env = append(env, "OMNIVIEW_PLUGIN_LOG_LEVEL="+cfg.LogLevel)
	}
	return env
}
