package graphhistorytest

import (
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// StoreEvaluator joins a scenario of the SDK's cases through a history, as the store of a provider does when it reads, and says the links that the read makes in the words of the
// cases, for linktest.Run with linktest.JoinStore. It gives the history the rules of the case, records every resource of the scenario in a history of its own, whether or not the case
// calls it live (a history has no live end: the cases that both joins must agree on are the same cases for it), tick by tick, with the keys that each carries then, at most the bound of
// the seam. It reads neighbourhoods, changes and differences at the instants of the requested ticks. The evaluator gives the history the strength mode of the read and
// withholds the values of kinds the host declares sensitive. An expectation of cuts must name one root: separate
// reads give counts, not the identities needed to take the union of the omitted holders.
func StoreEvaluator(harness Harness) linktest.Evaluator {
	return func(t testing.TB, c linktest.Case, s linktest.Scenario, e linktest.Expectation) linktest.Result {
		t.Helper()
		if e.Root == "" && len(e.Cuts) > 0 {
			t.Fatalf("%s: cuts require a root; separate read counts cannot identify distinct holders omitted across roots", c.Name)
		}
		if _, err := c.Table(); err != nil {
			t.Fatalf("the kinds of the case %q are not valid: %v", c.Name, err)
		}
		k := start(t, harness)
		k.rules(seamRules(c.Rules)...)
		last := e.At
		if e.Window != nil {
			last = e.Window.To
		}
		world := k.placeScenario(&s, last)
		world.record(k)
		return world.read(k, &c, &e)
	}
}

// seamRules gives the history exactly the joins and the agreement keys of the case.
func seamRules(rules []linktest.Rule) []graphhistory.KeyLinkRule {
	out := make([]graphhistory.KeyLinkRule, len(rules))
	for i, rule := range rules {
		out[i] = graphhistory.KeyLinkRule{
			Name: rule.Name, Join: graphhistory.KeyJoin(rule.Join), Kind: rule.Kind, With: rule.With, Agree: rule.Agree, Relationship: rule.Relationship,
			Sense: graphhistory.Sense(rule.Sense), Strength: graphhistory.KeyStrength(rule.Strength),
		}
	}
	return out
}

// scenarioWorld is a scenario that a history holds: where each resource is, and the instant of each tick.
type scenarioWorld struct {
	refs         map[string]graphhistory.Ref
	ids          map[graphhistory.Ref]string
	order        []string
	byPopulation map[graphhistory.Population][]string
	allow        []graphhistory.Population
	marks        []graphhistory.Instant
	names        map[graphhistory.Environment]string
	resources    map[string]*linktest.Resource
}

// activeKeys returns the keys that a resource carries at a tick, at most the bound of the seam.
func activeKeys(resource *linktest.Resource, tick int) []graphhistory.Key {
	var keys []graphhistory.Key
	for _, key := range resource.Keys {
		if key.Active(tick) && len(keys) < sdklink.MaxKeysPerResource {
			keys = append(keys, graphhistory.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship})
		}
	}
	return keys
}

