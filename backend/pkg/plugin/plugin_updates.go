package plugin

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	regclient "github.com/omniviewdev/registry"
)

const (
	pluginUpdateLookups = 4
	pluginUpdateBudget  = 30 * time.Second
)

// PluginUpdate is a newer release of an installed plugin.
//
//nolint:revive // Named so in the bindings, under which the windows read it.
type PluginUpdate struct {
	PluginID         string `json:"pluginID"`
	Name             string `json:"name"`
	InstalledVersion string `json:"installedVersion"`
	Version          string `json:"version"`
	Channel          string `json:"channel"`  // "stable" or the feature channel of Version.
	Registry         string `json:"registry"` // The name of the registry that offers it.
	// Release is what InstallRegistryRelease takes to install exactly this, and only over the installation it was
	// offered for.
	Release RegistryRelease `json:"release"`
	// WaitsFor is how many running operations the automatic update of the plugin waits for, and WaitsForTabs how many tabs with unsaved
	// changes. Both zero: it does not wait.
	WaitsFor     int `json:"waitsFor,omitempty"`
	WaitsForTabs int `json:"waitsForTabs,omitempty"`
	// WaitsForOthers is what else it waits for, in the words of the host: "1 terminal, 2 port forwards".
	WaitsForOthers string `json:"waitsForOthers,omitempty"`
}

// PluginAutoUpdate is an update the start-up sync installed.
//
//nolint:revive // Named so in the bindings, under which the windows read it.
type PluginAutoUpdate struct {
	PluginID    string `json:"pluginID"`
	Name        string `json:"name"`
	FromVersion string `json:"fromVersion"`
	Version     string `json:"version"`
}

// PluginUpdateFailure is a plugin whose update could not be checked or installed.
//
//nolint:revive // Named so in the bindings, under which the windows read it.
type PluginUpdateFailure struct {
	PluginID string `json:"pluginID"`
	Name     string `json:"name"`
	Message  string `json:"message"`
	// refused is the version that did not fit this build, where that is the failure.
	refused string
}

