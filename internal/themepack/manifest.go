package themepack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"gopkg.in/yaml.v3"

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

// ReadMetadata loads the SDK manifest without reopening a held bundle root. An
// invalid telemetry block is dropped, as DecodeManifest says.
func ReadMetadata(root *os.Root) (config.PluginMeta, error) {
	manifest, err := ReadMetadataReporting(root)
	return manifest.Meta, err
}

// ReadMetadataReporting is ReadMetadata that also says why a dropped telemetry
// block was invalid, for a caller that counts the rejection once per plugin load.
func ReadMetadataReporting(root *os.Root) (Manifest, error) {
	info, err := root.Lstat(manifestName)
	if err != nil {
		return Manifest{}, err
	}
	return readStatedMetadata(root, info)
}

func readStatedMetadata(root *os.Root, info os.FileInfo) (Manifest, error) {
	raw, err := readStatedFile(root, manifestName, info, maxManifestSize)
	if err != nil {
		return Manifest{}, err
	}
	manifest, err := DecodeManifest(raw)
	if err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", manifestName, err)
	}
	return manifest, nil
}

// Manifest is a decoded plugin.yaml.
type Manifest struct {
	Meta config.PluginMeta
	// DroppedTelemetry says why the manifest's telemetry block was invalid and
	// dropped; it is nil when nothing was dropped.
	DroppedTelemetry error
}

// DecodeManifest decodes and validates one plugin.yaml. A manifest whose
// telemetry block alone is invalid (config.ErrInvalidTelemetry) still loads:
// the block is dropped, and DroppedTelemetry says why, so the host can count
// the rejection (plans/03 sections 2.12 and 2.13). The plugin's pages then
// record no telemetry of their own, as for a plugin that declares none. Any
// other manifest error fails the decode, as before.
func DecodeManifest(raw []byte) (Manifest, error) {
	var meta config.PluginMeta
	err := meta.Load(bytes.NewReader(raw))
	if err == nil {
		return Manifest{Meta: meta, DroppedTelemetry: nil}, nil
	}
	if !errors.Is(err, config.ErrInvalidTelemetry) {
		return Manifest{}, err
	}
	stripped, ok := withoutTelemetry(raw)
	if !ok {
		return Manifest{}, err
	}
	var retry config.PluginMeta
	if retryErr := retry.Load(bytes.NewReader(stripped)); retryErr != nil {
		return Manifest{}, retryErr
	}
	return Manifest{Meta: retry, DroppedTelemetry: err}, nil
}

// mappingPair is the number of nodes of one key and its value in a YAML mapping.
const mappingPair = 2

// Retry only when removing exactly one telemetry key from a single document.
// Otherwise the first SDK refusal stands.
func withoutTelemetry(raw []byte) ([]byte, bool) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var document, extra yaml.Node
	if decoder.Decode(&document) != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !errors.Is(decoder.Decode(&extra), io.EOF) {
		return nil, false
	}
	mapping := document.Content[0]
	index := -1
	for i := 0; i < len(mapping.Content); i += mappingPair {
		key := mapping.Content[i]
		if key.Kind == yaml.ScalarNode && key.Value == "telemetry" {
			if index >= 0 {
				return nil, false
			}
			index = i
		}
	}
	if index < 0 {
		return nil, false
	}
	mapping.Content = slices.Delete(mapping.Content, index, index+mappingPair)
	out, err := yaml.Marshal(&document)
	return out, err == nil
}
