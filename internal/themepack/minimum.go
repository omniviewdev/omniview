package themepack

import (
	"bytes"
	"errors"
	"regexp"

	"gopkg.in/yaml.v3"
)

// min_ide_version is the oldest Omniview that runs a plugin. The host reads it beside the SDK's strict decode, which
// holds it in the manifest too, so that a refusal can name the release and nothing else that the manifest says.

const minimumKey = "min_ide_version"

var errMinimum = errors.New(`plugin.yaml: min_ide_version must be a version such as "0.37.0" (at min_ide_version)`)

// statedMinimum is the version that the manifest names: none where the key is absent, null or empty. What is not one
// mapping with the key once is left to the strict decode to refuse.
func statedMinimum(raw []byte) (string, error) {
	if !bytes.Contains(raw, []byte(minimumKey)) {
		return "", nil
	}
	var value *yaml.Node
	// Nothing is edited: the mapping is only looked into.
	editMapping(raw, func(mapping *yaml.Node) bool {
		if index := keyAt(mapping, minimumKey); index >= 0 {
			value = mapping.Content[index+1]
		}
		return false
	})
	if value == nil {
		return "", nil
	}
	minimum, ok := minimumOf(value)
	if !ok {
		return "", errMinimum
	}
	return minimum, nil
}

// release is a release of Omniview: three numbers and nothing else, so no word of a plugin's can travel in one.
var release = regexp.MustCompile(`^(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})$`)

// minimumOf reads the value of the key.
func minimumOf(value *yaml.Node) (string, bool) {
	if value.Kind != yaml.ScalarNode {
		return "", false
	}
	if value.Value == "" || value.ShortTag() == "!!null" {
		return "", true
	}
	return value.Value, release.MatchString(value.Value)
}
