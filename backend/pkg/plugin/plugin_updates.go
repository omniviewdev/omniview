package plugin

import (
	"cmp"
	"context"
	"errors"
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
}

// PluginUpdates is what there is to say about updates of the installed plugins. Its slices are never nil.
//
//nolint:revive // Named so in the bindings, under which the windows read it.
type PluginUpdates struct {
	Available []PluginUpdate        `json:"available"`
	Applied   []PluginAutoUpdate    `json:"applied"`
	Failed    []PluginUpdateFailure `json:"failed"`
}

// pluginSyncResults is what the start-up sync did in this run of the host.
type pluginSyncResults struct {
	mu      sync.Mutex
	applied map[string]PluginAutoUpdate
	failed  map[string]PluginUpdateFailure
	changed bool // since the last takeChanged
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
	case errors.As(err, &problem):
		if problem.Type == apperror.TypePluginThemeConsentMismatch || problem.Type == apperror.TypePluginVerificationFailed ||
			problem.Type == apperror.TypePluginSelectionChanged || problem.Status == http.StatusBadGateway {
			return problem.Detail
		}
		return "The update could not be installed. The installed version was kept."
	default:
		return registryReadError(err).Error()
	}
}

type pluginUpdateCandidate struct{ id, name, version, pinned string }

// ListPluginUpdates reports newer releases of the installed plugins and what the
// start-up sync did. It installs nothing.
func (pm *pluginManager) ListPluginUpdates(ctx context.Context) PluginUpdates {
	return pm.listPluginUpdates(ctx, true)
}

func (pm *pluginManager) listPluginUpdates(ctx context.Context, allowPrivate bool) PluginUpdates {
	result := PluginUpdates{Available: []PluginUpdate{}, Applied: []PluginAutoUpdate{}, Failed: []PluginUpdateFailure{}}

	names := make(map[string]string)
	var candidates []pluginUpdateCandidate
	pm.recordsMu.RLock()
	for id, record := range pm.records {
		names[id] = cmp.Or(record.Metadata.Name, id)
		// The same installations the Plugins page offers a release change for.
		if record.Enabled && record.Origin != builtinPluginOrigin && !devLinked(record.DevMode, record.DevPath) &&
			record.ArchiveProvenance.Kind != plugintypes.ArchiveLocal && record.Revision != "" {
			candidates = append(candidates, pluginUpdateCandidate{
				id: id, name: names[id], version: record.Metadata.Version, pinned: record.ReleaseChannel,
			})
		}
	}
	pm.recordsMu.RUnlock()

	available, failed := pm.lookupPluginUpdates(ctx, candidates, allowPrivate)
	result.Available = append(result.Available, available...)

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
	pm.syncResults.mu.Unlock()
	for _, failure := range failed {
		result.Failed = append(result.Failed, failure)
	}

	byName := func(aName, aID, bName, bID string) int {
		return cmp.Or(strings.Compare(strings.ToLower(aName), strings.ToLower(bName)), strings.Compare(aID, bID))
	}
	slices.SortFunc(result.Available, func(a, b PluginUpdate) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	slices.SortFunc(result.Applied, func(a, b PluginAutoUpdate) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	slices.SortFunc(result.Failed, func(a, b PluginUpdateFailure) int { return byName(a.Name, a.PluginID, b.Name, b.PluginID) })
	return result
}

// lookupPluginUpdates asks the registries about the candidates, a few at a time.
func (pm *pluginManager) lookupPluginUpdates(ctx context.Context, candidates []pluginUpdateCandidate, allowPrivate bool) ([]PluginUpdate, map[string]PluginUpdateFailure) {
	var available []PluginUpdate
	failed := make(map[string]PluginUpdateFailure)
	if pm.registryClient == nil || len(candidates) == 0 {
		return available, failed
	}
	pm.syncRegistryURL()
	ctx, cancel := context.WithTimeout(ctx, pluginUpdateBudget)
	defer cancel()
	var (
		mu   sync.Mutex
		wait sync.WaitGroup
	)
	slots := make(chan struct{}, pluginUpdateLookups)
	for _, candidate := range candidates {
		slots <- struct{}{}
		wait.Add(1)
		go func() {
			defer func() { <-slots; wait.Done() }()
			update, found, err := pm.findPluginUpdate(ctx, candidate, allowPrivate)
			if err != nil {
				telemetryutil.LogError(ctx, pm.logger, logging.LevelWarn, "failed to check plugin for updates",
					registryReadError(err), "pluginID", candidate.id)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed[candidate.id] = PluginUpdateFailure{PluginID: candidate.id, Name: candidate.name, Message: pluginUpdateMessage(err)}
			} else if found {
				available = append(available, update)
			}
		}()
	}
	wait.Wait()
	return available, failed
}

// findPluginUpdate picks the release the Plugins page recommends
// (recommendedRelease in ui-next/shell/plugins-page/core/catalog.ts) and keeps
// it only when it is newer than the installed one. A pinned plugin never leaves
// its channel.
func (pm *pluginManager) findPluginUpdate(ctx context.Context, plugin pluginUpdateCandidate, allowPrivate bool) (PluginUpdate, bool, error) {
	var none PluginUpdate
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	if !semver.IsValid(installed) {
		return none, false, nil
	}
	client, origin, err := pm.registryClientForPlugin(ctx, plugin.id)
	if errors.Is(err, registry.ErrRegistryChanged) {
		return none, false, nil // The registry it came from is no longer configured: no update source.
	}
	if err != nil {
		return none, false, err
	}
	// A caller who may not install from a private registry is not told about it.
	if !allowPrivate && !origin.Builtin {
		return none, false, nil
	}
	channel := pm.effectiveReleaseChannel(plugin.id)
	versions, more, err := client.GetPluginVersionsPage(ctx, plugin.id, channel, 0)
	if regclient.IsNotFound(err) {
		return none, false, nil // The registry publishes nothing for this plugin.
	}
	if err != nil {
		return none, false, errors.Join(err, ctx.Err())
	}

	available := func(v registry.VersionInfo) bool {
		return v.Compatible && v.PlatformAvailable != nil && *v.PlatformAvailable && v.ArtifactChecksum != ""
	}
	stable := func(v registry.VersionInfo) bool {
		core, _, _ := strings.Cut(v.Version, "+")
		return cmp.Or(v.Channel, releasechannel.Stable) == releasechannel.Stable && !strings.Contains(core, "-") && available(v)
	}
	index := slices.IndexFunc(versions, func(v registry.VersionInfo) bool {
		if channel == releasechannel.Stable {
			return stable(v)
		}
		return v.Channel == channel && available(v)
	})
	if index < 0 && plugin.pinned == "" && !more {
		index = slices.IndexFunc(versions, stable)
	}
	if index < 0 {
		return none, false, nil
	}

	version := versions[index]
	releaseChannel := cmp.Or(version.Channel, releasechannel.Stable)
	next := "v" + version.Version
	if !validChannelVersion(releaseChannel, version.Version) || !semver.IsValid(next) || semver.Compare(next, installed) <= 0 {
		return none, false, nil
	}
	return PluginUpdate{
		PluginID: plugin.id, Name: plugin.name, InstalledVersion: plugin.version, Version: version.Version,
	}, true, nil
}
