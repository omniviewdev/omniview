package themepack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"gopkg.in/yaml.v3"

	theme "github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Manifest holds the fields of plugin.yaml not modeled by the host's SDK pin.
type Manifest struct {
	theme.Declarations
	Accent *config.PluginTheme `yaml:"accent,omitempty"`
}

// DecodeManifest validates a captured YAML manifest's theme and role fields
// against the already-decoded plugin identity and capabilities.
func DecodeManifest(data []byte, meta config.PluginMeta) (Manifest, error) {
	if len(data) > maxManifestSize {
		return Manifest{}, fmt.Errorf("manifest exceeds %d bytes", maxManifestSize)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var node, extra yaml.Node
	if err := decoder.Decode(&node); err != nil {
		return Manifest{}, err
	}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected second YAML document")
		}
		return Manifest{}, err
	}
	var fields Manifest
	if err := node.Decode(&fields.Declarations); err != nil {
		return Manifest{}, err
	}
	if err := fields.Validate(meta.ID, meta.Capabilities); err != nil {
		return Manifest{}, err
	}
	if fields.Themes != nil {
		for i, capability := range meta.Capabilities {
			if slices.Contains(meta.Capabilities[:i], capability) {
				return Manifest{}, fmt.Errorf("duplicate capability %q", capability)
			}
			if _, ok := types.ParseCapability(capability); !ok && capability != theme.Capability {
				return Manifest{}, fmt.Errorf("unknown capability %q", capability)
			}
		}
	}
	var branding struct {
		Accent *config.PluginTheme `yaml:"accent"`
	}
	if err := node.Decode(&branding); err != nil {
		return Manifest{}, err
	}
	fields.Accent = branding.Accent
	return fields, nil
}

// EncodeManifest writes build metadata without dropping validated fields
// introduced after the SDK pin. The caller supplies any trusted provenance.
func EncodeManifest(meta config.PluginMeta, fields Manifest) ([]byte, error) {
	if fields.Themes == nil && len(fields.Roles) == 0 && fields.Accent == nil {
		return yaml.Marshal(meta)
	}
	var node yaml.Node
	if err := node.Encode(meta); err != nil {
		return nil, err
	}
	for _, field := range []struct {
		name  string
		value any
	}{
		{"themes", fields.Themes},
		{"roles", fields.Roles},
		{"accent", fields.Accent},
	} {
		var value yaml.Node
		if err := value.Encode(field.value); err != nil {
			return nil, err
		}
		if value.ShortTag() == "!!null" || value.Kind == yaml.SequenceNode && len(value.Content) == 0 {
			continue
		}
		replaced := false
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == field.name {
				node.Content[i+1] = &value
				replaced = true
				break
			}
		}
		if !replaced {
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: field.name}, &value)
		}
	}
	return yaml.Marshal(&node)
}