// placeScenario maps the SDK's environment names to the provider's opaque handles in the same byte order. It also
// records the inverse map, so a BeyondLink can be translated without looking up a hidden resource.
func (k *kit) placeScenario(s *linktest.Scenario, last int) *scenarioWorld {
	k.t.Helper()
	var names []string
	for i := range s.Resources {
		resource := &s.Resources[i]
		names = append(names, resource.Environment)
		for _, key := range resource.Keys {
			last = max(last, key.From, key.Until)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	handles := make([]graphhistory.Environment, len(names))
	for i, name := range names {
		handles[i] = k.environment(name)
	}
	slices.Sort(handles)
	w := &scenarioWorld{
		refs: make(map[string]graphhistory.Ref), ids: make(map[graphhistory.Ref]string), order: nil, byPopulation: make(map[graphhistory.Population][]string), allow: nil,
		marks: make([]graphhistory.Instant, last+1), names: make(map[graphhistory.Environment]string), resources: make(map[string]*linktest.Resource),
	}
	for i, handle := range handles {
		w.names[handle] = names[i]
	}
	for i := range s.Resources {
		resource := &s.Resources[i]
		index, _ := slices.BinarySearch(names, resource.Environment)
		w.place(resource, handles[index])
	}
	return w
}

// place puts a resource in its population, inside the reach or outside it.
func (w *scenarioWorld) place(resource *linktest.Resource, environment graphhistory.Environment) {
	// Reach in an SDK scenario is per resource. Here it is per population, with an empty scope admitting every
	// scope. Give each side its own nonempty scope prefix, preserving the byte order of all visible scopes.
	scope := "visible/" + resource.Scope
	if resource.Outside {
		scope = "hidden/" + resource.Scope
	}
	population := graphhistory.Population{Environment: environment, Type: resource.Type, Scope: scope}
	at := ref(population, resource.Name)
	w.refs[resource.ID], w.ids[at], w.resources[resource.ID] = at, resource.ID, resource
	w.byPopulation[population] = append(w.byPopulation[population], resource.ID)
	if resource.Outside {
		return
	}
	w.order = append(w.order, resource.ID)
	if !slices.Contains(w.allow, population) {
		w.allow = append(w.allow, population)
	}
}

// record gives the history the resources of the scenario and, tick by tick up to the last, the keys that each carries then, and keeps an instant after each tick for the reads to be as of.
func (w *scenarioWorld) record(k *kit) {
	k.t.Helper()
	given := make(map[string][]graphhistory.Key)
	for tick := range w.marks {
		for population, ids := range w.byPopulation {
			if upserts := w.changesAt(ids, tick, given); len(upserts) > 0 {
				k.give(population, upserts)
			}
		}
		w.marks[tick] = k.mark()
	}
}

// changesAt returns the upserts of the resources whose keys at a tick are not the keys that the history was given of them, and notes the keys that it gives.
func (w *scenarioWorld) changesAt(ids []string, tick int, given map[string][]graphhistory.Key) []graphhistory.Upsert {
	var upserts []graphhistory.Upsert
	for _, id := range ids {
		keys := activeKeys(w.resources[id], tick)
		if previous, recorded := given[id]; recorded && slices.Equal(previous, keys) {
			continue
		}
		given[id] = keys
		upserts = append(upserts, keyed(w.refs[id].Scope, w.resources[id].Name, "1", keys...))
	}
	return upserts
}

// told is what the reads of an expectation tell: the links and their cuts. A link that the neighbourhood of another root tells again is the same link, and one that a neighbourhood tells
// twice is told twice.
type told struct {
	result     linktest.Result
	dangling   map[string]int
	reportedBy map[string]string
}

// add tells a link once across the reads of different roots.
func (t *told) add(root string, link linktest.Link, key string) {
	if key != "" {
		if first, again := t.reportedBy[key]; again && first != root {
			return
		}
		t.reportedBy[key] = root
	}
	t.result.Links = append(t.result.Links, link)
}

// read says the links that the history makes, as of the tick of the expectation, in the words of the cases: those that touch the root it names, or every one when it names none, the
// holders that a reference left out, and the keys that each resource carries.
func (w *scenarioWorld) read(k *kit, c *linktest.Case, e *linktest.Expectation) linktest.Result {
	k.t.Helper()
	roots := w.order
	if e.Root != "" {
		roots = []string{e.Root}
	}
	var heard told
	if e.Window != nil {
		for _, id := range roots {
			w.readWindow(k, c, e, w.refs[id], &heard.result)
		}
		return heard.result
	}
	heard.dangling, heard.reportedBy = make(map[string]int), make(map[string]string)
	for _, id := range roots {
		w.readRoot(k, c, e, id, &heard)
	}
	for rule, count := range heard.dangling {
		heard.result.Dangling = append(heard.result.Dangling, linktest.Dangling{Rule: rule, Count: count})
	}
	carried := w.carriedAt(k, w.marks[e.At])
	for _, id := range w.order {
		heard.result.Carried = append(heard.result.Carried, linktest.Carried{Resource: id, Keys: carried[w.refs[id]]})
	}
	return heard.result
}

// readRoot reads the neighbourhood of one resource, or the pages of the changes around it when the expectation reads in pages, and tells what it holds.
func (w *scenarioWorld) readRoot(k *kit, c *linktest.Case, e *linktest.Expectation, id string, heard *told) {
	k.t.Helper()
	root := w.refs[id]
	query := graphhistory.NeighbourhoodQuery{
		Root: root, At: w.marks[e.At], Up: 1, Down: 1, Relationships: nil, Links: true, Weak: e.Mode == linktest.ModeAll, Beyond: e.Beyond, MaxNodes: e.MaxNodes, Allow: w.allow,
	}
	around, err := k.b.Neighbourhood(k.ctx, query)
	k.must("Neighbourhood", err)
	addCuts(&heard.result, around.LinkCuts, around.Truncation)
	w.addBeyond(&heard.result, root, around.Nodes)
	// The SDK counts references of the selected roots. A seam neighbourhood also includes references on
	// the far ends. Ask for the node alone when those might contribute, so each root is counted just once.
	coverage := around.Coverage
	if len(coverage.Dangling) != 0 && len(around.Nodes) > 1 {
		query.Up, query.Down = 0, 0
		alone, readErr := k.b.Neighbourhood(k.ctx, query)
		k.must("Neighbourhood of one resource", readErr)
		coverage = alone.Coverage
	}
	for _, missing := range coverage.Dangling {
		heard.dangling[missing.Rule] += missing.Count
	}
	for i := range around.Links {
		link := &around.Links[i]
		if link.Via == nil || e.PageSize > 0 || (link.Source != root && link.Target != root) {
			continue
		}
		made := w.linkOf(link, c)
		heard.add(id, made, scenarioLinkKey(&made))
	}
	if e.PageSize > 0 {
		for _, link := range w.pagesOf(k, root, e) {
			heard.add(id, w.linkOf(&link, c), "")
		}
	}
}

func addCuts(result *linktest.Result, cuts []graphhistory.LinkCut, truncation graphhistory.Truncation) {
	cause := ""
	if slices.Contains(truncation.Causes, graphhistory.CauseFanOut) {
		cause = string(graphhistory.CauseFanOut)
	}
	for _, cut := range cuts {
		result.Cuts = append(result.Cuts, linktest.Cut{Rule: cut.Rule, Count: cut.Count, Cause: cause})
	}
}

// A read without a root visits each visible resource in turn. Only collect the entries of this visit's near
// end, not those of a neighbour that will be read as a root in its own right.
func (w *scenarioWorld) addBeyond(result *linktest.Result, root graphhistory.Ref, nodes []graphhistory.Node) {
	for i := range nodes {
		node := &nodes[i]
		if node.Ref != root {
			continue
		}
		for _, match := range node.Beyond {
			if result.BeyondLinks == nil {
				result.BeyondLinks = make(map[string][]linktest.BeyondLink)
			}
			near := w.ids[node.Ref]
			result.BeyondLinks[near] = append(result.BeyondLinks[near], linktest.BeyondLink{
				Kind: match.Kind, Rule: match.Rule, Strength: sdklink.Strength(match.Strength), Environment: w.names[match.Environment], Type: match.Type,
			})
		}
		return
	}
}

// tickOf is the first tick whose mark includes the change. An open piece has no closing tick.
func (w *scenarioWorld) tickOf(at graphhistory.Instant) int {
	if at == "" {
		return 0
	}
	tick, _ := slices.BinarySearchFunc(w.marks, at, compareInstants)
	return tick
}

// readWindow translates actual changes and net differences, including the unclipped bounds of every link piece.
func (w *scenarioWorld) readWindow(k *kit, c *linktest.Case, e *linktest.Expectation, root graphhistory.Ref, result *linktest.Result) {
	k.t.Helper()
	from, to := w.marks[e.Window.From], w.marks[e.Window.To]
	var links []graphhistory.LinkChange
	switch e.Window.Read {
	case linktest.Diff:
		diff, err := k.b.Diff(k.ctx, graphhistory.DiffQuery{
			Root: root, Up: 1, Down: 1, Relationships: nil, Links: true, Weak: e.Mode == linktest.ModeAll, From: from, To: to, Allow: w.allow,
		})
		k.must("Diff", err)
		links = diff.Links
		addCuts(result, diff.LinkCuts, diff.Truncation)
	case linktest.Changes:
		page := w.linkChanges(k, root, e, from, to)
		links = page.Links
		addCuts(result, page.LinkCuts, page.Truncation)
	}
	for i := range links {
		change := &links[i]
		link := &change.Link
		if link.Source != root && (e.Root == "" || link.Target != root) {
			continue
		}
		if link.Via == nil {
			k.t.Fatalf("a link change between %v and %v lacks its key evidence", link.Source, link.Target)
		}
		if projected, keep := w.projectChange(k, root, change, e.Window.Read); keep {
			projected.Link = w.linkOf(link, c)
			result.Changes = append(result.Changes, projected)
		}
	}
}

// The sink stamps each population's frame independently. A real piece wholly between two frames of one SDK
// tick exists at no tick. Its neighbours meet at that tick: changes to Agree still split them, even if the
// conflict flag is unchanged. A pair, in contrast, continues when its chosen evidence changed only between frames.
func (w *scenarioWorld) projectChange(k *kit, root graphhistory.Ref, change *graphhistory.LinkChange, read linktest.WindowRead) (linktest.LinkChange, bool) {
	link := &change.Link
	var out linktest.LinkChange
	out.Kind, out.At = linktest.ChangeKind(change.Kind), w.tickOf(change.At)
	out.From, out.Until = w.tickOf(link.From), w.tickOf(link.To)
	if link.To != "" && out.From == out.Until && compareInstants(link.From, link.To) < 0 {
		return out, false
	}
	if link.Via.With == nil {
		return out, true
	}
	begin, end := out.From, out.Until
	out.From, out.Until = w.pairBounds(k, root, link, begin, end)
	// Changes has the outer boundary separately. Diff has just this entry for the net addition or removal.
	switch {
	case out.Kind == linktest.Added && out.From != begin:
		out.At = out.From
		return out, read == linktest.Diff
	case out.Kind == linktest.Removed && out.Until != end:
		out.At = out.Until
		return out, read == linktest.Diff
	}
	return out, true
}

func (w *scenarioWorld) pairBounds(k *kit, root graphhistory.Ref, link *graphhistory.Link, begin, end int) (int, int) {
	first, last := link, link
	for begin > 0 && w.bothChange(first, begin) {
		previous := w.pairAt(k, root, first, begin-1)
		if previous == nil || w.tickOf(previous.To) != begin || compareInstants(previous.To, first.From) >= 0 {
			break
		}
		first, begin = previous, w.tickOf(previous.From)
	}
	for end > 0 && w.bothChange(last, end) {
		next := w.pairAt(k, root, last, end)
		if next == nil || w.tickOf(next.From) != end || compareInstants(last.To, next.From) >= 0 {
			break
		}
		last, end = next, w.tickOf(next.To)
	}
	return begin, end
}

func (w *scenarioWorld) bothChange(link *graphhistory.Link, tick int) bool {
	changes := func(key linktest.Key) bool { return key.From == tick || key.Until == tick }
	return slices.ContainsFunc(w.resources[w.ids[link.Source]].Keys, changes) && slices.ContainsFunc(w.resources[w.ids[link.Target]].Keys, changes)
}

// Ask the provider, not the SDK join, for the neighbouring piece. A window can report only one of the two
// outer boundaries (especially a Diff), so its own events need not contain the other piece.
func (w *scenarioWorld) pairAt(k *kit, root graphhistory.Ref, link *graphhistory.Link, tick int) *graphhistory.Link {
	k.t.Helper()
	around, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: w.marks[tick], Up: 1, Down: 1, Relationships: nil, Links: true, Weak: link.Via.Strength == graphhistory.KeyWeak, Beyond: false, MaxNodes: 0, Allow: w.allow,
	})
	k.must("Neighbourhood at a pair boundary", err)
	for i := range around.Links {
		other := &around.Links[i]
		if other.Source == link.Source && other.Target == link.Target && other.Via != nil && other.Via.With != nil &&
			other.Via.Rule == link.Via.Rule && other.Via.Value == link.Via.Value && *other.Via.With == *link.Via.With {
			return other
		}
	}
	return nil
}

