package plugin

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/keycustody"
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
	versions, err := pm.registryClient.GetPluginVersions(context.Background(), pluginID, channel)
	return pm.markUnfit(pluginID, versions), err
}

func validChannelVersion(channel, version string) bool {
	if channel == releasechannel.Stable {
		prerelease := semver.Prerelease("v" + strings.TrimPrefix(version, "v"))
		return !strings.HasPrefix(prerelease, "-feature-")
	}
	return releasechannel.IsFeature(channel) && releasechannel.ValidVersion(channel, version)
}

func (pm *pluginManager) InstallPluginChannelVersion(pluginID, channel, version string) (*config.PluginMeta, error) {
	return pm.installPluginChannelVersion(pluginID, channel, version, true, keycustody.Person{})
}

func (pm *pluginManager) installPluginChannelVersion(
	pluginID, channel, version string, allowPrivate bool, person keycustody.Person,
) (*config.PluginMeta, error) {
	if !validChannelVersion(channel, version) {
		return nil, errors.New("invalid channel or version")
	}
	installMu := pm.installOpsLock(pluginID)
	installMu.Lock()
	defer installMu.Unlock()
	return pm.installPluginVersionLocked(pluginID, version, channel, nil, allowPrivate, person)
}

type hostChannelCandidate struct {
	id, version, revision string
	update                *automaticUpdate
}

// automaticUpdateTries is how often one automatic update unpacks its package and then finds the plugin in use again.
const automaticUpdateTries = 5

// automaticUpdate is the package of an automatic update: it is downloaded and verified once, and kept while the plugin is in use.
type automaticUpdate struct {
	release      registry.VersionInfo
	path         string // Empty until it is downloaded.
	verification archiveVerification
	tries        int
}

// kept says whether the package is there. The system may have cleaned it up in a long wait.
func (u *automaticUpdate) kept() bool {
	if u == nil || u.path == "" {
		return false
	}
	_, err := os.Stat(u.path)
	return err == nil
}

func (u *automaticUpdate) drop() {
	if u.path != "" {
		_ = os.Remove(u.path)
		u.path = ""
	}
}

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

// errPluginInUse means that an automatic update changed nothing, because an operation runs that it would cut off.
var errPluginInUse = errors.New("an operation runs in the plugin")

// errPluginNeverIdle ends an automatic update that found the plugin in use automaticUpdateTries times.
var errPluginNeverIdle = errors.New("the plugin was in use each time")

// replaceIdle is prepareReplace for an update that nobody asked for.
func (pm *pluginManager) replaceIdle(_ context.Context, pluginID, _, _ string) (func(), error) {
	release, _, _, _ := pm.replaceWhenIdle(pluginID)
	if release == nil {
		return nil, errPluginInUse
	}
	return release, nil
}

