package graphhistorytest

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// linkReport is what the walks of one read found about the links that keys made, besides the links they followed: the holders that the cap on a reference left out, and the links to
// what lies outside the list that the read asked to be told. The walks of one read share it: the two neighbourhoods of a window are one read.
type linkReport struct {
	cuts   map[cutID]int
	beyond map[graphhistory.BeyondLink]struct{}
}

// cutID is a reference that the cap cut: the resource that refers, the rule that joins it and the value it refers to.
type cutID struct {
	referrer    graphhistory.Ref
	rule, value string
}

func newLinkReport() *linkReport {
	return &linkReport{cuts: make(map[cutID]int), beyond: make(map[graphhistory.BeyondLink]struct{})}
}

// cut notes that a reference has count holders more than the cap allows. The same reference met again, as the two neighbourhoods of a window meet it, counts once, at the greater of
// the two counts.
func (l *linkReport) cut(id cutID, count int) {
	if l != nil {
		l.cuts[id] = max(l.cuts[id], count)
	}
}

// linkCuts returns the holders that the cap left out, by rule in order of rule, and nothing when it left none out.
func (l *linkReport) linkCuts(r *Reference) []graphhistory.LinkCut {
	if len(l.cuts) == 0 || r.is(mutFanOutNoCount) {
		return nil
	}
	byRule := make(map[string]int)
	for id, count := range l.cuts {
		byRule[id.rule] += count
	}
	cuts := make([]graphhistory.LinkCut, 0, len(byRule))
	for _, rule := range slices.Sorted(maps.Keys(byRule)) {
		cuts = append(cuts, graphhistory.LinkCut{Rule: rule, Count: byRule[rule]})
	}
	return cuts
}

// cause is the bound that the cuts name: the one that says a resource had more links than the read follows.
func (l *linkReport) cause(r *Reference) causeSet {
	if len(l.cuts) == 0 || r.is(mutFanOutNoCause) {
		return 0
	}
	return causeFanOut
}

// beyondLinks returns the links to what lies outside the list, each once, in order, at most the bound of the seam, and the cause when more were left out.
func (l *linkReport) beyondLinks() ([]graphhistory.BeyondLink, causeSet) {
	links := slices.Collect(maps.Keys(l.beyond))
	slices.SortFunc(links, func(a, b graphhistory.BeyondLink) int {
		return cmp.Or(
			compareRefs(a.Near, b.Near), strings.Compare(a.Relationship, b.Relationship), strings.Compare(string(a.Sense), string(b.Sense)),
			boolCompare(a.Outgoing, b.Outgoing), strings.Compare(a.Kind, b.Kind), strings.Compare(a.Rule, b.Rule), strings.Compare(string(a.Strength), string(b.Strength)),
			strings.Compare(string(a.Environment), string(b.Environment)), strings.Compare(a.Type, b.Type),
		)
	})
	if len(links) > graphhistory.MaxBeyondLinks {
		return links[:graphhistory.MaxBeyondLinks], causeEdges
	}
	return links, 0
}

// capKey is one reference of a resource: the rule that joins it and the value it refers to.
type capKey struct{ rule, value string }

// linkScope is what the cap on a reference needs of a read: the instant, the list, the relationships that the read follows, and where it tells what it cut.
type linkScope struct {
	at            int64
	allow         []graphhistory.Population
	relationships []string
	report        *linkReport
}

// relationshipsOf is the relationships that a pattern that names one follows, and every relationship for a pattern that names none.
func relationshipsOf(relationship string) []string {
	if relationship == "" {
		return nil
	}
	return []string{relationship}
}

// capLinksLocked keeps, of the links that keys made from a resource that refers, the first holders of each reference, in the order of their references, up to the bound of the seam,
// and notes in the report how many it left out. It counts the holders that the read may see and that held the value at the instant, and passes every other link: one of
// another kind, one that the walk does not follow, one that was not current at the instant, and one to what the list leaves out, so that the cut depends on nothing outside the list. The
// reverse side is never cut: a resource that holds a value is linked to everything that refers to it.
func (r *Reference) capLinksLocked(scope linkScope, here graphhistory.Ref, links []*edge) []*edge {
	if r.is(mutFanOutUncapped) {
		return links
	}
	groups := make(map[capKey][]*edge)
	kept := make([]*edge, 0, len(links))
	for _, e := range links {
		counted := e.join == graphhistory.JoinReference && e.via != nil && e.holder == here && e.current(scope.at) &&
			r.wantedLocked(scope.relationships, e.relationship) && admits(scope.allow, e.target)
		if !counted {
			kept = append(kept, e)
			continue
		}
		key := capKey{rule: e.via.Rule, value: e.via.Value}
		groups[key] = append(groups[key], e)
	}
	for key, group := range groups {
		slices.SortFunc(group, func(a, b *edge) int { return cmp.Or(compareRefs(a.target, b.target), cmp.Compare(a.from, b.from)) })
		if r.is(mutFanOutLastHolders) {
			slices.Reverse(group)
		}
		if len(group) > graphhistory.MaxLinksPerReference {
			scope.report.cut(cutID{referrer: here, rule: key.rule, value: key.value}, len(group)-graphhistory.MaxLinksPerReference)
			group = group[:graphhistory.MaxLinksPerReference]
		}
		kept = append(kept, group...)
	}
	return r.capReverseLocked(scope, here, kept)
}

