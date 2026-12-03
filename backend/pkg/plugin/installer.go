package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/sync/errgroup"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

// InstallInDevMode installs a plugin from a directory selected via dialog.
func (pm *pluginManager) InstallInDevMode() (*config.PluginMeta, error) {
	path, err := application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, apperror.Cancelled()
	}
	info, err := pm.InstallDevPluginFromPath(path)
	if info.ID == "" {
		return nil, err
	}
	return &info.Metadata, err
}

// InstallDevPluginFromPath links a local source without opening a native dialog.
// A failed build/load returns the retained, recoverable record and a non-nil
// structured error; it does not represent a ready installation.
func (pm *pluginManager) InstallDevPluginFromPath(path string) (info plugintypes.PluginInfo, err error) {
	return pm.installDevPluginFromPath(path, nil)
}

//nolint:funlen,gocognit,nonamedreturns // The lifecycle transaction and deferred diagnostics share the same result.
func (pm *pluginManager) installDevPluginFromPath(path string, review *localPluginSelection) (info plugintypes.PluginInfo, err error) {
	l := pm.logger.Named("InstallDevPluginFromPath")
	var pluginID string
	buildAttempted := false
	_, install := pm.beginInstall("dev", "", "")
	defer func() {
		install.setPlugin(pluginID, "")
		install.finish(err)
	}()
	defer func() {
		if r := recover(); r != nil {
			l.Errorw(pm.ctx, "panic in dev install", "panic", r, "stack", string(debug.Stack()))
			err = apperror.Internal(fmt.Errorf("panic: %v", r), "Install in dev mode failed")
		}
		if err != nil {
			var appErr *apperror.AppError
			if !errors.As(err, &appErr) {
				appErr = apperror.Wrap(err, apperror.TypePluginInstallFailed,
					http.StatusInternalServerError, "Dev mode installation failed")
			}
			// Copy before adding occurrence-specific context.
			diagnostic := *appErr
			var logs []devserver.LogEntry
			var startupErr *devserver.StartupError
			if errors.As(err, &startupErr) {
				logs = startupErr.Logs
			} else if logsSource, ok := pm.devServerMgr.(interface {
				GetDevServerLogs(string, int) []devserver.LogEntry
			}); buildAttempted && pluginID != "" && ok {
				logs = logsSource.GetDevServerLogs(pluginID, 200)
			}
			if pluginID != "" {
				diagnostic.Instance = pluginID
			}
			diagnostic.Detail = devInstallDiagnostic(path, pluginID, appErr.Detail, logs)
			err = &diagnostic
		}
	}()

	path, err = filepath.Abs(path)
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return info, apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Invalid plugin source path")
	}
	metadata, err := parseMetadataFromPluginPath(path)
	if err != nil {
		return info, apperror.Wrap(err, apperror.TypePluginInstallFailed, http.StatusUnprocessableEntity, "Failed to parse plugin metadata")
	}
	pluginID = metadata.ID
	if review != nil && !review.matches(path, metadata) {
		return info, localSelectionChanged()
	}
	if err := pm.guardProductOwned(pluginID); err != nil {
		return info, err
	}
	if _, selectionErr := pm.validateManagedSource(metadata.ID, path, nil); selectionErr != nil {
		return info, selectionErr
	}

	// Reviewed paths already hold the selected ID's installation lock.
	if review == nil {
		installMu := pm.installOpsLock(metadata.ID)
		installMu.Lock()
		defer installMu.Unlock()
	} else if checkErr := pm.requireNewLocalPlugin(metadata.ID); checkErr != nil {
		return info, checkErr
	}

	if pm.devServerMgr == nil {
		return info, apperror.New(
			apperror.TypeSettingsMissingConfig, http.StatusUnprocessableEntity,
			"No dev server manager configured",
			"The dev server manager is not available. Ensure developer settings are configured.",
		).WithActions(apperror.OpenSettingsAction("developer"))
	}
	if err := pm.guardUninstallRecovery(metadata.ID); err != nil {
		return info, err
	}
	if err = pm.settleOwedBeforeInstall(pm.installBaseContext(), metadata.ID); err != nil {
		return info, apperror.Internal(err, "Stored credentials of the plugin could not be erased").WithInstance(metadata.ID)
	}
	pm.emitter.Emit(EventDevInstallStart, metadata)

	// Stop the watcher before unloading so it cannot reload the old source
	// during the swap. Never trust StartDevServerForPath's existing-ID path.
	if err = pm.unloadForReinstall(metadata.ID, UnloadReloaded, true); err != nil {
		pm.emitter.Emit(EventDevInstallError, metadata)
		return info, err
	}
	// The window was told the old build is gone (UnloadReloaded, when it held the plugin): a link that fails before the load, in the copy of the metadata, the dev server or the build, tells it the new build did not start,
	// so it does not wait for a plugin that is not coming. The load tells the window itself when it fails.
	loadAttempted := false
	defer func() {
		if err != nil && !loadAttempted {
			emitUnloaded(pm.emitter, metadata.ID, UnloadFailed)
		}
	}()
	if err = pm.prepareDevInstallDir(path, metadata); err != nil {
		pm.emitter.Emit(EventDevInstallError, metadata)
		return info, err
	}

	buildAttempted = true
	state, startErr := pm.devServerMgr.StartDevServerForPath(metadata.ID, path)
	if startErr != nil {
		return pm.failedDevInstall(metadata, path, lifecycle.PhaseFailed,
			apperror.Wrap(startErr, apperror.TypePluginBuildFailed, http.StatusInternalServerError, "Dev server failed to start"))
	}
	if state.GoStatus == devserver.DevProcessStatusError || state.ViteStatus == devserver.DevProcessStatusError {
		buildErr := apperror.New(apperror.TypePluginBuildFailed, http.StatusUnprocessableEntity,
			"Dev plugin build failed", state.LastError).WithInstance(metadata.ID)
		return pm.failedDevInstall(metadata, path, lifecycle.PhaseBuildFailed, buildErr)
	}

	loadAttempted = true
	info, err = pm.LoadPlugin(metadata.ID, &LoadPluginOptions{DevMode: true, DevModePath: path})
	if err != nil {
		return pm.failedDevInstall(metadata, path, lifecycle.PhaseFailed,
			apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to load plugin"))
	}
	if err = pm.persistPluginOperation(metadata.ID); err != nil {
		pm.emitter.Emit(EventDevInstallError, metadata)
		return info, err
	}
	pm.emitter.Emit(EventDevInstallComplete, metadata)
	return info, nil
}

