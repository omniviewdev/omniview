package namesearch

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"unicode/utf8"
)

type ranking struct {
	context   uint8
	signals   Signals
	length    int
	name      string
	stableKey string
}

// Compare orders hits from the same query by tier, affinity (route, scope,
// active kind, kind priority for the host), profile signals, name length,
// folded name, stable key, then ID.
func Compare(a, b Hit) int {
	if n := cmp.Compare(priority(a.Tier), priority(b.Tier)); n != 0 {
		return n
	}
	if n := cmp.Compare(b.rank.context, a.rank.context); n != 0 {
		return n
	}
	return compareTies(a, b)
}

func compareEntries(a, b *entry, profile Profile) int {
	return compareTies(a.hit("", 0, profile), b.hit("", 0, profile))
}

func compareTies(a, b Hit) int {
	if n := cmp.Compare(b.rank.signals.Usage, a.rank.signals.Usage); n != 0 {
		return n
	}
	if n := cmp.Compare(b.rank.signals.UpdatedAt, a.rank.signals.UpdatedAt); n != 0 {
		return n
	}
	if n := cmp.Compare(a.rank.length, b.rank.length); n != 0 {
		return n
	}
	if n := strings.Compare(a.rank.name, b.rank.name); n != 0 {
		return n
	}
	if n := strings.Compare(a.rank.stableKey, b.rank.stableKey); n != 0 {
		return n
	}
	return strings.Compare(a.ID, b.ID)
}

const (
	exactPriority = iota
	prefixPriority
	phrasePriority
	tokensPriority
	substringPriority
	typoPriority
	contextPriority
	unmatchedPriority
)

func priority(t Tier) int {
	switch t {
	case Exact:
		return exactPriority
	case NamePrefix:
		return prefixPriority
	case TokenPhrase:
		return phrasePriority
	case AllTokens:
		return tokensPriority
	case Substring:
		return substringPriority
	case Typo:
		return typoPriority
	case ContextOnly:
		return contextPriority
	default:
		return unmatchedPriority
	}
}

func (p *queryPlan) rank(e *entry, affinity uint8) (Hit, bool) {
	tier := matchText(e, &p.primary)
	if p.implied != "" && priority(tier) > priority(TokenPhrase) && e.hasFacet(p.implied) {
		alt := matchText(e, &p.alternate)
		if alt == Exact || alt == NamePrefix {
			alt = TokenPhrase
		}
		if priority(alt) < priority(tier) {
			tier = alt
		}
	}
	if tier == "" {
		var noHit Hit
		return noHit, false
	}
	if p.profile != HostContextProfile {
		// Baseline counts folded facets independently. Host affinity has
		// already been computed from the byte-exact route, without aliases.
		for f, preferred := range p.context {
			if preferred != "" && e.has(field(f), preferred) {
				affinity++
			}
		}
	}
	return e.hit(tier, affinity, p.profile), true
}

func (e *entry) hit(tier Tier, affinity uint8, profile Profile) Hit {
	var signals Signals
	if profile != HostContextProfile {
		signals = e.signals
	}
	return Hit{
		ID:   e.id,
		Tier: tier,
		rank: ranking{context: affinity, signals: signals, length: e.length, name: e.name, stableKey: e.stableKey},
	}
}

const (
	hostRouteAffinity = 1
	hostScopeAffinity = 2
)

// Pack host affinity in order of significance. One step in a higher
// component outweighs every combination of the lower components.
const (
	hostRouteRankWeight = 8
	hostKindRankWeight  = 4
	kindRankLow         = 0
	kindRankNormal      = 1
	kindRankHigh        = 2
)

func kindRank(priority KindPriority) uint8 {
	switch priority {
	case LowKindPriority:
		return kindRankLow
	case HighKindPriority:
		return kindRankHigh
	default:
		return kindRankNormal
	}
}

func (p *queryPlan) wantsRawRoute() bool {
	return p.host.hasRoute() || p.plugin != ""
}

func (p *queryPlan) hostAffinity(raw HostContext, kind string) uint8 {
	if p.profile != HostContextProfile {
		return 0
	}
	var route uint8
	if p.host.hasRoute() {
		route = p.host.affinity(raw)
	}
	affinity := route * hostRouteRankWeight
	if kind == "" {
		return affinity + kindRankNormal
	}
	if route != 0 && p.activeKind == kind {
		affinity += hostKindRankWeight
	}
	if route != 0 || p.plugin != "" {
		return affinity + kindRank(p.kindPriorities[kind])
	}
	return affinity + kindRankNormal
}

func (h HostContext) hasRoute() bool {
	return h.Plugin != "" && h.Connection != ""
}

func (h HostContext) affinity(raw HostContext) uint8 {
	if h.Plugin != raw.Plugin || h.Connection != raw.Connection {
		return 0
	}
	if h.Scope != "" && h.Scope == raw.Scope {
		return hostScopeAffinity
	}
	return hostRouteAffinity
}

func matchText(e *entry, n *needle) Tier {
	switch {
	case n.literal == "":
		return ContextOnly
	case e.name == n.literal:
		return Exact
	case strings.HasPrefix(e.name, n.literal):
		return NamePrefix
	case len(n.terms) != 0 && len(n.terms) <= len(e.terms):
		if phrase(e.terms, n.terms) {
			return TokenPhrase
		}
		if allTerms(e.terms, n.terms) {
			return AllTokens
		}
	}
	if strings.Contains(e.name, n.literal) {
		return Substring
	}
	if n.editable != 0 {
		if len(n.terms) == 1 && n.literal == n.terms[0] && oneEdit(e.name, n.literal) {
			return Typo
		}
		if typoPhrase(e.terms, n) {
			return Typo
		}
	}
	return ""
}

