package graphhistorytest

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// linkOrigin is the origin of an edge that keys made: the history writes no such edge, and a read makes one when it joins keys, so the origin is
// the word that says so.
const linkOrigin = "link"

// keyInterval is a key that a resource carried, over the period it did, which is zero at its end while the key goes on.
type keyInterval struct {
	holder   graphhistory.Ref
	key      graphhistory.Key
	from, to int64
}

// current reports whether the key was carried at an instant, or is carried now for the instant zero.
func (k *keyInterval) current(at int64) bool {
	if at == 0 {
		return k.to == 0
	}
	return k.from <= at && (k.to == 0 || at < k.to)
}

// keySet is the keys that one resource carried, all that ever were and those that are carried now.
type keySet struct {
	all  []*keyInterval
	live map[graphhistory.Key]*keyInterval
}

// keyValue is what two keys are joined on: the kind and the value, whichever of them refers and whichever holds.
type keyValue struct{ kind, value string }

func valueOf(key graphhistory.Key) keyValue { return keyValue{kind: key.Kind, value: key.Value} }

// syncKeys gives a resource the keys of an upsert, which are the complete set: the keys it carried that the set leaves out end, and the keys the set
// names that it did not carry begin. It says whether any did. A key that is named twice is one.
func (g *graph) syncKeys(res *resource, u *graphhistory.Upsert, stamp int64) bool {
	set := g.keys[res.ref]
	if set == nil && len(u.Keys) == 0 {
		return false
	}
	if set == nil {
		set = &keySet{all: nil, live: make(map[graphhistory.Key]*keyInterval)}
		g.keys[res.ref] = set
	}
	wanted := make(map[graphhistory.Key]struct{}, len(u.Keys))
	for _, key := range u.Keys {
		wanted[key] = struct{}{}
	}
	changed := false
	for key, held := range set.live {
		if _, keep := wanted[key]; !keep && !g.is(mutKeysOnlyGrow) {
			held.to = stamp
			delete(set.live, key)
			changed = true
		}
	}
	for _, key := range u.Keys {
		if _, current := set.live[key]; current && !g.is(mutKeysRepeated) {
			continue
		}
		opening := &keyInterval{holder: res.ref, key: key, from: stamp, to: 0}
		set.all = append(set.all, opening)
		set.live[key] = opening
		g.keyIndex[valueOf(key)] = append(g.keyIndex[valueOf(key)], opening)
		changed = true
	}
	return changed
}

// closeKeys ends the keys that a resource carries.
func (g *graph) closeKeys(res *resource, stamp int64) {
	set := g.keys[res.ref]
	if set == nil {
		return
	}
	for key, held := range set.live {
		held.to = stamp
		delete(set.live, key)
	}
}

// forgetKey takes a key out of the index that the keys are joined by.
func (g *graph) forgetKey(held *keyInterval) {
	index := valueOf(held.key)
	g.keyIndex[index] = slices.DeleteFunc(g.keyIndex[index], func(known *keyInterval) bool { return known == held })
	if len(g.keyIndex[index]) == 0 {
		delete(g.keyIndex, index)
	}
}

// dropKey deletes a key that its holder carried, current or not.
func (g *graph) dropKey(held *keyInterval) {
	if set := g.keys[held.holder]; set != nil {
		set.all = slices.DeleteFunc(set.all, func(known *keyInterval) bool { return known == held })
		if set.live[held.key] == held {
			delete(set.live, held.key)
		}
	}
	g.forgetKey(held)
}

// holdsNoKey reports whether a resource carries no key that the history keeps.
func (g *graph) holdsNoKey(ref graphhistory.Ref) bool {
	set := g.keys[ref]
	return set == nil || len(set.all) == 0
}

// carriedAt reports whether a resource carried a key at an instant, or carries it now for the instant zero.
func (g *graph) carriedAt(ref graphhistory.Ref, key graphhistory.Key, at int64) bool {
	if set := g.keys[ref]; set != nil {
		return slices.ContainsFunc(set.all, func(held *keyInterval) bool { return held.key == key && held.current(at) })
	}
	return false
}

// ruleKey is what a rule is told by: the kind of key it joins and the relationship of the reference.
type ruleKey struct{ kind, relationship string }

// rulesIn is the rules in force, told by what they join.
type rulesIn map[ruleKey]graphhistory.KeyLinkRule

func newRules(rules []graphhistory.KeyLinkRule) rulesIn {
	set := make(rulesIn, len(rules))
	for _, rule := range rules {
		set[ruleKey{kind: rule.Kind, relationship: rule.Relationship}] = rule
	}
	return set
}

// ruleOf returns the rule that joins a reference to the holders of its value. A reference that no rule names makes no link, unless the reference
// is broken to make one anyway, under a rule it makes up.
func (r *Reference) ruleOf(key graphhistory.Key) (graphhistory.KeyLinkRule, bool) {
	rule, found := r.ruleBy[ruleKey{kind: key.Kind, relationship: key.Relationship}]
	if !found && r.is(mutRulesNotRequired) {
		return graphhistory.KeyLinkRule{Name: "made-up", Kind: key.Kind, Relationship: key.Relationship, Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong}, true
	}
	return rule, found
}

// linkID is what makes two links that keys made the same one: the two resources, the rule, the value and when it began.
type linkID struct {
	referrer, holder graphhistory.Ref
	rule, value      string
	from             int64
}