func devInstallDiagnostic(path, pluginID, cause string, logs []devserver.LogEntry) string {
	const limit = 1800
	const truncated = "\n[Diagnostic truncated.]"
	var detail strings.Builder
	fmt.Fprintf(&detail, "Source: %s\n", path)
	if pluginID != "" {
		fmt.Fprintf(&detail, "Plugin: %s\n", pluginID)
	}
	fmt.Fprintf(&detail, "\n%s", cause)
	context := detail.String()
	contextLimit := limit
	if len(logs) > 0 {
		contextLimit = limit / 2
	}
	if utf8.RuneCountInString(context) > contextLimit {
		context = diagnosticPrefix(context, contextLimit-utf8.RuneCountInString(truncated)) + truncated
	}
	if len(logs) == 0 {
		return context
	}
	const header = "\n\nBuild output (newest retained lines; earlier output may be omitted):\n"
	remaining := limit - utf8.RuneCountInString(context) - utf8.RuneCountInString(header)
	start := len(logs)
	for start > 0 {
		entry := logs[start-1]
		size := 7 + utf8.RuneCountInString(entry.Timestamp) + utf8.RuneCountInString(entry.Source) + utf8.RuneCountInString(entry.Message)
		if size > remaining {
			break
		}
		remaining -= size
		start--
	}
	var result strings.Builder
	result.WriteString(context)
	result.WriteString(header)
	if start == len(logs) {
		message := logs[start-1].Message
		for remaining > 0 && len(message) > 0 {
			_, size := utf8.DecodeLastRuneInString(message)
			message = message[:len(message)-size]
			remaining--
		}
		result.WriteString(logs[start-1].Message[len(message):])
	} else {
		for _, entry := range logs[start:] {
			fmt.Fprintf(&result, "[%s] [%s] %s\n", entry.Timestamp, entry.Source, entry.Message)
		}
	}
	return result.String()
}

