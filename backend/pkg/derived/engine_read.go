package derived

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// VisualsOf is the entity's bindings as a view record carries them, read when
// the record is emitted; nil when it has none.
func (e *Engine) VisualsOf(addressKey string) *Visuals {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if n := e.entities[addressKey]; n != nil {
		return n.visuals
	}
	return nil
}

// Visual is the current binding of a visual key; nil for the default.
func (e *Engine) Visual(key string) *VisualStyle {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.bindingLocked(key)
}

func (e *Engine) bindingLocked(key string) *VisualStyle {
	if address, ok := cutResource(key); ok {
		n := e.entities[address]
		if n == nil {
			return nil
		}
		if suffix := key[len(ResourceKeyPrefix)+len(address):]; suffix != "" {
			for _, part := range n.parts {
				if "#"+part.key == suffix {
					return part.style
				}
			}
			return nil
		}
		return n.style
	}
	if named := e.named[key]; named != nil {
		return named.style
	}
	if info := e.typeKeys[key]; info != nil {
		return info.style
	}
	return nil
}

// EntityFacts is what backend consumers (MCP, other plugins) read of an entity:
// every fact, host-derived and plugin-derived, and the resolved identities.
type EntityFacts struct {
	Facts    map[string]Value `json:"facts"`
	Identity string           `json:"identity,omitempty"`
	Parts    []PartSummary    `json:"parts,omitempty"`
}

// PartSummary is one part's facts and identity.
type PartSummary struct {
	Category string           `json:"category"`
	Name     string           `json:"name"`
	Facts    map[string]Value `json:"facts,omitempty"`
	Identity string           `json:"identity,omitempty"`
}

// Facts reads one entity by canonical address key.
func (e *Engine) Facts(addressKey string) (EntityFacts, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	n := e.entities[addressKey]
	if n == nil {
		return EntityFacts{}, false
	}
	return e.heldFacts(n), true
}

// heldFacts is what the store holds of n, with its resolved identities.
func (e *Engine) heldFacts(n *entity) EntityFacts {
	out := factsOf(n, n.labels, n.hasLabels)
	out.Identity = e.identityOf(n)
	for _, part := range n.parts {
		summary := summaryOf(part.facts)
		if part.style != nil {
			summary.Identity = part.style.Identity
		}
		out.Parts = append(out.Parts, summary)
	}
	return out
}

// DescribeInput is one record a backend consumer returns: its canonical
// address key and the record, whose Derived the caller validated against the
// record's type (nil when it did not).
type DescribeInput struct {
	AddressKey string
	Record     *resourcev2.Record
}

// Describe reads what the store derived of each record. A record the store
// holds reads as Facts does, with inherited and release identities. A record
// it does not hold is resolved on its own: its address facts, the plugin facts
// it carries and the identity its type's own rules and default give it;
// inheritance and release layers need the entities it links to and are
// absent. Records are read before any lock (links never: the description does
// not use them); held entities are read under the read lock, and only the
// identities of the others are classified under the write lock.
func (e *Engine) Describe(inputs []DescribeInput) []*EntityFacts {
	out := make([]*EntityFacts, len(inputs))
	unheld := make([]*entity, len(inputs))
	for i, input := range inputs {
		if input.Record == nil {
			continue
		}
		address := input.Record.Reference.Address
		n := &entity{provider: address.Provider, typ: address.Type, scope: address.Scope, name: address.ID}
		if derived := input.Record.Derived; derived != nil {
			n.facts = retainFactsAndParts(derived)
		}
		facts := factsOf(n, nil, false)
		parts := n.facts.Parts()
		for j := range parts {
			facts.Parts = append(facts.Parts, summaryOf(&parts[j]))
		}
		unheld[i], out[i] = n, &facts
	}
	classify := false
	e.mu.RLock()
	for i, input := range inputs {
		if n := e.entities[input.AddressKey]; n != nil && input.AddressKey != "" {
			facts := e.heldFacts(n)
			out[i], unheld[i] = &facts, nil
		}
		classify = classify || unheld[i] != nil
	}
	e.mu.RUnlock()
	if !classify {
		return out
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, n := range unheld {
		if n != nil {
			e.identify(n, out[i])
		}
	}
	return out
}

// identify resolves an unheld entity's identity from its own rules and its
// type's default, and each part's from the part's rules (write lock held: the
// classification stamps rules).
func (e *Engine) identify(n *entity, facts *EntityFacts) {
	rules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ})
	facts.Identity = fromPicks(e.classifyDirect(rules.user, n, n), e.classifyDirect(rules.pack, n, n)).identity
	if facts.Identity == "" {
		facts.Identity = e.identityOf(n)
	}
	parts := n.facts.Parts()
	for i := range parts {
		part := &parts[i]
		rules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ, part: part.Category})
		facts.Parts[i].Identity = fromPicks(e.classifyDirect(rules.user, part, n), e.classifyDirect(rules.pack, part, n)).identity
	}
}