// scenarioLinkKey is what makes two reads of one link the same link, as the cases say it: the two ends, the rule and the key.
func scenarioLinkKey(link *linktest.Link) string {
	from, to := link.From, link.To
	if link.Sense == linktest.SenseSymmetric && from > to {
		from, to = to, from
	}
	return from + "\x00" + to + "\x00" + link.Via.Rule + "\x00" + link.Via.Value
}

// linkOf says a link that the history made in the words of the cases: from the end that its relationship reads from to the end it reads to, and with no value for a kind that the host
// declares sensitive.
func (w *scenarioWorld) linkOf(link *graphhistory.Link, c *linktest.Case) linktest.Link {
	from, to := w.ids[link.Source], w.ids[link.Target]
	if link.Sense == graphhistory.SenseInverse {
		from, to = to, from
	}
	via := linktest.Via{Kind: link.Via.Kind, Value: link.Via.Value, Rule: link.Via.Rule, Strength: sdklink.Strength(link.Via.Strength), With: nil, Withheld: false}
	if with := link.Via.With; with != nil {
		via.With = &sdklink.Key{Kind: with.Kind, Value: with.Value, Relationship: ""}
	}
	if slices.Contains(c.Sensitive, via.Kind) || (via.With != nil && slices.Contains(c.Sensitive, via.With.Kind)) {
		via.Value, via.With, via.Withheld = "", nil, true
	}
	return linktest.Link{From: from, To: to, Relationship: link.Relationship, Sense: linktest.Sense(link.Sense), Via: via, Conflict: link.Conflict}
}

