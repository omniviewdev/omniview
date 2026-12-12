package plugin

import (
	"bytes"
	"slices"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// addThemeRoles projects fields not modeled by the host's SDK pin. Read the
// installed manifest, not an unadmitted linked-source edit. The final check
// fences the disk read from concurrent archive replacements.
func (pm *pluginManager) addThemeRoles(info *plugintypes.PluginInfo) {
	// Without an installation revision, no disk manifest can be attributed to this record.
	if info.Origin == builtinPluginOrigin || info.Revision == "" {
		return
	}
	root, err := pm.openPluginBundleRoot(info.ID, "", false)
	if err != nil {
		return
	}
	defer root.Close()
	data, err := themepack.ReadManifest(root)
	if err != nil {
		return
	}
	var meta config.PluginMeta
	if err = meta.Load(bytes.NewReader(data)); err != nil || meta.ID != info.ID ||
		meta.Version != info.Metadata.Version || !slices.Equal(meta.Capabilities, info.Metadata.Capabilities) {
		return
	}
	fields, err := themepack.DecodeManifest(data, meta)
	if err != nil || len(fields.Roles) == 0 && fields.Accent == nil {
		return
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[info.ID]
	if _, pending := pm.pendingArchiveState[info.ID]; pending || record == nil || record.Revision != info.Revision {
		return
	}
	info.ThemeRoles = fields.Roles
	if fields.Accent != nil {
		info.Metadata.Theme = *fields.Accent
	}
}