// capReverseLocked is the cap of a reference that is broken to cut the reverse side as well: a resource that holds a value is linked to the first holders' worth of the resources that
// refer to it, and no more.
func (r *Reference) capReverseLocked(scope linkScope, here graphhistory.Ref, links []*edge) []*edge {
	if !r.is(mutFanOutCapsTheReverse) {
		return links
	}
	var referring, kept []*edge
	for _, e := range links {
		if e.join == graphhistory.JoinReference && e.target == here && e.current(scope.at) {
			referring = append(referring, e)
		} else {
			kept = append(kept, e)
		}
	}
	slices.SortFunc(referring, func(a, b *edge) int { return compareRefs(a.holder, b.holder) })
	return append(kept, referring[:min(len(referring), graphhistory.MaxLinksPerReference)]...)
}

// noteBeyondLocked tells the report of a link that keys made between the resource of a walk and one that the list leaves out, when the read asks to be told them. A link that a
// resource declared as an edge is never told, unless the reference is broken to tell it.
func (r *Reference) noteBeyondLocked(spec *walkSpec, e *edge, near, far graphhistory.Ref) {
	asked := spec.beyond || r.is(mutBeyondUnasked)
	if spec.peek || !asked || r.is(mutBeyondIgnored) || (e.join == "" && !r.is(mutBeyondDeclaredEdges)) {
		return
	}
	told := graphhistory.BeyondLink{
		Near: near, Relationship: e.relationship, Sense: e.sense, Outgoing: e.holder == near || e.sense == graphhistory.SenseSymmetric, Kind: "", Rule: "", Strength: "",
		Environment: far.Environment, Type: far.Type,
	}
	if e.via != nil {
		told.Kind, told.Rule, told.Strength = e.via.Kind, e.via.Rule, e.via.Strength
	}
	spec.report.beyond[told] = struct{}{}
}

// danglingLocked counts, by kind, the references of the resources of a neighbourhood that a rule of references joins and that no resource the read may see holds the value of at the
// instant: a resource that the list leaves out counts as a holder only when the read asks to be told of what lies outside it. It names no value and no resource.
func (r *Reference) danglingLocked(spec *walkSpec, refs []graphhistory.Ref) []graphhistory.DanglingCount {
	if !spec.links || r.is(mutDanglingNotCounted) {
		return nil
	}
	counts := make(map[string]int)
	for _, ref := range refs {
		set := r.graph.keys[ref]
		if set == nil {
			continue
		}
		for _, mine := range set.all {
			if !mine.key.Refers() || !mine.current(spec.at) {
				continue
			}
			if _, joins := r.ruleBy.references[ruleKey{kind: mine.key.Kind, relationship: mine.key.Relationship}]; joins && !r.heldElsewhereLocked(spec, ref, mine) {
				counts[mine.key.Kind]++
			}
		}
	}
	dangling := make([]graphhistory.DanglingCount, 0, len(counts))
	for _, kind := range slices.Sorted(maps.Keys(counts)) {
		dangling = append(dangling, graphhistory.DanglingCount{Kind: kind, Count: counts[kind]})
	}
	return dangling
}

// heldElsewhereLocked reports whether another resource holds, at the instant, the value that a reference of a resource refers to, and the read may see it.
func (r *Reference) heldElsewhereLocked(spec *walkSpec, here graphhistory.Ref, reference *keyInterval) bool {
	for _, other := range r.graph.keyIndex[valueOf(reference.key)] {
		if other.key.Refers() || other.holder == here || !other.current(spec.at) {
			continue
		}
		if admits(spec.allow, other.holder) || spec.beyond || r.is(mutDanglingIgnoresReach) {
			return true
		}
	}
	return false
}
