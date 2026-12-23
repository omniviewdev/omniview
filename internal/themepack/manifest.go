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

// LoadInstalledMetadata is LoadPluginMetadata for an installed plugin (DecodeInstalled).
func LoadInstalledMetadata(location string) (config.PluginMeta, error) {
	root, err := os.OpenRoot(location)
	if err != nil {
		return config.PluginMeta{}, err
	}
	defer root.Close()
	manifest, err := ReadInstalled(root)
	return manifest.Meta, err
}

// ReadInstalled is ReadMetadataReporting for the bundle root of an installed plugin (DecodeInstalled).
func ReadInstalled(root *os.Root) (Manifest, error) {
	info, err := root.Lstat(manifestName)
	if err != nil {
		return Manifest{}, err
	}
	return readStatedMetadata(root, info, DecodeInstalled)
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
	return readStatedMetadata(root, info, DecodeManifest)
}

func readStatedMetadata(root *os.Root, info os.FileInfo, decode func([]byte) (Manifest, error)) (Manifest, error) {
	raw, err := readStatedFile(root, manifestName, info, maxManifestSize)
	if err != nil {
		return Manifest{}, err
	}
	manifest, err := decode(raw)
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
	// Retired says that the manifest of an installed plugin was read without keys or names this host no longer has (DecodeInstalled).
	Retired bool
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
		return Manifest{Meta: meta, DroppedTelemetry: nil, Retired: false}, nil
	}
	if !errors.Is(err, config.ErrInvalidTelemetry) {
		return Manifest{}, err
	}
	stripped, ok := editMapping(raw, withoutTelemetry)
	if !ok {
		return Manifest{}, err
	}
	var retry config.PluginMeta
	if retryErr := retry.Load(bytes.NewReader(stripped)); retryErr != nil {
		return Manifest{}, retryErr
	}
	return Manifest{Meta: retry, DroppedTelemetry: err, Retired: false}, nil
}

// DecodeInstalled is DecodeManifest for a plugin that a person already has. A release made for a host before this one names its accent `theme`, and could list the
// capability `tools`: such a manifest is read with the accent under its name and without that capability, and Retired says that it was. A package that is installed
// now is held to DecodeManifest, which refuses both.
func DecodeInstalled(raw []byte) (Manifest, error) {
	manifest, err := DecodeManifest(raw)
	if err == nil {
		return manifest, nil
	}
	adapted, ok := editMapping(raw, withoutRetired)
	if !ok {
		return Manifest{}, err
	}
	retried, retryErr := DecodeManifest(adapted)
	if retryErr != nil {
		return Manifest{}, err
	}
	retried.Retired = true
	return retried, nil
}

// mappingPair is the number of nodes of one key and its value in a YAML mapping.
const mappingPair = 2

// editMapping answers a manifest of a single document with its top-level mapping edited. Nothing where it is not one, or where the edit finds nothing to do.
func editMapping(raw []byte, edit func(mapping *yaml.Node) bool) ([]byte, bool) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var document, extra yaml.Node
	if decoder.Decode(&document) != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !errors.Is(decoder.Decode(&extra), io.EOF) {
		return nil, false
	}
	if !edit(document.Content[0]) {
		return nil, false
	}
	out, err := yaml.Marshal(&document)
	return out, err == nil
}

// keyAt is the place of the one top-level key of a name in a mapping: -1 where there is none, or more than one.
func keyAt(mapping *yaml.Node, name string) int {
	index := -1
	for i := 0; i < len(mapping.Content); i += mappingPair {
		if key := mapping.Content[i]; key.Kind == yaml.ScalarNode && key.Value == name {
			if index >= 0 {
				return -1
			}
			index = i
		}
	}
	return index
}

// Retry only when removing exactly one telemetry key from a single document.
// Otherwise the first SDK refusal stands.
func withoutTelemetry(mapping *yaml.Node) bool {
	index := keyAt(mapping, "telemetry")
	if index < 0 {
		return false
	}
	mapping.Content = slices.Delete(mapping.Content, index, index+mappingPair)
	return true
}

// withoutRetired names `theme` as `accent`, where no accent is named besides, and takes `tools` out of the capabilities.
func withoutRetired(mapping *yaml.Node) bool {
	edited := false
	if theme := keyAt(mapping, "theme"); theme >= 0 && keyAt(mapping, "accent") < 0 {
		mapping.Content[theme].Value = "accent"
		edited = true
	}
	if at := keyAt(mapping, "capabilities"); at >= 0 && mapping.Content[at+1].Kind == yaml.SequenceNode {
		list := mapping.Content[at+1]
		before := len(list.Content)
		list.Content = slices.DeleteFunc(list.Content, func(item *yaml.Node) bool { return item.Kind == yaml.ScalarNode && item.Value == "tools" })
		edited = edited || len(list.Content) != before
	}
	return edited
}
