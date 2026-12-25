package plugin

import (
	"fmt"
	"slices"
	"strings"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// installedMetadata reads the bounded, installed manifest. A development link's
// mutable source does not own the installed binding's metadata.
func (pm *pluginManager) installedMetadata(id string) (config.PluginMeta, error) {
	manifest, err := pm.installedManifest(id)
	return manifest.Meta, err
}

// installedMetadataForLoad is installedMetadata for a plugin load. A manifest
// whose telemetry block was invalid had the block dropped (themepack.DecodeManifest);
// the load counts and logs that, once per load rather than once per read. It
// also answers the manifest's min_ide_version.
func (pm *pluginManager) installedMetadataForLoad(id string) (config.PluginMeta, string, error) {
	manifest, err := pm.installedManifest(id)
	if err == nil && manifest.DroppedTelemetry != nil {
		ctx := pm.lifecycleCtx(id)
		telemetry.RecordPluginManifestTelemetryRejected(ctx, id)
		pm.logger.Warnw(ctx, "plugin manifest telemetry block is invalid; the plugin loads without it", "pluginID", id)
		pm.logger.Debugw(ctx, "plugin manifest telemetry block rejected", "pluginID", id,
			"reason", manifest.DroppedTelemetry.Error())
	}
	if err == nil && len(manifest.Retired) > 0 {
		pm.logger.Warnw(pm.lifecycleCtx(id), "plugin manifest is of an earlier host: "+strings.Join(manifest.Retired, ", "), "pluginID", id)
	}
	return manifest.Meta, manifest.MinIDEVersion, err
}

func (pm *pluginManager) installedManifest(id string) (themepack.Manifest, error) {
	root, err := pm.openPluginBundleRoot(id, "", false)
	if err != nil {
		return themepack.Manifest{}, err
	}
	defer root.Close()
	manifest, err := themepack.ReadInstalled(root)
	if err == nil && manifest.Meta.ID != id {
		return themepack.Manifest{}, fmt.Errorf("installed metadata ID %q does not match %q", manifest.Meta.ID, id)
	}
	return manifest, err
}

// A stopped workspace binding can outlive its checkout. Only restore its
// branding and roles from an installed manifest that still names that binding.
func (pm *pluginManager) restoreStoppedThemeMetadata(r *plugintypes.PluginRecord) {
	var accent config.PluginTheme
	r.Metadata.Accent, r.Metadata.Roles, r.Metadata.Themes = accent, nil, nil
	meta, err := pm.installedMetadata(r.ID)
	if err == nil && meta.Version == r.Metadata.Version && slices.Equal(meta.Capabilities, r.Metadata.Capabilities) {
		r.Metadata.Accent, r.Metadata.Roles, r.Metadata.Themes = meta.Accent, meta.Roles, meta.Themes
	}
}
