// Package estatepolicy loads the host administrator's startup allowlist for
// background resource inventory. A plugin's catalog only corroborates support.
package estatepolicy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	_ "embed"
)

const (
	FileName       = "resource-inventory.yaml"
	maxPolicyBytes = 64 << 10
	maxPlugins     = 64
	maxTokenBytes  = 1024
)

// ErrDisabled means the administrator left no background acquisition enabled.
var ErrDisabled = errors.New("background resource inventory disabled")

//go:embed kubernetes.yaml
var reviewedPolicy []byte

type document struct {
	Disabled bool              `yaml:"disabled"`
	Plugins  map[string][]rule `yaml:"plugins"`
}

type rule struct {
	Type           string                `yaml:"type"`
	Representation string                `yaml:"representation"`
	PartitionBy    string                `yaml:"partition_by"`
	Scope          resourcev2.QueryScope `yaml:"scope"`
}

// Load reads only the opened instance state root. An absent file uses the
// reviewed policy; a malformed file disables acquisition instead of falling
// back to a potentially broader policy. A supplied plugin list replaces its
// default, including when the list is empty. The result is immutable.
// ErrDisabled reports intentional opt-out, not a configuration failure.
func Load(root fs.FS, disabled bool) (resource.EstateInventoryPolicy, error) {
	if disabled {
		return nil, ErrDisabled
	}
	localData, err := readLocal(root)
	if err != nil {
		return nil, err
	}
	var local map[string][]resource.EstateInventoryRule
	if localData != nil {
		override, compileErr := decode(localData)
		if compileErr != nil {
			return nil, fmt.Errorf("%s: %w", FileName, compileErr)
		}
		if override.Disabled {
			return nil, ErrDisabled
		}
		local, err = compile(override.Plugins)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", FileName, err)
		}
	}
	builtIn, err := decode(reviewedPolicy)
	if err != nil {
		return nil, fmt.Errorf("reviewed inventory policy: %w", err)
	}
	rules, err := compile(builtIn.Plugins)
	if err != nil {
		return nil, fmt.Errorf("reviewed inventory policy: %w", err)
	}
	for plugin, override := range local {
		if len(override) == 0 {
			delete(rules, plugin)
		} else {
			rules[plugin] = override
		}
	}
	if len(rules) == 0 {
		return nil, ErrDisabled
	}
	return func(plugin string) []resource.EstateInventoryRule { return rules[plugin] }, nil
}

func readLocal(root fs.FS) ([]byte, error) {
	info, err := fs.Stat(root, FileName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPolicyBytes {
		return nil, errors.New("inventory policy must be a regular file no larger than 64 KiB")
	}
	file, err := root.Open(FileName)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPolicyBytes+1))
	if len(data) > maxPolicyBytes {
		return nil, errors.New("inventory policy exceeds 64 KiB")
	}
	return data, err
}

func decode(data []byte) (document, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := decoder.Decode(&root); err != nil || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return document{}, errors.New("expected one inventory policy mapping")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return document{}, errors.New("inventory policy must contain only one document")
	}
	// Decoding into bool and map fields silently treats explicit null as absent.
	// An unfinished opt-out must never restore the shipped rules.
	fields := root.Content[0].Content
	for i := 0; i < len(fields); i += 2 {
		if (fields[i].Value != "disabled" && fields[i].Value != "plugins") || fields[i+1].ShortTag() == "!!null" {
			return document{}, errors.New("inventory policy fields must be known and non-null")
		}
	}
	decoder = yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var policy document
	if err := decoder.Decode(&policy); err != nil {
		// YAML errors can quote config values, so don't include the decoder's text.
		return document{}, errors.New("expected inventory policy fields with valid types")
	}
	return policy, nil
}

func compile(plugins map[string][]rule) (map[string][]resource.EstateInventoryRule, error) {
	if len(plugins) > maxPlugins {
		return nil, errors.New("too many plugins in inventory policy")
	}
	out := make(map[string][]resource.EstateInventoryRule, len(plugins))
	for plugin, selected := range plugins {
		if !exactToken(plugin) || selected == nil || len(selected) > resource.MaxEstateInventoryRulesPerPlugin {
			return nil, fmt.Errorf("each exact plugin ID needs a list of at most %d inventory rules", resource.MaxEstateInventoryRulesPerPlugin)
		}
		types := make(map[string]struct{}, len(selected))
		rules := make([]resource.EstateInventoryRule, 0, len(selected))
		for i, raw := range selected {
			if !validRule(raw) {
				return nil, fmt.Errorf("invalid inventory rule %d for plugin %q", i+1, plugin)
			}
			if _, repeated := types[raw.Type]; repeated {
				return nil, fmt.Errorf("inventory rule %d repeats a resource type for plugin %q", i+1, plugin)
			}
			types[raw.Type] = struct{}{}
			rules = append(rules, resource.EstateInventoryRule{PluginID: plugin, ResourceType: raw.Type,
				Representation: raw.Representation, PartitionDimension: raw.PartitionBy, Scope: raw.Scope})
		}
		out[plugin] = rules
	}
	return out, nil
}

func validRule(r rule) bool {
	if !exactToken(r.Type) || !exactToken(r.Representation) || (r.PartitionBy != "" && !exactToken(r.PartitionBy)) ||
		resourcev2.ValidateScope(r.Scope) != nil {
		return false
	}
	for _, constraint := range r.Scope {
		if !exactToken(constraint.Dimension) || (constraint.Dimension == r.PartitionBy && constraint.Match != resourcev2.ScopeOneOf) {
			return false
		}
	}
	return true
}

func exactToken(s string) bool {
	return s != "" && len(s) <= maxTokenBytes && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "*?[]\r\n\t\x00")
}
