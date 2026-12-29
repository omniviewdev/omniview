package derived

import (
	"cmp"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// countChunk is how many entities the count copies per hold of the store's lock.
const countChunk = 512

// matchCount counts what every rule of the person's and of the packs matches,
// for one read of the catalog. It compiles the rules for itself, a pack at a
// time, so the rules of a pack that is off are counted too, and testing them
// shares nothing with the store.
type matchCount struct {
	user  *countedRules
	packs map[string]*countedRules
	pass  uint64
	item  int
	// read are the types of which something was read.
	read []typeKey
	// found and visit are one match's, kept for the next.
	found []*crule
	visit classifier
}

// countedRules is one list of rules, with what each group of it matched.
type countedRules struct {
	set    *ruleset
	groups map[string]*groupCount
	of     map[string]groupMember // by rule id
	types  []typeEntry
	typed  []int
}

type groupCount struct {
	matches int
	last    int // the last item counted, so that a resource and its parts count once
	size    int
	// met are the rules that the last item met, and hits what each set of rules
	// met, so that some of the group's rules can be counted without the others.
	met  uint32
	hits map[uint32]int
}

// groupMember is the place of a rule in its group.
type groupMember struct {
	group *groupCount
	bit   uint32
}

// lastMember is the place that every further rule of a group shares.
const lastMember = 30

func (g *groupCount) match(item int, bit uint32) {
	if g.last != item {
		g.settle()
		g.last = item
		g.matches++
	}
	g.met |= bit
}

func (g *groupCount) settle() {
	if g.met != 0 && g.size > 1 {
		if g.hits == nil {
			g.hits = map[uint32]int{}
		}
		g.hits[g.met]++
	}
	g.met = 0
}

func newMatchCount(user []visuals.Rule) *matchCount {
	return &matchCount{user: countRules(pointers(user)), packs: map[string]*countedRules{}, pass: 0, item: 0, read: nil, found: nil, visit: newClassifier(nil, nil)}
}

func pointers(rules []visuals.Rule) []*visuals.Rule {
	out := make([]*visuals.Rule, len(rules))
	for i := range rules {
		out[i] = &rules[i]
	}
	return out
}

func (c *matchCount) addPack(held *loadedPack) {
	counted := countRules(held.rules())
	counted.types = held.typeEntries()
	counted.typed = make([]int, len(counted.types))
	c.packs[held.pack.ID] = counted
}

func countRules(rules []*visuals.Rule) *countedRules {
	out := &countedRules{set: newRuleset(), groups: map[string]*groupCount{}, of: make(map[string]groupMember, len(rules)), types: nil, typed: nil}
	inputs := make([]compiledRule, len(rules))
	for i, group := range groupsOf(rules) {
		// A rule that is off is counted like the others.
		rule := *rules[i]
		rule.Enabled = nil
		inputs[i] = compiledRule{rule: &rule, pack: "", asset: nil}
		counted := out.groups[group]
		if counted == nil {
			counted = &groupCount{matches: 0, last: 0, size: 0, met: 0, hits: nil}
			out.groups[group] = counted
		}
		out.of[rule.ID] = groupMember{group: counted, bit: 1 << min(counted.size, lastMember)}
		counted.size++
	}
	out.set, _ = compileRules(inputs, tierPack, nil)
	return out
}

// groupsOf names, for each rule, the group it is of: a rule for a part joins
// the one whose id its own starts with ("a/b" and "a/b/container") when both
// say the same, but for the names of the facts, which differ between a resource
// and its parts, and their order, by which no two of them compete.
func groupsOf(rules []*visuals.Rule) []string {
	first := make(map[string]*visuals.Rule, len(rules))
	groups := make([]string, len(rules))
	for i, rule := range rules {
		if rule.Part == "" {
			first[rule.ID] = rule
		}
		groups[i] = rule.ID
	}
	for i, rule := range rules {
		base, partly := strings.CutSuffix(rule.ID, "/"+rule.Part)
		if rule.Part == "" || !partly {
			continue
		}
		lead := first[base]
		if lead == nil {
			first[base] = rule
			lead = rule
		}
		if sameButFacts(lead, rule) {
			groups[i] = base
		}
	}
	return groups
}

func sameButFacts(a, b *visuals.Rule) bool {
	return a.Target == b.Target && a.Style == b.Style && a.IsEnabled() == b.IsEnabled() && (a.Label == b.Label || !strings.HasPrefix(a.ID, "user/")) &&
		slices.EqualFunc(a.When, b.When, func(x, y visuals.Selector) bool {
			return x.Key == y.Key && x.Op == y.Op && slices.Equal(x.Values, y.Values) &&
				(x.Value == y.Value || x.Value != nil && y.Value != nil && *x.Value == *y.Value)
		})
}

// run counts over everything the store holds.
func (c *matchCount) run(e *Engine) {
	named, byType := e.countable()
	c.read = make([]typeKey, 0, len(byType))
	for key := range byType {
		c.read = append(c.read, key)
	}
	for i := range named {
		c.named(&named[i])
	}
	copies := make([]entity, countChunk)
	for key, list := range byType {
		c.countType(key, len(list))
		of := c.typeBuckets(key)
		for start := 0; start < len(list); start += countChunk {
			chunk := list[start:min(start+countChunk, len(list))]
			e.copyFacts(copies, chunk)
			for i := range chunk {
				if !copies[i].deleted {
					c.entity(of, &copies[i])
				}
			}
		}
	}
}

// countable is a copy of the connections and folders, and the resources by type.
func (e *Engine) countable() ([]namedEntity, map[typeKey][]*entity) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	named := make([]namedEntity, 0, len(e.named))
	for _, n := range e.named {
		named = append(named, *n)
	}
	byType := make(map[typeKey][]*entity, len(e.byType))
	for key, members := range e.byType {
		list := make([]*entity, 0, len(members))
		for n := range members {
			if !n.described {
				list = append(list, n)
			}
		}
		if len(list) != 0 {
			byType[key] = list
		}
	}
	for key := range e.reading {
		if byType[key] == nil {
			byType[key] = nil // read, and there is none
		}
	}
	return named, byType
}