// linkChanges collects the links of every page, keeping the cuts of the first page. A repeated entry stays repeated.
func (w *scenarioWorld) linkChanges(k *kit, root graphhistory.Ref, e *linktest.Expectation, from, to graphhistory.Instant) graphhistory.ChangesResult {
	k.t.Helper()
	query := graphhistory.ChangesQuery{
		Root: root, Up: 1, Down: 1, Relationships: nil, Links: true, Weak: e.Mode == linktest.ModeAll, From: from, To: to, Limit: e.PageSize, Cursor: "", Allow: w.allow,
	}
	var result graphhistory.ChangesResult
	for range attempts {
		page, err := k.b.Changes(k.ctx, query)
		k.must("Changes", err)
		if query.Cursor == "" {
			result = page
		} else {
			result.Links = append(result.Links, page.Links...)
		}
		if page.Next == "" {
			return result
		}
		query.Cursor = page.Next
	}
	k.t.Fatalf("the changes around a resource did not end in %d pages", attempts)
	return result
}

// pagesOf reads the links of a resource a few at a time, up to the instant of the tick.
func (w *scenarioWorld) pagesOf(k *kit, root graphhistory.Ref, e *linktest.Expectation) []graphhistory.Link {
	k.t.Helper()
	var added, removed []graphhistory.Link
	for _, change := range w.linkChanges(k, root, e, "", w.marks[e.At]).Links {
		switch change.Kind {
		case graphhistory.ChangeAdded:
			added = append(added, change.Link)
		case graphhistory.ChangeRemoved:
			removed = append(removed, change.Link)
		case graphhistory.ChangeModified:
		}
	}
	return slices.DeleteFunc(added, func(link graphhistory.Link) bool {
		return slices.ContainsFunc(removed, func(gone graphhistory.Link) bool { return sameLink(&gone, &link) })
	})
}

