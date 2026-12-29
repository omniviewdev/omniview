package derived

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// ConnectionLook is what a person chose for how one connection is drawn: letters, a glyph or an image (one of them at most), and a color.
// What is empty was not chosen. Mask says the image is drawn as a mask, in the color of a glyph.
type ConnectionLook struct {
	Letters string       `json:"letters,omitempty"`
	Icon    string       `json:"icon,omitempty"`
	Asset   string       `json:"asset,omitempty"`
	Mask    bool         `json:"mask,omitempty"`
	Tone    visuals.Tone `json:"tone,omitempty"`
}

// IsZero says that nothing was chosen.
func (l ConnectionLook) IsZero() bool { return !l.hasFace() && l.Tone == "" }

func (l ConnectionLook) hasFace() bool { return l.Letters != "" || l.Icon != "" || l.Asset != "" }

// NamedLook is how a connection is drawn. What a person chose stands over every rule, and Letters and Hue, which the host gave it or
// a plugin offered, under every rule.
type NamedLook struct {
	Chosen  ConnectionLook
	Letters string
	Hue     visuals.Tone
}

// wear lays a connection's look over and under what the rules say of it. Letters are always said, for an image that does not load.
func (e *Engine) wear(value resolved, look NamedLook) resolved {
	chosen := look.Chosen
	value.auto = chosen.IsZero() && value.glyph == "" && value.asset == nil && value.tone == "" && value.identity == ""
	value.letters = look.Letters
	switch {
	case chosen.Asset != "":
		if asset := e.lookAsset(chosen); asset != nil {
			value.glyph, value.asset = "", asset
		}
	case chosen.Icon != "":
		value.glyph, value.asset = chosen.Icon, nil
	case chosen.Letters != "":
		value.glyph, value.asset, value.letters = "", nil, chosen.Letters
	}
	if chosen.Tone != "" {
		value.tone = chosen.Tone
	} else if value.tone == "" {
		value.tone = look.Hue
	}
	value.above = value.above || value.letters != "" || value.glyph != "" || value.asset != nil || value.tone != ""
	return value
}

func (e *Engine) lookAsset(look ConnectionLook) *assetRef {
	if e.opts.Assets == nil {
		return nil
	}
	stored, ok := e.opts.Assets.Lookup(look.Asset)
	if !ok {
		return nil
	}
	mode := visuals.ModeImage
	if look.Mask {
		mode = visuals.ModeMask
	}
	return &assetRef{id: stored.ID, url: stored.URL, mode: mode}
}

// ConnectionDefault answers what a person chose for a connection, the address of its image, and how the connection is drawn without that
// under name, whose default letters are letters.
func (e *Engine) ConnectionDefault(plugin, id, name, letters string) (ConnectionLook, string, *VisualStyle, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	named := e.named[ConnectionKeyPrefix+plugin+"/"+id]
	if named == nil {
		var none ConnectionLook
		return none, "", nil, false
	}
	asked := *named
	asked.name = name
	user := e.classify(single(e.user.conns[plugin]), &asked, nil, nil)
	pack := e.classify(single(e.pack.conns[plugin]), &asked, nil, nil)
	var src string
	if asset := e.lookAsset(named.look.Chosen); named.look.Chosen.Asset != "" && asset != nil {
		src = asset.url
	}
	bare := NamedLook{Letters: letters, Hue: named.look.Hue} //nolint:exhaustruct // Nothing is chosen.
	return named.look.Chosen, src, styleOf(e.wear(resolveDirect(user, pack), bare)), true
}

