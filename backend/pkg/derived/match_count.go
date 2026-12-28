package derived

import (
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
	// found and visit are one match's, kept for the next.
	found []*crule
	visit classifier
}

// countedRules is one list of rules, with what each group of it matched.
type countedRules struct {
	set    *ruleset
	groups map[string]*groupCount
	of     map[string]*groupCount // by rule id
	types  []typeEntry
	typed  []int
}

type groupCount struct {
	matches int
	last    int // the last item counted, so that a resource and its parts count once
}

func newMatchCount(user []visuals.Rule) *matchCount {
	rules := make([]*visuals.Rule, len(user))
	for i := range user {
		rules[i] = &user[i]
	}
	return &matchCount{user: countRules(rules), packs: map[string]*countedRules{}, pass: 0, item: 0, found: nil, visit: newClassifier(nil, nil)}
}

func (c *matchCount) addPack(held *loadedPack) {
	counted := countRules(held.rules())
	counted.types = held.typeEntries()
	counted.typed = make([]int, len(counted.types))
	c.packs[held.pack.ID] = counted
}

func countRules(rules []*visuals.Rule) *countedRules {
	out := &countedRules{set: newRuleset(), groups: map[string]*groupCount{}, of: make(map[string]*groupCount, len(rules)), types: nil, typed: nil}
	inputs := make([]compiledRule, len(rules))
	for i, group := range groupsOf(rules) {
		// A rule that is off is counted like the others.
		rule := *rules[i]
		rule.Enabled = nil
		inputs[i] = compiledRule{rule: &rule, pack: "", asset: nil}
		if out.groups[group] == nil {
			out.groups[group] = &groupCount{matches: 0, last: 0}
		}
		out.of[rule.ID] = out.groups[group]
	}
	out.set, _ = compileRules(inputs, tierPack, nil)
	return out
}

// groupsOf names, for each rule, the group it is of: a rule for a part joins
// the one whose id its own starts with ("a/b" and "a/b/container") when both
// say the same, but for the names of the facts, which differ between a resource
// and its parts.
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
	return a.Target == b.Target && a.Style == b.Style && a.Order == b.Order && a.IsEnabled() == b.IsEnabled() &&
		slices.EqualFunc(a.When, b.When, func(x, y visuals.Selector) bool {
			return x.Key == y.Key && x.Op == y.Op && slices.Equal(x.Values, y.Values) &&
				(x.Value == y.Value || x.Value != nil && y.Value != nil && *x.Value == *y.Value)
		})
}

// run counts over everything the store holds.
func (c *matchCount) run(e *Engine) {
	named, byType := e.countable()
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
		byType[key] = list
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
		if group := counted.of[rule.id]; group.last != c.item {
			group.last = c.item
			group.matches++
		}
	}
}

// fill writes the counts into the catalog.
func (c *matchCount) fill(out *CatalogResult) {
	for id, group := range c.user.groups {
		out.UserMatches[id] = group.matches
	}
	for i := range out.Packs {
		pack := &out.Packs[i]
		counted := c.packs[pack.ID]
		if counted == nil {
			continue
		}
		for j := range pack.Rules {
			pack.Rules[j].Matches = counted.groups[pack.Rules[j].Group].matches
		}
		for j := range pack.Types {
			pack.Types[j].Matches = counted.typed[j]
		}
	}
}
