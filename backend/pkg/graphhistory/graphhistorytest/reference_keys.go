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

// linkCache holds each edge once per read. All visits to a value at one instant share its ordered candidates, not a scan
// of all its holders per visit. After the two walks of a window only their bounded union is needed for historical joins.
type linkCache struct {
	weak   bool
	edges  map[linkID]*edge
	at     map[instantValue]*keyMatches
	window map[keyValue]*keyMatches
}

type instantValue struct {
	key keyValue
	at  int64
}

type keyMatches struct {
	holders   holderGroup
	referrers []*keyInterval
	pairs     map[keyValue]*holderGroup
}

func newLinkCache(weak bool) *linkCache {
	return &linkCache{weak: weak, edges: make(map[linkID]*edge), at: make(map[instantValue]*keyMatches), window: nil}
}

func (r *Reference) follows(cache *linkCache, rule *graphhistory.KeyLinkRule, relationships []string) bool {
	return (rule.Strength == graphhistory.KeyStrong || cache.weak || r.is(mutWeakAlways)) && r.wantedLocked(relationships, rule.Relationship)
}

func (r *Reference) windowKeysLocked(cache *linkCache, members map[graphhistory.Ref]int) {
	cache.window = make(map[keyValue]*keyMatches)
	for ref := range members {
		if set := r.graph.keys[ref]; set != nil {
			for _, held := range set.all {
				if !held.key.Refers() {
					key := valueOf(held.key)
					if cache.window[key] == nil {
						cache.window[key] = new(keyMatches)
					}
					cache.window[key].holders.add(held, true)
				}
			}
		}
	}
}

// keyMatchesLocked indexes only the candidates of this instant, with the allow list applied before the cap. Pair buckets
// are indexed on both values so that many visits sharing a first value need not scan its holders for a second value.
func (r *Reference) keyMatchesLocked(cache *linkCache, scope *linkScope, key *keyInterval) *keyMatches {
	if scope == nil {
		return cache.window[valueOf(key.key)]
	}
	id := instantValue{key: valueOf(key.key), at: scope.at}
	if known := cache.at[id]; known != nil {
		return known
	}
	matches := new(keyMatches)
	cache.at[id] = matches
	for _, other := range r.holdersOfLocked(key) {
		if !r.activeForJoin(other, scope) {
			continue
		}
		visible := admits(scope.allow, other.holder) || r.is(mutFanOutCountsHidden) || r.is(mutLeakKeyLinks) || r.is(mutLeakNeighbourhood) || r.is(mutLeakStatement)
		if !visible && !scope.beyond && !r.is(mutBeyondUnasked) && !r.is(mutDanglingIgnoresReach) {
			continue
		}
		if other.key.Refers() {
			matches.referrers = append(matches.referrers, other)
			continue
		}
		matches.holders.add(other, visible)
		for i := range r.ruleBy.pairs {
			rule := &r.ruleBy.pairs[i]
			if rule.Kind == key.key.Kind && r.follows(cache, rule, scope.relationships) {
				r.indexPairLocked(matches, other, rule.With, scope.at, visible)
			}
		}
	}
	r.sortHolders(&matches.holders)
	for _, group := range matches.pairs {
		r.sortHolders(group)
	}
	if r.is(mutFanOutCapsTheReverse) {
		slices.SortFunc(matches.referrers, func(a, b *keyInterval) int { return compareRefs(a.holder, b.holder) })
		matches.referrers = matches.referrers[:min(len(matches.referrers), graphhistory.MaxLinksPerReference)]
	}
	return matches
}

func (r *Reference) indexPairLocked(matches *keyMatches, first *keyInterval, with string, at int64, visible bool) {
	for _, second := range r.graph.keys[first.holder].all {
		if second.key.Refers() || second.key.Kind != with || !second.current(at) {
			continue
		}
		if matches.pairs == nil {
			matches.pairs = make(map[keyValue]*holderGroup)
		}
		value := valueOf(second.key)
		if matches.pairs[value] == nil {
			matches.pairs[value] = new(holderGroup)
		}
		matches.pairs[value].add(first, visible)
	}
}

func (r *Reference) activeForJoin(key *keyInterval, scope *linkScope) bool {
	return scope == nil || key.current(scope.at) || r.is(mutKeysLinkIgnoresIntervals) || r.is(mutKeysLinkNeverEnds)
}

// overlap is the period in which keys were carried together, and whether there was one. A key that goes on has no end.
func overlap(first, second *keyInterval) (int64, int64, bool) {
	from, to := max(first.from, second.from), first.to
	if to == 0 || (second.to != 0 && second.to < to) {
		to = second.to
	}
	return from, to, to == 0 || from < to
}

