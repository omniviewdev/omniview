package plugin

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	regclient "github.com/omniviewdev/registry"
)

type PluginReleaseState struct {
	EffectiveChannel string                    `json:"effectiveChannel"`
	Explicit         bool                      `json:"explicit"`
	Channels         []regclient.PluginChannel `json:"channels"`
}

func (pm *pluginManager) effectiveReleaseChannel(id string) string {
	pm.recordsMu.RLock()
	record := pm.records[id]
	channel := ""
	if record != nil {
		channel = record.ReleaseChannel
	}
	pm.recordsMu.RUnlock()
	if channel != "" {
		return channel
	}
	if pm.registryClient != nil && releasechannel.IsFeature(pm.registryClient.HostReleaseChannel()) {
		return pm.registryClient.HostReleaseChannel()
	}
	return releasechannel.Stable
}

func (pm *pluginManager) GetPluginReleaseState(pluginID string) (PluginReleaseState, error) {
	pm.syncRegistryURL()
	channels, err := pm.registryClient.ListChannels(context.Background(), pluginID)
	if err != nil {
		return PluginReleaseState{}, err
	}
	pm.recordsMu.RLock()
	record := pm.records[pluginID]
	explicit := record != nil && record.ReleaseChannel != ""
	pm.recordsMu.RUnlock()
	return PluginReleaseState{EffectiveChannel: pm.effectiveReleaseChannel(pluginID), Explicit: explicit, Channels: channels}, nil
}

func (pm *pluginManager) GetPluginChannelVersions(pluginID, channel string) ([]registry.VersionInfo, error) {
	if channel != releasechannel.Stable && !releasechannel.IsFeature(channel) {
		return nil, errors.New("invalid channel")
	}
	pm.syncRegistryURL()
	return pm.registryClient.GetPluginVersions(context.Background(), pluginID, channel)
}

func validChannelVersion(channel, version string) bool {
	if channel == releasechannel.Stable {
		prerelease := semver.Prerelease("v" + strings.TrimPrefix(version, "v"))
		return !strings.HasPrefix(prerelease, "-feature-")
	}
	return releasechannel.IsFeature(channel) && releasechannel.ValidVersion(channel, version)
}

func (pm *pluginManager) InstallPluginChannelVersion(pluginID, channel, version string) (*config.PluginMeta, error) {
	return pm.installPluginChannelVersion(pluginID, channel, version, true)
}

func (pm *pluginManager) installPluginChannelVersion(pluginID, channel, version string, allowPrivate bool) (*config.PluginMeta, error) {
	if !validChannelVersion(channel, version) {
		return nil, errors.New("invalid channel or version")
	}
	installMu := pm.installOpsLock(pluginID)
	installMu.Lock()
	defer installMu.Unlock()
	return pm.installPluginVersionLocked(pluginID, version, channel, nil, allowPrivate)
}

type hostChannelCandidate struct{ id, version, revision string }

func followsHostChannel(record *plugintypes.PluginRecord) bool {
	return record != nil && record.Enabled && record.Origin != builtinPluginOrigin && !record.DevMode &&
		record.ReleaseChannel == "" && record.ArchiveProvenance.Kind != plugintypes.ArchiveLocal
}

func (pm *pluginManager) syncHostChannelPlugin(ctx context.Context, host string, plugin hostChannelCandidate) error {
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	if !semver.IsValid(installed) {
		return nil // Automatic updates require a comparable installed version.
	}
	client, origin, err := pm.registryClientForPlugin(ctx, plugin.id)
	if errors.Is(err, registry.ErrRegistryChanged) {
		return nil // The registry it came from is no longer configured: no update source.
	}
	if err != nil {
		return err
	}
	channels, err := client.ListChannels(ctx, plugin.id)
	if regclient.IsNotFound(err) {
		return nil // The registry publishes nothing for this plugin.
	}
	if err != nil || !slices.ContainsFunc(channels, func(channel regclient.PluginChannel) bool {
		return channel.Channel == host && channel.Status == "active"
	}) {
		return err
	}
	version, err := client.LatestChannelRelease(ctx, plugin.id, host)
	if regclient.IsNotFound(err) {
		return nil // No compatible release, not even a stable fallback.
	}
	if err != nil {
		return err
	}
	if version.Channel != host || !version.Compatible || !validChannelVersion(host, version.Version) ||
		semver.Compare("v"+version.Version, installed) <= 0 {
		return nil
	}
	if version.RegistrySource != origin.Source || !registry.IsArtifactChecksum(version.ArtifactChecksum) {
		return registry.ErrRegistryChanged // Retry the newest compatible release, never a lower one.
	}
	return pm.installHostChannelRelease(ctx, plugin, version)
}

