package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// Every check of a plugin judges every object of every connection the plugin has, and each can hold findings. A plugin
// may declare config.MaxCheckPacks packs of check.MaxChecksPerPack checks, which are 2,048 of them.
const maxChecksPerPlugin = 2 * check.MaxChecksPerPack

// parseCheckPack reads one declared file from the pinned plugin bundle. A plugin
// can target another provider, but can never supply a user check. Facts need no
// binding. Engine.LoadPacks is the sole admission and compilation step: without
// a body need it refuses body reads in every expression, including evidence and
// message placeholders.
func parseCheckPack(pluginID string, bundle *os.Root, file string) (check.Pack, error) {
	if !config.ValidCheckPackPath(file) {
		return check.Pack{}, errors.New("invalid check pack path")
	}
	data, err := readRegularFile(bundle, filepath.FromSlash(file), check.MaxPackBytes)
	if errors.Is(err, errExtensionTooLarge) {
		return check.Pack{}, fmt.Errorf("a check pack is at most %d bytes", check.MaxPackBytes)
	}
	if err != nil {
		return check.Pack{}, errors.New("the check pack could not be read")
	}
	pack, err := check.DecodePack(data)
	if err != nil {
		return check.Pack{}, err
	}
	if pack.Schema != check.PackSchema {
		return check.Pack{}, fmt.Errorf("the check pack schema must be %s", check.PackSchema)
	}
	if len(pack.Checks) == 0 || len(pack.Checks) > check.MaxChecksPerPack {
		return check.Pack{}, fmt.Errorf("a pack must contain between 1 and %d checks", check.MaxChecksPerPack)
	}
	for i := range pack.Checks {
		c := &pack.Checks[i]
		owner, name, _ := strings.Cut(c.ID, "/")
		if owner == "" || owner == "user" || owner != pluginID || name == "" || strings.Contains(name, "/") {
			return check.Pack{}, fmt.Errorf("check %d must have an id of the form <plugin>/<name> owned by the declaring plugin", i+1)
		}
		if len(c.Needs) != 0 || c.Clock != "" {
			return check.Pack{}, fmt.Errorf("check %d must use only subject facts, without extra inputs or a clock", i+1)
		}
	}
	return pack, nil
}
