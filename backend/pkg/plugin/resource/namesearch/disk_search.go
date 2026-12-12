package namesearch

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

// DiskSearchPartition describes one authorized acquisition. Its rows share
// the exact Plugin, Connection and NavigationKind; the row scope can vary.
// The caller must authorize the partition before passing it to Search.
type DiskSearchPartition struct {
	ID             uint64
	Route          HostContext // Scope is ignored; use Query.HostContext to prefer a scope.
	NavigationKind string
}

// DiskSearchOptions applies row restrictions before choosing the best hits.
// Allow executes only for matching rows, inside View. It must not reenter the store.
type DiskSearchOptions struct {
	Partitions []DiskSearchPartition
	ExactName  string // Optional byte-exact native name or ID.
	Allow      func(partition uint64, row DiskRow) bool
}

// DiskMatch retains rank and the evidence that earned it in the same snapshot.
type DiskMatch struct {
	Hit       Hit
	Partition uint64
	Row       uint64
	Evidence  DiskRow
}

// DiskResult contains the best distinct addresses, not one hit per acquisition.
// Limited reports incomplete rank traversal, not the ordinary top-K limit.
// The caller separately accounts for incomplete acquisition or expired proof.
type DiskResult struct {
	Hits          []DiskMatch
	Limited       bool
	Examined      int
	NameWordCount int
}

const (
	diskMaxPostingOps = 32 * 1024
	diskMaxRowReads   = 4 * 1024
	diskGramAnchors   = 12
	diskVisitedInline = 32
	diskSeenInitial   = 2 * diskVisitedInline
)

// Search ranks indexed rows in the authorized partitions without collecting
// their candidate IDs. Better text tiers and affinities precede lower ones.
// A posting's static rank bounds all its remaining candidates, except when a
// baseline query uses signals. If proof would require more cursor operations
// or row reads than the work caps, Search returns the best it saw as Limited.
func (r *DiskRead) Search(ctx context.Context, q Query, options DiskSearchOptions) (DiskResult, error) {
	p := compileQueryScoped(q, len(options.Partitions) != 0)
	var out DiskResult
	out.Limited, out.NameWordCount = p.limited || ctx.Err() != nil, p.nameWords
	if !p.valid || len(options.Partitions) == 0 {
		return out, nil
	}
	var s diskRanker
	s.read, s.ctx, s.plan, s.options = r, ctx, &p, options
	s.top.limit = p.limit
	if options.ExactName != "" {
		name, ok := normalizedName(options.ExactName)
		if !ok {
			return out, nil
		}
		s.exactName = diskLiteral{name: name, exact: true}
		s.filters = append(s.filters, diskTextKey(diskRawNameGroup, options.ExactName))
	}
	for _, f := range p.filters {
		s.filters = append(s.filters, diskFacetKey(f.field, f.value))
	}
	s.prepareLanes()
	s.run()
	if s.err != nil {
		return DiskResult{}, s.err
	}
	out.Hits = s.top.result()
	out.Limited = out.Limited || s.stopped || ctx.Err() != nil
	out.Examined = s.examined
	return out, nil
}

type diskLane struct {
	partition uint64
	posts     *bolt.Bucket
	need      [fieldCount + 1]string
	avoid     [fieldCount + 1]string
	affinity  uint8
	ordered   bool
}

type diskRanker struct {
	read      *DiskRead
	ctx       context.Context
	plan      *queryPlan
	options   DiskSearchOptions
	filters   []string
	exactName diskLiteral
	lanes     []diskLane
	top       diskTop
	tier      Tier
	probes    int
	visited   [diskVisitedInline]diskRowRef
	seen      map[diskRowRef]struct{}
	rowReads  int
	examined  int
	stopped   bool
	err       error
}