// copyFacts copies what a rule reads of each entity of chunk.
func (e *Engine) copyFacts(copies []entity, chunk []*entity) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for i, n := range chunk {
		at := &copies[i]
		at.provider, at.typ, at.scope, at.name, at.labels = n.provider, n.typ, n.scope, n.name, n.labels
		at.hasLabels, at.facts, at.checks, at.deleted = n.hasLabels, n.facts, n.checks, n.deleted
	}
}

func (c *matchCount) named(n *namedEntity) {
	c.item++
	for _, counted := range c.all() {
		buckets := counted.set.conns
		if n.kind == visuals.TargetFolder {
			buckets = counted.set.folders
		}
		c.match(counted, single(buckets[n.plugin]), n)
	}
}

func (c *matchCount) all() []*countedRules {
	out := []*countedRules{c.user}
	for _, counted := range c.packs {
		out = append(out, counted)
	}
	return out
}

// countType adds the resources of a type to the type styles that reach it.
func (c *matchCount) countType(key typeKey, members int) {
	var entries []typeEntry
	for _, counted := range c.packs {
		entries = append(entries, counted.types...)
	}
	for _, counted := range c.packs {
		for i := range counted.types {
			if counted.types[i].reaches(entries, key.provider, key.typ) {
				counted.typed[i] += members
			}
		}
	}
}

// typeBuckets are the buckets of one list of rules that cover a type: of the
// resource itself, and of each category of its parts as they are met.
type typeBuckets struct {
	counted *countedRules
	key     typeKey
	own     []*bucket
	parts   map[string][]*bucket
}

func (c *matchCount) typeBuckets(key typeKey) []*typeBuckets {
	var out []*typeBuckets
	for _, counted := range c.all() {
		out = append(out, &typeBuckets{counted: counted, key: key, own: bucketsFor(counted.set, key), parts: map[string][]*bucket{}})
	}
	return out
}

func (t *typeBuckets) part(category string) []*bucket {
	held, ok := t.parts[category]
	if !ok {
		held = bucketsFor(t.counted.set, typeKey{provider: t.key.provider, typ: t.key.typ, part: category})
		t.parts[category] = held
	}
	return held
}

func (c *matchCount) entity(of []*typeBuckets, n *entity) {
	c.item++
	parts := n.facts.Parts()
	for _, buckets := range of {
		c.match(buckets.counted, buckets.own, n)
		for i := range parts {
			c.match(buckets.counted, buckets.part(parts[i].Category), &parts[i])
		}
	}
}

func (c *matchCount) match(counted *countedRules, buckets []*bucket, source facts) {
	if len(buckets) == 0 {
		return
	}
	c.pass++
	c.found = c.found[:0]
	visit := &c.visit
	*visit = newClassifier(nil, &c.found)
	for _, b := range buckets {
		b.match(source, c.pass, visit)
	}
	for _, rule := range c.found {
		at := counted.of[rule.id]
		at.group.match(c.item, at.bit)
	}
}

// told is a count, or nil where nothing was read that the target names.
func (c *matchCount) told(target visuals.Target, matches int) *int {
	if !reachesRead(target, c.read) {
		return nil
	}
	return &matches
}

// fill writes the counts into the catalog.
func (c *matchCount) fill(out *CatalogResult, user []visuals.Rule) {
	for i, group := range groupsOf(pointers(user)) {
		out.UserMatches[group] = c.told(user[i].Target, c.user.groups[group].matches)
	}
	for i := range out.Packs {
		if counted := c.packs[out.Packs[i].ID]; counted != nil {
			c.fillPack(&out.Packs[i], counted)
		}
	}
}

func (c *matchCount) fillPack(pack *CatalogPack, counted *countedRules) {
	for j := range pack.Rules {
		rule := &pack.Rules[j]
		group := counted.groups[rule.Group]
		rule.Matches = c.told(rule.Target, group.matches)
		if counted.of[rule.ID].bit != 1 {
			continue
		}
		group.settle()
		for met, matches := range group.hits {
			rule.Hits = append(rule.Hits, RuleHits{Rules: met, Matches: matches})
		}
		slices.SortFunc(rule.Hits, func(a, b RuleHits) int { return cmp.Compare(a.Rules, b.Rules) })
	}
	for j := range pack.Types {
		target := visuals.Target{Provider: pack.Types[j].Target.Provider, Type: pack.Types[j].Target.Type, Connection: nil, Folder: nil}
		pack.Types[j].Matches = c.told(target, counted.typed[j])
	}
}
