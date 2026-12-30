package derived

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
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
	if n := e.entities[key]; n != nil && n.described {
		return n.style
	}
	if named := e.named[key]; named != nil {
		return named.style
	}
	if info := e.typeKeys[key]; info != nil {
		return info.style
	}
	return e.savedStyle(key)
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
		var none EntityFacts
		return none, false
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
		// An identity the store does not hold: classified, never stored.
		n := new(entity)
		n.provider, n.typ, n.scope, n.name = address.Provider, address.Type, address.Scope, address.ID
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
	rules := e.rulesFor(n.typeOf())
	facts.Identity = fromPicks(e.classifyDirect(rules.user, n, n), e.classifyDirect(rules.pack, n, n)).identity
	if facts.Identity == "" {
		facts.Identity = e.identityOf(n)
	}
	parts := n.facts.Parts()
	for i := range parts {
		part := &parts[i]
		partRules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ, part: part.Category})
		facts.Parts[i].Identity = fromPicks(e.classifyDirect(partRules.user, part, n), e.classifyDirect(partRules.pack, part, n)).identity
	}
}

// identityOf is an entity's resolved identity, its type's default when no
// tier above the default sets one.
func (e *Engine) identityOf(n *entity) string {
	if n.style != nil && n.style.Identity != "" {
		return n.style.Identity
	}
	if info := e.known[n.typeOf()]; info != nil && info.style != nil {
		return info.style.Identity
	}
	return ""
}

// factsOf is every host-derived and plugin-derived fact of n itself.
func factsOf(n *entity, labels map[string]string, hasLabels bool) EntityFacts {
	out := EntityFacts{Facts: map[string]Value{nameFact: stringValue(n.name), typeFact: stringValue(n.typ)}, Identity: "", Parts: nil}
	if hasLabels {
		out.Facts[labelsFact] = dictValue(labels)
	}
	for _, entry := range n.scope {
		out.Facts[entry.Dimension] = stringValue(entry.Value)
	}
	if n.facts != nil {
		for _, f := range n.facts.facts {
			out.Facts[f.name] = f.value
		}
	}
	forgetHostSaid(out.Facts)
	return out
}

func summaryOf(part *PartFacts) PartSummary {
	out := PartSummary{Category: part.Category, Name: part.Name, Facts: nil, Identity: ""}
	if len(part.facts) != 0 {
		out.Facts = make(map[string]Value, len(part.facts))
		for _, f := range part.facts {
			out.Facts[f.name] = f.value
		}
		forgetHostSaid(out.Facts)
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

// TypeStyles is every non-default type, connection and folder binding, those
// of connections that no plugin lists now by what the host has on file.
func (e *Engine) TypeStyles() map[string]*VisualStyle {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]*VisualStyle, len(e.known)+len(e.named)+len(e.saved))
	for key, saved := range e.saved {
		if saved.style != nil {
			out[key] = saved.style
		}
	}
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
				out = append(out, Binding{Key: key, Style: nil})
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

// CatalogResult is what the rule editor needs: targetable types with their
// facts, connections, folders, the packs and every skipped rule.
type CatalogResult struct {
	Targets     []CatalogTarget `json:"targets"`
	Connections []CatalogNamed  `json:"connections"`
	Folders     []CatalogNamed  `json:"folders"`
	Packs       []CatalogPack   `json:"packs"`
	// UserMatches counts what the person's rules match, by their groups' ids
	// (CatalogRule.Group); null as CatalogRule.Matches.
	UserMatches map[string]*int `json:"userMatches"`
	UserIssues  []Issue         `json:"userIssues"`
	// OverrideIssues are the problems of the person's overrides, numbered as
	// ParseOverrides numbers them.
	OverrideIssues []Issue `json:"overrideIssues"`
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
	Types   []CatalogType `json:"types"`
	Issues  []Issue       `json:"issues"`
}

// CatalogRule is one pack rule as the pack holds it, with its resolved style
// (id 0: not interned).
type CatalogRule struct {
	ID string `json:"id"`
	// Group is the id that a rule and the same rule for each part share: the
	// rule's own id when it is alone.
	Group     string             `json:"group"`
	Label     string             `json:"label,omitempty"`
	Target    visuals.Target     `json:"target"`
	When      []visuals.Selector `json:"when,omitempty"`
	Part      string             `json:"part,omitempty"`
	Style     *VisualStyle       `json:"style"`
	Propagate *bool              `json:"propagate,omitempty"`
	Order     int64              `json:"order,omitempty"`
	// Asset is the stored id of the image the style draws, for a rule of the
	// person's to name.
	Asset string `json:"asset,omitempty"`
	// Matches counts the resources, connections and folders the group matches
	// among what is read, null where nothing was read that the rule targets.
	Matches *int `json:"matches"`
	// Hits, on the first rule of a group of more, counts by the rules that
	// matched, for a count of some of them.
	Hits []RuleHits `json:"hits,omitempty"`
}

// RuleHits is how many things met one set of a group's rules: a bit for each, in
// the order of the pack; the 31st stands for every further one.
type RuleHits struct {
	Rules   uint32 `json:"rules"`
	Matches int    `json:"matches"`
}

// CatalogType is one pack type style.
type CatalogType struct {
	Target TypeTarget `json:"target"`
	// Label is what the type is called, when the store knows it.
	Label string       `json:"label,omitempty"`
	Style *VisualStyle `json:"style"`
	Asset string       `json:"asset,omitempty"`
	// Matches counts the resources of the types that no pack style names more
	// closely, null as CatalogRule.Matches.
	Matches *int `json:"matches"`
}

// Catalog describes the store for the rule editor, and counts what each rule
// matches. The count reads copies: the store's lock is held to take them, a
// bounded number at a time, and never while a rule is tested.
func (e *Engine) Catalog() CatalogResult {
	out, count, user := e.describeCatalog()
	count.run(e)
	count.fill(&out, user)
	return out
}

func (e *Engine) describeCatalog() (CatalogResult, *matchCount, []visuals.Rule) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	count := newMatchCount(e.userRules.rules)
	out := CatalogResult{Targets: []CatalogTarget{}, Connections: []CatalogNamed{}, Folders: []CatalogNamed{}, Packs: []CatalogPack{},
		UserMatches: map[string]*int{}, UserIssues: append([]Issue{}, e.userIssues...),
		OverrideIssues: append([]Issue{}, e.userRules.overrides.issues...)}
	for _, info := range e.sortedKnown() {
		if info.met {
			out.Targets = append(out.Targets, catalogTarget(info))
		}
	}
	for _, named := range e.named {
		item := CatalogNamed{Plugin: named.plugin, ID: named.id, Name: named.name}
		if named.kind == visuals.TargetFolder {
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
			out.Packs = append(out.Packs, e.catalogPack(plugin, held))
			if held.pack != nil {
				count.addPack(held)
			}
		}
	}
	slices.SortFunc(out.Packs, func(a, b CatalogPack) int { return strings.Compare(a.ID, b.ID) })
	return out, count, e.userRules.rules
}