func diagnosticPrefix(value string, limit int) string {
	for offset := range value {
		if limit == 0 {
			return value[:offset]
		}
		limit--
	}
	return value
}

// installOpsLock serializes install/rebind/unlink/uninstall transactions, but
// does not hold the load/reload mutex while the watcher's initial build calls
// back into ReloadPlugin.
func (pm *pluginManager) installOpsLock(id string) *sync.Mutex {
	pm.pluginOpsMu.Lock()
	defer pm.pluginOpsMu.Unlock()
	if pm.installOpsLocks == nil {
		pm.installOpsLocks = make(map[string]*sync.Mutex)
	}
	mu := pm.installOpsLocks[id]
	if mu == nil {
		mu = &sync.Mutex{}
		pm.installOpsLocks[id] = mu
	}
	return mu
}

// unloadForReinstall stops the plugin so its files can be replaced or removed, and tells the window why it is gone: `cause` is what the caller is about to do (UnloadUninstalled to remove
// it, UnloadReloaded to put a new build in its place). A plugin the manager does not hold is not told of: no window holds an interface of it.
func (pm *pluginManager) unloadForReinstall(pluginID string, cause UnloadCause, tellWindow bool) error {
	held := pm.holds(pluginID)
	if pm.healthChecker != nil {
		pm.healthChecker.CancelRecovery(pluginID)
	}
	if pm.devServerMgr != nil && pm.devServerMgr.IsManaged(pluginID) {
		if err := pm.devServerMgr.StopDevServer(pluginID); err != nil {
			return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusConflict,
				"Failed to stop existing dev server").WithInstance(pluginID)
		}
	}
	if err := pm.UnloadPlugin(pluginID); err != nil {
		return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusConflict,
			"Failed to unload existing plugin").WithInstance(pluginID)
	}
	if held && tellWindow {
		emitUnloaded(pm.emitter, pluginID, cause)
	}
	return nil
}

func (pm *pluginManager) persistPluginOperation(pluginID string) error {
	if err := pm.writePluginStateJSON(); err != nil {
		pm.installLogger().Warnw(pm.installBaseContext(), "plugin state persist failed", "pluginID", pluginID,
			"errorClass", telemetryutil.ErrorClass(err))
		pm.emitter.Emit(EventStateWriteError, StateWriteErrorPayload{PluginID: pluginID, Detail: err.Error()})
		return apperror.Internal(err, "Failed to persist plugin state").WithInstance(pluginID)
	}
	return nil
}

// prepareDevInstallDir copies plugin.yaml from the dev source path into the
// plugin's install directory and creates the bin directory the GoWatcher
// transfers the built binary into.
func (pm *pluginManager) prepareDevInstallDir(path string, metadata *config.PluginMeta) error {
	if err := pm.transferPluginBuild(path, metadata, metadata.ID, plugintypes.BuildOpts{
		ExcludeBackend: true,
		ExcludeUI:      true,
		GoPath:         "",
		PnpmPath:       "",
		NodePath:       "",
	}); err != nil {
		return apperror.Wrap(
			err, apperror.TypePluginInstallFailed, http.StatusInternalServerError, "Failed to copy plugin metadata",
		)
	}

	installLocation := pm.pluginsRoot.ResolvePath(metadata.ID)
	if err := os.MkdirAll(filepath.Join(installLocation, "bin"), 0755); err != nil {
		return apperror.Wrap(
			err, apperror.TypePluginInstallFailed, http.StatusInternalServerError, "Failed to create plugin bin directory",
		)
	}
	// A failed build of a newly linked source must not leave the previous
	// source's executable available for startup/reload.
	if err := os.Remove(filepath.Join(installLocation, "bin", plugintypes.BinaryName())); err != nil && !os.IsNotExist(err) {
		return apperror.Wrap(err, apperror.TypePluginInstallFailed, http.StatusInternalServerError,
			"Failed to remove previous dev plugin binary")
	}
	return nil
}