func (pm *pluginManager) installHostChannelRelease(ctx context.Context, plugin hostChannelCandidate, version registry.VersionInfo) error {
	installMu := pm.installOpsLock(plugin.id)
	if !installMu.TryLock() {
		return nil // A user operation already owns this installation. Check again next launch.
	}
	defer installMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	pm.recordsMu.RLock()
	selection, eligible := plugin.selection(pm.records[plugin.id], version)
	pm.recordsMu.RUnlock()
	if !eligible {
		return nil
	}
	_, err := pm.installPluginVersionLocked(plugin.id, version.Version, "", &selection, true)

	pm.recordHostChannelInstall(plugin, version.Version, err)
	return err
}

// recordHostChannelInstall keeps what an install of the start-up pass did.
// Failed lookups are not kept: ListPluginUpdates asks the registry again.
func (pm *pluginManager) recordHostChannelInstall(plugin hostChannelCandidate, version string, err error) {
	pm.recordsMu.RLock()
	name, applied := plugin.id, false
	if record := pm.records[plugin.id]; record != nil {
		name = cmp.Or(record.Metadata.Name, plugin.id)
		// An install can commit and still report unfinished cleanup.
		applied = record.Metadata.Version == version
	}
	pm.recordsMu.RUnlock()
	switch {
	case applied:
		pm.syncResults.recordApplied(PluginAutoUpdate{PluginID: plugin.id, Name: name, FromVersion: plugin.version, Version: version})
	case err != nil && !errors.Is(err, context.Canceled):
		pm.syncResults.recordFailed(PluginUpdateFailure{PluginID: plugin.id, Name: name, Message: pluginUpdateMessage(err)})
	}
}

// Automatic updates have no per-release review. Bind the execution boundary
// to the same installed revision as the update, not to the registry listing.
func (plugin hostChannelCandidate) selection(current *plugintypes.PluginRecord, version registry.VersionInfo) (RegistryRelease, bool) {
	if !followsHostChannel(current) || current.Revision != plugin.revision || current.Metadata.Version != plugin.version {
		var none RegistryRelease
		return none, false
	}
	return RegistryRelease{
		PreviousVersion: &plugin.version, PreviousRevision: plugin.revision, PreviousChannel: "",
		Version: version.Version, Channel: version.Channel, PinChannel: false,
		RegistrySource: version.RegistrySource, ArtifactChecksum: version.ArtifactChecksum,
		RequireDataOnly: current.Metadata.IsDataOnly(),
	}, true
}

// Nothing is downloaded unless the person turned automatic updates on.
func (pm *pluginManager) installsUpdatesAutomatically() bool {
	if pm.settingsProvider == nil {
		return false
	}
	mode, err := pm.settingsProvider.GetString("general.update_mode")
	return err == nil && mode == coresettings.UpdateModeAutomatic
}

// Run once in the background after each successful startup. The old profile
// marker cannot say which plugins were installed or which builds exist today.
func (pm *pluginManager) syncHostChannelPlugins(ctx context.Context) {
	if pm.registryClient == nil {
		return
	}
	host := pm.registryClient.HostReleaseChannel()
	if !releasechannel.IsFeature(host) || !pm.installsUpdatesAutomatically() {
		return
	}
	pm.recordsMu.RLock()
	var candidates []hostChannelCandidate
	for id, record := range pm.records {
		if followsHostChannel(record) {
			candidates = append(candidates, hostChannelCandidate{id: id, version: record.Metadata.Version, revision: record.Revision})
		}
	}
	pm.recordsMu.RUnlock()
	if len(candidates) == 0 {
		return
	}

	// Bound discovery across the whole pass, not per plugin. A signed install
	// already underway uses the manager lifetime and normal transaction limits.
	const discoveryBudget = 30 * time.Second
	ctx, cancel := context.WithTimeout(ctx, discoveryBudget)
	defer cancel()
	for _, plugin := range candidates {
		if ctx.Err() != nil {
			break
		}
		if err := pm.syncHostChannelPlugin(ctx, host, plugin); err != nil {
			telemetryutil.LogError(ctx, pm.logger, logging.LevelWarn, "failed to sync plugin release channel", registryReadError(err), "pluginID", plugin.id)
		}
	}
	if pm.syncResults.takeChanged() {
		pm.emitter.Emit(EventUpdatesChanged)
	}
}