// sameLink reports whether an addition and a removal describe the same piece, not a later piece of the same link.
func sameLink(a, b *graphhistory.Link) bool {
	return a.From == b.From && a.Source == b.Source && a.Target == b.Target && a.Via != nil && b.Via != nil && a.Via.Rule == b.Via.Rule && a.Via.Value == b.Via.Value
}

// carriedAt counts the keys that each resource carries at an instant, from the keys that began and ended up to it.
func (w *scenarioWorld) carriedAt(k *kit, at graphhistory.Instant) map[graphhistory.Ref]int {
	k.t.Helper()
	carried := make(map[graphhistory.Ref]int)
	query := graphhistory.KeyChangesQuery{Kinds: nil, From: "", To: at, Limit: 0, Cursor: "", Allow: w.allow}
	for range attempts {
		page, err := k.b.KeyChanges(k.ctx, query)
		k.must("KeyChanges", err)
		for _, change := range page.Keys {
			switch change.Kind {
			case graphhistory.ChangeAdded:
				carried[change.Ref]++
			case graphhistory.ChangeRemoved:
				carried[change.Ref]--
			case graphhistory.ChangeModified:
			}
		}
		if page.Next == "" {
			return carried
		}
		query.Cursor = page.Next
	}
	k.t.Fatalf("the feed of keys did not end in %d pages", attempts)
	return carried
}