// failedDevInstall preserves the source binding so watcher/manual reload can
// recover after a failed initial build or load. Failure is never completion.
func (pm *pluginManager) failedDevInstall(
	metadata *config.PluginMeta,
	path string,
	phase lifecycle.PluginPhase,
	cause error,
) (plugintypes.PluginInfo, error) {
	record := plugintypes.NewPluginRecord(metadata.ID, *metadata, phase)
	record.DevMode = true
	record.DevPath = path
	record.LastError = cause.Error()
	pm.recordsMu.Lock()
	pm.records[metadata.ID] = record
	pm.recordsMu.Unlock()
	pm.emitter.Emit(EventDevInstallError, metadata)
	if persistErr := pm.persistPluginOperation(metadata.ID); persistErr != nil {
		return record.ToInfo(), apperror.Wrap(errors.Join(cause, persistErr),
			apperror.TypePluginInstallFailed, http.StatusInternalServerError,
			"Dev install failed and state could not be persisted").WithInstance(metadata.ID)
	}
	return record.ToInfo(), cause
}

// InstallFromPathPrompt installs a plugin from a file selected via dialog.
func (pm *pluginManager) InstallFromPathPrompt() (*config.PluginMeta, error) {
	path, err := application.Get().Dialog.OpenFile().
		PromptForSingleSelection()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, apperror.Cancelled()
	}

	return pm.InstallPluginFromPath(path)
}

// InstallPluginVersion installs a plugin from the registry.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) InstallPluginVersion(
	pluginID string,
	version string,
) (meta *config.PluginMeta, err error) {
	installMu := pm.installOpsLock(pluginID)
	installMu.Lock()
	defer installMu.Unlock()
	return pm.installPluginVersionLocked(pluginID, version, "", nil)
}

// MarketplaceRelease is a selection from the registry and the installed identity reviewed with it.
type MarketplaceRelease struct {
	PreviousVersion  *string `json:"previousVersion"`
	Version          string  `json:"version"`
	Channel          string  `json:"channel"`
	RegistrySource   string  `json:"registrySource"`
	ArtifactChecksum string  `json:"artifactChecksum"`
	PreviousChannel  string  `json:"previousChannel"`
	PreviousRevision string  `json:"previousRevision"`
	PinChannel       bool    `json:"pinChannel"`
}

func (selection *MarketplaceRelease) checkInstalled(current *plugintypes.PluginRecord, _ *config.PluginMeta) error {
	if selection == nil || (current == nil && selection.PreviousVersion == nil && selection.PreviousRevision == "") ||
		(current != nil && selection.PreviousVersion != nil && current.Enabled && !current.DevMode &&
			selection.PreviousRevision != "" && current.Revision == selection.PreviousRevision &&
			current.Metadata.Version == *selection.PreviousVersion && current.ReleaseChannel == selection.PreviousChannel) {
		return nil
	}
	return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
		"Installed plugin changed", "Review the current installed version and enablement before changing the package.")
}

// InstallMarketplaceRelease commits the selection only if its installed identity and registry still match.
func (pm *pluginManager) InstallMarketplaceRelease(pluginID string, selection MarketplaceRelease) (*config.PluginMeta, error) {
	if selection.RegistrySource == "" || selection.Version == "" ||
		!registry.IsArtifactChecksum(selection.ArtifactChecksum) || !validChannelVersion(selection.Channel, selection.Version) {
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Invalid marketplace selection", "Choose a published version before changing the package.")
	}

	installMu := pm.installOpsLock(pluginID)
	installMu.Lock()
	defer installMu.Unlock()

	pm.recordsMu.RLock()
	err := selection.checkInstalled(pm.records[pluginID], nil)
	pm.recordsMu.RUnlock()
	if err != nil {
		return nil, err
	}

	channel := ""
	if selection.PinChannel {
		channel = selection.Channel
	}
	return pm.installPluginVersionLocked(pluginID, selection.Version, channel, &selection)
}

