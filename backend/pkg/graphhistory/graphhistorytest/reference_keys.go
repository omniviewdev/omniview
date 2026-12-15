package graphhistorytest

import (
	"context"
	"slices"
	"strings"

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
	keys := u.Keys
	if g.is(mutKeysFoldValues) {
		// A graph that is broken to read the values of keys folds the case of them, and so joins two values that differ in it.
		keys = slices.Clone(u.Keys)
		for i := range keys {
			keys[i].Value = strings.ToLower(keys[i].Value)
		}
	}
	wanted := make(map[graphhistory.Key]struct{}, len(keys))
	for _, key := range keys {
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
	for _, key := range keys {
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

// ruleKey is what a rule of references is told by: the kind of key it joins and the relationship of the reference.
type ruleKey struct{ kind, relationship string }

// rulesIn is the rules in force, told by what each joins: the references by kind and relationship, the holders by kind, and the pairs in order.
type rulesIn struct {
	references map[ruleKey]graphhistory.KeyLinkRule
	holders    map[string]graphhistory.KeyLinkRule
	pairs      []graphhistory.KeyLinkRule
}

func newRules(rules []graphhistory.KeyLinkRule) rulesIn {
	set := rulesIn{references: make(map[ruleKey]graphhistory.KeyLinkRule), holders: make(map[string]graphhistory.KeyLinkRule), pairs: nil}
	for _, rule := range rules {
		switch rule.Join {
		case graphhistory.JoinReference:
			set.references[ruleKey{kind: rule.Kind, relationship: rule.Relationship}] = rule
		case graphhistory.JoinHolders:
			set.holders[rule.Kind] = rule
		case graphhistory.JoinPair:
			set.pairs = append(set.pairs, rule)
		}
	}
	return set
}

// ruleOf returns the rule that joins a reference to the holders of its value. A reference that no rule names makes no link, unless the reference
// is broken to make one anyway, under a rule it makes up.
func (r *Reference) ruleOf(key graphhistory.Key) (graphhistory.KeyLinkRule, bool) {
	rule, found := r.ruleBy.references[ruleKey{kind: key.Kind, relationship: key.Relationship}]
	if !found && r.is(mutRulesNotRequired) {
		return graphhistory.KeyLinkRule{
			Name: "made-up", Join: graphhistory.JoinReference, Kind: key.Kind, With: "", Agree: nil, Relationship: key.Relationship, Sense: graphhistory.SenseForward,
			Strength: graphhistory.KeyStrong,
		}, true
	}
	return rule, found
}

// linkID is what makes two links that keys made the same one: the two resources, the rule, the values and when it began.
type linkID struct {
	referrer, holder  graphhistory.Ref
	rule, value, with string
	from              int64
}

// linkCache holds the links that keys made in one read, as edges, so that a link that is met from both of its ends is one edge and not two.
type linkCache struct {
	edges map[linkID]*edge
}

func newLinkCache() *linkCache { return &linkCache{edges: make(map[linkID]*edge)} }

// overlap is the period in which keys were carried together, and whether there was one. A key that goes on has no end.
func overlap(first *keyInterval, others ...*keyInterval) (int64, int64, bool) {
	from, to := first.from, first.to
	for _, next := range others {
		from = max(from, next.from)
		if to == 0 || (next.to != 0 && next.to < to) {
			to = next.to
		}
	}
	return from, to, to == 0 || from < to
}

// keyLinksLocked returns the links that keys make between a resource and the others: every one that ever held, each as the edge that its holder holds, which is the
// resource that refers for a rule of references and the one whose reference sorts first for the other rules. A link is made by a rule, between a reference and a holder
// of its value, between two holders of one value of an exclusive kind, or between two holders of one value of each of the two kinds of a pair, that are other resources,
// and lasts while the keys do.
func (r *Reference) keyLinksLocked(cache *linkCache, here graphhistory.Ref) []*edge {
	set := r.graph.keys[here]
	if set == nil || r.is(mutKeysNoLinks) {
		return nil
	}
	var found []*edge
	for _, mine := range set.all {
		for _, other := range r.holdersOfLocked(mine) {
			if other.holder == here && !r.is(mutKeysSelfLink) {
				continue
			}
			if mine.key.Refers() == other.key.Refers() {
				if !mine.key.Refers() {
					found = appendEdge(found, r.sameLocked(cache, mine, other))
				}
				continue
			}
			referrer, holder := mine, other
			if !mine.key.Refers() {
				if r.is(mutKeysNoReverse) {
					continue
				}
				referrer, holder = other, mine
			}
			found = appendEdge(found, r.linkLocked(cache, referrer, holder))
		}
	}
	return append(found, r.pairLinksLocked(cache, here)...)
}

// appendEdge adds an edge to a list, unless there is none.
func appendEdge(edges []*edge, made *edge) []*edge {
	if made == nil {
		return edges
	}
	return append(edges, made)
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

// linkLocked returns the link that a rule of references makes of a reference and a key it is held by, as an edge held by the resource that refers, and nil when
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
	return r.edgeLocked(cache, &joined{
		rule: rule, source: referrer.holder, target: holder.holder, value: referrer.key.Value, with: nil, from: from, to: to, conflict: false,
	})
}

// sameLocked returns the link that a rule of holders makes of two keys that two resources hold, which carry one value of the kind of the rule: one edge, held by the
// resource whose reference sorts first, that reads both ways. It is nil when no rule joins the kind or the two keys were never carried together.
func (r *Reference) sameLocked(cache *linkCache, a, b *keyInterval) *edge {
	rule, found := r.ruleBy.holders[a.key.Kind]
	if !found || r.is(mutHoldersIgnored) {
		return nil
	}
	first, second := a, b
	if compareRefs(first.holder, second.holder) > 0 && !r.is(mutHoldersBothWays) {
		first, second = second, first
	}
	from, to, together := overlap(first, second)
	if !together {
		return nil
	}
	conflict := r.disagreeLocked(&rule, first.holder, second.holder, from)
	if conflict && r.is(mutConflictHidesTheLink) {
		return nil
	}
	if r.is(mutHoldersWriteKeys) {
		r.writeKeyLocked(first.holder, graphhistory.Key{Kind: rule.Relationship, Value: second.holder.Name, Relationship: ""}, from)
		r.writeKeyLocked(second.holder, graphhistory.Key{Kind: rule.Relationship, Value: first.holder.Name, Relationship: ""}, from)
	}
	return r.edgeLocked(cache, &joined{
		rule: rule, source: first.holder, target: second.holder, value: a.key.Value, with: nil, from: from, to: to, conflict: conflict,
	})
}

// writeKeyLocked gives a resource a key that nothing sent it: what a reference that is broken to write the link that it reads does, as a row of the keys of both of its ends.
func (r *Reference) writeKeyLocked(ref graphhistory.Ref, key graphhistory.Key, from int64) {
	set := r.graph.keys[ref]
	if set == nil {
		return
	}
	if _, known := set.live[key]; known {
		return
	}
	opening := &keyInterval{holder: ref, key: key, from: from, to: 0}
	set.all = append(set.all, opening)
	set.live[key] = opening
	r.graph.keyIndex[valueOf(key)] = append(r.graph.keyIndex[valueOf(key)], opening)
}

// disagreeLocked reports whether two resources that hold one value of the kind of a rule of holders disagree, at an instant, on another exclusive kind that the rule
// names: each holds a value of it, and they share none.
func (r *Reference) disagreeLocked(rule *graphhistory.KeyLinkRule, a, b graphhistory.Ref, at int64) bool {
	switch {
	case r.is(mutConflictNeverMarked):
		return false
	case r.is(mutConflictAlwaysMarked):
		return true
	}
	for _, kind := range rule.Agree {
		valuesA, valuesB := r.heldValuesLocked(a, kind, at), r.heldValuesLocked(b, kind, at)
		if len(valuesA) > 0 && len(valuesB) > 0 && !slices.ContainsFunc(valuesA, func(value string) bool { return slices.Contains(valuesB, value) }) {
			return true
		}
	}
	return false
}

// heldValuesLocked returns the values of a kind that a resource held at an instant.
func (r *Reference) heldValuesLocked(ref graphhistory.Ref, kind string, at int64) []string {
	var values []string
	if set := r.graph.keys[ref]; set != nil {
		for _, held := range set.all {
			if held.key.Kind == kind && !held.key.Refers() && held.current(at) {
				values = append(values, held.key.Value)
			}
		}
	}
	return values
}

// pairLinksLocked returns the links that the rules of a pair make between a resource and the others that hold the same value of the first kind of a rule and the same value
// of its second kind.
func (r *Reference) pairLinksLocked(cache *linkCache, here graphhistory.Ref) []*edge {
	var found []*edge
	set := r.graph.keys[here]
	for i := range r.ruleBy.pairs {
		rule := &r.ruleBy.pairs[i]
		for _, first := range set.all {
			if first.key.Refers() || first.key.Kind != rule.Kind {
				continue
			}
			for _, other := range r.graph.keyIndex[valueOf(first.key)] {
				if !other.key.Refers() && other.holder != here {
					found = r.pairedLocked(cache, found, rule, first, other)
				}
			}
		}
	}
	return found
}

// pairedLocked adds the links that a rule of a pair makes of two resources that hold one value of its first kind, one for each value of its second kind that they hold
// alike: it is none when they hold no value of the second kind alike, unless the reference is broken to link on the first kind alone.
func (r *Reference) pairedLocked(cache *linkCache, found []*edge, rule *graphhistory.KeyLinkRule, first, other *keyInterval) []*edge {
	matched := false
	for _, second := range r.graph.keys[first.holder].all {
		if second.key.Refers() || second.key.Kind != rule.With {
			continue
		}
		for _, partner := range r.graph.keyIndex[valueOf(second.key)] {
			if partner.key.Refers() || partner.holder != other.holder {
				continue
			}
			matched = true
			from, to, together := overlap(first, other, second, partner)
			if together {
				with := &graphhistory.LinkKey{Kind: second.key.Kind, Value: second.key.Value}
				found = appendEdge(found, r.pairEdgeLocked(cache, &joined{
					rule: *rule, source: first.holder, target: other.holder, value: first.key.Value, with: with, from: from, to: to, conflict: false,
				}))
			}
		}
	}
	if !matched && r.is(mutPairEitherKind) {
		if from, to, together := overlap(first, other); together {
			found = appendEdge(found, r.pairEdgeLocked(cache, &joined{
				rule: *rule, source: first.holder, target: other.holder, value: first.key.Value, with: nil, from: from, to: to, conflict: false,
			}))
		}
	}
	return found
}

// pairEdgeLocked makes the edge of a link that a rule of a pair made, held by the resource whose reference sorts first.
func (r *Reference) pairEdgeLocked(cache *linkCache, made *joined) *edge {
	if compareRefs(made.source, made.target) > 0 {
		made.source, made.target = made.target, made.source
	}
	return r.edgeLocked(cache, made)
}

// joined is a link that a rule made, before it is an edge: the resource that holds it and the one at its far end, the value of the key that joined them, the second key of
// a pair, the period it lasts and whether its two resources disagree.
type joined struct {
	rule           graphhistory.KeyLinkRule
	source, target graphhistory.Ref
	value          string
	with           *graphhistory.LinkKey
	from, to       int64
	conflict       bool
}

// edgeLocked returns the edge of a link that a rule made, the same one however often a read meets it, so that a link that is met from both of its ends is one edge.
func (r *Reference) edgeLocked(cache *linkCache, made *joined) *edge {
	id := linkID{referrer: made.source, holder: made.target, rule: made.rule.Name, value: made.value, with: "", from: made.from}
	if made.with != nil {
		id.with = made.with.Value
	}
	if known := cache.edges[id]; known != nil {
		return known
	}
	sense := made.rule.Sense
	if r.is(mutKeysLinkNoSense) {
		sense = graphhistory.SenseForward
	}
	built := &edge{
		holder: made.source, target: made.target, relationship: made.rule.Relationship, label: "", origin: linkOrigin, sense: sense,
		from: made.from, to: made.to, via: r.viaOf(&made.rule, made.value, made.with), join: made.rule.Join, conflict: made.conflict,
	}
	cache.edges[id] = built
	return built
}

// viaOf says what joined two resources, as the link that the rule made carries it.
func (r *Reference) viaOf(rule *graphhistory.KeyLinkRule, value string, with *graphhistory.LinkKey) *graphhistory.LinkVia {
	if r.is(mutKeysLinkNoVia) {
		return nil
	}
	via := &graphhistory.LinkVia{Kind: rule.Kind, Value: value, Rule: rule.Name, Strength: rule.Strength, With: with}
	if r.is(mutKeysLinkNoStrength) {
		via.Strength = ""
	}
	if r.is(mutPairNoSecondKey) {
		via.With = nil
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
	changed := !graphhistory.EqualKeyLinkRules(next, r.rules) || r.is(mutRulesAlwaysTold)
	r.rules, r.ruleBy = next, newRules(next)
	var done commit
	if changed && !r.is(mutRulesNoEvent) {
		done = commit{populations: nil, overflow: r.environmentsLocked(), at: r.commitAtLocked(r.tickLocked())}
	}
	r.mu.Unlock()
	r.announce(done)
	return nil
}