// identityOf is an entity's resolved identity, its type's default when no
// tier above the default sets one.
func (e *Engine) identityOf(n *entity) string {
	if n.style != nil && n.style.Identity != "" {
		return n.style.Identity
	}
	if info := e.known[typeKey{provider: n.provider, typ: n.typ}]; info != nil && info.style != nil {
		return info.style.Identity
	}
	return ""
}

// factsOf is every host-derived and plugin-derived fact of n itself.
func factsOf(n *entity, labels map[string]string, hasLabels bool) EntityFacts {
	out := EntityFacts{Facts: map[string]Value{"name": stringValue(n.name), "type": stringValue(n.typ)}}
	if hasLabels {
		out.Facts["labels"] = Value{kind: valueStringMap, dict: labels}
	}
	for _, entry := range n.scope {
		out.Facts[entry.Dimension] = stringValue(entry.Value)
	}
	if n.facts != nil {
		for _, f := range n.facts.facts {
			out.Facts[f.name] = f.value
		}
	}
	return out
}

func summaryOf(part *PartFacts) PartSummary {
	out := PartSummary{Category: part.Category, Name: part.Name}
	if len(part.facts) != 0 {
		out.Facts = make(map[string]Value, len(part.facts))
		for _, f := range part.facts {
			out.Facts[f.name] = f.value
		}
	}
	return out
}

// Binding is one key's current style, encoded as the tuple [key, style].
type Binding struct {
	Key   string
	Style *VisualStyle
}

// MarshalJSON encodes [key, style].
func (b Binding) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]any{b.Key, b.Style})
}

// TypeStyles is every non-default type, connection and folder binding.
func (e *Engine) TypeStyles() map[string]*VisualStyle {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]*VisualStyle, len(e.known)+len(e.named))
	for _, info := range e.known {
		if info.style != nil {
			out[info.visualKey] = info.style
		}
	}
	for key, named := range e.named {
		if named.style != nil {
			out[key] = named.style
		}
	}
	return out
}

// Pin keeps the entities of resource keys, and their last values, while a
// window watches them, even when no session holds them. Each pin is undone by
// one Unpin.
func (e *Engine) Pin(keys []string) {
	e.mu.Lock()
	e.pin(keys)
	e.mu.Unlock()
}

// Unpin releases keys Pin held.
func (e *Engine) Unpin(keys []string) {
	e.mu.Lock()
	e.unpin(keys)
	e.unlockAndWake()
}

// Bindings answers the current binding of each key, nil for the default. A
// resource key also answers each part its entity has, so a window that held a
// stale value for the key or a part can clear it.
func (e *Engine) Bindings(keys []string) []Binding {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Binding, 0, len(keys))
	for _, key := range keys {
		address, resource := cutResource(key)
		if resource && len(key) == len(ResourceKeyPrefix)+len(address) {
			n := e.entities[address]
			if n == nil {
				out = append(out, Binding{Key: key})
				continue
			}
			out = append(out, Binding{Key: key, Style: n.style})
			for _, part := range n.parts {
				out = append(out, Binding{Key: key + "#" + part.key, Style: part.style})
			}
			continue
		}
		out = append(out, Binding{Key: key, Style: e.bindingLocked(key)})
	}
	return out
}

// Preview bounds: the items it reports, and the entities it classifies per
// hold of the store's lock.
const (
	previewItems = 8
	previewChunk = 256
)

// PreviewResult is what a draft rule would do to the live store.
type PreviewResult struct {
	Matches int             `json:"matches"`
	Winners []PreviewWinner `json:"winners"`
	Samples []PreviewSample `json:"samples"`
	Issues  []Issue         `json:"issues"`
}

// PreviewSample is one matched entity, part, connection or folder.
type PreviewSample struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// PreviewWinner is a matched item the draft would restyle, with the style it
// would show. Preview styles are not interned: their id is 0.
type PreviewWinner struct {
	Key   string       `json:"key"`
	Label string       `json:"label"`
	Style *VisualStyle `json:"style"`
}

