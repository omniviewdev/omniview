package namesearch

import (
	"context"
	"slices"
	"unicode/utf8"
)

const (
	maxCandidates    = 4096
	maxPostingVisits = 32768
	smallScope       = 256
	cancelCheckEvery = 64
)

// SearchContext finds the best matches, stopping when no remaining tier can
// improve top-K or a work bound is reached. A canceled search is incomplete.
func (i *Index) SearchContext(ctx context.Context, q Query) Result {
	if ctx.Err() != nil {
		return emptyResult(true, 0)
	}
	p := compileQuery(q)
	if !p.valid {
		return emptyResult(p.limited || ctx.Err() != nil, p.nameWords)
	}

	i.mu.RLock()
	defer i.mu.RUnlock()
	if ctx.Err() != nil {
		return emptyResult(true, p.nameWords)
	}
	var r retrieval
	r.index, r.plan, r.ctx = i, &p, ctx
	r.out.limit, r.tier = p.limit, ContextOnly
	for n, f := range p.filters {
		list := i.facets[f]
		if list == nil {
			return emptyResult(p.limited || ctx.Err() != nil, p.nameWords)
		}
		r.filterLists[n] = list
		r.scope = smaller(r.scope, list)
	}
	if p.plugin != "" {
		r.pluginFilter = i.exactFacet(pluginField, p.plugin)
		if list := r.pluginFilter.include.list; list != nil {
			r.scope = smaller(r.scope, list)
		} else {
			return emptyResult(p.limited || ctx.Err() != nil, p.nameWords)
		}
	}
	r.preparePreference()
	switch {
	case p.primary.literal == "" && r.scope == nil:
		i.names.walk(func(list *posting) bool {
			return r.visit(list, false)
		})
	case p.primary.literal == "" || r.scope != nil && r.scope.size() <= smallScope:
		r.visit(r.scope, false)
	default:
		r.search()
	}
	return r.out.result(p.limited || r.stopped || ctx.Err() != nil, p.nameWords)
}

type retrieval struct {
	index        *Index
	plan         *queryPlan
	ctx          context.Context
	out          collector
	scope        *posting
	filterLists  [2 * fieldCount]*posting
	pluginFilter exactFacet
	preferred    [fieldCount]*posting
	route        preferredRoute
	kinds        preferredKinds
	implied      [fieldCount]*posting
	frontier     []rankCursor
	seen         visitedSlots
	tier         Tier
	steps        int
	stopped      bool
}

func (r *retrieval) preparePreference() {
	if r.plan.profile == HostContextProfile {
		if host := r.plan.host; host.hasRoute() {
			first := r.index.exactFacet(pluginField, host.Plugin)
			second := r.index.exactFacet(connectionField, host.Connection)
			if first.include.list.size() > second.include.list.size() {
				first, second = second, first
			}
			r.route = preferredRoute{
				first: first, second: second, scope: r.index.exactFacet(namespaceField, host.Scope),
				active:     postingProbe{list: r.index.navigationKinds[r.plan.activeKind], nextWord: 0},
				activeRank: kindRank(r.plan.kindPriorities[r.plan.activeKind]),
			}
		}
		for kind, priority := range r.plan.kindPriorities {
			if list := r.index.navigationKinds[kind]; list != nil {
				r.kinds.add(list, priority)
			}
		}
		return
	}
	for f, preferred := range r.plan.context {
		if preferred != "" {
			r.preferred[f] = r.index.facets[facetKey{field(f), foldedSpelling, preferred}]
		}
	}
}

func (r *retrieval) search() {
	p := r.plan
	impliedSize := r.prepareImplied()
	for _, tier := range [...]Tier{Exact, NamePrefix, TokenPhrase, AllTokens, Substring, Typo} {
		r.tier = tier
		if !r.stage(&p.primary, tier, false) || !r.searchImplied(tier, impliedSize) || r.out.complete(tier) {
			return
		}
	}
}

func (r *retrieval) prepareImplied() int {
	value := r.plan.implied
	if value == "" {
		return 0
	}
	size := 0
	for f := range r.implied {
		r.implied[f] = r.index.facets[facetKey{field(f), foldedSpelling, value}]
		size += r.implied[f].size()
	}
	return size
}

func (r *retrieval) searchImplied(tier Tier, size int) bool {
	if size == 0 || priority(tier) < priority(TokenPhrase) {
		return true
	}
	if size <= smallScope {
		// The first pass can score the entire implied scope across all tiers.
		if tier == TokenPhrase {
			for _, list := range r.implied {
				if !r.visit(list, false) {
					return false
				}
			}
		}
		return true
	}
	alt := &r.plan.alternate
	// An exact or name-prefix match with an implied facet ranks as a phrase.
	if tier == TokenPhrase && (!r.stage(alt, Exact, true) || !r.stage(alt, NamePrefix, true)) {
		return false
	}
	return r.stage(alt, tier, true)
}