// installPluginVersionLocked requires the plugin's installation lock.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) installPluginVersionLocked(pluginID, version, channel string, selection *MarketplaceRelease) (meta *config.PluginMeta, err error) {
	ctx, install := pm.beginInstall("registry", pluginID, version)
	defer func() { install.finish(err) }()
	if err := pm.guardProductOwned(pluginID); err != nil {
		return nil, err
	}
	if err := pm.guardUninstallRecovery(pluginID); err != nil {
		return nil, err
	}
	if err := pm.guardArchiveRecovery(pluginID); err != nil {
		return nil, err
	}
	pm.emitter.Emit(EventUpdateStarted, UpdatePayload{PluginID: pluginID, Version: version})

	pm.syncRegistryURL()
	source := ""
	var check archiveInstallCheck
	if selection != nil {
		source = selection.RegistrySource
		check = selection.checkInstalled
	}
	downloadCtx, downloadSpan := installSpanChild(ctx, "plugin.Download", pluginID, attribute.String("version", version))
	tmpPath, digest, err := pm.registryClient.DownloadPluginFromSource(downloadCtx, pluginID, version, source)
	if err != nil {
		installSpanEnd(downloadSpan, err)
		if errors.Is(err, registry.ErrMarketplaceChanged) {
			err = apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
				"Marketplace changed", "Refresh the marketplace and review the currently published package.")
		}
		if errors.Is(err, registry.ErrInvalidMarketplaceKey) {
			err = apperror.New(apperror.TypeSettingsInvalidConfig, http.StatusUnprocessableEntity,
				"Invalid marketplace verification key", "Correct or clear the registry public key in Developer settings.").
				WithActions(apperror.OpenSettingsAction("developer"))
		}
		pm.installLogger().Errorw(ctx, "plugin download failed", "pluginID", pluginID, "version", version,
			"errorClass", telemetryutil.ErrorClass(err))
		pm.emitter.Emit(EventUpdateError, UpdateErrorPayload{PluginID: pluginID, Error: err.Error()})
		return nil, err
	}
	if info, statErr := os.Stat(tmpPath); statErr == nil {
		downloadSpan.SetAttributes(attribute.Int64("bytes", info.Size()))
		pm.installLogger().Debugw(ctx, "plugin archive downloaded", "pluginID", pluginID, "version", version,
			"bytes", info.Size())
	}
	installSpanEnd(downloadSpan, nil)
	defer os.Remove(tmpPath) // DownloadPlugin transfers ownership of this temporary archive.
	if selection != nil && digest != selection.ArtifactChecksum {
		err = apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Marketplace package changed", "Refresh and review the newly published package before installing it.")
		pm.emitter.Emit(EventUpdateError, UpdateErrorPayload{PluginID: pluginID, Error: err.Error()})
		return nil, err
	}

	pm.installLogger().Debugw(ctx, "installing plugin from downloaded archive", "pluginID", pluginID, "version", version)
	meta, err = pm.installPluginArchive(ctx, tmpPath, pluginID, version, channel, digest, check)
	if err != nil {
		pm.emitter.Emit(EventUpdateError, UpdateErrorPayload{PluginID: pluginID, Error: err.Error()})
		return meta, err
	}

	pm.emitter.Emit(EventUpdateComplete, UpdatePayload{PluginID: pluginID, Version: version})
	return meta, nil
}

// InstallPluginFromPath installs a caller-owned tarball without deleting it.
// Download callers, not this transaction, own temporary archive cleanup.
//
//nolint:nonamedreturns // Deferred telemetry records the returned metadata and error.
func (pm *pluginManager) InstallPluginFromPath(path string) (meta *config.PluginMeta, err error) {
	ctx, install := pm.beginInstall("path", "", "")
	defer func() {
		if meta != nil {
			install.setPlugin(meta.ID, meta.Version)
		}
		install.finish(err)
	}()
	return pm.installPluginArchive(ctx, path, "", "", "", "", nil)
}

