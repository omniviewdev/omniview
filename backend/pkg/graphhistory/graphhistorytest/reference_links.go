package graphhistorytest

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// linkReport is shared by all walks of a read, including both ends of a window. A holder omitted more than once by a rule counts once.
type linkReport struct {
	cuts   map[string]map[graphhistory.Ref]struct{}
	tails  map[cutGroup]*keyInterval
	beyond map[graphhistory.Ref]map[graphhistory.BeyondLink]struct{}
}

type cutGroup struct {
	rule  string
	group *holderGroup
}

func newLinkReport() *linkReport {
	return &linkReport{cuts: make(map[string]map[graphhistory.Ref]struct{}), tails: nil, beyond: nil}
}

// cut records the tail of a sorted group once per rule, not once per visited node. At most one holder in that tail escapes
// the cut: the visiting node itself, or the ninth holder when the visiting node was among the first eight. A later visit
// with a different exception leaves out that last holder too.
func (l *linkReport) cut(rule string, group *holderGroup, except graphhistory.Ref) {
	if l == nil {
		return
	}
	id := cutGroup{rule: rule, group: group}
	if previous, done := l.tails[id]; done {
		if previous != nil && previous.holder != except {
			l.omit(rule, previous.holder)
			l.tails[id] = nil
		}
		return
	}
	if l.tails == nil {
		l.tails = make(map[cutGroup]*keyInterval)
	}
	var spared *keyInterval
	for _, entry := range group.visible[graphhistory.MaxLinksPerReference:] {
		if entry.holder == except {
			spared = entry
		} else {
			l.omit(rule, entry.holder)
		}
	}
	l.tails[id] = spared
}

func (l *linkReport) omit(rule string, ref graphhistory.Ref) {
	if l.cuts[rule] == nil {
		l.cuts[rule] = make(map[graphhistory.Ref]struct{})
	}
	l.cuts[rule][ref] = struct{}{}
}