// Preview evaluates a user rule draft, replacing a stored rule with its id,
// against everything the store holds. It changes nothing. The entities of the
// target's types are collected under the read lock and classified in chunks,
// so one keystroke's preview never holds the store for a whole type.
func (e *Engine) Preview(draft Rule) PreviewResult {
	out := PreviewResult{Winners: []PreviewWinner{}, Samples: []PreviewSample{}, Issues: []Issue{}}
	if err := ValidateRule(draft); err != nil {
		out.Issues = append(out.Issues, Issue{Rule: -1, ID: boundedText(draft.ID, maxRuleIDBytes), Message: sentence(err)})
		return out
	}
	var asset *assetRef
	if draft.Style.Asset != "" && e.opts.Assets != nil {
		if stored, ok := e.opts.Assets.Lookup(draft.Style.Asset); ok {
			asset = &assetRef{id: stored.ID, url: stored.URL, mode: ModeImage}
		}
	}
	rule := buildRule(compiledRule{rule: &draft, asset: asset}, tierUser)
	p := previewer{e: e, rule: rule, out: &out}
	if draft.Target.Connection != nil || draft.Target.Folder != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		p.named(draft.Target)
		return out
	}
	e.mu.RLock()
	var matched []*entity
	for key, members := range e.byType {
		if key.provider != draft.Target.Provider || !matchesPattern(draft.Target.Type, key.typ) {
			continue
		}
		for n := range members {
			matched = append(matched, n)
		}
	}
	e.mu.RUnlock()
	// An entity's key never changes, so the candidates sort without the lock.
	slices.SortFunc(matched, func(a, b *entity) int { return strings.Compare(a.key, b.key) })
	for start := 0; start < len(matched); start += previewChunk {
		e.mu.Lock()
		for _, n := range matched[start:min(start+previewChunk, len(matched))] {
			if !n.deleted {
				p.entity(n, draft.Part)
			}
		}
		e.mu.Unlock()
	}
	return out
}

// named previews a connection or folder rule (write lock held).
func (p *previewer) named(target Target) {
	e := p.e
	named := make([]*namedEntity, 0)
	for _, n := range e.named {
		if namedTarget(target, n) {
			named = append(named, n)
		}
	}
	slices.SortFunc(named, func(a, b *namedEntity) int { return strings.Compare(a.key, b.key) })
	for _, n := range named {
		if !p.rule.test(n) {
			continue
		}
		buckets := e.user.conns
		if n.kind == targetFolder {
			buckets = e.user.folders
		}
		user := p.classify(single(buckets[n.plugin]), n, nil)
		p.matched(n.key, n.name, resolveDirect(user, n.pack))
	}
}

// entity previews a resource rule on n, or on n's parts of the rule's
// category (write lock held).
func (p *previewer) entity(n *entity, category string) {
	e := p.e
	if category == "" {
		if !p.rule.test(n) {
			return
		}
		rules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ})
		user := p.classify(rules.user, n, n)
		value := resolveEntity(user, n.pack, e.releaseOf(n), n.parentInherited(), e.defaultFor(n.provider, n.typ))
		p.matched(n.visualKey, entityLabel(n), value)
		return
	}
	for _, part := range n.parts {
		if part.facts.Category != category || !p.rule.test(part.facts) {
			continue
		}
		rules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ, part: part.facts.Category})
		user := p.classify(rules.user, part.facts, n)
		p.matched(n.visualKey+"#"+part.key, entityLabel(n)+" · "+part.key, resolveDirect(user, part.pack))
	}
}

type previewer struct {
	e    *Engine
	rule *crule
	out  *PreviewResult
	won  bool
}

// classify is the user tier with the draft in place of a stored rule of its id.
func (p *previewer) classify(buckets []*bucket, source facts, origin *entity) *classified {
	p.e.pass++
	matched := make([]*crule, 0, 8)
	c := classifier{origin: origin, matched: &matched}
	for _, b := range buckets {
		b.match(source, p.e.pass, &c)
	}
	keep := classifier{origin: origin}
	for _, rule := range matched {
		if rule.id != p.rule.id {
			keep.consider(rule)
		}
	}
	keep.consider(p.rule)
	p.won = keep.direct.icon.rule == p.rule || keep.direct.tone.rule == p.rule || keep.direct.identity.rule == p.rule
	return keep.result(nil)
}

func (p *previewer) matched(key, label string, value resolved) {
	p.out.Matches++
	if len(p.out.Samples) < previewItems {
		p.out.Samples = append(p.out.Samples, PreviewSample{Key: key, Label: label})
	}
	wins := value.icon.rule == p.rule || value.toneFrom.rule == p.rule || value.identityFrom.rule == p.rule
	if value.icon.rule == nil && value.toneFrom.rule == nil && value.identityFrom.rule == nil {
		wins = p.won // a direct style (part, connection) does not record its rules
	}
	if wins && len(p.out.Winners) < previewItems {
		p.out.Winners = append(p.out.Winners, PreviewWinner{Key: key, Label: label, Style: styleOf(value)})
	}
}

func styleOf(value resolved) *VisualStyle {
	style := &VisualStyle{Icon: value.glyph, Tone: value.tone, Identity: value.identity}
	if value.asset != nil {
		style.Src, style.Mode = value.asset.url, value.asset.mode
	}
	return style
}

