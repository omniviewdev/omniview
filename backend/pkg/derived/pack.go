package derived

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// PackSchema is the schema a pack file declares.
const PackSchema = "omniview.visuals/v1"

// Byte units of the pack bounds and their messages.
const (
	kib = 1 << 10
	mib = 1 << 20
)

// Pack bounds.
const (
	// MaxPluginPacks bounds the packs one plugin declares.
	MaxPluginPacks       = 32
	maxPackBytes         = 4 * mib
	maxPackRules         = 8192
	maxPackTypes         = 4096
	maxPackConnections   = 256
	maxPackAssets        = 1024
	maxPackAssetBytes    = 256 * kib
	maxPackAssetTotal    = 16 * mib
	maxPackAssetIDBytes  = 64
	maxPackFilePathBytes = 256
)

// PackAsset is an image a pack declares, read from the bundle.
type PackAsset struct {
	ID   string
	File string
	Mode visuals.Mode
	Data []byte
}

// TypeStyle is a pack's default style for the resource types its target matches.
type TypeStyle struct {
	Target visuals.Target
	Style  visuals.Style
}

// Pack is a parsed, validated visual pack. Rule ids are full ("<packId>/<id>");
// style assets name the pack's own assets.
type Pack struct {
	ID            string
	Plugin        string
	Assets        []PackAsset
	Types         []TypeStyle
	Connections   []visuals.Rule
	Rules         []visuals.Rule
	Graph         *GraphHints
	GraphWarnings []string
}

type packDocument struct {
	Schema      string            `json:"schema"`
	ID          string            `json:"id"`
	Assets      []packAssetJSON   `json:"assets"`
	Types       []packTypeJSON    `json:"types"`
	Connections []packConnJSON    `json:"connections"`
	Rules       []json.RawMessage `json:"rules"`
	Graph       graphSection      `json:"graph"`
	// Provenance is the author's record (sources, digests, licenses); the host ignores it.
	Provenance json.RawMessage `json:"provenance"`
}

type packAssetJSON struct {
	ID   string       `json:"id"`
	File string       `json:"file"`
	Mode visuals.Mode `json:"mode"`
}

type packTypeJSON struct {
	Target struct {
		Provider string `json:"provider"`
		Type     string `json:"type"`
	} `json:"target"`
	Style visuals.Style `json:"style"`
}

type packConnJSON struct {
	ID     string `json:"id"`
	Target struct {
		Plugin string `json:"plugin"`
	} `json:"target"`
	When  []visuals.Selector `json:"when"`
	Style visuals.Style      `json:"style"`
	Order int64              `json:"order"`
}

// ParsePack reads and validates the pack at file (a path in fsys, the plugin
// bundle root) for pluginID. Asset files are relative to the pack file's
// directory and must stay inside fsys. Any invalid member fails the pack.
func ParsePack(pluginID string, fsys fs.FS, file string) (Pack, error) {
	if !fs.ValidPath(file) || path.Ext(file) != ".json" {
		return Pack{}, fmt.Errorf("pack path %q is not a .json file inside the bundle", file)
	}
	return parsePack(pluginID, file, func(name string, limit int) ([]byte, error) {
		return readBounded(fsys, name, limit)
	}, false)
}

func parsePack(pluginID, file string, read func(string, int) ([]byte, error), strictPaths bool) (Pack, error) {
	data, err := read(file, maxPackBytes)
	if err != nil {
		return Pack{}, fmt.Errorf("pack %s: %w", file, err)
	}
	var doc packDocument
	if err = strictDecode(data, &doc); err != nil {
		var problem *GraphHintError
		if errors.As(err, &problem) {
			return Pack{}, fmt.Errorf("pack %s: %w", file, problem)
		}
		return Pack{}, fmt.Errorf("pack %s is not well formed: %s", file, jsonProblem(err))
	}
	pack, err := doc.parse(pluginID, path.Dir(file), read, strictPaths)
	if err != nil {
		return Pack{}, fmt.Errorf("pack %s: %w", file, err)
	}
	return pack, nil
}

// parse validates a pack document of pluginID and reads its assets, which are
// relative to dir.
func (doc *packDocument) parse(pluginID, dir string, read func(string, int) ([]byte, error), strictPaths bool) (Pack, error) {
	if doc.Schema != PackSchema {
		return Pack{}, fmt.Errorf("schema is not %q", PackSchema)
	}
	if !visuals.ValidPackID(doc.ID) || !strings.HasPrefix(doc.ID, pluginID+"/") {
		return Pack{}, fmt.Errorf("id %q is not %q followed by a name", doc.ID, pluginID+"/")
	}
	if err := doc.checkCounts(); err != nil {
		return Pack{}, err
	}
	warnings, err := doc.Graph.hints.validate(pluginID)
	if err != nil {
		return Pack{}, err
	}
	assets, modes, err := doc.readAssets(dir, read, strictPaths)
	if err != nil {
		return Pack{}, err
	}
	context := visuals.RuleContext{User: false, Assets: modes}
	types, err := doc.typeStyles(context)
	if err != nil {
		return Pack{}, err
	}
	seen := make(map[string]bool, len(doc.Connections)+len(doc.Rules))
	connections, err := doc.connectionRules(context, seen)
	if err != nil {
		return Pack{}, err
	}
	rules, err := doc.resourceRules(context, seen)
	if err != nil {
		return Pack{}, err
	}
	return Pack{
		ID: doc.ID, Plugin: pluginID, Assets: assets, Types: types, Connections: connections, Rules: rules,
		Graph: doc.Graph.hints, GraphWarnings: warnings,
	}, nil
}