// installPluginArchive requires the requested identity lock when provided.
// Unreviewed local archives acquire the lock for their manifest identity.
func (pm *pluginManager) installPluginArchive(
	ctx context.Context, path, requestedID, version, channel, verifiedDigest string,
	check archiveInstallCheck,
) (*config.PluginMeta, error) {
	log := pm.installLogger()
	if !isGzippedTarball(path) {
		log.Warnw(ctx, "plugin package rejected", "reason", "not_gzip_tarball", "pluginID", requestedID)
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Invalid plugin package",
			fmt.Sprintf("The file at '%s' is not a valid tar.gz archive.", path)).
			WithSuggestions("Ensure the file is a .tar.gz plugin package")
	}

	if err := checkTarball(path); err != nil {
		log.Warnw(ctx, "plugin package rejected", "reason", "corrupt_tarball", "pluginID", requestedID,
			"errorClass", telemetryutil.ErrorClass(err))
		return nil, apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Corrupt plugin package").
			WithSuggestions("Re-download the plugin package and try again")
	}

	metadata, err := parseMetadataFromArchive(path)
	if err != nil {
		return nil, apperror.Wrap(
			err, apperror.TypePluginInstallFailed, http.StatusInternalServerError, "Failed to parse plugin metadata",
		)
	}
	installSpanSetPlugin(ctx, metadata.ID, "")
	if requestedID != "" && metadata.ID != requestedID {
		log.Warnw(ctx, "plugin package rejected", "reason", "identity_mismatch", "pluginID", requestedID)
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Plugin package identity mismatch",
			fmt.Sprintf("Requested plugin %q, but the package contains %q.", requestedID, metadata.ID)).
			WithInstance(requestedID)
	}
	if err := pm.guardProductOwned(metadata.ID); err != nil {
		return nil, err
	}
	if requestedID == "" {
		installMu := pm.installOpsLock(metadata.ID)
		installMu.Lock()
		defer installMu.Unlock()
	}
	if check != nil {
		pm.recordsMu.RLock()
		checkErr := check(pm.records[metadata.ID], metadata)
		pm.recordsMu.RUnlock()
		if checkErr != nil {
			return nil, checkErr
		}
	}
	if err := pm.guardUninstallRecovery(metadata.ID); err != nil {
		return nil, err
	}
	if err := pm.guardArchiveRecovery(metadata.ID); err != nil {
		return nil, err
	}
	if err = pm.settleOwedBeforeInstall(ctx, metadata.ID); err != nil {
		return nil, apperror.Internal(err, "Stored credentials of the plugin could not be erased").WithInstance(metadata.ID)
	}

	statePublished, err := pm.installArchiveCandidate(ctx, path, metadata, version, channel, verifiedDigest, check)
	if err != nil {
		var problem *apperror.AppError
		if !errors.As(err, &problem) || problem.Type != apperror.TypePluginCommittedCleanupPending {
			pm.emitter.Emit(EventInstallError, metadata)
		}
		if statePublished {
			return metadata, err
		}
		return nil, err
	}

	return metadata, nil
}

// UninstallPlugin uninstalls a plugin from the manager and removes it from the filesystem.
// It also erases the credential-class state the plugin has outside its directory, as the last
// step of the uninstall's recovery path (see finishUninstall). Until that has succeeded the
// uninstall is incomplete: the plugin stays listed as failed, its ID cannot be installed
// again, and uninstalling it again, also after a restart, retries the erase.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) UninstallPlugin(id string) (info plugintypes.PluginInfo, err error) {
	ctx, span := installSpanChild(pm.installBaseContext(), "plugin.Uninstall", id)
	defer func() { installSpanEnd(span, err) }()
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	return pm.uninstallPlugin(ctx, id)
}

// UnlinkDevPlugin stops and removes the installed dev binding and copied build
// artifacts using the normal uninstall transaction. The source tree is never
// removed. Installed (non-dev) plugins must use UninstallPlugin explicitly.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) UnlinkDevPlugin(id string) (info plugintypes.PluginInfo, err error) {
	ctx, span := installSpanChild(pm.installBaseContext(), "plugin.UnlinkDev", id)
	defer func() { installSpanEnd(span, err) }()
	if err := pm.guardProductOwned(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	pm.recordsMu.RLock()
	record := pm.records[id]
	isDev := record != nil && record.DevMode
	pm.recordsMu.RUnlock()
	if record == nil {
		return plugintypes.PluginInfo{}, apperror.PluginNotFound(id)
	}
	if !isDev {
		return record.ToInfo(), apperror.New(apperror.TypeValidation, http.StatusConflict,
			"Plugin is not linked in dev mode", "Use uninstall for installed plugins.").WithInstance(id)
	}
	return pm.uninstallPlugin(ctx, id)
}

