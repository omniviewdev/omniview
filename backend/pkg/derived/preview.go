package derived

import (
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Preview bounds: the rules a draft holds, the items it reports, and the
// entities it classifies per hold of the store's lock.
const (
	previewDrafts = 64
	previewItems  = 200
	previewChunk  = 256
)

// PreviewDraft is what a person is changing, as one: a rule and the same rule
// for each part, or the style of a type. A rule stands in for the stored rule
// of its id, and a type style for the person's stored one of its target. Packs
// are the pack rules the draft stands over, each as the draft has it, changed
// or not: what they match is matched too, unless they are off.
type PreviewDraft struct {
	Rules []visuals.Rule `json:"rules,omitempty"`
	Types []TypeRule     `json:"types,omitempty"`
	Packs []PackChange   `json:"packs,omitempty"`
	// Drops are the stored rules of the person's that the draft leaves out.
	Drops []string `json:"drops,omitempty"`
}

// PreviewResult is what a draft matches in the live store: how many things,
// and the first of them by key.
type PreviewResult struct {
	Matches int           `json:"matches"`
	Items   []PreviewItem `json:"items"`
	Issues  []Issue       `json:"issues"`
	// Read is false where nothing was read that the draft targets.
	Read bool `json:"read"`
}

// PreviewItem is one matched resource, connection or folder. A resource that
// only a part rule matches is told once, with the visuals of its first part
// that does.
type PreviewItem struct {
	// Key is the visual key: that of a resource holds its address.
	Key  string `json:"key"`
	Name string `json:"name"`
	// Kind is the label of the resource's type.
	Kind string `json:"kind,omitempty"`
	// Plugin and Connection name a session that holds the resource.
	Plugin     string `json:"plugin,omitempty"`
	Connection string `json:"connection,omitempty"`
	// Now is what it shows and Next what it would show; nil draws the default.
	Now  *VisualStyle `json:"now"`
	Next *VisualStyle `json:"next"`
}

// Preview evaluates a draft against everything the store holds. It changes
// nothing. The entities of the targets' types are collected under the read lock
// and classified in chunks, so one keystroke's preview never holds the store
// for a whole type.
func (e *Engine) Preview(draft PreviewDraft) PreviewResult {
	out := PreviewResult{Matches: 0, Items: []PreviewItem{}, Issues: draftIssues(draft), Read: false}
	if len(out.Issues) != 0 {
		return out
	}
	p := previewer{e: e, out: &out, own: nil, parts: nil, named: nil, types: nil, entries: nil, covering: nil, replaced: nil, covers: nil, packs: nil}
	e.mu.RLock()
	p.compile(draft)
	out.Read = p.targetsRead(draft)
	matched := p.candidates()
	e.mu.RUnlock()
	// An entity's key never changes, so the candidates sort without the lock.
	slices.SortFunc(matched, func(a, b *entity) int { return strings.Compare(a.key, b.key) })
	for start := 0; start < len(matched); start += previewChunk {
		e.mu.Lock()
		for _, n := range matched[start:min(start+previewChunk, len(matched))] {
			if !n.deleted {
				p.entity(n)
			}
		}
		e.mu.Unlock()
	}
	if len(p.named) != 0 || slices.ContainsFunc(p.covers, func(rule *crule) bool {
		return rule.source.Target.Connection != nil || rule.source.Target.Folder != nil
	}) {
		e.mu.Lock()
		p.namedEntities()
		e.mu.Unlock()
	}
	return out
}

func draftIssues(draft PreviewDraft) []Issue {
	issues := []Issue{}
	if len(draft.Rules)+len(draft.Types)+len(draft.Packs) > previewDrafts {
		return append(issues, Issue{Rule: -1, ID: "", Message: "The draft has too many rules."})
	}
	for i := range draft.Rules {
		if err := visuals.ValidateRule(draft.Rules[i], visuals.RuleContext{User: true, Assets: nil}); err != nil {
			issues = append(issues, Issue{Rule: i, ID: boundedText(draft.Rules[i].ID, visuals.MaxRuleIDBytes), Message: sentence(err)})
		}
	}
	for i := range draft.Types {
		if err := draft.Types[i].validate(); err != nil {
			issues = append(issues, Issue{Rule: len(draft.Rules) + i, ID: "", Message: sentence(err)})
		}
	}
	return issues
}

// previewer is one draft, compiled: its rules for a resource itself, for parts
// and for connections and folders, and its type styles with the entries of the
// store that they would stand among.
type previewer struct {
	e       *Engine
	out     *PreviewResult
	own     []*crule
	parts   []*crule
	named   []*crule
	types   []typeEntry
	entries []typeEntry
	// covering are the same entries, as a merge of defaults takes them.
	covering []*typeEntry
	// replaced are the rules the draft stands in for, covers what it makes of the
	// pack's, and packs those of a pack that is on.
	replaced map[string]bool
	covers   []*crule
	packs    []*crule
}

func (p *previewer) compile(draft PreviewDraft) {
	for i := range draft.Rules {
		rule := &draft.Rules[i]
		compiled := buildRule(compiledRule{rule: rule, pack: "", asset: p.e.userAsset(rule.Style.Asset)}, tierUser)
		switch {
		case rule.Target.Connection != nil || rule.Target.Folder != nil:
			p.named = append(p.named, compiled)
		case rule.Part != "":
			p.parts = append(p.parts, compiled)
		default:
			p.own = append(p.own, compiled)
		}
	}
	p.replaced = make(map[string]bool, len(draft.Packs)+len(draft.Drops))
	for _, id := range draft.Drops {
		p.replaced[id] = true
	}
	p.standOver(draft.Packs)
	if len(draft.Types) == 0 {
		return
	}
	p.types = p.e.userEntries(draft.Types)
	p.entries = slices.Clone(p.types)
	for i := range p.e.entries {
		entry := &p.e.entries[i]
		if !entry.user || !slices.ContainsFunc(p.types, func(own typeEntry) bool { return own.provider == entry.provider && own.pattern == entry.pattern }) {
			p.entries = append(p.entries, *entry)
		}
	}
	for i := range p.entries {
		p.covering = append(p.covering, &p.entries[i])
	}
}

// standOver takes the pack rules that the draft names as it has them. Those that
// are not off match beside its rules; those of a pack that is on also draw.
func (p *previewer) standOver(changes []PackChange) {
	in := make(map[string]packChange, len(changes))
	for _, change := range changes {
		p.replaced[change.Rule], in[change.Rule] = true, packChange{off: change.Off, own: change.Own}
	}
	if len(in) == 0 {
		return
	}
	for _, packs := range p.e.packs {
		for _, held := range packs {
			if held.pack != nil {
				p.standOverPack(held, in)
			}
		}
	}
}

func (p *previewer) standOverPack(held *loadedPack, in map[string]packChange) {
	draws := !slices.Contains(p.e.disabled, held.pack.ID)
	for _, rule := range held.rules() {
		change, named := in[rule.ID]
		if !named || change.off {
			continue
		}
		rule = change.apply(rule)
		compiled := buildRule(compiledRule{rule: rule, pack: held.pack.ID, asset: held.assets[rule.Style.Asset]}, tierPack)
		p.covers = append(p.covers, compiled)
		if draws {
			p.packs = append(p.packs, compiled)
		}
	}
}

// targetsRead reports whether the store read anything that the draft targets.
func (p *previewer) targetsRead(draft PreviewDraft) bool {
	read := p.e.readTypes()
	for i := range draft.Rules {
		if reachesRead(draft.Rules[i].Target, read) {
			return true
		}
	}
	for i := range draft.Types {
		target := draft.Types[i].Target
		if reachesRead(visuals.Target{Provider: target.Provider, Type: target.Type, Connection: nil, Folder: nil}, read) {
			return true
		}
	}
	return slices.ContainsFunc(p.covers, func(rule *crule) bool { return reachesRead(rule.source.Target, read) })
}

// candidates are the entities of every type the draft targets.
func (p *previewer) candidates() []*entity {
	var matched []*entity
	for key, members := range p.e.byType {
		targets := func(rule *crule) bool {
			return rule.source.Target.Provider == key.provider && matchesPattern(rule.source.Target.Type, key.typ)
		}
		if !slices.ContainsFunc(p.own, targets) && !slices.ContainsFunc(p.parts, targets) && !slices.ContainsFunc(p.covers, targets) && p.typeEntry(key) == nil {
			continue
		}
		for n := range members {
			if !n.described {
				matched = append(matched, n)
			}
		}
	}
	return matched
}

// typeEntry is the draft's type style that reaches a type: no entry names it
// more closely.
func (p *previewer) typeEntry(key typeKey) *typeEntry {
	for i := range p.types {
		if p.types[i].reaches(p.entries, key.provider, key.typ) {
			return &p.types[i]
		}
	}
	return nil
}

// entity previews the draft on n, or on the first part of n that it matches
// (write lock held).
func (p *previewer) entity(n *entity) {
	e := p.e
	key := n.typeOf()
	own := matching(p.own, key, n)
	defaults := e.defaultFor(n.provider, n.typ)
	typed := p.typeEntry(key) != nil
	if typed {
		defaults = mergeDefaults(nil, p.covering, n.provider, n.typ)
	}
	if len(own) != 0 || typed || len(matching(p.covers, key, n)) != 0 {
		user := n.user
		if len(own) != 0 || len(p.replaced) != 0 {
			user = p.classify(e.rulesFor(key).user, n, n, own)
		}
		pack := p.classifyPack(e.rulesFor(key).pack, key, n, n, n.pack)
		parent := n.parentInherited()
		value := resolveEntity(user, pack, e.art[e.logoOf(n, user, pack, parent)], e.releaseOf(n), parent, defaults)
		p.resource(n, e.shown(n), styleOf(value))
		return
	}
	for _, part := range n.parts {
		of := typeKey{provider: n.provider, typ: n.typ, part: part.facts.Category}
		drafts := matching(p.parts, of, part.facts)
		if len(drafts) == 0 && len(matching(p.covers, of, part.facts)) == 0 {
			continue
		}
		user := p.classify(e.rulesFor(of).user, part.facts, n, drafts)
		pack := p.classifyPack(e.rulesFor(of).pack, of, part.facts, n, part.pack)
		p.resource(n, part.style, styleOf(resolveDirect(user, pack)))
		return
	}
}

// shown is the style n shows: its own, else its type's.
func (e *Engine) shown(n *entity) *VisualStyle {
	if info := e.known[n.typeOf()]; n.style == nil && info != nil {
		return info.style
	}
	return n.style
}

func (p *previewer) resource(n *entity, now, next *VisualStyle) {
	p.out.Matches++
	if len(p.out.Items) >= previewItems {
		return
	}
	item := PreviewItem{Key: n.visualKey, Name: n.name, Kind: n.typ, Plugin: "", Connection: "", Now: now, Next: next}
	if info := p.e.known[n.typeOf()]; info != nil && info.label != "" {
		item.Kind = info.label
	}
	for _, holder := range n.holders {
		if holder.plugin != "" {
			item.Plugin, item.Connection = holder.plugin, holder.connection
			break
		}
	}
	p.out.Items = append(p.out.Items, item)
}

// namedEntities previews the draft on connections and folders (write lock held).
func (p *previewer) namedEntities() {
	e := p.e
	named := make([]*namedEntity, 0, len(e.named))
	for _, n := range e.named {
		named = append(named, n)
	}
	slices.SortFunc(named, func(a, b *namedEntity) int { return strings.Compare(a.key, b.key) })
	for _, n := range named {
		drafts := matchingNamed(p.named, n)
		if len(drafts) == 0 && len(matchingNamed(p.covers, n)) == 0 {
			continue
		}
		buckets, packs, connection, kind := e.user.conns, e.pack.conns, n.id, "Connection"
		if n.kind == visuals.TargetFolder {
			buckets, packs, connection, kind = e.user.folders, e.pack.folders, "", "Folder"
		}
		p.out.Matches++
		if len(p.out.Items) < previewItems {
			user, pack := p.classify(single(buckets[n.plugin]), n, nil, drafts), n.pack
			if len(p.replaced) != 0 {
				pack = p.classify(single(packs[n.plugin]), n, nil, matchingNamed(p.packs, n))
			}
			p.out.Items = append(p.out.Items, PreviewItem{Key: n.key, Name: n.name, Kind: kind, Plugin: n.plugin, Connection: connection,
				Now: n.style, Next: styleOf(e.wear(resolveDirect(user, pack), n.look))})
		}
	}
}

func matchingNamed(rules []*crule, n *namedEntity) []*crule {
	var out []*crule
	for _, rule := range rules {
		if namedTarget(rule.source.Target, n) && rule.test(n) {
			out = append(out, rule)
		}
	}
	return out
}

// matching are the rules that cover a type and match source.
func matching(rules []*crule, key typeKey, source facts) []*crule {
	var out []*crule
	for _, rule := range rules {
		target := rule.source.Target
		if rule.source.Part == key.part && target.Provider == key.provider && matchesPattern(target.Type, key.typ) && rule.test(source) {
			out = append(out, rule)
		}
	}
	return out
}

// classify is the user tier with drafts in place of the stored rules of their ids.
func (p *previewer) classify(buckets []*bucket, source facts, origin *entity, drafts []*crule) *classified {
	p.e.pass++
	var matched []*crule
	c := newClassifier(origin, &matched)
	for _, b := range buckets {
		b.match(source, p.e.pass, &c)
	}
	keep := newClassifier(origin, nil)
	for _, rule := range matched {
		if !p.replaced[rule.id] && !slices.ContainsFunc(drafts, func(draft *crule) bool { return draft.id == rule.id }) {
			keep.consider(rule)
		}
	}
	for _, rule := range drafts {
		keep.consider(rule)
	}
	return keep.result(nil)
}

// classifyPack is the pack tier with the rules the draft stands over as it has them.
func (p *previewer) classifyPack(buckets []*bucket, key typeKey, source facts, origin *entity, held *classified) *classified {
	if len(p.replaced) == 0 {
		return held
	}
	return p.classify(buckets, source, origin, matching(p.packs, key, source))
}

func styleOf(value resolved) *VisualStyle {
	var src string
	var mode visuals.Mode
	if value.asset != nil {
		src, mode = value.asset.url, value.asset.mode
	}
	return &VisualStyle{ID: 0, Icon: value.glyph, Src: src, Mode: mode, Tone: value.tone, Identity: value.identity, Letters: value.letters, Auto: value.auto, Graph: nil}
}