func (doc *packDocument) checkCounts() error {
	switch {
	case len(doc.Assets) > maxPackAssets:
		return fmt.Errorf("declares more than %d assets", maxPackAssets)
	case len(doc.Types) > maxPackTypes:
		return fmt.Errorf("declares more than %d type styles", maxPackTypes)
	case len(doc.Connections) > maxPackConnections:
		return fmt.Errorf("declares more than %d connection rules", maxPackConnections)
	case len(doc.Rules) > maxPackRules:
		return fmt.Errorf("declares more than %d rules", maxPackRules)
	}
	return nil
}

// readAssets reads the declared assets from dir, with their modes by id.
func (doc *packDocument) readAssets(dir string, read func(string, int) ([]byte, error), strictPaths bool) ([]PackAsset, map[string]visuals.Mode, error) {
	var assets []PackAsset
	modes := make(map[string]visuals.Mode, len(doc.Assets))
	total := 0
	for i, asset := range doc.Assets {
		name, err := assetFile(i, asset, modes, dir)
		if err != nil {
			return nil, nil, err
		}
		if strictPaths && (!validDataPath(asset.File) || DataPackMemberLimit(name) != maxPackAssetBytes) {
			return nil, nil, fmt.Errorf("asset %q has a noncanonical path %q", asset.ID, asset.File)
		}
		data, err := read(name, maxPackAssetBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("asset %q: %w", asset.ID, err)
		}
		if total += len(data); total > maxPackAssetTotal {
			return nil, nil, fmt.Errorf("assets exceed %d MiB", maxPackAssetTotal/mib)
		}
		modes[asset.ID] = asset.Mode
		assets = append(assets, PackAsset{ID: asset.ID, File: name, Mode: asset.Mode, Data: data})
	}
	return assets, modes, nil
}

// assetFile checks the declaration of asset i, whose id must not be in modes
// yet, and names its file in the bundle.
func assetFile(i int, asset packAssetJSON, modes map[string]visuals.Mode, dir string) (string, error) {
	if asset.ID == "" || len(asset.ID) > maxPackAssetIDBytes || !idText(asset.ID) {
		return "", fmt.Errorf("asset %d has an invalid id", i+1)
	}
	if _, dup := modes[asset.ID]; dup {
		return "", fmt.Errorf("asset id %q is declared twice", asset.ID)
	}
	if asset.Mode != visuals.ModeMask && asset.Mode != visuals.ModeImage {
		return "", fmt.Errorf("asset %q mode is not mask or image", asset.ID)
	}
	name := path.Join(dir, asset.File)
	ext := path.Ext(name)
	if asset.File == "" || len(asset.File) > maxPackFilePathBytes || !fs.ValidPath(name) || (ext != ".svg" && ext != ".png") {
		return "", fmt.Errorf("asset %q file is not a .svg or .png inside the bundle", asset.ID)
	}
	return name, nil
}

func (doc *packDocument) typeStyles(context visuals.RuleContext) ([]TypeStyle, error) {
	var types []TypeStyle
	for i, entry := range doc.Types {
		target := visuals.Target{Provider: entry.Target.Provider, Type: entry.Target.Type, Connection: nil, Folder: nil}
		if !resourceTarget(target) {
			return nil, fmt.Errorf("type style %d: the target is {provider, type}", i+1)
		}
		if err := validateStyle(entry.Style, context.Assets); err != nil {
			return nil, fmt.Errorf("type style %d: %w", i+1, err)
		}
		types = append(types, TypeStyle{Target: target, Style: entry.Style})
	}
	return types, nil
}

// connectionRules are the pack's connection rules; seen collects rule ids.
func (doc *packDocument) connectionRules(context visuals.RuleContext, seen map[string]bool) ([]visuals.Rule, error) {
	var rules []visuals.Rule
	for i, entry := range doc.Connections {
		id := entry.ID
		if id == "" {
			id = fmt.Sprintf("connections.%d", i+1)
		}
		rule := visuals.Rule{ID: fullRuleID(doc.ID, id), Label: "", Enabled: nil,
			Target: visuals.Target{Provider: "", Type: "", Connection: &visuals.PluginTarget{Plugin: entry.Target.Plugin}, Folder: nil},
			When:   entry.When, Part: "", Style: entry.Style, Propagate: nil, Order: entry.Order}
		if err := visuals.ValidateRule(rule, context); err != nil {
			return nil, fmt.Errorf("connection rule %d: %w", i+1, err)
		}
		if seen[rule.ID] {
			return nil, fmt.Errorf("rule id %q is declared twice", rule.ID)
		}
		seen[rule.ID] = true
		rules = append(rules, rule)
	}
	return rules, nil
}

// resourceRules are the pack's resource rules; seen collects rule ids.
func (doc *packDocument) resourceRules(context visuals.RuleContext, seen map[string]bool) ([]visuals.Rule, error) {
	var rules []visuals.Rule
	for i, raw := range doc.Rules {
		rule, err := visuals.DecodeRule(raw)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
		if rule.Target.Connection != nil || rule.Target.Folder != nil {
			return nil, fmt.Errorf("rule %d: pack rules target {provider, type}; connections have their own section", i+1)
		}
		local := rule.ID
		rule.ID = fullRuleID(doc.ID, local)
		if local == "" || len(local) > visuals.MaxRuleIDBytes {
			return nil, fmt.Errorf("rule %d: the id is not 1 to 128 characters", i+1)
		}
		if err = visuals.ValidateRule(rule, context); err != nil {
			return nil, fmt.Errorf("rule %d (%s): %w", i+1, local, err)
		}
		if seen[rule.ID] {
			return nil, fmt.Errorf("rule id %q is declared twice", rule.ID)
		}
		seen[rule.ID] = true
		rules = append(rules, rule)
	}
	return rules, nil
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
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit/kib)
	}
	file, err := fsys.Open(name)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read", name)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read", name)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit/kib)
	}
	return data, nil
}