//nolint:gocognit,funlen // Uninstall preserves recovery state across each failure path.
func (pm *pluginManager) uninstallPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	started := time.Now()
	log := pm.installLogger()
	if err := pm.guardProductOwned(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	pm.recordsMu.RLock()
	record, ok := pm.records[id]
	pm.recordsMu.RUnlock()
	if !ok {
		return plugintypes.PluginInfo{}, apperror.PluginNotFound(id)
	}
	if err := sdkstate.ValidateComponent(id); err != nil {
		return record.ToInfo(), apperror.Internal(err, "Invalid installed plugin identity")
	}
	if err := pm.guardArchiveRecovery(id); err != nil {
		return record.ToInfo(), err
	}
	recovery, err := pm.prepareUninstallRecovery(id, record)
	if err != nil {
		return record.ToInfo(), apperror.Internal(err, "Failed to prepare owned uninstall recovery").WithInstance(id)
	}
	canonical, staged, err := pm.locateUninstallRecovery(recovery)
	if err != nil {
		record.LastError = fmt.Sprintf("pending uninstall recovery at %s: %v", pm.pluginsRoot.ResolvePath(recovery.Stage), err)
		return record.ToInfo(), apperror.Internal(err, "Uninstall recovery path is occupied or changed").WithInstance(id)
	}
	info := record.ToInfo()
	// The window was told the plugin is gone when this uninstall first unloaded it,
	// before disposal began. Retrying an uninstall that got that far is not a new
	// stop, so it unloads without telling the window a second time.
	tellWindow := recovery == nil || !recovery.cleanupStarted
	if err = pm.unloadForReinstall(id, UnloadUninstalled, tellWindow); err != nil {
		// The pre-unload ownership marker remains available for a safe retry.
		return info, err
	}
	installSpanPhase(ctx, "unloaded")
	restore := func(cause error, incomplete bool) (plugintypes.PluginInfo, error) {
		// A failed erase comes after disposal finished: no partial artifact remains
		// in staging, and the cause says what is owed.
		var eraseOwed *uninstallCleanupError
		erasePending := errors.As(cause, &eraseOwed)
		if recovery != nil && staged && recovery.cleanupStarted {
			incomplete = true
			if !erasePending {
				cause = errors.Join(cause, errors.New("disposal began; partial artifacts remain in owned staging"))
			}
		}
		if recovery != nil && staged && !recovery.cleanupStarted {
			_, stillStaged, ownershipErr := pm.locateUninstallRecovery(recovery)
			if ownershipErr == nil && stillStaged {
				ownershipErr = pm.pluginsRoot.RenameDirectoryNoReplace(filepath.Join(recovery.Stage, "plugin"), id)
				if ownershipErr == nil {
					identity, identityErr := pm.pluginsRoot.DirectoryIdentity(id)
					if identityErr != nil || identity != recovery.OwnedIdentity {
						ownershipErr = errors.Join(identityErr, errors.New("restored plugin directory identity changed"))
					}
				}
			} else if ownershipErr == nil {
				ownershipErr = errors.New("owned staged installation is no longer complete")
			}
			if ownershipErr != nil {
				incomplete = true
				cause = errors.Join(cause, ownershipErr)
			}
		}
		// Keep durable proof on every incomplete transaction, including when the
		// main inventory write is unavailable. Never recapture a replacement inode.
		if recovery != nil && !erasePending {
			cause = fmt.Errorf("pending uninstall recovery at %s: %w", pm.pluginsRoot.ResolvePath(recovery.Stage), cause)
		}
		log.Warnw(ctx, "plugin uninstall did not complete", "pluginID", id, "incomplete", incomplete,
			"staged", staged, "errorClass", telemetryutil.ErrorClass(cause))
		record.Phase = lifecycle.PhaseStopped
		if incomplete {
			record.Phase = lifecycle.PhaseFailed
		}
		record.Backend = nil
		record.LastError = cause.Error()
		if record.StateMachine != nil {
			record.StateMachine.ForcePhase(record.Phase, "uninstall did not complete")
		}
		pm.recordsMu.Lock()
		pm.records[id] = record
		pm.recordsMu.Unlock()
		return record.ToInfo(), apperror.Internal(errors.Join(cause, pm.persistPluginOperation(id)), "Failed to uninstall plugin").WithInstance(id)
	}
	if recovery != nil && canonical {
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(id, filepath.Join(recovery.Stage, "plugin")); err != nil {
			return restore(err, false)
		}
		staged = true
		installSpanPhase(ctx, "staged")
		if _, _, err = pm.locateUninstallRecovery(recovery); err != nil {
			return restore(err, true)
		}
	}
	if err = pm.persistPluginOperation(id); err != nil {
		return restore(err, false)
	}
	installSpanPhase(ctx, "persisted")
	// The erase of the credential state kept outside the installation runs inside
	// this step, before the recovery marker goes: see finishUninstall.
	if err = pm.removeUninstallRecovery(recovery, func() error { return pm.finishUninstall(ctx, id) }); err != nil {
		return restore(err, true)
	}
	installSpanPhase(ctx, "recovery_removed")
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: id})
	log.Infow(ctx, "plugin uninstalled", "pluginID", id, "durationMs", time.Since(started).Milliseconds())
	return info, nil
}