// linkCuts returns the holders that the cap left out, by rule in order of rule, and nothing when it left none out.
func (l *linkReport) linkCuts(r *Reference) []graphhistory.LinkCut {
	if len(l.cuts) == 0 || r.is(mutFanOutNoCount) {
		return nil
	}
	cuts := make([]graphhistory.LinkCut, 0, len(l.cuts))
	for _, rule := range slices.Sorted(maps.Keys(l.cuts)) {
		cuts = append(cuts, graphhistory.LinkCut{Rule: rule, Count: len(l.cuts[rule])})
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

// attachBeyond attaches only to nodes retained in the answer. The whole read shares the bound, in node order.
func (l *linkReport) attachBeyond(nodes []graphhistory.Node) causeSet {
	left := graphhistory.MaxBeyondLinks
	for i := range nodes {
		group := l.beyond[nodes[i].Ref]
		if len(group) == 0 {
			continue
		}
		links := slices.SortedFunc(maps.Keys(group), func(a, b graphhistory.BeyondLink) int {
			return cmp.Or(
				strings.Compare(a.Kind, b.Kind), strings.Compare(a.Rule, b.Rule), strings.Compare(string(a.Strength), string(b.Strength)),
				strings.Compare(string(a.Environment), string(b.Environment)), strings.Compare(a.Type, b.Type),
			)
		})
		nodes[i].Beyond = links[:min(left, len(links))]
		left -= len(links)
		if left < 0 {
			return causeEdges
		}
	}
	return 0
}

// linkScope limits joins to the instant and reach of a walk. A nil scope joins all intervals within the already bounded members of a window.
type linkScope struct {
	at            int64
	allow         []graphhistory.Population
	relationships []string
	// told limits the relationships whose capped holders the report is told of, for a read that joins more than it was asked for.
	told   []string
	report *linkReport
	beyond bool
	sign   int
}

func (s *linkScope) filters() []string {
	if s == nil {
		return nil
	}
	return s.relationships
}

// relationshipsOf is the relationships that a pattern that names one follows, and every relationship for a pattern that names none.
func relationshipsOf(relationship string) []string {
	if relationship == "" {
		return nil
	}
	return []string{relationship}
}

// holderGroup holds the ordered candidates for a value (or a pair of values) at one instant. Matches outside reach never
// compete for a place in the visible prefix. For Beyond only one witness per environment and type is needed.
type holderGroup struct {
	visible []*keyInterval
	outside map[typeKey]*keyInterval
}

func (g *holderGroup) add(entry *keyInterval, visible bool) {
	if visible {
		g.visible = append(g.visible, entry)
		return
	}
	if g.outside == nil {
		g.outside = make(map[typeKey]*keyInterval)
	}
	g.outside[typeKey{environment: entry.holder.Environment, typ: entry.holder.Type}] = entry
}

func (r *Reference) sortHolders(group *holderGroup) {
	slices.SortFunc(group.visible, func(a, b *keyInterval) int {
		if r.is(mutFanOutNameFirst) {
			return strings.Compare(a.holder.Name, b.holder.Name)
		}
		return compareRefs(a.holder, b.holder)
	})
	if r.is(mutFanOutLastHolders) {
		slices.Reverse(group.visible)
	}
}

// selected returns a bounded prefix before any edges or agreement intervals are built. The caller excludes self.
func (r *Reference) selected(scope *linkScope, rule *graphhistory.KeyLinkRule, here graphhistory.Ref, group *holderGroup) []*keyInterval {
	prefix := group.visible
	const bound = graphhistory.MaxLinksPerReference
	if scope != nil && len(prefix) > bound && !r.is(mutFanOutUncapped) && (rule.Join == graphhistory.JoinReference || !r.is(mutFanOutSkipsSymmetric)) {
		except := here
		size := bound
		if slices.ContainsFunc(prefix[:bound], func(held *keyInterval) bool { return held.holder == here }) {
			size++
			except = prefix[bound].holder
		}
		if r.wantedLocked(scope.told, rule.Relationship) {
			scope.report.cut(rule.Name, group, except)
		}
		prefix = prefix[:size:size]
	}
	if len(group.outside) != 0 {
		prefix = slices.AppendSeq(slices.Clip(prefix), maps.Values(group.outside))
	}
	return prefix
}

// noteBeyondLocked tells the report of a link that keys made between the resource of a walk and one that the list leaves out, when the read asks to be told them. A link that a
// resource declared as an edge is never told, unless the reference is broken to tell it.
func (r *Reference) noteBeyondLocked(spec *walkSpec, e *edge, near, far graphhistory.Ref) {
	asked := spec.beyond || r.is(mutBeyondUnasked)
	if spec.peek || !asked || r.is(mutBeyondIgnored) || (e.join == "" && !r.is(mutBeyondDeclaredEdges)) {
		return
	}
	told := graphhistory.BeyondLink{Kind: "", Rule: "", Strength: "", Environment: far.Environment, Type: far.Type}
	if e.via != nil {
		told.Kind, told.Rule, told.Strength = e.via.Kind, e.via.Rule, e.via.Strength
	}
	if spec.report.beyond == nil {
		spec.report.beyond = make(map[graphhistory.Ref]map[graphhistory.BeyondLink]struct{})
	}
	if spec.report.beyond[near] == nil {
		if r.is(mutBeyondOneNode) && len(spec.report.beyond) > 0 {
			return
		}
		spec.report.beyond[near] = make(map[graphhistory.BeyondLink]struct{})
	}
	spec.report.beyond[near][told] = struct{}{}
}

// danglingLocked counts, by rule, the references of the resources of a neighbourhood that a rule of references joins and that no resource the read may see holds the value of at the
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
			rule, joins := r.ruleBy.references[ruleKey{kind: mine.key.Kind, relationship: mine.key.Relationship}]
			if !joins || !r.follows(spec.cache, &rule, spec.relationships) || r.heldElsewhereLocked(spec, ref, mine) {
				continue
			}
			name := rule.Name
			if r.is(mutDanglingByKind) {
				name = rule.Kind
			}
			counts[name]++
		}
	}
	dangling := make([]graphhistory.DanglingCount, 0, len(counts))
	for _, rule := range slices.Sorted(maps.Keys(counts)) {
		dangling = append(dangling, graphhistory.DanglingCount{Rule: rule, Count: counts[rule]})
	}
	return dangling
}

// heldElsewhereLocked reports whether another resource holds, at the instant, the value that a reference of a resource refers to, and the read may see it.
func (r *Reference) heldElsewhereLocked(spec *walkSpec, here graphhistory.Ref, reference *keyInterval) bool {
	scope := linkScope{at: spec.at, allow: spec.allow, relationships: spec.relationships, report: nil, beyond: spec.beyond, sign: 0}
	group := &r.keyMatchesLocked(spec.cache, &scope, reference).holders
	return len(group.visible) > 1 || (len(group.visible) == 1 && group.visible[0].holder != here) ||
		((spec.beyond || r.is(mutDanglingIgnoresReach)) && len(group.outside) > 0)
}
