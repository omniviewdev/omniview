package derived

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// PackSchema is the schema a pack file declares.
const PackSchema = "omniview.visuals/v1"

// Pack bounds.
const (
	// MaxPluginPacks bounds the packs one plugin declares.
	MaxPluginPacks       = 32
	maxPackBytes         = 4 << 20
	maxPackRules         = 8192
	maxPackTypes         = 4096
	maxPackConnections   = 256
	maxPackAssets        = 1024
	maxPackAssetBytes    = 256 << 10
	maxPackAssetTotal    = 16 << 20
	maxPackAssetIDBytes  = 64
	maxPackFilePathBytes = 256
)

// PackAsset is an image a pack declares, read from the bundle.
type PackAsset struct {
	ID   string
	File string
	Mode Mode
	Data []byte
}

// TypeStyle is a pack's default style for the resource types its target matches.
type TypeStyle struct {
	Target Target
	Style  Style
}

// Pack is a parsed, validated visual pack. Rule ids are full ("<packId>/<id>");
// style assets name the pack's own assets.
type Pack struct {
	ID          string
	Plugin      string
	Assets      []PackAsset
	Types       []TypeStyle
	Connections []Rule
	Rules       []Rule
}

type packDocument struct {
	Schema      string            `json:"schema"`
	ID          string            `json:"id"`
	Assets      []packAssetJSON   `json:"assets"`
	Types       []packTypeJSON    `json:"types"`
	Connections []packConnJSON    `json:"connections"`
	Rules       []json.RawMessage `json:"rules"`
	// Provenance is the author's record (sources, digests, licenses); the host ignores it.
	Provenance json.RawMessage `json:"provenance"`
}

type packAssetJSON struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Mode Mode   `json:"mode"`
}

type packTypeJSON struct {
	Target struct {
		Provider string `json:"provider"`
		Type     string `json:"type"`
	} `json:"target"`
	Style Style `json:"style"`
}

type packConnJSON struct {
	ID     string `json:"id"`
	Target struct {
		Plugin string `json:"plugin"`
	} `json:"target"`
	When  []Selector `json:"when"`
	Style Style      `json:"style"`
	Order int64      `json:"order"`
}