// keyLinksLocked joins a node to other holders and to the resources that refer to it. A window gathers only
// links held here; a walk can also reach them in reverse.
func (r *Reference) keyLinksLocked(cache *linkCache, scope *linkScope, here graphhistory.Ref) []*edge {
	set := r.graph.keys[here]
	if set == nil || r.is(mutKeysNoLinks) {
		return nil
	}
	var found []*edge
	for _, mine := range set.all {
		if !r.activeForJoin(mine, scope) {
			continue
		}
		if mine.key.Refers() {
			found = r.fromReferenceLocked(cache, scope, found, mine)
		} else {
			found = r.fromHolderLocked(cache, scope, found, mine)
		}
	}
	for i := range r.ruleBy.pairs {
		rule := &r.ruleBy.pairs[i]
		if r.follows(cache, rule, scope.filters()) {
			found = r.pairLinksLocked(cache, scope, found, rule, here)
		}
	}
	return found
}

func (r *Reference) fromReferenceLocked(cache *linkCache, scope *linkScope, found []*edge, mine *keyInterval) []*edge {
	rule, ok := r.ruleOf(mine.key)
	if !ok || !r.follows(cache, &rule, scope.filters()) || !walksFromReferrer(scope, rule.Sense) {
		return found
	}
	matches := r.keyMatchesLocked(cache, scope, mine)
	if matches == nil {
		return found
	}
	for _, other := range r.selected(scope, &rule, mine.holder, &matches.holders) {
		if other.holder != mine.holder || r.is(mutKeysSelfLink) {
			found = appendEdge(found, r.linkLocked(cache, rule, mine, other))
		}
	}
	return found
}

func (r *Reference) fromHolderLocked(cache *linkCache, scope *linkScope, found []*edge, mine *keyInterval) []*edge {
	matches := r.keyMatchesLocked(cache, scope, mine)
	if scope != nil && !r.is(mutKeysNoReverse) {
		for _, other := range matches.referrers {
			rule, ok := r.ruleOf(other.key)
			if ok && (other.holder != mine.holder || r.is(mutKeysSelfLink)) && r.follows(cache, &rule, scope.relationships) {
				found = appendEdge(found, r.linkLocked(cache, rule, other, mine))
			}
		}
	}
	rule, ok := r.ruleBy.holders[mine.key.Kind]
	if !ok || r.is(mutHoldersIgnored) || !r.follows(cache, &rule, scope.filters()) {
		return found
	}
	for _, other := range r.selected(scope, &rule, mine.holder, &matches.holders) {
		if other.holder != mine.holder || r.is(mutKeysSelfLink) {
			found = r.sameLocked(cache, found, &rule, mine, other)
		}
	}
	return found
}