// HostStyle is how a connection is drawn by what the host and the person say of it, and the id of its image. It is nil where a plugin's pack
// changes that. It is for a place where the drawing says which connection a person decides about: there it is as in every window or not at
// all, as the pack may give a connection the look of another.
func (e *Engine) HostStyle(plugin, id string) (*VisualStyle, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	named := e.named[ConnectionKeyPrefix+plugin+"/"+id]
	if named == nil {
		return nil, ""
	}
	user := e.classify(single(e.user.conns[plugin]), named, nil, nil)
	value := e.wear(resolveDirect(user, e.classify(nil, named, nil, nil)), named.look)
	drawn := e.wear(resolveDirect(user, e.classify(single(e.pack.conns[plugin]), named, nil, nil)), named.look)
	style, shown := styleOf(value), styleOf(drawn)
	style.Auto, shown.Auto = false, false // Who chose it is not drawn.
	if *style != *shown {
		return nil, ""
	}
	asset := ""
	if value.asset != nil {
		asset = value.asset.id
	}
	return style, asset
}

// HoldAssets has the image store keep ids for root, in place of those it kept for it before.
func (e *Engine) HoldAssets(root string, ids []string) {
	if e.opts.Assets != nil {
		e.opts.Assets.Retain(root, ids)
	}
}

// HasAsset says that the image store has the image.
func (e *Engine) HasAsset(id string) bool {
	if e.opts.Assets == nil {
		return false
	}
	_, ok := e.opts.Assets.Lookup(id)
	return ok
}

// SetSavedLooks replaces what the host has on file of one plugin's connections. A connection that the plugin does not list, or not yet, is
// drawn by it, under the person's rules as a listed one is, and under a plugin's packs only while they are loaded, which is while the plugin
// runs. The file has no labels, and may have no name (""): where a rule asks for what it lacks, no color is said, as a wrong one would name
// another connection.
func (e *Engine) SetSavedLooks(plugin string, looks []NamedInput) {
	e.mu.Lock()
	defer e.mu.Unlock()
	present := make(map[string]bool, len(looks))
	for _, input := range looks {
		key := ConnectionKeyPrefix + plugin + "/" + input.ID
		present[key] = true
		saved := e.saved[key]
		if saved == nil {
			saved = &namedEntity{
				key: key, kind: visuals.TargetConnection, plugin: plugin, id: input.ID, name: "", labels: nil, look: input.Look, saved: true, user: nil, pack: nil, style: nil,
			}
			e.saved[key] = saved
		} else if saved.name == input.Name && saved.look == input.Look {
			continue
		}
		saved.name, saved.look = input.Name, input.Look
		e.resolveNamed(saved, true)
	}
	for key, saved := range e.saved {
		if saved.plugin != plugin || present[key] {
			continue
		}
		delete(e.saved, key)
		if saved.style != nil {
			e.styles.release(saved.style)
			e.tellNamed(saved, nil)
		}
	}
}

// tellNamed tells every window how a connection or folder is drawn. A saved look is not told of a connection that is listed (write lock
// held).
func (e *Engine) tellNamed(named *namedEntity, style *VisualStyle) {
	if e.sink != nil && (!named.saved || e.named[named.key] == nil) {
		e.sink.Changed(sharedChange(named.key, style))
	}
}

// savedStyle is the style of a saved look, nil for none.
func (e *Engine) savedStyle(key string) *VisualStyle {
	if saved := e.saved[key]; saved != nil {
		return saved.style
	}
	return nil
}

// unsure says that a rule on a saved look asks for what the file lacks, and would match by all else that it asks.
func (e *Engine) unsure(saved *namedEntity) bool {
	for _, b := range []*bucket{e.user.conns[saved.plugin], e.pack.conns[saved.plugin]} {
		if b != nil && slices.ContainsFunc(b.rules, saved.mayMatch) {
			return true
		}
	}
	return false
}

func (n *namedEntity) mayMatch(rule *crule) bool {
	lacks := false
	for i := range rule.preds {
		asked := &rule.preds[i]
		if asked.ref.field == labelsFact || (asked.ref.field == nameFact && n.name == "") {
			lacks = true
		} else if !asked.test(n) {
			return false
		}
	}
	return lacks
}