func (r *retrieval) stage(n *needle, tier Tier, implied bool) bool {
	switch tier {
	case Exact:
		return r.visit(r.index.names.get(n.literal), implied)
	case NamePrefix:
		return r.visitPrefix(r.index.names.withPrefix(n.literal), implied, nil)
	case TokenPhrase:
		return r.visit(r.termAnchor(n.terms), implied)
	case AllTokens:
		return r.allTokens(n.terms, implied)
	case Substring:
		return r.visit(r.gramAnchor(n.literal), implied)
	case Typo:
		return r.typo(n, implied)
	case ContextOnly:
		// Context-only queries have no text stage.
	}
	return true
}

func (r *retrieval) allTokens(terms []string, implied bool) bool {
	if len(terms) == 0 {
		return true
	}
	last := len(terms) - 1
	prefix := r.index.terms.withPrefix(terms[last])
	if prefix == nil {
		return true
	}
	var exact *posting
	if last != 0 {
		exact = r.termAnchor(terms[:last])
		if exact == nil {
			return true
		}
		// Every match requires an earlier whole term and a final prefix.
		// Drive from the cheaper side, including unique trailing serials.
		if prefix.cover() == nil && r.driver(exact).size() <= prefix.weight {
			return r.visit(exact, implied)
		}
	}
	return r.visitPrefix(prefix, implied, exact)
}

func (r *retrieval) visitPrefix(node *radix, implied bool, exact *posting) bool {
	if node == nil {
		return true
	}
	if p := node.cover(); p != nil {
		if exact != nil && exact.size() < p.size() {
			p, exact = exact, p
		}
		return r.visitMatching(p, implied, requirePosting(exact))
	}
	return node.walk(func(p *posting) bool {
		return r.visitMatching(p, implied, requirePosting(exact))
	})
}

func (r *retrieval) termAnchor(terms []string) *posting {
	var anchor *posting
	for _, term := range terms {
		p := r.index.terms.get(term)
		if p == nil {
			return nil
		}
		anchor = smaller(anchor, p)
	}
	return anchor
}

func (r *retrieval) gramAnchor(text string) *posting {
	width := min(trigramWidth, utf8.RuneCountInString(text))
	var anchor *posting
	for g := range grams(text, width, width) {
		p := r.index.grams[g]
		if p == nil {
			return nil
		}
		anchor = smaller(anchor, p)
	}
	return anchor
}

func (r *retrieval) typo(n *needle, implied bool) bool {
	if n.editable == 0 {
		return true
	}
	if len(n.terms) == 1 {
		var probe postingMatch
		probe.grams = r.typoGrams(n.terms[0])
		return r.visitTypo(probe, implied)
	}

	// Only one term can differ. Intersect a guaranteed exact term with the
	// union of the changed term's gram anchors before scoring a candidate.
	var lists [maxTerms]*posting
	var used [maxTerms]postingMatch
	for at, term := range n.terms {
		lists[at] = r.index.terms.get(term)
	}
	count := 0
	for edited := range n.terms {
		if n.editable&(1<<edited) == 0 {
			continue
		}
		anchor := typoAnchor(lists[:len(n.terms)], edited)
		if anchor == nil {
			continue
		}
		probe := postingMatch{required: anchor, grams: r.typoGrams(n.terms[edited])}
		if slices.Contains(used[:count], probe) {
			continue
		}
		used[count] = probe
		count++
		if !r.visitTypo(probe, implied) {
			return false
		}
	}
	return true
}

func typoAnchor(lists []*posting, edited int) *posting {
	var anchor *posting
	for at, p := range lists {
		if at == edited {
			continue
		}
		if p == nil {
			return nil
		}
		anchor = smaller(anchor, p)
	}
	return anchor
}

type gramPair [2]*posting

func (g gramPair) size() int {
	return g[0].size() + g[1].size()
}

// A candidate can require one posting and the union of two gram postings.
type postingMatch struct {
	required *posting
	grams    gramPair
}

func requirePosting(p *posting) postingMatch {
	var match postingMatch
	match.required = p
	return match
}

func (m postingMatch) accepts(slot uint32) bool {
	return (m.required == nil || m.required.has(slot)) &&
		(m.grams == (gramPair{}) || m.grams[0] != nil && m.grams[0].has(slot) ||
			m.grams[1] != nil && m.grams[1].has(slot))
}

