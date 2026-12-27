package plugin

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/omniviewdev/omniview/internal/version"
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
		Version: version, Checksum: checksum, Fit: fit, Build: contractindex.Build(), App: appBuild(),
	})
	record.UnfitReleases = kept[max(len(kept)-maxUnfitReleases, 0):]
}

// appBuild names this build of the app.
func appBuild() string { return version.Version + "+" + version.GitCommit }

// unfitReason is the sentence for a release that this build of the app has refused, or empty.
func (pm *pluginManager) unfitReason(pluginID, version, checksum string) string {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[pluginID]
	if record == nil || checksum == "" {
		return ""
	}
	for _, r := range record.UnfitReleases {
		if r.Version == version && r.Checksum == checksum && r.Build == contractindex.Build() && r.App == appBuild() {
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

// unfitAhead is what is in the way of a newer release: the newest of versions, which are newest first, that this build
// refused, unless one as new or newer is to be had. It goes by what the registry answers now, so a release that was
// withdrawn, published anew or left behind with its channel is not spoken of. had says that a release can be installed.
func (pm *pluginManager) unfitAhead(
	plugin pluginUpdateCandidate, channel string, versions []registry.VersionInfo, had func(registry.VersionInfo) bool,
) *PluginUpdateBlocked {
	installed := "v" + strings.TrimPrefix(plugin.version, "v")
	for _, v := range versions {
		if on := cmp.Or(v.Channel, releasechannel.Stable); on != channel && on != releasechannel.Stable {
			continue
		}
		if had(v) || semver.Compare("v"+v.Version, installed) <= 0 {
			return nil
		}
		if reason := pm.unfitReason(plugin.id, v.Version, v.ArtifactChecksum); reason != "" {
			return &PluginUpdateBlocked{PluginID: plugin.id, Name: plugin.name, Version: v.Version, Message: reason}
		}
	}
	return nil
}