// A sweep against the sense of a reference from its referring end must not report a cut.
func walksFromReferrer(scope *linkScope, sense graphhistory.Sense) bool {
	return scope == nil || scope.sign == 0 || sense == graphhistory.SenseSymmetric || (scope.sign > 0) == (sense == graphhistory.SenseForward)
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
func (r *Reference) linkLocked(cache *linkCache, rule graphhistory.KeyLinkRule, referrer, holder *keyInterval) *edge {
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

// sameLocked splits the shared interval at every change to the agreement keys on either end, even when the verdict does not change.
func (r *Reference) sameLocked(cache *linkCache, found []*edge, rule *graphhistory.KeyLinkRule, first, second *keyInterval) []*edge {
	if compareRefs(first.holder, second.holder) > 0 && !r.is(mutHoldersBothWays) {
		first, second = second, first
	}
	from, to, together := overlap(first, second)
	if !together {
		return found
	}
	if r.is(mutHoldersWriteKeys) {
		r.writeKeyLocked(first.holder, graphhistory.Key{Kind: rule.Relationship, Value: second.holder.Name, Relationship: ""}, from)
		r.writeKeyLocked(second.holder, graphhistory.Key{Kind: rule.Relationship, Value: first.holder.Name, Relationship: ""}, from)
	}
	var breaks []int64
	if len(rule.Agree) > 0 && !r.is(mutConflictAtStart) {
		breaks = r.graph.keys[first.holder].agreementChanges(breaks, rule.Agree, from, to)
		breaks = r.graph.keys[second.holder].agreementChanges(breaks, rule.Agree, from, to)
		slices.Sort(breaks)
		breaks = slices.Compact(breaks)
	}
	for _, until := range append(breaks, to) {
		conflict := r.disagreeLocked(rule, first.holder, second.holder, from)
		if !conflict || !r.is(mutConflictHidesTheLink) {
			found = append(found, r.edgeLocked(cache, &joined{
				rule: *rule, source: first.holder, target: second.holder, value: first.key.Value, with: nil, from: from, to: until, conflict: conflict,
			}))
		}
		from = until
	}
	return found
}

// agreementChanges adds the interior boundaries of the keys on which two holders must agree.
func (set *keySet) agreementChanges(breaks []int64, agree []string, from, to int64) []int64 {
	for _, held := range set.all {
		if held.key.Refers() || !slices.Contains(agree, held.key.Kind) {
			continue
		}
		for _, at := range [...]int64{held.from, held.to} {
			if at > from && (to == 0 || at < to) {
				breaks = append(breaks, at)
			}
		}
	}
	return breaks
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

// pairLinksLocked merges the prefixes of all matching value pairs before applying the rule's single cap. A holder
// outside any prefix cannot be among the first eight of the union. No combination multiplies the link between two resources.
func (r *Reference) pairLinksLocked(cache *linkCache, scope *linkScope, found []*edge, rule *graphhistory.KeyLinkRule, here graphhistory.Ref) []*edge {
	var groups []*holderGroup
	set := r.graph.keys[here]
	for _, first := range set.all {
		if first.key.Refers() || first.key.Kind != rule.Kind || !r.activeForJoin(first, scope) {
			continue
		}
		matches := r.keyMatchesLocked(cache, scope, first)
		if scope == nil || r.is(mutPairEitherKind) {
			groups = append(groups, &matches.holders)
			continue
		}
		for _, second := range set.all {
			if !second.key.Refers() && second.key.Kind == rule.With && second.current(scope.at) {
				if group := matches.pairs[valueOf(second.key)]; group != nil {
					groups = append(groups, group)
				}
			}
		}
	}
	for _, other := range r.pairHolders(scope, rule, here, groups) {
		if other.holder != here {
			found = r.pairedLocked(cache, found, rule, here, other.holder)
		}
	}
	return found
}

func (r *Reference) pairHolders(scope *linkScope, rule *graphhistory.KeyLinkRule, here graphhistory.Ref, groups []*holderGroup) []*keyInterval {
	if len(groups) == 0 {
		return nil
	}
	if len(groups) == 1 && scope != nil {
		return r.selected(scope, rule, here, groups[0])
	}
	var union holderGroup
	seen := make(map[graphhistory.Ref]bool)
	for _, group := range groups {
		for _, other := range r.selected(scope, rule, here, group) {
			if other.holder == here || seen[other.holder] {
				continue
			}
			seen[other.holder] = true
			union.add(other, scope == nil || admits(scope.allow, other.holder) || r.is(mutFanOutCountsHidden))
		}
	}
	if scope != nil && len(union.visible) > graphhistory.MaxLinksPerReference {
		r.sortHolders(&union)
	}
	return r.selected(scope, rule, here, &union)
}

// sharedValue is one continuous overlap of a value held by both ends of a pair.
type sharedValue struct {
	value    string
	from, to int64
}

// leastShared chooses the least shared value at the instant, retaining its interval so that recreation of the same key
// ends the old piece. The order in which keys arrived never decides the evidence.
func (r *Reference) leastShared(values []sharedValue, at int64) *sharedValue {
	var best *sharedValue
	for i := range values {
		next := &values[i]
		if next.from <= at && (next.to == 0 || at < next.to) && (best == nil || (next.value < best.value) != r.is(mutPairGreatest)) {
			best = next
		}
	}
	return best
}

// sharedValuesLocked collects overlaps of the same held key and adds their boundaries to the times to sweep.
func (r *Reference) sharedValuesLocked(a, b graphhistory.Ref, kind string, times []int64) ([]sharedValue, []int64) {
	var values []sharedValue
	for _, left := range r.graph.keys[a].all {
		if left.key.Refers() || left.key.Kind != kind {
			continue
		}
		for _, right := range r.graph.keys[b].all {
			if left.key != right.key {
				continue
			}
			from, to, ok := overlap(left, right)
			if !ok {
				continue
			}
			values = append(values, sharedValue{value: left.key.Value, from: from, to: to})
			times = append(times, from)
			if to != 0 {
				times = append(times, to)
			}
		}
	}
	return values, times
}

// pairedLocked sweeps the starts and ends of shared values of each kind independently. Only a change in the chosen
// evidence can close a piece, and only two simultaneous matches open one.
func (r *Reference) pairedLocked(cache *linkCache, found []*edge, rule *graphhistory.KeyLinkRule, a, b graphhistory.Ref) []*edge {
	if compareRefs(a, b) > 0 {
		a, b = b, a
	}
	first, times := r.sharedValuesLocked(a, b, rule.Kind, nil)
	second, times := r.sharedValuesLocked(a, b, rule.With, times)
	slices.Sort(times)
	var primary, with *sharedValue
	var start int64
	closePiece := func(end int64) {
		if primary == nil || (with == nil && !r.is(mutPairEitherKind)) {
			return
		}
		var evidence *graphhistory.LinkKey
		if with != nil {
			evidence = &graphhistory.LinkKey{Kind: rule.With, Value: with.value}
		}
		found = append(found, r.edgeLocked(cache, &joined{
			rule: *rule, source: a, target: b, value: primary.value, with: evidence, from: start, to: end, conflict: false,
		}))
	}
	for _, at := range slices.Compact(times) {
		next, other := r.leastShared(first, at), r.leastShared(second, at)
		if next != primary || other != with {
			closePiece(at)
			start, primary, with = at, next, other
		}
	}
	closePiece(0)
	return found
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
		holder: made.source, target: made.target, relationship: made.rule.Relationship, label: "", origin: linkOrigin, sense: sense, attributes: nil, serial: 0,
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
