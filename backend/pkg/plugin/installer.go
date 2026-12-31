package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
	regclient "github.com/omniviewdev/registry"
)

const (
	pluginInstallDirMode   = 0o755
	pluginManifestFileMode = 0o644
)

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
		if errors.Is(err, errInvalidPluginManifest) {
			l.Warnw(pm.ctx, "plugin manifest refused", "error.type", telemetryutil.ErrorClass(err))
			l.Debugw(pm.ctx, "plugin manifest refused", "error", err)
			err = folderManifestError(err)
			return
		}
		if err != nil && !errors.As(err, new(pluginIDError)) {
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
	metadata, manifest, err := pm.readDevInstallManifest(path)
	// A refusal of the manifest, or of this host for it, says what it is.
	var refused *apperror.AppError
	if errors.Is(err, errInvalidPluginManifest) || errors.As(err, &refused) {
		return info, err
	}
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
	if err = pm.forgetBeforeFirstInstall(pm.installBaseContext(), metadata.ID); err != nil {
		return info, apperror.Internal(err, earlierNotForgotten).WithInstance(metadata.ID)
	}
	// Linking over a plugin that runs replaces it, as an update does.
	if pm.prepareReplace != nil {
		release, endErr := pm.prepareReplace(pm.installBaseContext(), metadata.ID, "Link plugin", "link")
		if endErr != nil {
			return info, endErr
		}
		defer release()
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
	if err = pm.prepareDevInstallDir(metadata.ID, manifest); err != nil {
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
func (l *pluginLocks) installOpsLock(id string) *sync.Mutex {
	l.pluginOpsMu.Lock()
	defer l.pluginOpsMu.Unlock()
	if l.installOpsLocks == nil {
		l.installOpsLocks = make(map[string]*sync.Mutex)
	}
	mu := l.installOpsLocks[id]
	if mu == nil {
		mu = &sync.Mutex{}
		l.installOpsLocks[id] = mu
	}
	return mu
}

// unloadForReinstall stops the plugin so its files can be replaced or removed, and tells the window why it is gone: `cause` is what the caller is about to do (UnloadUninstalled to remove
// it, UnloadReloaded to put a new build in its place). A plugin the manager does not hold is not told of: no window holds an interface of it.
func (pm *pluginManager) unloadForReinstall(pluginID string, cause UnloadCause, tellWindow bool) error {
	held := pm.holds(pluginID)
	// What the plugin's issuer is owed to revoke is asked before it stops, and, for a plugin that is removed, what it made and still serves.
	pm.settleRevocations(pluginID, cause == UnloadUninstalled)
	if pm.healthChecker != nil {
		pm.healthChecker.CancelRecovery(pluginID)
	}
	if pm.devServerMgr != nil && pm.devServerMgr.IsManaged(pluginID) {
		if err := pm.devServerMgr.StopDevServer(pluginID); err != nil {
			return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusConflict,
				"Failed to stop existing dev server").WithInstance(pluginID)
		}
	}
	if err := pm.unloadPlugin(pluginID, cause == UnloadReloaded); err != nil {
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

func (pm *pluginManager) readDevInstallManifest(source string) (*config.PluginMeta, []byte, error) {
	root, err := pm.openPluginBundleRoot("", source, true)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	manifest, err := themepack.ReadManifest(root)
	if err != nil {
		return nil, nil, err
	}
	meta, err := decodePluginManifest(manifest)
	return meta, manifest, err
}

// prepareDevInstallDir writes the admitted metadata, not a second read of the
// source. In particular a data-only link cannot pick up executable capabilities
// if its manifest changes between selection and installing the copy.
func (pm *pluginManager) prepareDevInstallDir(id string, manifest []byte) error {
	if err := pm.pluginsRoot.MkdirAll(id, pluginInstallDirMode); err != nil {
		return apperror.Internal(err, "Failed to create plugin install location")
	}
	root, err := pm.openPluginBundleRoot(id, "", false)
	if err != nil {
		return apperror.Internal(err, "Failed to open plugin install location")
	}
	defer root.Close()
	if err = root.WriteFile(pluginMetaFile, manifest, pluginManifestFileMode); err != nil {
		return apperror.Internal(err, "Failed to copy plugin metadata")
	}
	if err = root.MkdirAll("bin", pluginInstallDirMode); err != nil {
		return apperror.Internal(err, "Failed to create plugin bin directory")
	}
	// A failed build of a newly linked source must not leave the previous
	// source's executable available for startup/reload.
	if err = root.Remove(filepath.Join("bin", plugintypes.BinaryName())); err != nil && !os.IsNotExist(err) {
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

// InstallPluginVersion installs a plugin from the registry.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) InstallPluginVersion(
	pluginID string,
	version string,
) (meta *config.PluginMeta, err error) {
	return pm.installPluginVersion(pluginID, version, true, keycustody.Person{})
}

func (pm *pluginManager) installPluginVersion(
	pluginID, version string, allowPrivate bool, person keycustody.Person,
) (*config.PluginMeta, error) {
	installMu := pm.installOpsLock(pluginID)
	installMu.Lock()
	defer installMu.Unlock()
	return pm.installPluginVersionLocked(pluginID, version, "", nil, allowPrivate, person)
}

// RegistryRelease is a selection from the registry and the installed identity reviewed with it.
type RegistryRelease struct {
	PreviousVersion  *string `json:"previousVersion"`
	Version          string  `json:"version"`
	Channel          string  `json:"channel"`
	RegistrySource   string  `json:"registrySource"`
	ArtifactChecksum string  `json:"artifactChecksum"`
	RequireDataOnly  bool    `json:"requireDataOnly,omitempty"`
	PreviousChannel  string  `json:"previousChannel"`
	PreviousRevision string  `json:"previousRevision"`
	PinChannel       bool    `json:"pinChannel"`
	// Unreviewed is set on a release that no one chose in a review: it gives no process to a plugin that has none.
	Unreviewed bool `json:"unreviewed,omitempty"`
	// automatic is set on a release that the host installs by itself. It keeps the package while the plugin is in use.
	automatic *automaticUpdate
}

// checkInstalled holds the selection to the installation it was made for, and, once the downloaded manifest is known, to
// what a release that no one reviewed may bring.
func (selection *RegistryRelease) checkInstalled(current *plugintypes.PluginRecord, candidate *config.PluginMeta) error {
	if selection == nil || (current == nil && selection.PreviousVersion == nil && selection.PreviousRevision == "") ||
		(current != nil && selection.PreviousVersion != nil && current.Enabled && !current.DevMode &&
			selection.PreviousRevision != "" && current.Revision == selection.PreviousRevision &&
			current.Metadata.Version == *selection.PreviousVersion && current.ReleaseChannel == selection.PreviousChannel) {
		if selection != nil && selection.Unreviewed && current != nil && candidate != nil &&
			!current.Metadata.HasBackendCapabilities() && candidate.HasBackendCapabilities() {
			return unreviewedProcess()
		}
		return nil
	}
	return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
		"Installed plugin changed", "Review the current installed version and enablement before changing the package.")
}

// InstallRegistryRelease commits the selection only if its installed identity and registry still match.
func (pm *pluginManager) InstallRegistryRelease(pluginID string, selection RegistryRelease) (*config.PluginMeta, error) {
	return pm.installRegistryRelease(pluginID, selection, true, keycustody.Person{})
}

func (pm *pluginManager) installRegistryRelease(
	pluginID string, selection RegistryRelease, allowPrivate bool, person keycustody.Person,
) (*config.PluginMeta, error) {
	if selection.RegistrySource == "" || selection.Version == "" ||
		!registry.IsArtifactChecksum(selection.ArtifactChecksum) || !validChannelVersion(selection.Channel, selection.Version) {
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Invalid registry selection", "Choose a published version before changing the package.")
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
	return pm.installPluginVersionLocked(pluginID, selection.Version, channel, &selection, allowPrivate, person)
}

// Local review also hashes the selected file. Only the signed download path can
// attach a registry identity to that digest and issue a verified install receipt.
type archiveVerification struct {
	digest          string
	registry        Registry
	requireDataOnly bool // No consent to install code, whether reviewed as data or updated automatically.
	automatic       bool // Nobody asked for it: it never asks, and waits for what runs in the plugin.
}

func (v archiveVerification) provenance() plugintypes.ArchiveProvenance {
	if v.registry.ID == "" {
		return plugintypes.ArchiveProvenance{
			Kind: plugintypes.ArchiveLocal, RegistryID: "", RegistryName: "", RegistryURL: "", VerifiedSHA256: "",
		}
	}
	return plugintypes.ArchiveProvenance{
		Kind: plugintypes.ArchiveRegistry, RegistryID: v.registry.ID, RegistryName: v.registry.Name,
		RegistryURL: v.registry.URL, VerifiedSHA256: v.digest,
	}
}

func registryDownloadError(err error) error {
	var sentence *registryKeyringError
	switch {
	case errors.Is(err, registry.ErrRegistryChanged):
		return apperror.WrapWithDetail(err, apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Registry changed", "Refresh the registry and review the currently published package.")
	case errors.Is(err, registry.ErrInvalidRegistryKey):
		return apperror.WrapWithDetail(err, apperror.TypeSettingsInvalidConfig, http.StatusUnprocessableEntity,
			"Invalid registry verification key", "Check the signing key for this registry in Developer settings.").
			WithActions(apperror.OpenSettingsAction("developer"))
	case errors.Is(err, regclient.ErrUnsignedArtifact):
		return packageVerificationError(err, "The registry did not supply a signature.")
	case errors.Is(err, regclient.ErrInvalidSignature):
		return packageVerificationError(err, "The package signature is not valid for this registry’s trusted key.")
	case errors.Is(err, regclient.ErrChecksumMismatch), errors.Is(err, errArchiveDigestMismatch):
		return packageVerificationError(err, "The downloaded package does not match its expected checksum.")
	case errors.Is(err, context.Canceled):
		return apperror.Cancelled()
	case errors.As(err, &sentence):
		return apperror.WrapWithDetail(err, apperror.TypePluginInstallFailed, http.StatusBadGateway,
			"Package download unavailable", sentence.Error()+" Nothing was installed.")
	default:
		// SDK and transport errors can quote a registry response or a presigned
		// artifact URL. Neither belongs in the binding or the update_error event.
		return apperror.WrapWithDetail(err, apperror.TypePluginInstallFailed, http.StatusBadGateway,
			"Package download unavailable", "Check the registry connection and access settings, then refresh the listing.")
	}
}

func packageVerificationError(cause error, reason string) error {
	return apperror.WrapWithDetail(cause, apperror.TypePluginVerificationFailed, http.StatusUnprocessableEntity,
		"Package verification failed", reason+" Nothing was installed. Refresh the listing or contact the registry administrator.")
}

// The source token binds the configured key and endpoint to this download. The
// durable receipt records only the credential-free registry identity, not that token.
func (pm *pluginManager) downloadRegistryArchive(ctx context.Context, id, version string, selection *RegistryRelease, allowPrivate bool) (string, archiveVerification, error) {
	var client *registry.Client
	var origin Registry
	var err error
	if selection == nil {
		client, origin, err = pm.registryClientForPlugin(ctx, id)
	} else {
		client, origin, err = pm.registryClientForSource(ctx, selection.RegistrySource)
	}
	if err != nil {
		return "", archiveVerification{}, registryDownloadError(err)
	}
	if !allowPrivate && !origin.Builtin {
		return "", archiveVerification{}, apperror.Forbidden("Private registry access denied", "Use the host’s Plugins page to install from a private registry.")
	}
	source := origin.Source
	if selection != nil {
		source = selection.RegistrySource
		pm.recordsMu.RLock()
		current := pm.records[id]
		different := current != nil && current.ArchiveProvenance.Kind == plugintypes.ArchiveRegistry &&
			(current.ArchiveProvenance.RegistryID != origin.ID || current.ArchiveProvenance.RegistryURL != origin.URL)
		pm.recordsMu.RUnlock()
		if different {
			return "", archiveVerification{}, apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
				"Installed plugin belongs to another registry", "Choose a release from the registry shown in the installed plugin’s details.")
		}
	}
	if err = pm.askForToken(ctx, client); err != nil {
		return "", archiveVerification{}, registryDownloadError(err)
	}
	path, digest, err := client.DownloadPluginFromSource(ctx, id, version, source)
	if err != nil {
		if origin.ID == sharedRegistryID {
			err = sharedDownloadError(err)
		}
		return "", archiveVerification{}, registryDownloadError(err)
	}
	if selection != nil && digest != selection.ArtifactChecksum {
		_ = os.Remove(path)
		return "", archiveVerification{}, apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Registry package changed", "Refresh and review the newly published package before installing it.")
	}
	return path, archiveVerification{digest: digest, registry: origin, requireDataOnly: selection != nil && selection.RequireDataOnly, automatic: selection != nil && selection.automatic != nil}, nil
}

// installPluginVersionLocked requires the plugin's installation lock. person is the one who asked for the install, or no one.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) installPluginVersionLocked(
	pluginID, version, channel string, selection *RegistryRelease, allowPrivate bool, person keycustody.Person,
) (meta *config.PluginMeta, err error) {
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
	if selection != nil && selection.automatic.kept() {
		return pm.installAutomaticUpdate(ctx, pluginID, version, channel, selection)
	}

	downloadCtx, downloadSpan := installSpanChild(ctx, "plugin.Download", pluginID, attribute.String("version", version))
	tmpPath, verification, err := pm.downloadRegistryArchive(person.Context(downloadCtx), pluginID, version, selection, allowPrivate)
	if err != nil {
		installSpanEnd(downloadSpan, err)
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
	if selection != nil && selection.automatic != nil {
		selection.automatic.path, selection.automatic.verification = tmpPath, verification
		return pm.installAutomaticUpdate(ctx, pluginID, version, channel, selection)
	}
	defer os.Remove(tmpPath) // DownloadPlugin transfers ownership of this temporary archive.
	check := keepUnreviewedUpdateDataOnly
	if selection != nil {
		check = selection.checkInstalled
	}

	pm.installLogger().Debugw(ctx, "installing plugin from downloaded archive", "pluginID", pluginID, "version", version)
	meta, err = pm.installPluginArchive(ctx, tmpPath, pluginID, version, channel, verification, check)
	if err != nil {
		pm.rememberRefusal(ctx, pluginID, version, verification.digest, err)
		pm.emitter.Emit(EventUpdateError, UpdateErrorPayload{PluginID: pluginID, Error: err.Error()})
		return meta, err
	}

	pm.emitter.Emit(EventUpdateComplete, UpdatePayload{PluginID: pluginID, Version: version})
	return meta, nil
}

// installAutomaticUpdate installs the package that an automatic update has downloaded, once nothing runs in the plugin.
func (pm *pluginManager) installAutomaticUpdate(ctx context.Context, pluginID, version, channel string, selection *RegistryRelease) (*config.PluginMeta, error) {
	update := selection.automatic
	if pm.replaceWhenIdle != nil {
		release, err := pm.replaceIdle(ctx, pluginID, "Update plugin", "update")
		if err != nil {
			return nil, err // Before the package is unpacked.
		}
		release()
	}
	update.tries++
	meta, err := pm.installPluginArchive(ctx, update.path, pluginID, version, channel, update.verification, selection.checkInstalled)
	if errors.Is(err, errPluginInUse) && update.tries < automaticUpdateTries {
		return meta, err
	}
	update.drop()
	pm.rememberRefusal(ctx, pluginID, version, update.verification.digest, err)
	if errors.Is(err, errPluginInUse) {
		err = errPluginNeverIdle
	}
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
	var verification archiveVerification
	return pm.installPluginArchive(ctx, path, "", "", "", verification, nil)
}

// installPluginArchive requires the requested identity lock when provided.
// Unreviewed local archives acquire the lock for their manifest identity.
func (pm *pluginManager) installPluginArchive(
	ctx context.Context, path, requestedID, version, channel string, verification archiveVerification,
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
		var problem *apperror.AppError
		if errors.As(err, &problem) {
			log.Warnw(ctx, "plugin package rejected", "reason", "needs_newer_host", "pluginID", requestedID)
			return nil, problem
		}
		if errors.Is(err, errInvalidPluginManifest) {
			log.Warnw(ctx, "plugin package rejected", "reason", "incompatible_manifest", "pluginID", requestedID,
				"errorClass", telemetryutil.ErrorClass(err))
			// The line and the key that refused it: of the package's own text, so it stays on this computer.
			log.Debugw(ctx, "plugin package rejected", "error", err)
			return nil, incompatibleManifestError(err)
		}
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
		if verification.registry.ID != "" {
			return nil, packageVerificationError(nil, "The signed archive identifies a different plugin.")
		}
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
	if err = pm.forgetBeforeFirstInstall(ctx, metadata.ID); err != nil {
		return nil, apperror.Internal(err, earlierNotForgotten).WithInstance(metadata.ID)
	}

	statePublished, err := pm.installArchiveCandidate(ctx, path, metadata, version, channel, verification, check)
	if err != nil {
		var problem *apperror.AppError
		if !errors.As(err, &problem) || problem.Type != apperror.TypePluginCommittedCleanupPending {
			pm.emitter.Emit(EventInstallError, metadata)
		}
		if statePublished {
			// A committed update whose cleanup failed has the new version running: what waited for it can start it.
			pm.loadWaiting(metadata.ID)
			pm.forgetPluginSyncFailure(metadata.ID)
			return metadata, err
		}
		pm.loadWaiting() // The load that was undone may have started an owner on its way.
		return nil, err
	}
	// The update is committed: the plugins that waited for it can start it.
	pm.loadWaiting(metadata.ID)

	pm.forgetPluginSyncFailure(metadata.ID)
	return metadata, nil
}

// incompatibleManifestError reports a package whose plugin.yaml this host
// refuses. Only a release built for this host, not a new download, fixes it.
// A manifest refused for its id is the host's refusal of that id instead
// (manifestIDRefusal), with the host's own sentence.
func incompatibleManifestError(err error) error {
	refusal := folderManifestError(err)
	var problem *apperror.AppError
	var unknown *unknownKeyError
	if errors.As(err, &unknown) && errors.As(refusal, &problem) {
		problem.Detail = unknown.sentence()
	}
	if errors.Is(err, errBuiltForOlderOmniview) && errors.As(refusal, &problem) {
		problem.Code, problem.Title = "PLUGIN_BUILT_FOR_OLDER_OMNIVIEW", registry.NoVersionYet
	}
	return refusal
}

// folderManifestError is the refusal of a development folder's manifest: its author reads the line and the key that refused it, however old the format.
func folderManifestError(err error) error {
	if refusal, refused := manifestIDRefusal(err); refused {
		return refusal
	}
	problem := apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Incompatible plugin manifest")
	problem.Code = "INVALID_PLUGIN_MANIFEST"
	return problem.WithSuggestions("Install a version of the plugin built for this Omniview release, or ask its publisher for one")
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
	if err = pm.guardBuiltin(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	pm.recordsMu.RLock()
	record := pm.records[id]
	isDev := record != nil && record.DevMode
	if record != nil {
		info = record.ToInfo()
	}
	pm.recordsMu.RUnlock()
	if record == nil {
		return plugintypes.PluginInfo{}, apperror.PluginNotFound(id)
	}
	if !isDev {
		return info, apperror.New(apperror.TypeValidation, http.StatusConflict,
			"Plugin is not linked in dev mode", "Use uninstall for installed plugins.").WithInstance(id)
	}
	return pm.uninstallPlugin(ctx, id)
}

//nolint:gocognit,funlen // Uninstall preserves recovery state across each failure path.
func (pm *pluginManager) uninstallPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	started := time.Now()
	log := pm.installLogger()
	if err := pm.guardBuiltin(id); err != nil {
		return plugintypes.PluginInfo{}, err
	}
	pm.recordsMu.RLock()
	held, ok := pm.records[id]
	var record *plugintypes.PluginRecord
	if ok {
		// A crash that is reported meanwhile changes the record that is held.
		snapshot := *held
		record = &snapshot
	}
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
	if err := pm.recordRefusedID(id); err != nil {
		return record.ToInfo(), err
	}
	recovery, err := pm.prepareUninstallRecovery(id, record)
	if err != nil {
		return record.ToInfo(), apperror.Internal(err, "Failed to prepare owned uninstall recovery").WithInstance(id)
	}
	canonical, staged, err := pm.locateUninstallRecovery(recovery)
	if err != nil {
		record.LastError = fmt.Sprintf("pending uninstall recovery at %s: %v", pm.pluginsRoot.ResolvePath(recovery.Stage), err)
		// The plugin stays listed. A load reads its own record under the lifecycle lock alone, so the error is written under both locks.
		opsMu := pm.pluginOpsLock(id)
		opsMu.Lock()
		pm.recordsMu.Lock()
		if listed := pm.records[id]; listed != nil {
			listed.LastError = record.LastError
		}
		pm.recordsMu.Unlock()
		opsMu.Unlock()
		return record.ToInfo(), apperror.Internal(err, "Uninstall recovery path is occupied or changed").WithInstance(id)
	}
	info := record.ToInfo()
	// The window was told the plugin is gone when this uninstall first unloaded it,
	// before disposal began. Retrying an uninstall that got that far is not a new
	// stop, so it unloads without telling the window a second time.
	tellWindow := recovery.published || !recovery.cleanupStarted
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
				ownershipErr = pm.pluginsRoot.RenameDirectoryNoReplace(filepath.Join(recovery.Stage, stagedPluginDirectory), id)
				if ownershipErr == nil {
					identity, identityErr := pm.pluginsRoot.DirectoryIdentity(id)
					if identityErr != nil || !identity.Same(recovery.OwnedIdentity) {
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
		// Copied again: a release that was refused until the unload is remembered on the record that was held.
		pm.recordsMu.RLock()
		restored := *held
		pm.recordsMu.RUnlock()
		restored.Phase = lifecycle.PhaseStopped
		if incomplete {
			restored.Phase = lifecycle.PhaseFailed
		}
		restored.Backend = nil
		restored.LastError = cause.Error()
		if restored.StateMachine != nil {
			restored.StateMachine.ForcePhase(restored.Phase, "uninstall did not complete")
		}
		failed := restored.ToInfo()
		pm.recordsMu.Lock()
		pm.records[id] = &restored
		pm.recordsMu.Unlock()
		return failed, apperror.Internal(errors.Join(cause, pm.persistPluginOperation(id)), "Failed to uninstall plugin").WithInstance(id)
	}
	if recovery != nil && canonical {
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(id, filepath.Join(recovery.Stage, stagedPluginDirectory)); err != nil {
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
	if err = pm.removeUninstallRecovery(recovery, func() error { return pm.completeUninstall(ctx, id, recovery.Stage) }); err != nil {
		return restore(err, true)
	}
	installSpanPhase(ctx, "recovery_removed")
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: id})
	log.Infow(ctx, "plugin uninstalled", "pluginID", id, "durationMs", time.Since(started).Milliseconds())
	return info, nil
}
