package plugin

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// The host remembers, for an installed plugin, the releases it refused for their contract.json: by the checksum of the
// package and by the offer of this app build. Such a release is not downloaded again and not offered. Another package
// under the same version, or another build of the app, is judged anew; a good install starts an empty list.

// maxUnfitReleases bounds the list of one plugin.
const maxUnfitReleases = 8

// rememberRefusal keeps a release that cause refused for what it lacks itself. A refusal for what another plugin lacks
// says nothing of this package.
func (pm *pluginManager) rememberRefusal(ctx context.Context, pluginID, version, checksum string, cause error) {
	var refused *plugintypes.IncompatibleError
	if !errors.As(cause, &refused) || refused.Unfit == nil || refused.WaitsFor != "" {
		return
	}
	pm.rememberUnfit(pluginID, version, checksum, refused.Unfit.Fit)
	if err := pm.writePluginStateJSON(); err != nil {
		pm.installLogger().Warnw(ctx, "a refused release could not be remembered", "pluginID", pluginID)
	}
}

func (pm *pluginManager) rememberUnfit(pluginID, version, checksum, fit string) {
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	record := pm.records[pluginID]
	if record == nil || checksum == "" {
		return
	}
	// A new list: copies of the record that were made before keep theirs.
	kept := slices.DeleteFunc(slices.Clone(record.UnfitReleases), func(r plugintypes.UnfitRelease) bool {
		return r.Version == version && r.Checksum == checksum
	})
	kept = append(kept, plugintypes.UnfitRelease{
		Version: version, Checksum: checksum, Fit: fit, Build: contractindex.Build(),
	})
	record.UnfitReleases = kept[max(len(kept)-maxUnfitReleases, 0):]
}

// unfitReason is the sentence for a release that this build of the app has refused, or empty.
func (pm *pluginManager) unfitReason(pluginID, version, checksum string) string {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[pluginID]
	if record == nil || checksum == "" {
		return ""
	}
	for _, r := range record.UnfitReleases {
		if r.Version == version && r.Checksum == checksum && r.Build == contractindex.Build() {
			words := contract.Fit(r.Fit).Words()
			if words != "" && semver.IsValid("v"+version) {
				return version + " " + words + "."
			}
		}
	}
	return ""
}

// markUnfit is versions with those that this build refused marked as not to be had, so that none is offered.
func (pm *pluginManager) markUnfit(pluginID string, versions []registry.VersionInfo) []registry.VersionInfo {
	for i := range versions {
		if reason := pm.unfitReason(pluginID, versions[i].Version, versions[i].ArtifactChecksum); reason != "" {
			versions[i].Compatible, versions[i].CompatibilityReason = false, reason
		}
	}
	return versions
}

// listUnfit puts what this build refused among what is in the way, and nowhere else: not offered, and not also failed.
// failed is the failures by plugin, which the caller has yet to list.
func (pm *pluginManager) listUnfit(result *PluginUpdates, failed map[string]PluginUpdateFailure) {
	result.Available = slices.DeleteFunc(result.Available, func(update PluginUpdate) bool {
		return pm.unfitReason(update.PluginID, update.Version, update.Release.ArtifactChecksum) != ""
	})
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	for id, record := range pm.records {
		installed := "v" + record.Metadata.Version
		var newest plugintypes.UnfitRelease
		for _, r := range record.UnfitReleases {
			if r.Build == contractindex.Build() && semver.Compare("v"+r.Version, installed) > 0 &&
				semver.Compare("v"+r.Version, "v"+newest.Version) > 0 {
				newest = r
			}
		}
		words := contract.Fit(newest.Fit).Words()
		if words == "" {
			continue
		}
		delete(failed, id)
		result.Blocked = slices.DeleteFunc(result.Blocked, func(b PluginUpdateBlocked) bool {
			return b.PluginID == id && b.Version == newest.Version
		})
		result.Blocked = append(result.Blocked, PluginUpdateBlocked{
			PluginID: id, Name: cmp.Or(record.Metadata.Name, id), Version: newest.Version,
			Message: newest.Version + " " + words + ".",
		})
	}
}
