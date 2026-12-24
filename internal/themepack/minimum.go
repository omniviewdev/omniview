package themepack

import (
	"bytes"
	"errors"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
)

// min_ide_version is the oldest Omniview that runs a plugin. The host takes it out of the manifest before the SDK's
// strict decode and reads it itself, so that it does not depend on the SDK that it is built with knowing the key.

const minimumKey = "min_ide_version"

var errMinimum = errors.New(`plugin.yaml: min_ide_version must be a version such as "0.37.0" (at min_ide_version)`)

// takeMinimum answers the manifest without the key, and the version that it named: none where it is absent, null or
// empty. What is not one mapping with the key once is left to the strict decode to refuse.
func takeMinimum(raw []byte) ([]byte, string, error) {
	if !bytes.Contains(raw, []byte(minimumKey)) {
		return raw, "", nil
	}
	var value *yaml.Node
	stripped, ok := editMapping(raw, func(mapping *yaml.Node) bool {
		index := keyAt(mapping, minimumKey)
		if index < 0 {
			return false
		}
		value = mapping.Content[index+1]
		mapping.Content = slices.Delete(mapping.Content, index, index+mappingPair)
		return true
	})
	if !ok {
		return raw, "", nil
	}
	minimum, ok := minimumOf(value)
	if !ok {
		return nil, "", errMinimum
	}
	return stripped, minimum, nil
}

// release is a release of Omniview: three numbers and nothing else, so no word of a plugin's can travel in one.
var release = regexp.MustCompile(`^(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})$`) //nolint:gochecknoglobals // Read-only.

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
