package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	maxCheckPackBytes = 256 << 10
	maxChecksPerPack  = 128
	// Every check of a plugin judges every object of every connection the plugin has, and each can hold findings. A plugin
	// may declare config.MaxCheckPacks packs of maxChecksPerPack checks, which are 2,048 of them.
	maxChecksPerPlugin = 2 * maxChecksPerPack
	// Bound nested collections before decoding into SDK values. In particular,
	// yaml.v3 compares each mapping key with every other key to find duplicates.
	maxCheckPackDepth    = 32
	maxCheckPackChildren = 256
)

// parseCheckPack reads one declared file from the pinned plugin bundle. A plugin
// can target another provider, but can never supply a user check. Facts need no
// binding. Engine.LoadPacks is the sole admission and compilation step: without
// a body need it refuses body reads in every expression, including evidence and
// message placeholders.
func parseCheckPack(pluginID string, bundle *os.Root, file string) (check.Pack, error) {
	if !config.ValidCheckPackPath(file) {
		return check.Pack{}, errors.New("invalid check pack path")
	}
	data, err := readRegularFile(bundle, filepath.FromSlash(file), maxCheckPackBytes)
	if errors.Is(err, errExtensionTooLarge) {
		return check.Pack{}, fmt.Errorf("a check pack is at most %d bytes", maxCheckPackBytes)
	}
	if err != nil {
		return check.Pack{}, errors.New("the check pack could not be read")
	}
	pack, err := decodeCheckPack(data)
	if err != nil {
		return check.Pack{}, err
	}
	if pack.Schema != check.PackSchema {
		return check.Pack{}, fmt.Errorf("the check pack schema must be %s", check.PackSchema)
	}
	if len(pack.Checks) == 0 || len(pack.Checks) > maxChecksPerPack {
		return check.Pack{}, fmt.Errorf("a pack must contain between 1 and %d checks", maxChecksPerPack)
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

func decodeCheckPack(data []byte) (check.Pack, error) {
	// Inspect the tree before any alias expansion or typed allocation. Node.Decode
	// lacks KnownFields, so use the strict SDK decoder on the same bounded bytes.
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || !boundedCheckYAML(&doc, 0) {
		return check.Pack{}, errors.New("invalid or oversized check pack YAML")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var pack check.Pack
	if err := decoder.Decode(&pack); err != nil {
		// YAML diagnostics can quote arbitrary values from the plugin's file.
		return check.Pack{}, errors.New("invalid, unknown or duplicate check pack field")
	}
	if err := decoder.Decode(&doc); !errors.Is(err, io.EOF) {
		return check.Pack{}, errors.New("a check pack must contain exactly one YAML document")
	}
	return pack, nil
}

func boundedCheckYAML(node *yaml.Node, depth int) bool {
	const yamlStringTag = "!!str"
	if depth > maxCheckPackDepth || len(node.Content) > maxCheckPackChildren ||
		node.Kind == yaml.AliasNode || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
		return false
	}
	for i, child := range node.Content {
		// Only string keys, never YAML merge keys that could override a field.
		if node.Kind == yaml.MappingNode && i%2 == 0 && child.ShortTag() != yamlStringTag {
			return false
		}
		if !boundedCheckYAML(child, depth+1) {
			return false
		}
	}
	return true
}