func (s *diskRanker) prepareLanes() {
	if s.ctx.Err() != nil {
		s.stopped = true
		return
	}
	p := s.plan
	var scopeKey string
	if p.host.Scope != "" {
		scopeKey = diskTextKey(diskScopeGroup, p.host.Scope)
	}
	for _, partition := range s.options.Partitions {
		if s.stopped {
			return
		}
		if p.plugin != "" && p.plugin != partition.Route.Plugin {
			continue
		}
		posts := s.read.postings(partition.ID)
		if posts == nil || !s.hasGroups(posts, s.filters) {
			continue
		}
		var lane diskLane
		lane.partition, lane.posts, lane.ordered = partition.ID, posts, true
		if p.profile != HostContextProfile {
			s.addBaselineLanes(lane)
			continue
		}
		route := partition.Route
		route.Scope = ""
		lane.affinity = p.hostAffinity(route, partition.NavigationKind)
		if scopeKey != "" && p.host.affinity(route) != 0 && s.hasGroup(posts, scopeKey) {
			scoped := lane
			route.Scope = p.host.Scope
			scoped.affinity = p.hostAffinity(route, partition.NavigationKind)
			scoped.need[0] = scopeKey
			s.lanes = append(s.lanes, scoped)
			lane.avoid[0] = scopeKey
		}
		s.lanes = append(s.lanes, lane)
	}
	slices.SortStableFunc(s.lanes, func(a, b diskLane) int { return cmp.Compare(b.affinity, a.affinity) })
}

func (s *diskRanker) addBaselineLanes(lane diskLane) {
	signals := s.hasGroup(lane.posts, diskSignalsGroup)
	var preferences [fieldCount]string
	count := 0
	for f, value := range s.plan.context {
		if value != "" {
			group := diskFacetKey(field(f), value)
			if s.hasGroup(lane.posts, group) {
				preferences[count] = group
				count++
			}
		}
	}
	for mask := range 1 << count {
		current := lane
		for at, group := range preferences[:count] {
			if mask&(1<<at) != 0 {
				current.need[at] = group
				current.affinity++
			} else {
				current.avoid[at] = group
			}
		}
		if signals {
			withSignals := current
			withSignals.ordered = false
			withSignals.need[fieldCount] = diskSignalsGroup
			s.lanes = append(s.lanes, withSignals)
			current.avoid[fieldCount] = diskSignalsGroup
		}
		s.lanes = append(s.lanes, current)
	}
}

func (s *diskRanker) run() {
	p := s.plan
	if p.primary.literal == "" {
		s.tier = ContextOnly
		s.stage(&p.primary, ContextOnly, false)
		return
	}
	for _, tier := range [...]Tier{Exact, NamePrefix, TokenPhrase, AllTokens, Substring, Typo} {
		s.tier = tier
		s.stage(&p.primary, tier, false)
		if p.implied != "" && priority(tier) >= phrasePriority {
			if tier == TokenPhrase {
				// Literal exact and prefix become phrases with an implied facet.
				s.stage(&p.alternate, NamePrefix, true)
			}
			s.stage(&p.alternate, tier, true)
		}
		if s.stopped || s.top.complete(tier) {
			return
		}
	}
}

func (s *diskRanker) stage(n *needle, tier Tier, implied bool) {
	if s.stopped {
		return
	}
	var keys [maxTerms + diskGramAnchors]string
	pattern, possible := diskPatternFor(n, tier, keys[:0])
	if !possible {
		return
	}
	var impliedGroups [fieldCount]string
	impliedCount := 1
	if implied {
		impliedCount = int(fieldCount)
		for f := range impliedGroups {
			impliedGroups[f] = diskFacetKey(field(f), s.plan.implied)
		}
	}
	for at := range s.lanes {
		lane := &s.lanes[at]
		if s.stopped || !s.competitive(lane, nil) {
			return // Remaining lanes have no better affinity.
		}
		s.visitStage(lane, n, tier, pattern, impliedGroups[:impliedCount])
	}
}

func (s *diskRanker) visitStage(lane *diskLane, n *needle, tier Tier, pattern diskStagePattern, facets []string) {
	for _, facet := range facets {
		if s.stopped {
			return
		}
		if facet != "" && !s.hasGroup(lane.posts, facet) {
			continue
		}
		switch {
		case tier == Typo:
			s.typo(lane, n, facet)
		case pattern.tailPrefix != "":
			s.visitTokenPrefix(lane, pattern.groups, len(n.terms)-1, pattern.tailPrefix, facet)
		default:
			s.visit(lane, pattern.groups, pattern.literal, facet)
		}
	}
}

type diskStagePattern struct {
	literal    diskLiteral
	groups     []string
	tailPrefix string
}