// PluginUpdateBlocked is why a newer release, or the installed one, is in the way.
type PluginUpdateBlocked struct { //nolint:revive // Named like its sibling binding models.
	PluginID string `json:"pluginID"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Message  string `json:"message"`
}

// PluginUpdates is what there is to say about updates of the installed plugins. Its slices are never nil.
//
//nolint:revive // Named so in the bindings, under which the windows read it.
type PluginUpdates struct {
	Available []PluginUpdate        `json:"available"`
	Applied   []PluginAutoUpdate    `json:"applied"`
	Failed    []PluginUpdateFailure `json:"failed"`
	Blocked   []PluginUpdateBlocked `json:"blocked"`
}

// pluginSyncResults is what the start-up sync did in this run of the host.
type pluginSyncResults struct {
	mu      sync.Mutex
	applied map[string]PluginAutoUpdate
	failed  map[string]PluginUpdateFailure
	waiting map[string]updateWait // What each waiting update waits for.
	changed bool                  // since the last takeChanged
	retry   time.Duration         // Zero is automaticUpdateRetry. Set before the sync.
}

func (r *pluginSyncResults) recordApplied(update PluginAutoUpdate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.applied == nil {
		r.applied = make(map[string]PluginAutoUpdate)
	}
	r.applied[update.PluginID] = update
	r.changed = true
	delete(r.failed, update.PluginID)
}

func (r *pluginSyncResults) recordFailed(failure PluginUpdateFailure) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed == nil {
		r.failed = make(map[string]PluginUpdateFailure)
	}
	r.failed[failure.PluginID] = failure
	r.changed = true
}

// updateWait is what an automatic update waits for.
type updateWait struct {
	operations, tabs int
	others           string
}

func (r *pluginSyncResults) recordWaiting(waiting map[string]updateWait) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changed = r.changed || !maps.Equal(r.waiting, waiting)
	r.waiting = waiting
}

func (r *pluginSyncResults) takeChanged() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := r.changed
	r.changed = false
	return changed
}

func (r *pluginSyncResults) clearFailed(pluginID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.failed[pluginID]
	delete(r.failed, pluginID)
	return ok
}

// forgetPluginSyncFailure drops the failure of a plugin whose package was just installed.
func (pm *pluginManager) forgetPluginSyncFailure(pluginID string) {
	if pm.syncResults.clearFailed(pluginID) {
		pm.emitter.Emit(EventUpdatesChanged)
	}
}

// pluginUpdateMessage is the sentence shown for a failed check or install. Error
// text can quote registry responses, signed URLs or host paths, so only details
// the host wrote itself pass through.
func pluginUpdateMessage(err error) string {
	var problem *apperror.AppError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "The registry did not answer in time."
	case errors.Is(err, registry.ErrRegistryChanged):
		return "The registry changed while the update was being checked."
	case errors.Is(err, errPluginNeverIdle):
		return "It was in use each time. The next start tries again."
	case errors.As(err, &problem):
		// The host's own words; the title says which release is needed.
		var refused *plugintypes.IncompatibleError
		if problem.Type == apperror.TypePluginNeedsNewerOmniview || errors.As(err, &refused) && refused.Unfit != nil {
			return problem.Title + ". " + problem.Detail
		}
		if problem.Type == apperror.TypePluginThemeConsentMismatch || problem.Type == apperror.TypePluginVerificationFailed ||
			problem.Type == apperror.TypePluginSelectionChanged || problem.Type == apperror.TypePluginOwnerUpdateNeeded ||
			problem.Type == apperror.TypePluginIncompatible || problem.Status == http.StatusBadGateway {
			return problem.Detail
		}
		return "The update could not be installed. The installed version was kept."
	default:
		return registryReadError(err).Error()
	}
}

type pluginUpdateCandidate struct {
	id, name, version, pinned, channel string
	// What an install binds to: the installation that was asked about.
	revision string
	dataOnly bool
	// process reports that a process of the plugin runs, or that its manifest does not say what it is.
	process bool
}

// release is the selection of one offered release for this installation. A pinned plugin stays pinned to its channel, also
// with a stable release: a selection that pins none leaves the pin.
func (plugin pluginUpdateCandidate) release(version, channel, source, checksum string) RegistryRelease {
	return RegistryRelease{
		PreviousVersion: &plugin.version, PreviousRevision: plugin.revision, PreviousChannel: plugin.pinned,
		PinChannel: plugin.pinned != "" && plugin.pinned == channel, RequireDataOnly: plugin.dataOnly,
		Version: version, Channel: channel, RegistrySource: source, ArtifactChecksum: checksum, Unreviewed: true,
	}
}

// pluginUpdateGroup is the plugins installed from one registry snapshot.
type pluginUpdateGroup struct {
	client  *registry.Client
	source  string
	name    string // The registry's.
	shared  bool   // The registry of plugins shared with the person.
	plugins []pluginUpdateCandidate
}

// groupByRegistry sorts candidates by the registry they were installed from. A
// plugin of a removed registry has no update source; a caller who may not
// install from a private registry is not told about it.
func (pm *pluginManager) groupByRegistry(
	ctx context.Context, candidates []pluginUpdateCandidate, allowPrivate bool,
) ([]*pluginUpdateGroup, map[string]error) {
	var groups []*pluginUpdateGroup
	failed := make(map[string]error)
	bySource := make(map[string]*pluginUpdateGroup)
	for _, plugin := range candidates {
		client, origin, err := pm.registryClientForPlugin(ctx, plugin.id)
		switch {
		case errors.Is(err, registry.ErrRegistryChanged):
			continue
		case !allowPrivate && origin.ID != "" && !origin.Builtin:
			continue
		case err != nil:
			failed[plugin.id] = err
			continue
		}
		group := bySource[origin.Source]
		if group == nil {
			group = &pluginUpdateGroup{client: client, source: origin.Source, name: origin.Name, shared: origin.ID == sharedRegistryID, plugins: nil}
			bySource[origin.Source] = group
			groups = append(groups, group)
		}
		plugin.channel = pm.effectiveReleaseChannel(plugin.id)
		if group.shared {
			plugin.channel = releasechannel.Stable // Shared builds have no channels.
		}
		group.plugins = append(group.plugins, plugin)
	}
	return groups, failed
}

// checkRegistryUpdates sends one registry its own plugins. ErrRegistryChanged
// means the answer is not from the configured registry and must be dropped.
// ErrUpdateCheckUnsupported is remembered for this run against the source stamp,
// which is replaced whenever the registry's URL, key or token changes.
func (pm *pluginManager) checkRegistryUpdates(ctx context.Context, group *pluginUpdateGroup) (map[string]regclient.PluginUpdate, error) {
	if _, known := pm.noUpdateCheck.Load(group.source); known {
		return nil, regclient.ErrUpdateCheckUnsupported
	}
	plugins := make([]regclient.InstalledPlugin, 0, len(group.plugins))
	for _, plugin := range group.plugins {
		plugins = append(plugins, regclient.InstalledPlugin{
			ID: plugin.id, Version: strings.TrimPrefix(plugin.version, "v"), Channel: plugin.channel, Pinned: plugin.pinned != "",
		})
	}
	updates, source, err := group.client.CheckUpdates(ctx, plugins)
	if source != group.source {
		return nil, registry.ErrRegistryChanged
	}
	if _, _, changed := pm.registryClientForSource(context.WithoutCancel(ctx), source); changed != nil {
		return nil, registry.ErrRegistryChanged
	}
	if errors.Is(err, regclient.ErrUpdateCheckUnsupported) && group.shared {
		// This registry has always had the check. A 404 for the whole route says nothing about a plugin, and asking for each would read as removed access.
		return nil, errSharedFailed
	}
	if errors.Is(err, regclient.ErrUpdateCheckUnsupported) {
		pm.noUpdateCheck.Store(source, struct{}{})
		return nil, regclient.ErrUpdateCheckUnsupported
	}
	if err != nil {
		return nil, errors.Join(err, ctx.Err())
	}
	answers := make(map[string]regclient.PluginUpdate, len(updates))
	for _, update := range updates {
		answers[update.ID] = update
	}
	return answers, nil
}

func stableVersion(version string) bool {
	core, _, _ := strings.Cut(version, "+")
	return !strings.Contains(core, "-")
}

// offeredTarget is the release of a batch answer that this plugin may move to.
// The host holds the answer to the same rules as a version listing; the artifact
// checksum is left to the caller.
func offeredTarget(
	group *pluginUpdateGroup, plugin pluginUpdateCandidate, update regclient.PluginUpdate,
) (regclient.UpdateTarget, bool) {
	var none regclient.UpdateTarget
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	if update.Status != regclient.UpdateAvailable || update.Target == nil || !semver.IsValid(installed) {
		return none, false
	}
	target := *update.Target
	target.Channel = cmp.Or(target.Channel, releasechannel.Stable)
	next := "v" + target.Version
	// The registry offers stable to a plugin on a channel once it is newer than the builds of the channel.
	if target.Channel != plugin.channel && target.Channel != releasechannel.Stable {
		return none, false
	}
	// A shared build may be a prerelease: testing those is what it is shared for.
	if target.Channel == releasechannel.Stable && !group.shared && !stableVersion(target.Version) {
		return none, false
	}
	// An answer to an update check names no capabilities: the installation says whether a process runs.
	older := plugin.process && group.client.HostReleaseChannel() != "nightly" && registry.OlderFormat(target.Channel, target.MinIDEVersion)
	if older || !group.client.Compatible(target.MinIDEVersion, target.MaxIDEVersion) || !validChannelVersion(target.Channel, target.Version) ||
		!semver.IsValid(next) || semver.Compare(next, installed) <= 0 {
		return none, false
	}
	return target, true
}

// blockedMessage is the sentence for a release that cannot be installed. Only
// well-formed versions from the registry are quoted.
func blockedMessage(blocked regclient.BlockedUpdate) string {
	switch {
	case blocked.Reason == regclient.BlockHostTooOld && semver.IsValid("v"+blocked.MinIDEVersion):
		return "Update Omniview to " + blocked.MinIDEVersion + " or newer to get " + blocked.Version + "."
	case blocked.Reason == regclient.BlockHostTooNew && semver.IsValid("v"+blocked.MaxIDEVersion):
		return blocked.Version + " supports Omniview " + blocked.MaxIDEVersion + " or older."
	case blocked.Reason == regclient.BlockNoPlatformArtifact:
		return blocked.Version + " has no build for this computer."
	default:
		return blocked.Version + " cannot be installed."
	}
}

const (
	withdrawnMessage = "The installed version is no longer available from the registry."

	// What is said of an installed plugin from the registry of shared plugins. None of them stops it.
	sharedEndedMessage     = "No longer shared with you. It stays installed, but gets no updates, security fixes included."
	sharedSignInMessage    = "Sign in on the Plugins page to get updates."
	sharedNoBuildMessage   = "No current build is offered. Ask the publisher for a new one. The installed version stays."
	sharedWithdrawnMessage = "This build is no longer offered. The installed version stays."
)

// ListPluginUpdates reports newer releases of the installed plugins and what the
// start-up sync did. It installs nothing.
func (pm *pluginManager) ListPluginUpdates(ctx context.Context) PluginUpdates {
	return pm.listPluginUpdates(ctx, true)
}

func (pm *pluginManager) listPluginUpdates(ctx context.Context, allowPrivate bool) PluginUpdates {
	result := PluginUpdates{
		Available: []PluginUpdate{}, Applied: []PluginAutoUpdate{}, Failed: []PluginUpdateFailure{}, Blocked: []PluginUpdateBlocked{},
	}

	names := make(map[string]string)
	borrows := make(map[string][]string)
	var candidates []pluginUpdateCandidate
	pm.recordsMu.RLock()
	for id, record := range pm.records {
		names[id] = cmp.Or(record.Metadata.Name, id)
		borrows[id] = ownersOf(record.Metadata)
		// The same installations the Plugins page offers a release change for.
		if record.Enabled && record.Origin != builtinPluginOrigin && !devLinked(record.DevMode, record.DevPath) &&
			record.ArchiveProvenance.Kind != plugintypes.ArchiveLocal && record.Revision != "" && record.Metadata.Version != "" {
			candidates = append(candidates, pluginUpdateCandidate{
				id: id, name: names[id], version: record.Metadata.Version, pinned: record.ReleaseChannel, channel: "",
				revision: record.Revision, dataOnly: record.Metadata.IsDataOnly(),
				process: len(record.Metadata.Capabilities) == 0 || slices.ContainsFunc(record.Metadata.Capabilities, registry.RunsProcess),
			})
		}
	}
	pm.recordsMu.RUnlock()

	failed := pm.lookupPluginUpdates(ctx, candidates, allowPrivate, &result)

	pm.syncResults.mu.Lock()
	for id, update := range pm.syncResults.applied {
		if _, installed := names[id]; installed {
			result.Applied = append(result.Applied, update)
		}
	}
	// What the sync failed to install says more than a failed lookup.
	for id, failure := range pm.syncResults.failed {
		if _, installed := names[id]; installed {
			failed[id] = failure
		}
	}
	if pm.installsUpdatesAutomatically() {
		for i := range result.Available {
			wait := pm.syncResults.waiting[result.Available[i].PluginID]
			result.Available[i].WaitsFor, result.Available[i].WaitsForTabs, result.Available[i].WaitsForOthers = wait.operations, wait.tabs, wait.others
		}
	}
	pm.syncResults.mu.Unlock()
	// A failure that was the refusal of a release now listed as in the way is not said twice.
	for id, failure := range failed {
		if failure.refused != "" && slices.ContainsFunc(result.Blocked, func(b PluginUpdateBlocked) bool {
			return b.PluginID == id && b.Version == failure.refused
		}) {
			delete(failed, id)
		}
	}
	for _, failure := range failed {
		result.Failed = append(result.Failed, failure)
	}

	byName := func(aName, aID, bName, bID string) int {
		return cmp.Or(strings.Compare(strings.ToLower(aName), strings.ToLower(bName)), strings.Compare(aID, bID))
	}
	slices.SortFunc(result.Available, func(a, b PluginUpdate) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	result.Available = ownersFirst(result.Available, func(update PluginUpdate) string { return update.PluginID }, borrows)
	slices.SortFunc(result.Applied, func(a, b PluginAutoUpdate) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	slices.SortFunc(result.Failed, func(a, b PluginUpdateFailure) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	slices.SortFunc(result.Blocked, func(a, b PluginUpdateBlocked) int {
		return cmp.Or(byName(a.Name, a.PluginID, b.Name, b.PluginID), strings.Compare(a.Version, b.Version))
	})
	return result
}

// ownersOf are the plugins that a manifest borrows connections from.
func ownersOf(meta config.PluginMeta) []string {
	if meta.Requires == nil {
		return nil
	}
	var owners []string
	for _, connection := range meta.Requires.Connections {
		owners = append(owners, connection.Plugin)
	}
	return owners
}

// ownersFirst orders updates, each of the plugin that idOf names, so that a plugin comes after those it borrows
// connections from: a borrower that is updated first may need what the old owner does not give. It keeps the order
// otherwise; of plugins that borrow from each other, one comes first.
func ownersFirst[T any](updates []T, idOf func(T) string, borrows map[string][]string) []T {
	waiting := make(map[string]T, len(updates))
	for _, update := range updates {
		waiting[idOf(update)] = update
	}
	ordered := make([]T, 0, len(updates))
	var place func(id string)
	place = func(id string) {
		update, ok := waiting[id]
		if !ok {
			return
		}
		delete(waiting, id)
		for _, owner := range borrows[id] {
			place(owner)
		}
		ordered = append(ordered, update)
	}
	for _, update := range updates {
		place(idOf(update))
	}
	return ordered
}

// pluginLookup gathers the answers of the registry requests of one listing.
type pluginLookup struct {
	pm           *pluginManager
	allowPrivate bool
	slots        chan struct{} // Requests in flight, across registries.
	wait         sync.WaitGroup

	mu     sync.Mutex // Guards result and failed.
	result *PluginUpdates
	failed map[string]PluginUpdateFailure
}

// lookupPluginUpdates asks each registry once about its plugins, a few requests
// at a time. It adds what there is to result and returns the failed lookups.
func (pm *pluginManager) lookupPluginUpdates(
	ctx context.Context, candidates []pluginUpdateCandidate, allowPrivate bool, result *PluginUpdates,
) map[string]PluginUpdateFailure {
	lookup := &pluginLookup{ //nolint:exhaustruct // The locks start at their zero value.
		pm: pm, allowPrivate: allowPrivate, slots: make(chan struct{}, pluginUpdateLookups),
		result: result, failed: make(map[string]PluginUpdateFailure),
	}
	if pm.registryClient == nil || len(candidates) == 0 {
		return lookup.failed
	}
	pm.syncRegistryURL()
	ctx, cancel := context.WithTimeout(ctx, pluginUpdateBudget)
	defer cancel()
	groups, unresolved := pm.groupByRegistry(ctx, candidates, allowPrivate)
	for _, plugin := range candidates {
		switch err := unresolved[plugin.id]; {
		case errors.Is(err, errSharedSignedOut.is):
			lookup.signedOut(plugin)
		case err != nil:
			lookup.fail(plugin, err)
		}
	}
	for _, group := range groups {
		lookup.wait.Add(1)
		go lookup.group(ctx, group)
	}
	lookup.wait.Wait()
	return lookup.failed
}

func (l *pluginLookup) fail(plugin pluginUpdateCandidate, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failed[plugin.id] = PluginUpdateFailure{PluginID: plugin.id, Name: plugin.name, Message: pluginUpdateMessage(err)}
}

// signedOut lists a shared plugin that cannot be asked about until the person signs in. That is no failure.
func (l *pluginLookup) signedOut(plugin pluginUpdateCandidate) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.result.Blocked = append(l.result.Blocked, PluginUpdateBlocked{
		PluginID: plugin.id, Name: plugin.name, Version: plugin.version, Message: sharedSignInMessage,
	})
}

// group asks one registry about its plugins in one request, or plugin by plugin
// when it has no batch check.
func (l *pluginLookup) group(ctx context.Context, group *pluginUpdateGroup) {
	defer l.wait.Done()
	l.slots <- struct{}{}
	answers, err := l.pm.checkRegistryUpdates(ctx, group)
	<-l.slots
	switch {
	case errors.Is(err, regclient.ErrUpdateCheckUnsupported):
		for _, plugin := range group.plugins {
			l.wait.Add(1)
			go l.plugin(ctx, plugin)
		}
	case errors.Is(err, registry.ErrRegistryChanged):
	case errors.Is(err, errSharedSignedOut.is):
		for _, plugin := range group.plugins {
			l.signedOut(plugin)
		}
	case err != nil:
		if group.shared {
			err = sharedReadError(err)
		}
		// No per-plugin fallback: it would multiply requests against a failing registry.
		telemetryutil.LogError(ctx, l.pm.logger, logging.LevelWarn, "failed to check plugins for updates",
			registryReadError(err), "count", len(group.plugins))
		for _, plugin := range group.plugins {
			l.fail(plugin, err)
		}
	default:
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, plugin := range group.plugins {
			before := len(l.result.Available)
			l.result.add(group, plugin, answers[plugin.id])
			if len(l.result.Available) == before {
				continue
			}
			offered := l.result.Available[before]
			if l.pm.unfitReason(plugin.id, offered.Version, offered.Release.ArtifactChecksum) == "" {
				continue
			}
			// The one the batch names was refused: the list of releases says what is in the way, and an older one that fits.
			l.result.Available = l.result.Available[:before]
			l.wait.Add(1)
			go l.plugin(ctx, plugin)
		}
	}
}

func (l *pluginLookup) plugin(ctx context.Context, plugin pluginUpdateCandidate) {
	defer l.wait.Done()
	l.slots <- struct{}{}
	defer func() { <-l.slots }()
	update, found, blocked, err := l.pm.findPluginUpdate(ctx, plugin, l.allowPrivate)
	if blocked != nil {
		l.mu.Lock()
		l.result.Blocked = append(l.result.Blocked, *blocked)
		l.mu.Unlock()
	}
	if err != nil {
		telemetryutil.LogError(ctx, l.pm.logger, logging.LevelWarn, "failed to check plugin for updates",
			registryReadError(err), "pluginID", plugin.id)
		l.fail(plugin, err)
	} else if found {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.result.Available = append(l.result.Available, update)
	}
}

// add lists what one batch answer says about a plugin.
func (result *PluginUpdates) add(group *pluginUpdateGroup, plugin pluginUpdateCandidate, update regclient.PluginUpdate) {
	block := func(version, message string) {
		result.Blocked = append(result.Blocked, PluginUpdateBlocked{
			PluginID: plugin.id, Name: plugin.name, Version: version, Message: message,
		})
	}
	switch {
	case group.shared && update.Status == regclient.UpdateNotFound:
		block(plugin.version, sharedEndedMessage)
		return
	case update.Status == regclient.UpdateSignInRequired:
		block(plugin.version, sharedSignInMessage)
		return
	case update.Status == regclient.UpdateNotFound:
		return
	}
	target, offered := offeredTarget(group, plugin, update)
	offered = offered && registry.IsArtifactChecksum(target.Checksum)
	if offered {
		result.Available = append(result.Available, PluginUpdate{
			PluginID: plugin.id, Name: plugin.name, InstalledVersion: plugin.version, Version: target.Version, Channel: target.Channel,
			Registry: group.name,
			Release:  plugin.release(target.Version, target.Channel, group.source, target.Checksum),
		})
	}
	if blocked := update.Blocked; blocked != nil && semver.IsValid("v"+blocked.Version) {
		block(blocked.Version, blockedMessage(*blocked))
	}
	switch {
	case offered:
	case group.shared && update.Offer == regclient.OfferNone:
		block(plugin.version, sharedNoBuildMessage)
	case group.shared && update.InstalledWithdrawn:
		block(plugin.version, sharedWithdrawnMessage)
	case update.InstalledWithdrawn:
		block(plugin.version, withdrawnMessage)
	}
}

// offerRules are which releases a lookup may take: a stable one, one of the channel that is followed, and either of
// these as the choice makes it (fallback: the whole list is here, so a stable release may stand in for the channel's). Shared builds may be prereleases.
func offerRules(channel string, fallback, prereleases bool) (func(registry.VersionInfo) bool, func(registry.VersionInfo) bool,
	func(registry.VersionInfo) bool,
) {
	available := func(v registry.VersionInfo) bool {
		return v.Compatible && v.PlatformAvailable != nil && *v.PlatformAvailable && v.ArtifactChecksum != ""
	}
	stable := func(v registry.VersionInfo) bool {
		return cmp.Or(v.Channel, releasechannel.Stable) == releasechannel.Stable && (prereleases || stableVersion(v.Version)) && available(v)
	}
	onChannel := func(v registry.VersionInfo) bool {
		if channel == releasechannel.Stable {
			return stable(v)
		}
		return v.Channel == channel && available(v)
	}
	offerable := func(v registry.VersionInfo) bool { return onChannel(v) || fallback && stable(v) }
	return stable, onChannel, offerable
}

// findPluginUpdate asks a registry without the batch check about one plugin. It picks the release the Plugins page recommends
// (recommendedRelease in ui-next/shell/plugins-page/core/catalog.ts) and keeps
// it only when it is newer than the installed one.
func (pm *pluginManager) findPluginUpdate(ctx context.Context, plugin pluginUpdateCandidate, allowPrivate bool) (PluginUpdate, bool, *PluginUpdateBlocked, error) {
	var none PluginUpdate
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	if !semver.IsValid(installed) {
		return none, false, nil, nil
	}
	client, origin, err := pm.registryClientForPlugin(ctx, plugin.id)
	if errors.Is(err, registry.ErrRegistryChanged) {
		return none, false, nil, nil // The registry it came from is no longer configured: no update source.
	}
	if err != nil {
		return none, false, nil, err
	}
	// A caller who may not install from a private registry is not told about it.
	if !allowPrivate && !origin.Builtin {
		return none, false, nil, nil
	}
	channel, shared := pm.effectiveReleaseChannel(plugin.id), origin.ID == sharedRegistryID
	if shared {
		channel = releasechannel.Stable // Shared builds have no channels.
	}
	versions, more, err := client.GetPluginVersionsPage(ctx, plugin.id, channel, 0)
	if shared && err != nil {
		return none, false, nil, sharedReadError(err)
	}
	if regclient.IsNotFound(err) {
		return none, false, nil, nil // The registry publishes nothing for this plugin.
	}
	if err != nil {
		return none, false, nil, errors.Join(err, ctx.Err())
	}

	versions = pm.markUnfit(plugin.id, versions)
	stable, onChannel, offerable := offerRules(channel, !more, shared)
	blocked := pm.unfitAhead(plugin, channel, versions, offerable)
	index := slices.IndexFunc(versions, onChannel)
	if standIn := slices.IndexFunc(versions, stable); standIn >= 0 && (index < 0 && !more ||
		index >= 0 && semver.Compare("v"+versions[standIn].Version, "v"+versions[index].Version) > 0) {
		index = standIn // Stable, where it is newer than the channel's newest build or the channel has none.
	}
	if index < 0 {
		return none, false, blocked, nil
	}

	version := versions[index]
	releaseChannel := cmp.Or(version.Channel, releasechannel.Stable)
	next := "v" + version.Version
	if !validChannelVersion(releaseChannel, version.Version) || !semver.IsValid(next) || semver.Compare(next, installed) <= 0 {
		return none, false, blocked, nil
	}
	return PluginUpdate{
		PluginID: plugin.id, Name: plugin.name, InstalledVersion: plugin.version, Version: version.Version, Channel: releaseChannel,
		Registry: origin.Name,
		Release:  plugin.release(version.Version, releaseChannel, version.RegistrySource, version.ArtifactChecksum),
	}, true, blocked, nil
}
