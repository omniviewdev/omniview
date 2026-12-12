package themepack

import (
	"fmt"
	"io"
	"os"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	manifestName    = "plugin.yaml"
	maxManifestSize = 1 << 20
)

// ReadManifest captures the bounded, confined metadata of a bundle for callers
// that must preserve the original bytes.
func ReadManifest(root *os.Root) ([]byte, error) {
	return readFile(root, manifestName, maxManifestSize)
}

// LoadPluginMetadata loads the SDK manifest from a bounded, confined bundle file.
func LoadPluginMetadata(location string) (config.PluginMeta, error) {
	root, err := os.OpenRoot(location)
	if err != nil {
		return config.PluginMeta{}, err
	}
	defer root.Close()
	return ReadMetadata(root)
}

// ReadMetadata loads the SDK manifest without reopening a held bundle root.
func ReadMetadata(root *os.Root) (config.PluginMeta, error) {
	info, err := root.Lstat(manifestName)
	if err != nil {
		return config.PluginMeta{}, err
	}
	return readStatedMetadata(root, info)
}

func readStatedMetadata(root *os.Root, info os.FileInfo) (config.PluginMeta, error) {
	var meta config.PluginMeta
	file, err := openStatedFile(root, manifestName, info, maxManifestSize)
	if err != nil {
		return meta, err
	}
	defer file.Close()
	reader := &io.LimitedReader{R: file, N: maxManifestSize + 1}
	if err = meta.Load(reader); err != nil {
		return config.PluginMeta{}, fmt.Errorf("%s: %w", manifestName, err)
	}
	if reader.N == 0 {
		return config.PluginMeta{}, fmt.Errorf("%s exceeds %d bytes", manifestName, maxManifestSize)
	}
	return meta, nil
}