// ParsePack reads and validates the pack at file (a path in fsys, the plugin
// bundle root) for pluginID. Asset files are relative to the pack file's
// directory and must stay inside fsys. Any invalid member fails the pack.
func ParsePack(pluginID string, fsys fs.FS, file string) (Pack, error) {
	if !fs.ValidPath(file) || path.Ext(file) != ".json" {
		return Pack{}, fmt.Errorf("pack path %q is not a .json file inside the bundle", file)
	}
	data, err := readBounded(fsys, file, maxPackBytes)
	if err != nil {
		return Pack{}, fmt.Errorf("pack %s: %w", file, err)
	}
	var doc packDocument
	if err := strictDecode(data, &doc); err != nil {
		return Pack{}, fmt.Errorf("pack %s is not well formed: %s", file, jsonProblem(err))
	}
	fail := func(format string, args ...any) (Pack, error) {
		return Pack{}, fmt.Errorf("pack %s: %s", file, fmt.Sprintf(format, args...))
	}
	if doc.Schema != PackSchema {
		return fail("schema is not %q", PackSchema)
	}
	if !validPackID(doc.ID) || !strings.HasPrefix(doc.ID, pluginID+"/") {
		return fail("id %q is not %q followed by a name", doc.ID, pluginID+"/")
	}
	switch {
	case len(doc.Assets) > maxPackAssets:
		return fail("declares more than %d assets", maxPackAssets)
	case len(doc.Types) > maxPackTypes:
		return fail("declares more than %d type styles", maxPackTypes)
	case len(doc.Connections) > maxPackConnections:
		return fail("declares more than %d connection rules", maxPackConnections)
	case len(doc.Rules) > maxPackRules:
		return fail("declares more than %d rules", maxPackRules)
	}
	pack := Pack{ID: doc.ID, Plugin: pluginID}
	modes := make(map[string]Mode, len(doc.Assets))
	total := 0
	dir := path.Dir(file)
	for i, asset := range doc.Assets {
		if asset.ID == "" || len(asset.ID) > maxPackAssetIDBytes || !idText(asset.ID) {
			return fail("asset %d has an invalid id", i+1)
		}
		if _, dup := modes[asset.ID]; dup {
			return fail("asset id %q is declared twice", asset.ID)
		}
		if asset.Mode != ModeMask && asset.Mode != ModeImage {
			return fail("asset %q mode is not mask or image", asset.ID)
		}
		name := path.Join(dir, asset.File)
		ext := path.Ext(name)
		if asset.File == "" || len(asset.File) > maxPackFilePathBytes || !fs.ValidPath(name) || (ext != ".svg" && ext != ".png") {
			return fail("asset %q file is not a .svg or .png inside the bundle", asset.ID)
		}
		bytes, err := readBounded(fsys, name, maxPackAssetBytes)
		if err != nil {
			return fail("asset %q: %v", asset.ID, err)
		}
		if total += len(bytes); total > maxPackAssetTotal {
			return fail("assets exceed %d MiB", maxPackAssetTotal>>20)
		}
		modes[asset.ID] = asset.Mode
		pack.Assets = append(pack.Assets, PackAsset{ID: asset.ID, File: name, Mode: asset.Mode, Data: bytes})
	}
	context := ruleContext{assets: modes}
	for i, entry := range doc.Types {
		target := Target{Provider: entry.Target.Provider, Type: entry.Target.Type}
		if kind, err := validateTarget(target); err != nil || kind != targetResource {
			return fail("type style %d: the target is {provider, type}", i+1)
		}
		if err := validateStyle(entry.Style, context); err != nil {
			return fail("type style %d: %s", i+1, err)
		}
		pack.Types = append(pack.Types, TypeStyle{Target: target, Style: entry.Style})
	}
	seen := make(map[string]bool, len(doc.Connections)+len(doc.Rules))
	for i, entry := range doc.Connections {
		id := entry.ID
		if id == "" {
			id = fmt.Sprintf("connections.%d", i+1)
		}
		rule := Rule{ID: fullRuleID(doc.ID, id), Target: Target{Connection: &PluginTarget{Plugin: entry.Target.Plugin}},
			When: entry.When, Style: entry.Style, Order: entry.Order}
		if err := validateRule(&rule, context); err != nil {
			return fail("connection rule %d: %s", i+1, err)
		}
		if seen[rule.ID] {
			return fail("rule id %q is declared twice", rule.ID)
		}
		seen[rule.ID] = true
		pack.Connections = append(pack.Connections, rule)
	}
	for i, raw := range doc.Rules {
		rule, err := decodeRule(raw)
		if err != nil {
			return fail("rule %d: %s", i+1, err)
		}
		if rule.Target.Connection != nil || rule.Target.Folder != nil {
			return fail("rule %d: pack rules target {provider, type}; connections have their own section", i+1)
		}
		local := rule.ID
		rule.ID = fullRuleID(doc.ID, local)
		if local == "" || len(local) > maxRuleIDBytes {
			return fail("rule %d: the id is not 1 to 128 characters", i+1)
		}
		if err := validateRule(&rule, context); err != nil {
			return fail("rule %d (%s): %s", i+1, local, err)
		}
		if seen[rule.ID] {
			return fail("rule id %q is declared twice", rule.ID)
		}
		seen[rule.ID] = true
		pack.Rules = append(pack.Rules, rule)
	}
	return pack, nil
}

// fullRuleID prefixes a pack-local id with the pack id unless it already is.
func fullRuleID(packID, id string) string {
	if strings.HasPrefix(id, packID+"/") {
		return id
	}
	return packID + "/" + id
}

// AssetIDs lists the pack's asset ids in declaration order.
func (p *Pack) AssetIDs() []string {
	ids := make([]string, 0, len(p.Assets))
	for _, asset := range p.Assets {
		ids = append(ids, asset.ID)
	}
	return ids
}

// readBounded reads a regular file of at most limit bytes.
func readBounded(fsys fs.FS, name string, limit int) ([]byte, error) {
	info, err := fs.Stat(fsys, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s does not exist", name)
		}
		return nil, fmt.Errorf("%s cannot be read", name)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit>>10)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read", name)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit>>10)
	}
	return data, nil
}
