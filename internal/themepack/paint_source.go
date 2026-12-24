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
	read := ReadInstalled
	if linked {
		read = ReadMetadataReporting
	}
	manifest, err := read(root)
	source := manifest.Meta
	if err != nil || source.ID != installed.ID || !slices.Equal(source.Capabilities, installed.Capabilities) ||
		(!linked && source.Version != installed.Version) || source.Themes == nil || !slices.Contains(source.Themes.Families, path) {
		return false
	}
	reader := bundleFiles{root: root, themes: nil, observe: nil}
	defer reader.close()
	data, err := reader.readFamily(path)
	return err == nil && bytes.Equal(data, admitted)
}