// linkCache holds the links that keys made in one read, as edges, so that a link that is met from both of its ends is one edge and not two.
type linkCache struct {
	edges map[linkID]*edge
}

func newLinkCache() *linkCache { return &linkCache{edges: make(map[linkID]*edge)} }

// overlap is the period in which two keys were carried together, and whether there was one. A key that goes on has no end.
func overlap(a, b *keyInterval) (int64, int64, bool) {
	from := max(a.from, b.from)
	to := a.to
	if to == 0 || (b.to != 0 && b.to < to) {
		to = b.to
	}
	return from, to, to == 0 || from < to
}

// keyLinksLocked returns the links that keys make between a resource and the others, whichever of the two refers: every one that ever held, each
// as the edge that the resource that refers holds. A link is made by a rule, between a reference and a holder of its value that is another resource,
// and lasts while both keys do.
func (r *Reference) keyLinksLocked(cache *linkCache, here graphhistory.Ref) []*edge {
	set := r.graph.keys[here]
	if set == nil || r.is(mutKeysNoLinks) {
		return nil
	}
	var found []*edge
	for _, mine := range set.all {
		for _, other := range r.holdersOfLocked(mine) {
			if (other.holder == here && !r.is(mutKeysSelfLink)) || mine.key.Refers() == other.key.Refers() {
				continue
			}
			referrer, holder := mine, other
			if !mine.key.Refers() {
				if r.is(mutKeysNoReverse) {
					continue
				}
				referrer, holder = other, mine
			}
			if made := r.linkLocked(cache, referrer, holder); made != nil {
				found = append(found, made)
			}
		}
	}
	return found
}

// holdersOfLocked returns the keys that a key is joined with: the keys of the same value and kind, and when the reference is broken to join on the
// kind alone, every key of the kind.
func (r *Reference) holdersOfLocked(key *keyInterval) []*keyInterval {
	if !r.is(mutKeysLinkByKind) {
		return r.graph.keyIndex[valueOf(key.key)]
	}
	var every []*keyInterval
	for index, intervals := range r.graph.keyIndex {
		if index.kind == key.key.Kind {
			every = append(every, intervals...)
		}
	}
	return every
}

// linkLocked returns the link that a rule makes of a reference and a key it is held by, as an edge held by the resource that refers, and nil when
// no rule joins them or the two keys were never carried together.
func (r *Reference) linkLocked(cache *linkCache, referrer, holder *keyInterval) *edge {
	rule, found := r.ruleOf(referrer.key)
	if !found {
		return nil
	}
	from, to, together := overlap(referrer, holder)
	if r.is(mutKeysLinkIgnoresIntervals) {
		from, to, together = referrer.from, 0, true
	}
	if !together {
		return nil
	}
	if r.is(mutKeysLinkNeverEnds) {
		to = 0
	}
	id := linkID{referrer: referrer.holder, holder: holder.holder, rule: rule.Name, value: referrer.key.Value, from: from}
	if known := cache.edges[id]; known != nil {
		return known
	}
	sense := rule.Sense
	if r.is(mutKeysLinkNoSense) {
		sense = graphhistory.SenseForward
	}
	made := &edge{
		holder: referrer.holder, target: holder.holder, relationship: rule.Relationship, label: "", origin: linkOrigin, sense: sense,
		from: from, to: to, via: r.viaOf(rule, referrer.key),
	}
	cache.edges[id] = made
	return made
}

// viaOf says what joined two resources, as the link that the rule made carries it.
func (r *Reference) viaOf(rule graphhistory.KeyLinkRule, key graphhistory.Key) *graphhistory.LinkVia {
	if r.is(mutKeysLinkNoVia) {
		return nil
	}
	via := &graphhistory.LinkVia{Kind: key.Kind, Value: key.Value, Rule: rule.Name, Strength: rule.Strength}
	if r.is(mutKeysLinkNoStrength) {
		via.Strength = ""
	}
	return via
}

// environmentsLocked returns the handles of the environments the reference holds, in order.
func (r *Reference) environmentsLocked() []graphhistory.Environment {
	return r.graph.sortedEnvironments()
}

// SetKeyLinkRules replaces the rules that join keys into links, and tells every environment that what a read returns may have changed when the
// set is not the one that was in force.
func (r *Reference) SetKeyLinkRules(ctx context.Context, rules []graphhistory.KeyLinkRule) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !r.is(mutRulesAcceptInvalid) {
		if err := graphhistory.ValidateKeyLinkRules(rules); err != nil {
			return err
		}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return graphhistory.ErrClosed
	}
	next := slices.Clone(rules)
	switch {
	case r.is(mutRulesAppend):
		next = append(slices.Clone(r.rules), rules...)
	case r.is(mutRulesKeepFirst) && len(next) > 1:
		next = next[:1]
	}
	// A set that is the one in force changes nothing, and is told to no one: a reference that is broken to tell it tells it as a change.
	changed := !slices.Equal(next, r.rules) || r.is(mutRulesAlwaysTold)
	r.rules, r.ruleBy = next, newRules(next)
	var done commit
	if changed && !r.is(mutRulesNoEvent) {
		done = commit{populations: nil, overflow: r.environmentsLocked(), at: r.commitAtLocked(r.tickLocked())}
	}
	r.mu.Unlock()
	r.announce(done)
	return nil
}