func diskPatternFor(n *needle, tier Tier, keys []string) (diskStagePattern, bool) {
	var pattern diskStagePattern
	switch tier {
	case Exact:
		keys = append(keys, diskNameKey(n.literal, utf8.RuneCountInString(n.literal)))
		pattern.groups = keys
	case NamePrefix:
		pattern.literal.name = n.literal
		if len(n.literal) > diskRankNameBytes {
			pattern.groups = diskSubstringGroups(keys, n.literal)
		}
	case TokenPhrase, AllTokens:
		if len(n.terms) == 0 {
			return pattern, false
		}
		pattern.groups, pattern.tailPrefix = diskTokenGroups(keys, n.terms, tier == AllTokens)
	case Substring:
		pattern.groups = diskSubstringGroups(keys, n.literal)
	case Typo:
		return pattern, n.editable != 0
	case ContextOnly:
	}
	return pattern, true
}

func diskTokenGroups(keys, terms []string, prefixLast bool) ([]string, string) {
	whole := len(terms)
	if prefixLast {
		whole--
	}
	for _, term := range terms[:whole] {
		keys = append(keys, diskTextKey(diskTermGroup, term))
	}
	if !prefixLast {
		return keys, ""
	}
	term := terms[whole]
	prefix := diskWordPrefix(term)
	keys = append(keys, diskTextKey(diskTermPrefixGroup, prefix))
	if len(prefix) == len(term) {
		return keys, ""
	}
	return diskSubstringGroups(keys, term), term
}

func diskSubstringGroups(dst []string, text string) []string {
	length := utf8.RuneCountInString(text)
	width := min(trigramWidth, length)
	count := length - width + 1
	anchors := min(count, diskGramAnchors)
	at, picked := 0, 0
	for gram := range grams(text, width, width) {
		if at == picked*(count-1)/max(1, anchors-1) {
			dst = appendDiskGroup(dst, diskGramKey(gram))
			picked++
		}
		at++
	}
	return dst
}

func (s *diskRanker) competitive(lane *diskLane, suffix []byte) bool {
	if len(s.top.hits) != s.top.limit {
		return true
	}
	worst := s.top.hits[0].Hit
	if s.tier != worst.Tier {
		return priority(s.tier) < priority(worst.Tier)
	}
	if lane.affinity != worst.rank.context {
		return lane.affinity > worst.rank.context
	}
	if suffix == nil || !lane.ordered {
		return true
	}
	if signals := worst.rank.signals; signals.Usage != 0 || signals.UpdatedAt != 0 {
		return signals.Usage == 0 && signals.UpdatedAt < 0
	}
	return bytes.Compare(suffix[:len(suffix)-diskRowKeyBytes], s.top.bound) <= 0
}

func (s *diskRanker) step() bool {
	if s.stopped || s.probes == diskMaxPostingOps || s.probes%cancelCheckEvery == 0 && s.ctx.Err() != nil {
		s.stopped = true
		return false
	}
	s.probes++
	return true
}

type diskRowRef struct {
	partition, row uint64
}

// Different posting stages may lead to the same proof. The first visit
// scores its best tier, so subsequent visits consume no row-read budget.
func (s *diskRanker) firstVisit(ref diskRowRef) bool {
	if s.rowReads < len(s.visited) {
		if slices.Contains(s.visited[:s.rowReads], ref) {
			return false
		}
		s.visited[s.rowReads] = ref
		return true
	}
	if s.seen == nil {
		s.seen = make(map[diskRowRef]struct{}, diskSeenInitial)
		for _, old := range s.visited {
			s.seen[old] = struct{}{}
		}
	}
	if _, exists := s.seen[ref]; exists {
		return false
	}
	s.seen[ref] = struct{}{}
	return true
}

func (s *diskRanker) score(lane *diskLane, row uint64) {
	if !s.firstVisit(diskRowRef{partition: lane.partition, row: row}) {
		return
	}
	if s.rowReads == diskMaxRowReads {
		s.stopped = true
		return
	}
	s.rowReads++
	d, found, err := s.read.Row(lane.partition, row)
	if err != nil {
		s.err, s.stopped = err, true
		return
	}
	if !found || s.options.ExactName != "" && d.Document.Name != s.options.ExactName {
		return
	}
	e, ok := prepare(d.Document, nil)
	if !ok || !s.plan.accept(&e, d.Document.Plugin) {
		return
	}
	s.examined++
	affinity := s.plan.hostAffinity(documentHostContext(&d.Document), e.navigationKind)
	hit, matched := s.plan.rank(&e, affinity)
	if !matched || s.options.Allow != nil && !s.options.Allow(lane.partition, d) {
		return
	}
	s.top.add(DiskMatch{Hit: hit, Partition: lane.partition, Row: row, Evidence: d})
}