func (pm *pluginManager) installHostChannelRelease(ctx context.Context, plugin hostChannelCandidate, version registry.VersionInfo) error {
	plugin.update.release = version
	installMu := pm.installOpsLock(plugin.id)
	if !installMu.TryLock() {
		return nil // A user operation already owns this installation. Check again next launch.
	}
	defer installMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Discovery and earlier downloads take time: the person may have turned it off.
	if !pm.installsUpdatesAutomatically() {
		return nil
	}
	// Refused before by this build of the app: not one byte is asked for again.
	if pm.unfitReason(plugin.id, version.Version, version.ArtifactChecksum) != "" {
		return nil
	}

	pm.recordsMu.RLock()
	selection, eligible := plugin.selection(pm.records[plugin.id], version)
	pm.recordsMu.RUnlock()
	if !eligible {
		return nil
	}
	_, err := pm.installPluginVersionLocked(plugin.id, version.Version, "", &selection, true, keycustody.Person{})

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
	case err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, errPluginInUse):
		failure := PluginUpdateFailure{PluginID: plugin.id, Name: name, Message: pluginUpdateMessage(err), refused: ""}
		var unfit *plugintypes.IncompatibleError
		if errors.As(err, &unfit) && unfit.Unfit != nil && unfit.WaitsFor == "" {
			failure.refused = version
		}
		pm.syncResults.recordFailed(failure)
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
		RequireDataOnly: current.Metadata.IsDataOnly(), Unreviewed: true, automatic: plugin.update,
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
	borrows := make(map[string][]string)
	for id, record := range pm.records {
		borrows[id] = ownersOf(record.Metadata)
		if followsHostChannel(record) {
			candidates = append(candidates, hostChannelCandidate{id: id, version: record.Metadata.Version, revision: record.Revision, update: new(automaticUpdate)})
		}
	}
	pm.recordsMu.RUnlock()
	if len(candidates) == 0 {
		return
	}
	// The order of the offered updates: a borrower's new version may need its owner's.
	slices.SortFunc(candidates, func(a, b hostChannelCandidate) int { return strings.Compare(a.id, b.id) })
	candidates = ownersFirst(candidates, func(plugin hostChannelCandidate) string { return plugin.id }, borrows)

	// Bound discovery across the whole pass, not per plugin. A signed install
	// uses the manager lifetime and normal transaction limits.
	const discoveryBudget = 30 * time.Second
	defer func() {
		for _, plugin := range candidates {
			plugin.update.drop()
		}
	}()
	for ready := slices.Clone(candidates); ; {
		if len(ready) != 0 {
			discovery, cancel := context.WithTimeout(ctx, discoveryBudget)
			inUse := pm.syncDiscovered(discovery, ctx, host, ready, borrows)
			cancel()
			candidates = slices.DeleteFunc(candidates, func(plugin hostChannelCandidate) bool {
				done := slices.Contains(ready, plugin) && !slices.Contains(inUse, plugin)
				if done {
					plugin.update.drop()
				}
				return done
			})
		}
		var changed <-chan struct{}
		ready, changed = pm.idleUpdates(candidates, borrows)
		if pm.syncResults.takeChanged() {
			pm.emitter.Emit(EventUpdatesChanged)
		}
		if len(candidates) == 0 {
			return
		}
		if len(ready) != 0 {
			continue
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// idleUpdates is which of the waiting updates can go on now, and the channel that closes when that may have changed. A borrower waits until
// the update of its owner is done. What the others wait for is kept for the list of updates.
func (pm *pluginManager) idleUpdates(waiting []hostChannelCandidate, borrows map[string][]string) ([]hostChannelCandidate, <-chan struct{}) {
	var ready []hostChannelCandidate
	var first <-chan struct{}
	inUse := make(map[string]updateWait)
	before := make(map[string]bool)
	for _, plugin := range waiting {
		release, operations, tabs, changed := pm.replaceWhenIdle(plugin.id)
		if first == nil {
			first = changed
		}
		if release != nil {
			release()
		}
		if operations+tabs != 0 {
			inUse[plugin.id] = updateWait{operations: operations, tabs: tabs}
		} else if !slices.ContainsFunc(borrows[plugin.id], func(owner string) bool { return before[owner] }) {
			ready = append(ready, plugin)
		}
		before[plugin.id] = true
	}
	pm.syncResults.recordWaiting(inUse)
	return ready, first
}

// syncDiscovered asks each registry once about its plugins, then installs one at
// a time. A registry without the batch check is asked plugin by plugin. It returns the plugins that are in use, and their borrowers: their
// updates wait.
func (pm *pluginManager) syncDiscovered(
	ctx, install context.Context, host string, plugins []hostChannelCandidate, borrows map[string][]string,
) []hostChannelCandidate {
	var inUse []hostChannelCandidate
	candidates := make([]pluginUpdateCandidate, 0, len(plugins))
	for _, plugin := range plugins {
		if !plugin.update.kept() && semver.IsValid("v"+strings.TrimPrefix(plugin.version, "v")) {
			candidates = append(candidates, pluginUpdateCandidate{
				id: plugin.id, name: plugin.id, version: plugin.version, pinned: "", channel: "", revision: plugin.revision, dataOnly: false,
			})
		}
	}
	warn := func(err error, key string, value any) {
		telemetryutil.LogError(ctx, pm.logger, logging.LevelWarn, "failed to sync plugin release channel", registryReadError(err), key, value)
	}
	pm.syncRegistryURL()
	groups, unresolved := pm.groupByRegistry(ctx, candidates, true)
	for id, err := range unresolved {
		warn(err, "pluginID", id)
	}

	found := pm.discoverBatch(ctx, groups, warn)

	for _, plugin := range plugins {
		if !pm.installsUpdatesAutomatically() {
			return inUse
		}
		if slices.ContainsFunc(inUse, func(owner hostChannelCandidate) bool { return slices.Contains(borrows[plugin.id], owner.id) }) {
			inUse = append(inUse, plugin)
			continue
		}
		answer, ok := found[plugin.id]
		var err error
		switch {
		case plugin.update.kept():
			err = pm.installHostChannelRelease(install, plugin, plugin.update.release)
		case !ok:
			continue
		case errors.Is(answer.err, regclient.ErrUpdateCheckUnsupported):
			if ctx.Err() != nil {
				continue
			}
			err = pm.syncHostChannelPlugin(ctx, host, plugin)
		case answer.err == nil:
			err = pm.installDiscoveredRelease(install, host, plugin, answer.group, answer.answers[plugin.id])
		}
		switch {
		case errors.Is(err, errPluginInUse):
			inUse = append(inUse, plugin)
		case err != nil:
			warn(err, "pluginID", plugin.id)
		}
	}
	return inUse
}

// hostDiscovery is what one registry answered for the group of one plugin.
type hostDiscovery struct {
	group   *pluginUpdateGroup
	answers map[string]regclient.PluginUpdate
	err     error
}

// discoverBatch checks the registries in parallel and returns the answer by plugin id.
func (pm *pluginManager) discoverBatch(
	ctx context.Context, groups []*pluginUpdateGroup, warn func(error, string, any),
) map[string]hostDiscovery {
	found := make(map[string]hostDiscovery)
	var (
		mu   sync.Mutex
		wait sync.WaitGroup
	)
	slots := make(chan struct{}, pluginUpdateLookups)
	for _, group := range groups {
		slots <- struct{}{}
		wait.Add(1)
		go func() {
			defer func() { <-slots; wait.Done() }()
			answers, err := pm.checkRegistryUpdates(ctx, group)
			if err != nil && !errors.Is(err, regclient.ErrUpdateCheckUnsupported) && !errors.Is(err, registry.ErrRegistryChanged) {
				warn(err, "count", len(group.plugins))
			}
			mu.Lock()
			defer mu.Unlock()
			for _, plugin := range group.plugins {
				found[plugin.id] = hostDiscovery{group: group, answers: answers, err: err}
			}
		}()
	}
	wait.Wait()
	return found
}

// installDiscoveredRelease holds a batch answer to what syncHostChannelPlugin
// requires. A stable release offered as a fallback is never installed.
func (pm *pluginManager) installDiscoveredRelease(
	ctx context.Context, host string, plugin hostChannelCandidate, group *pluginUpdateGroup, update regclient.PluginUpdate,
) error {
	target, offered := offeredTarget(group, pluginUpdateCandidate{
		id: plugin.id, name: plugin.id, version: plugin.version, pinned: "", channel: host, revision: plugin.revision, dataOnly: false, process: false,
	}, update)
	if !offered || !update.ChannelActive || target.Channel != host {
		return nil
	}
	if !registry.IsArtifactChecksum(target.Checksum) {
		return registry.ErrRegistryChanged // Retry the newest compatible release, never a lower one.
	}
	return pm.installHostChannelRelease(ctx, plugin, registry.VersionInfo{ //nolint:exhaustruct // Only what an install reads.
		Version: target.Version, Channel: target.Channel,
		ArtifactChecksum: target.Checksum, RegistrySource: group.source,
	})
}
