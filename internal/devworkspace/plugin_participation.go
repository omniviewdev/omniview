package devworkspace

import (
	"os"

	"github.com/omniviewdev/omniview/internal/devcompose"
)

func pluginParticipation(source string) (dataOnly, includeUI bool, err error) {
	root, err := openArchiveRoot(source)
	if os.IsNotExist(err) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	defer root.Close()
	meta, _, err := readArchiveManifest(root)
	if os.IsNotExist(err) {
		return false, true, nil // Planning skeleton without plugin.yaml.
	}
	if err != nil {
		return false, false, err
	}
	dataOnly, includeUI = devcompose.PluginParticipation(&meta)
	return dataOnly, includeUI, nil
}
