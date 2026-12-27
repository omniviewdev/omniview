package plugin

import (
	"bytes"
	"strings"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// maxKeyName bounds a key of a manifest as a refusal names it.
const maxKeyName = 64

// laterManifest is why an installed plugin.yaml that cannot be read is one of a later Omniview: it reads but for keys
// this host does not know, which it names. nil for every other fault, a key of an earlier format included.
func (pm *pluginManager) laterManifest(id string) *plugintypes.Unfit {
	root, err := pm.openPluginBundleRoot(id, "", false)
	if err != nil {
		return nil
	}
	defer root.Close()
	raw, err := themepack.ReadManifest(root)
	if err != nil {
		return nil
	}
	var meta config.PluginMeta
	ignored, err := meta.LoadRunning(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	unfit := &plugintypes.Unfit{Fit: string(contract.FitTooNew), Lacks: nil, More: 0}
	for _, path := range ignored {
		top, _, _ := strings.Cut(path, ".")
		if _, retired := config.RetiredKey(top); retired {
			return nil
		}
		// The key is the plugin's text: only a plain name is repeated.
		plain := len(path) <= maxKeyName && strings.IndexFunc(path, func(r rune) bool { return r <= ' ' || r > '~' }) < 0
		switch {
		case path == "min_ide_version" || !plain:
		case len(unfit.Lacks) == maxLacks:
			unfit.More++
		default:
			unfit.Lacks = append(unfit.Lacks, plugintypes.Lack{Surface: "plugin.yaml", Item: "key:" + path, Needs: 0, Has: 0})
		}
	}
	if len(unfit.Lacks) == 0 {
		return nil
	}
	return unfit
}