func phrase(terms, query []string) bool {
	for start := 0; start+len(query) <= len(terms); start++ {
		if slices.Equal(terms[start:start+len(query)], query) {
			return true
		}
	}
	return false
}

func allTerms(terms, query []string) bool {
	last := len(query) - 1
	var matched uint32
	complete := uint32(1)<<len(query) - 1
	for _, term := range terms {
		found := false
		for at, want := range query[:last] {
			if matched&(1<<at) == 0 && term == want {
				matched |= 1 << at
				found = true
				break
			}
		}
		if !found && matched&(1<<last) == 0 && strings.HasPrefix(term, query[last]) {
			matched |= 1 << last
		}
		if matched == complete {
			return true
		}
	}
	return false
}

func typoPhrase(terms []string, query *needle) bool {
	for start := 0; start+len(query.terms) <= len(terms); start++ {
		edited, valid := false, true
		for at, want := range query.terms {
			term := terms[start+at]
			if term == want {
				continue
			}
			if edited || query.editable&(1<<at) == 0 || !oneEdit(term, want) {
				valid = false
				break
			}
			edited = true
		}
		if valid && edited {
			return true
		}
	}
	return false
}

// After removing the common prefix, one edit must touch the first rune.
// Comparing suffix slices verifies the edit without allocating rune arrays.
func oneEdit(a, b string) bool {
	for a != "" && b != "" {
		ar, aw := utf8.DecodeRuneInString(a)
		br, bw := utf8.DecodeRuneInString(b)
		if ar == br {
			a, b = a[aw:], b[bw:]
			continue
		}
		at, bt := a[aw:], b[bw:]
		if at == bt || at == b || a == bt {
			return true
		}
		an, anw := utf8.DecodeRuneInString(at)
		bn, bnw := utf8.DecodeRuneInString(bt)
		return anw != 0 && bnw != 0 && an == br && bn == ar && at[anw:] == bt[bnw:]
	}
	rest := a
	if rest == "" {
		rest = b
	}
	_, width := utf8.DecodeRuneInString(rest)
	return width != 0 && width == len(rest)
}

// Select exhaustively ranks distinct candidates from another retrieval engine.
// It uses the same filters and ranking as Search but does not bound traversal.
func Select(q Query, candidates iter.Seq[Document]) Result {
	p := compileQuery(q)
	if !p.valid {
		return emptyResult(p.limited, p.nameWords)
	}
	var out collector
	out.limit = p.limit
	for d := range candidates {
		e, ok := prepare(d, nil)
		if !ok {
			continue
		}
		route := documentHostContext(&d)
		if p.accept(&e, route.Plugin) {
			out.score(&p, &e, p.hostAffinity(route, e.navigationKind))
		}
	}
	return out.result(p.limited, p.nameWords)
}

// SelectAnalyzed ranks previously analyzed candidates without repeating text
// normalization and tokenization. Do not modify CandidateDocument values
// returned by AnalyzeDocument before passing them here.
func SelectAnalyzed(q Query, candidates iter.Seq[CandidateDocument]) Result {
	p := compileQuery(q)
	if !p.valid {
		return emptyResult(p.limited, p.nameWords)
	}
	var out collector
	out.limit = p.limit
	for d := range candidates {
		if d.id == "" || d.Literal == "" {
			continue
		}
		e := d.entry()
		var route HostContext
		if p.wantsRawRoute() {
			route = d.hostContext(&e)
		}
		if p.accept(&e, route.Plugin) {
			out.score(&p, &e, p.hostAffinity(route, e.navigationKind))
		}
	}
	return out.result(p.limited, p.nameWords)
}

func (p *queryPlan) accept(e *entry, plugin string) bool {
	if p.plugin != "" && p.plugin != plugin {
		return false
	}
	for _, f := range p.filters {
		if !e.has(f.field, f.value) {
			return false
		}
	}
	return p.allow == nil || p.allow(e.id)
}

const heapBranching = 2

// Keep only top-K hits in a max heap (the least relevant hit is at the root).
// Compare is also the final sort and the host's cross-partition merge order.
type collector struct {
	hits     []Hit
	limit    int
	examined int
}

func (c *collector) score(p *queryPlan, e *entry, affinity uint8) {
	c.examined++
	h, ok := p.rank(e, affinity)
	if ok {
		c.add(h)
	}
}

func (c *collector) add(h Hit) {
	if len(c.hits) < c.limit {
		at := len(c.hits)
		c.hits = append(c.hits, h)
		for at > 0 {
			parent := (at - 1) / heapBranching
			if Compare(c.hits[parent], h) >= 0 {
				break
			}
			c.hits[at] = c.hits[parent]
			at = parent
		}
		c.hits[at] = h
		return
	}
	if Compare(h, c.hits[0]) >= 0 {
		return
	}
	at := 0
	for child := 1; child < len(c.hits); child = heapBranching*at + 1 {
		if other := child + 1; other < len(c.hits) && Compare(c.hits[other], c.hits[child]) > 0 {
			child = other
		}
		if Compare(h, c.hits[child]) >= 0 {
			break
		}
		c.hits[at] = c.hits[child]
		at = child
	}
	c.hits[at] = h
}

func (c *collector) complete(tier Tier) bool {
	return len(c.hits) == c.limit && priority(c.hits[0].Tier) <= priority(tier)
}

func (c *collector) result(limited bool, nameWords int) Result {
	slices.SortFunc(c.hits, Compare)
	return Result{Hits: c.hits, Limited: limited, Examined: c.examined, NameWordCount: nameWords}
}
