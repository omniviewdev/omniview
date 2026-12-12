package themepack

import (
	"bytes"
	"os"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// MatchesPaintSource checks that the current manifest still declares the
// selected family and that its original admitted bytes are unchanged. It uses
// the same confined reader as the catalog without reparsing other families.
func MatchesPaintSource(root *os.Root, installed config.PluginMeta, linked bool, path string, admitted []byte) bool {
	reader := bundleFiles{root: root, themes: nil, observe: nil}
	defer reader.close()
	data, err := reader.read("plugin.yaml", maxManifestSize)
	if err != nil {
		return false
	}
	var source config.PluginMeta
	if source.Load(bytes.NewReader(data)) != nil || source.ID != installed.ID ||
		!slices.Equal(source.Capabilities, installed.Capabilities) || (!linked && source.Version != installed.Version) {
		return false
	}
	manifest, err := DecodeManifest(data, source)
	if err != nil || manifest.Themes == nil || !slices.Contains(manifest.Themes.Families, path) ||
		(IsDataOnly(source) && source.Requires != nil && len(source.Requires.Connections) != 0) {
		return false
	}
	data, err = reader.read(path, MaxFileSize)
	return err == nil && bytes.Equal(data, admitted)
}