func (m postingMatch) restrict(block uint32, mask uint64) uint64 {
	if m.required != nil {
		mask &= m.required.blockMask(block)
	}
	if m.grams != (gramPair{}) {
		mask &= m.grams[0].blockMask(block) | m.grams[1].blockMask(block)
	}
	return mask
}

func (r *retrieval) typoGrams(term string) gramPair {
	var head2, head3, tail uint64
	length := 0
	for _, ch := range term {
		tail = rollGram(tail, ch)
		length++
		switch length {
		case bigramWidth:
			head2 = tail
		case trigramWidth:
			head3 = tail
		}
	}
	pair := func(head, tail uint64) gramPair {
		a, b := r.index.grams[head], r.index.grams[tail]
		if a == b {
			b = nil
		}
		if a.size() > b.size() {
			a, b = b, a
		}
		return gramPair{a, b}
	}
	tail2, tail3 := tail&gramMask(bigramWidth), tail&gramMask(trigramWidth)
	// Leave at least one rune between the anchors. Even an adjacent
	// transposition cannot touch both. Six runes allow either 2/3 split.
	switch length {
	case minTypoRunes:
		return pair(head2, tail2)
	case bigramWidth + trigramWidth + 1:
		a, b := pair(head3, tail2), pair(head2, tail3)
		if a.size() <= b.size() {
			return a
		}
		return b
	default:
		return pair(head3, tail3)
	}
}

func (r *retrieval) visitTypo(probe postingMatch, implied bool) bool {
	grams := probe.grams
	if grams == (gramPair{}) {
		return true
	}
	if probe.required != nil && r.driver(probe.required).size() <= grams.size() {
		p := probe.required
		probe.required = nil
		return r.visitMatching(p, implied, probe)
	}
	probe.grams = gramPair{}
	return r.visitMatching(grams[0], implied, probe) && r.visitMatching(grams[1], implied, probe)
}

func smaller(a, b *posting) *posting {
	if a == nil || b.size() < a.size() {
		return b
	}
	return a
}

func (r *retrieval) visit(p *posting, implied bool) bool {
	return r.visitMatching(p, implied, requirePosting(nil))
}

func (r *retrieval) driver(p *posting) *posting {
	if r.scope != nil && r.scope.size() < p.size() {
		return r.scope
	}
	return p
}

func (r *retrieval) visitMatching(p *posting, implied bool, match postingMatch) bool {
	if p == nil {
		return true
	}
	driver := r.driver(p)
	// An unscoped, policy-only search has no indexable constraint. Walk it
	// directly instead of paying for ordered traversal of opaque rejections.
	if driver.size() >= rankedAt && (r.plan.primary.literal != "" || r.scope != nil) {
		return r.visitRanked(driver, p, implied, match)
	}
	return driver.visit(func(slot uint32) bool {
		if !r.step() {
			return false
		}
		if driver != p && !p.has(slot) || !match.accepts(slot) {
			return true
		}
		return r.score(slot, implied)
	})
}

func (r *retrieval) step() bool {
	if r.steps == maxPostingVisits || r.steps&(cancelCheckEvery-1) == 0 && r.ctx.Err() != nil {
		r.stopped = true
		return false
	}
	r.steps++
	return true
}

func (r *retrieval) score(slot uint32, implied bool) bool {
	e := &r.index.entries[slot]
	if implied && !e.hasFacet(r.plan.implied) || r.plan.primary.literal != "" && !r.seen.add(slot) {
		return true
	}
	var route HostContext
	if r.plan.wantsRawRoute() {
		route = r.index.hostContext(slot, e)
	}
	if !r.plan.accept(e, route.Plugin) {
		return true
	}
	if r.out.examined == maxCandidates {
		r.stopped = true
		return false
	}
	r.out.score(r.plan, e, r.plan.hostAffinity(route, e.navigationKind))
	return true
}

// Small queries avoid allocating a candidate deduplication map.
type visitedSlots struct {
	inline [16]uint32
	n      int
	large  map[uint32]struct{}
}

func (s *visitedSlots) add(slot uint32) bool {
	if s.large == nil {
		if slices.Contains(s.inline[:s.n], slot) {
			return false
		}
		if s.n < len(s.inline) {
			s.inline[s.n] = slot
			s.n++
			return true
		}
		s.large = make(map[uint32]struct{}, len(s.inline)+1)
		for _, id := range s.inline {
			s.large[id] = struct{}{}
		}
	}
	if _, ok := s.large[slot]; ok {
		return false
	}
	s.large[slot] = struct{}{}
	return true
}
