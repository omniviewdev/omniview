package plugin

import (
	"fmt"
	"slices"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// installedMetadata reads the bounded, installed manifest. A development link's
// mutable source does not own the installed binding's metadata.
func (pm *pluginManager) installedMetadata(id string) (config.PluginMeta, error) {
	root, err := pm.openPluginBundleRoot(id, "", false)
	if err != nil {
		return config.PluginMeta{}, err
	}
	defer root.Close()
	meta, err := themepack.ReadMetadata(root)
	if err == nil && meta.ID != id {
		return config.PluginMeta{}, fmt.Errorf("installed metadata ID %q does not match %q", meta.ID, id)
	}
	return meta, err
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