// Build-related helper functions (extracted from dev.go).

func (pm *pluginManager) transferPluginBuild(
	path string,
	meta *config.PluginMeta,
	pluginID string,
	opts plugintypes.BuildOpts,
) error {
	installLocation := pm.pluginsRoot.ResolvePath(pluginID)

	if err := os.MkdirAll(installLocation, 0755); err != nil {
		return apperror.Internal(err, "Failed to create plugin install location")
	}

	ctx := context.Background()
	g, _ := errgroup.WithContext(ctx)

	g.Go(func() error { return copyPluginMeta(path, installLocation) })

	if meta.HasBackendCapabilities() && !opts.ExcludeBackend {
		g.Go(func() error { return movePluginBinary(path, installLocation) })
	}

	if meta.HasUICapabilities() && !opts.ExcludeUI {
		g.Go(func() error { return copyPluginUIAssets(path, installLocation) })
	}

	return g.Wait()
}

// copyPluginMeta copies plugin.yaml from the plugin source path to installLocation.
func copyPluginMeta(path, installLocation string) error {
	metaPath := filepath.Join(path, pluginMetaFile)
	targetMetaPath := filepath.Join(installLocation, pluginMetaFile)

	sourceMetaFile, err := os.Open(metaPath)
	if err != nil {
		return apperror.Internal(err, "Failed to open metadata file")
	}
	defer sourceMetaFile.Close()

	destMetaFile, err := os.Create(targetMetaPath)
	if err != nil {
		return apperror.Internal(err, "Failed to create metadata file")
	}
	defer destMetaFile.Close()

	if _, err = io.Copy(destMetaFile, sourceMetaFile); err != nil {
		return apperror.Internal(err, "Failed to copy metadata to plugin location")
	}
	return nil
}

// movePluginBinary moves the built plugin binary into installLocation/bin.
func movePluginBinary(path, installLocation string) error {
	binaryPath := filepath.Join(path, "build", "bin", plugintypes.BinaryName())
	targetBinPath := filepath.Join(installLocation, "bin", plugintypes.BinaryName())

	if err := os.MkdirAll(filepath.Dir(targetBinPath), 0755); err != nil {
		return apperror.Internal(err, "Failed to create plugin binary directory")
	}
	if err := os.Rename(binaryPath, targetBinPath); err != nil {
		return apperror.Internal(err, "Failed to move binary to plugin location")
	}
	return nil
}

// copyPluginUIAssets replaces installLocation/assets with the plugin's built UI assets.
func copyPluginUIAssets(path, installLocation string) error {
	uiPath := filepath.Join(path, "ui", "dist", "assets")
	targetUIPath := filepath.Join(installLocation, "assets")

	if err := os.RemoveAll(targetUIPath); err != nil {
		return apperror.Internal(err, "Failed to remove existing UI directory")
	}
	if err := os.MkdirAll(targetUIPath, 0755); err != nil {
		return apperror.Internal(err, "Failed to create UI directory")
	}

	if _, err := os.Stat(uiPath); err == nil {
		if err = CopyDirectory(uiPath, targetUIPath); err != nil {
			return apperror.Internal(err, "Failed to copy UI to plugin location")
		}
	}
	return nil
}