// catalogTarget is one known type with the facts its rules can read: the
// host-derived ones, its scope dimensions and the facts the type declares.
func catalogTarget(info *typeInfo) CatalogTarget {
	label := info.label
	if label == "" {
		label = info.typ
	}
	target := CatalogTarget{Provider: info.provider, Type: info.typ, Label: label, Parts: info.parts, Facts: []resourcev2.FactField{
		{Name: nameFact, Kind: resourcev2.FactKindString, Description: "Display name, or id."},
		{Name: typeFact, Kind: resourcev2.FactKindString, Description: "Resource type."},
		{Name: labelsFact, Kind: resourcev2.FactKindStringMap, Description: "Labels."},
	}}
	for _, dimension := range info.dims {
		target.Facts = append(target.Facts, resourcev2.FactField{Name: dimension, Kind: resourcev2.FactKindString, Description: ""})
	}
	target.Facts = append(target.Facts, info.facts...)
	//nolint:exhaustruct // The host records no history of either.
	target.Facts = append(slices.DeleteFunc(target.Facts, func(field resourcev2.FactField) bool { return hostSaid(field.Name) }),
		resourcev2.FactField{Name: worstFact, Kind: resourcev2.FactKindString, Description: "Severity of the worst open finding."},
		resourcev2.FactField{Name: countFact, Kind: resourcev2.FactKindNumber, Description: "Open findings."})
	return target
}

// catalogPack is one loaded pack and its rules, or a pack that failed to load
// with the reason.
func (e *Engine) catalogPack(plugin string, held *loadedPack) CatalogPack {
	if held.pack == nil {
		return CatalogPack{ID: plugin + ":" + held.file, Plugin: plugin, Enabled: false, Rules: []CatalogRule{}, Types: []CatalogType{},
			Issues: []Issue{{Rule: -1, ID: "", Message: held.failure}}}
	}
	pack := held.pack
	item := CatalogPack{ID: pack.ID, Plugin: plugin, Enabled: !slices.Contains(e.disabled, pack.ID), Rules: []CatalogRule{}, Types: []CatalogType{},
		Issues: append([]Issue{}, held.issues...)}
	rules := held.rules()
	groups := groupsOf(rules)
	for i, rule := range rules {
		style, asset := held.styled(rule.Style)
		item.Rules = append(item.Rules, CatalogRule{ID: rule.ID, Group: groups[i], Label: rule.Label, Target: rule.Target, When: rule.When, Part: rule.Part,
			Style: style, Propagate: rule.Propagate, Order: rule.Order, Asset: asset, Matches: nil, Hits: nil})
	}
	for i := range pack.Types {
		target := TypeTarget{Provider: pack.Types[i].Target.Provider, Type: pack.Types[i].Target.Type}
		style, asset := held.styled(pack.Types[i].Style)
		entry := CatalogType{Target: target, Label: "", Style: style, Asset: asset, Matches: nil}
		if info := e.known[typeKey{provider: target.Provider, typ: target.Type, part: ""}]; info != nil {
			entry.Label = info.label
		}
		item.Types = append(item.Types, entry)
	}
	return item
}

// rules are the pack's connection rules and then its resource rules.
func (held *loadedPack) rules() []*visuals.Rule {
	rules := make([]*visuals.Rule, 0, len(held.pack.Connections)+len(held.pack.Rules))
	for _, list := range [][]visuals.Rule{held.pack.Connections, held.pack.Rules} {
		for i := range list {
			rules = append(rules, &list[i])
		}
	}
	return rules
}

// styled is a style of the pack as it is drawn, and the stored id of its image.
func (held *loadedPack) styled(style visuals.Style) (*VisualStyle, string) {
	var value resolved
	value.glyph, value.asset, value.tone, value.identity = style.Icon, held.assets[style.Asset], style.Tone, style.Identity
	if value.asset == nil {
		return styleOf(value), ""
	}
	return styleOf(value), value.asset.id
}
