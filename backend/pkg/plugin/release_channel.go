package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/omniviewdev/omniview/internal/themepack"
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
	client, origin, err := pm.marketplaceClientForPlugin(ctx, plugin.id)
	if err != nil {
		return err
	}
	channels, err := client.ListChannels(ctx, plugin.id)
	if err != nil || !slices.ContainsFunc(channels, func(channel regclient.PluginChannel) bool {
		return channel.Channel == host && channel.Status == "active"
	}) {
		return err
	}
	versions, err := client.GetPluginVersions(ctx, plugin.id, host)
	if err != nil {
		return err
	}
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	if !semver.IsValid(installed) {
		return nil // Automatic updates require a comparable installed version.
	}
	for _, version := range versions {
		if version.Channel != host || !version.Compatible || !validChannelVersion(host, version.Version) {
			continue
		}
		if version.RegistrySource != origin.Source {
			return registry.ErrMarketplaceChanged
		}
		if semver.Compare("v"+strings.TrimPrefix(version.Version, "v"), installed) <= 0 {
			return nil
		}
		if !registry.IsArtifactChecksum(version.ArtifactChecksum) {
			return registry.ErrMarketplaceChanged // Retry the newest compatible release, never a lower one.
		}
		return pm.installHostChannelRelease(plugin, version)
	}
	return nil
}

func (pm *pluginManager) installHostChannelRelease(plugin hostChannelCandidate, version registry.VersionInfo) error {
	installMu := pm.installOpsLock(plugin.id)
	installMu.Lock()
	defer installMu.Unlock()

	pm.recordsMu.RLock()
	current := pm.records[plugin.id]
	eligible := followsHostChannel(current) && current.Revision == plugin.revision && current.Metadata.Version == plugin.version
	dataOnlyTheme := eligible && themepack.IsDataOnly(current.Metadata)
	pm.recordsMu.RUnlock()
	if !eligible {
		return nil
	}
	selection := MarketplaceRelease{
		PreviousVersion: &plugin.version, PreviousRevision: plugin.revision, PreviousChannel: "",
		Version: version.Version, Channel: version.Channel, PinChannel: false,
		RegistrySource: version.RegistrySource, ArtifactChecksum: version.ArtifactChecksum,
		DataOnlyTheme: dataOnlyTheme,
	}
	_, err := pm.installPluginVersionLocked(plugin.id, version.Version, "", &selection, true)
	return err
}

func (pm *pluginManager) syncHostChannelPlugins(ctx context.Context) {
	if pm.registryClient == nil {
		return
	}
	host := pm.registryClient.HostReleaseChannel()
	if !releasechannel.IsFeature(host) {
		return
	}
	path := pm.stateRoot.ResolvePath("plugin-channel-sync.json")
	var marker struct {
		HostChannel string `json:"hostChannel"`
	}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &marker) == nil && marker.HostChannel == host {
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
	failed := false
	for _, plugin := range candidates {
		if ctx.Err() != nil {
			return
		}
		if err := pm.syncHostChannelPlugin(ctx, host, plugin); err != nil {
			failed = true
			pm.logger.Warnw(ctx, "failed to sync plugin release channel", "pluginID", plugin.id, "error", marketplaceRegistryReadError(err))
		}
	}
	if failed || ctx.Err() != nil {
		return
	}
	marker.HostChannel = host
	data, err := json.Marshal(marker)
	if err == nil {
		tmp := filepath.Join(filepath.Dir(path), ".plugin-channel-sync.json.tmp")
		err = os.WriteFile(tmp, data, 0o600)
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			_ = os.Remove(tmp)
		}
	}
	if err != nil {
		pm.logger.Warnw(ctx, "failed to save plugin channel sync", "error", err)
	}
}