// entityLabel is the entity's scope values and name: "default/nginx".
func entityLabel(n *entity) string {
	if len(n.scope) == 0 {
		return n.name
	}
	var b strings.Builder
	for _, entry := range n.scope {
		b.WriteString(entry.Value)
		b.WriteByte('/')
	}
	b.WriteString(n.name)
	return b.String()
}

// CatalogResult is what the rule editor needs: targetable types with their
// facts, connections, folders, the packs and every skipped rule.
type CatalogResult struct {
	Targets     []CatalogTarget `json:"targets"`
	Connections []CatalogNamed  `json:"connections"`
	Folders     []CatalogNamed  `json:"folders"`
	Packs       []CatalogPack   `json:"packs"`
	UserIssues  []Issue         `json:"userIssues"`
}

// CatalogTarget is one known resource type.
type CatalogTarget struct {
	Provider string                 `json:"provider"`
	Type     string                 `json:"type"`
	Label    string                 `json:"label"`
	Facts    []resourcev2.FactField `json:"facts"`
	Parts    []string               `json:"parts,omitempty"`
}

// CatalogNamed is one connection or folder.
type CatalogNamed struct {
	Plugin string `json:"plugin"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}

// CatalogPack is one declared pack.
type CatalogPack struct {
	ID      string        `json:"id"`
	Plugin  string        `json:"plugin"`
	Enabled bool          `json:"enabled"`
	Rules   []CatalogRule `json:"rules"`
	Issues  []Issue       `json:"issues"`
}

// CatalogRule is one pack rule with its resolved style (id 0: not interned).
type CatalogRule struct {
	ID     string       `json:"id"`
	Label  string       `json:"label,omitempty"`
	Target Target       `json:"target"`
	When   []Selector   `json:"when,omitempty"`
	Part   string       `json:"part,omitempty"`
	Style  *VisualStyle `json:"style"`
}

// Catalog describes the store for the rule editor.
func (e *Engine) Catalog() CatalogResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := CatalogResult{Targets: []CatalogTarget{}, Connections: []CatalogNamed{}, Folders: []CatalogNamed{}, Packs: []CatalogPack{},
		UserIssues: append([]Issue{}, e.userIssues...)}
	for _, info := range e.sortedKnown() {
		label := info.label
		if label == "" {
			label = info.typ
		}
		target := CatalogTarget{Provider: info.provider, Type: info.typ, Label: label, Parts: info.parts, Facts: []resourcev2.FactField{
			{Name: "name", Kind: resourcev2.FactKindString, Description: "Display name, or id."},
			{Name: "type", Kind: resourcev2.FactKindString, Description: "Resource type."},
			{Name: "labels", Kind: resourcev2.FactKindStringMap, Description: "Labels."},
		}}
		for _, dimension := range info.dims {
			target.Facts = append(target.Facts, resourcev2.FactField{Name: dimension, Kind: resourcev2.FactKindString})
		}
		target.Facts = append(target.Facts, info.facts...)
		out.Targets = append(out.Targets, target)
	}
	for _, named := range e.named {
		item := CatalogNamed{Plugin: named.plugin, ID: named.id, Name: named.name}
		if named.kind == targetFolder {
			out.Folders = append(out.Folders, item)
		} else {
			out.Connections = append(out.Connections, item)
		}
	}
	byName := func(a, b CatalogNamed) int {
		return cmp.Or(strings.Compare(a.Plugin, b.Plugin), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	}
	slices.SortFunc(out.Connections, byName)
	slices.SortFunc(out.Folders, byName)
	for plugin, packs := range e.packs {
		for _, held := range packs {
			if held.pack == nil {
				out.Packs = append(out.Packs, CatalogPack{ID: plugin + ":" + held.file, Plugin: plugin, Rules: []CatalogRule{},
					Issues: []Issue{{Rule: -1, Message: held.failure}}})
				continue
			}
			pack := held.pack
			item := CatalogPack{ID: pack.ID, Plugin: plugin, Enabled: !slices.Contains(e.disabled, pack.ID), Rules: []CatalogRule{},
				Issues: append([]Issue{}, held.issues...)}
			for _, list := range [][]Rule{pack.Connections, pack.Rules} {
				for i := range list {
					rule := &list[i]
					value := resolved{glyph: rule.Style.Icon, asset: held.assets[rule.Style.Asset], tone: rule.Style.Tone, identity: rule.Style.Identity}
					item.Rules = append(item.Rules, CatalogRule{ID: rule.ID, Label: rule.Label, Target: rule.Target, When: rule.When, Part: rule.Part,
						Style: styleOf(value)})
				}
			}
			out.Packs = append(out.Packs, item)
		}
	}
	slices.SortFunc(out.Packs, func(a, b CatalogPack) int { return strings.Compare(a.ID, b.ID) })
	return out
}
