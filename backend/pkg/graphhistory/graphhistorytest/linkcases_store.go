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
// the seam, and reads the neighbourhood of the resources that the expectation reads as of the instant of its tick. A rule of holders compares two holders on every other exclusive kind of
// the kinds of the case. What a read leaves to the host the evaluator does as the host does: it drops the weak links for a read that follows the strong ones alone, and tells no value
// for a kind that the host declares sensitive.
func StoreEvaluator(harness Harness) linktest.Evaluator {
	return func(t testing.TB, c linktest.Case, s linktest.Scenario, e linktest.Expectation) linktest.Result {
		t.Helper()
		table, err := c.Table()
		if err != nil {
			t.Fatalf("the kinds of the case %q are not valid: %v", c.Name, err)
		}
		k := start(t, harness)
		k.rules(seamRules(c.Rules, table)...)
		world, last := k.placeScenario(&s, e.At)
		world.record(k, last)
		return world.read(k, &c, &e)
	}
}

// seamRules says the rules of a case to the seam: the join, the kinds and the sense are the same words, and a rule of holders compares its holders on every other exclusive kind of the
// table of the case, which the history knows nothing of.
func seamRules(rules []linktest.Rule, table *sdklink.Table) []graphhistory.KeyLinkRule {
	var exclusive []string
	for _, kind := range table.Kinds() {
		if kind.Cardinality == sdklink.Exclusive {
			exclusive = append(exclusive, kind.Name)
		}
	}
	slices.Sort(exclusive)
	out := make([]graphhistory.KeyLinkRule, len(rules))
	for i, rule := range rules {
		out[i] = graphhistory.KeyLinkRule{
			Name: rule.Name, Join: graphhistory.KeyJoin(rule.Join), Kind: rule.Kind, With: rule.With, Agree: nil, Relationship: rule.Relationship,
			Sense: graphhistory.Sense(rule.Sense), Strength: graphhistory.KeyStrength(rule.Strength),
		}
		if rule.Join == linktest.RuleHolders {
			out[i].Agree = slices.DeleteFunc(slices.Clone(exclusive), func(kind string) bool { return kind == rule.Kind })
		}
	}
	return out
}

// farEnd is the environment and the type that a link to a resource outside the list tells of its far end.
type farEnd struct {
	environment graphhistory.Environment
	typ         string
}

// scenarioWorld is a scenario that a history holds: where each resource is, and the instant of each tick.
type scenarioWorld struct {
	refs         map[string]graphhistory.Ref
	ids          map[graphhistory.Ref]string
	order        []string
	byPopulation map[graphhistory.Population][]string
	allow        []graphhistory.Population
	outside      map[farEnd][]string
	marks        map[int]graphhistory.Instant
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

// placeScenario finds the population of each resource of a scenario, in the environment that it names, and the last tick that the scenario or the expectation names.
func (k *kit) placeScenario(s *linktest.Scenario, last int) (*scenarioWorld, int) {
	k.t.Helper()
	w := &scenarioWorld{
		refs: make(map[string]graphhistory.Ref), ids: make(map[graphhistory.Ref]string), order: nil, byPopulation: make(map[graphhistory.Population][]string), allow: nil,
		outside: make(map[farEnd][]string), marks: make(map[int]graphhistory.Instant), resources: make(map[string]*linktest.Resource),
	}
	environments := make(map[string]graphhistory.Environment)
	for i := range s.Resources {
		resource := &s.Resources[i]
		environment, known := environments[resource.Environment]
		if !known {
			environment = k.environment(resource.Environment)
			environments[resource.Environment] = environment
		}
		w.place(resource, environment)
		for _, key := range resource.Keys {
			last = max(last, key.From, key.Until)
		}
	}
	for population, ids := range w.byPopulation {
		if slices.Contains(w.allow, population) && slices.ContainsFunc(ids, func(id string) bool { return w.resources[id].Outside }) {
			k.t.Fatalf("a scenario puts a resource outside the reach in a population that the reach holds: the reach is of populations")
		}
	}
	return w, last
}

// place puts a resource in its population, inside the reach or outside it.
func (w *scenarioWorld) place(resource *linktest.Resource, environment graphhistory.Environment) {
	population := graphhistory.Population{Environment: environment, Type: resource.Type, Scope: ""}
	at := ref(population, resource.Name)
	w.refs[resource.ID], w.ids[at], w.resources[resource.ID] = at, resource.ID, resource
	w.byPopulation[population] = append(w.byPopulation[population], resource.ID)
	if resource.Outside {
		far := farEnd{environment: environment, typ: resource.Type}
		w.outside[far] = append(w.outside[far], resource.ID)
		return
	}
	w.order = append(w.order, resource.ID)
	if !slices.Contains(w.allow, population) {
		w.allow = append(w.allow, population)
	}
}

// record gives the history the resources of the scenario and, tick by tick up to the last, the keys that each carries then, and keeps an instant after each tick for the reads to be as of.
func (w *scenarioWorld) record(k *kit, last int) {
	k.t.Helper()
	given := make(map[string][]graphhistory.Key)
	for tick := 1; tick <= last; tick++ {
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
		upserts = append(upserts, keyed("", w.resources[id].Name, "1", keys...))
	}
	return upserts
}

// told is what the reads of an expectation tell: the links and their cuts. A link that the neighbourhood of another root tells again is the same link, and one that a neighbourhood tells
// twice is told twice.
type told struct {
	mode       linktest.Mode
	links      []linktest.Link
	cuts       map[string]int
	reportedBy map[string]string
}

// add tells a link, as the read of a root: a weak link is left out of a read that follows the strong ones alone.
func (t *told) add(root string, link linktest.Link, key string) {
	if t.mode == linktest.ModeStrong && link.Via.Strength == sdklink.Weak {
		return
	}
	if key != "" {
		if first, again := t.reportedBy[key]; again && first != root {
			return
		}
		t.reportedBy[key] = root
	}
	t.links = append(t.links, link)
}

// read says the links that the history makes, as of the tick of the expectation, in the words of the cases: those that touch the root it names, or every one when it names none, the
// holders that a reference left out, and the keys that each resource carries.
func (w *scenarioWorld) read(k *kit, c *linktest.Case, e *linktest.Expectation) linktest.Result {
	k.t.Helper()
	at := w.marks[e.At]
	roots := w.order
	if e.Root != "" {
		roots = []string{e.Root}
	}
	heard := &told{mode: e.Mode, links: nil, cuts: make(map[string]int), reportedBy: make(map[string]string)}
	for _, id := range roots {
		w.readRoot(k, c, e, id, heard)
	}
	var result linktest.Result
	result.Links = heard.links
	for rule, count := range heard.cuts {
		result.Cuts = append(result.Cuts, linktest.Cut{Rule: rule, Count: count})
	}
	carried := w.carriedAt(k, at)
	for _, id := range w.order {
		result.Carried = append(result.Carried, linktest.Carried{Resource: id, Keys: carried[w.refs[id]]})
	}
	return result
}

// readRoot reads the neighbourhood of one resource, or the pages of the changes around it when the expectation reads in pages, and tells what it holds.
func (w *scenarioWorld) readRoot(k *kit, c *linktest.Case, e *linktest.Expectation, id string, heard *told) {
	k.t.Helper()
	root := w.refs[id]
	around := k.neighbourhoodAround(w.allow, root, w.marks[e.At], true)
	for _, cut := range around.LinkCuts {
		heard.cuts[cut.Rule] += cut.Count
	}
	for i := range around.Links {
		link := &around.Links[i]
		if link.Via == nil || e.PageSize > 0 || (e.Root != "" && link.Source != root && link.Target != root) {
			continue
		}
		made := w.linkOf(link, c)
		heard.add(id, made, scenarioLinkKey(&made))
	}
	for i := range around.Beyond {
		if stub := w.stubOf(&around.Beyond[i]); stub != nil {
			heard.add(id, *stub, scenarioLinkKey(stub))
		}
	}
	if e.PageSize > 0 {
		for _, link := range w.pagesOf(k, root, e.At, e.PageSize) {
			heard.add(id, w.linkOf(&link, c), "")
		}
	}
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
	if slices.Contains(c.Sensitive, via.Kind) {
		via.Value, via.With, via.Withheld = "", nil, true
	}
	return linktest.Link{From: from, To: to, Relationship: link.Relationship, Sense: linktest.Sense(link.Sense), Via: via, Conflict: link.Conflict, Stub: false}
}

// stubOf says a link to a resource that the list leaves out as the cases do: a stub, which tells the kind and the rule and no value. The far end is the resource of the scenario that
// is outside the list and has the environment and the type that the history told, and there is none when the scenario has no such resource.
func (w *scenarioWorld) stubOf(beyond *graphhistory.BeyondLink) *linktest.Link {
	far := w.outside[farEnd{environment: beyond.Environment, typ: beyond.Type}]
	if len(far) == 0 {
		return nil
	}
	from, to := w.ids[beyond.Near], far[0]
	if !beyond.Outgoing {
		from, to = to, from
	}
	if beyond.Sense == graphhistory.SenseInverse {
		from, to = to, from
	}
	return &linktest.Link{
		From: from, To: to, Relationship: beyond.Relationship, Sense: linktest.Sense(beyond.Sense),
		Via:      linktest.Via{Kind: beyond.Kind, Value: "", Rule: beyond.Rule, Strength: sdklink.Strength(beyond.Strength), With: nil, Withheld: true},
		Conflict: false, Stub: true,
	}
}

// pagesOf reads the links of a resource a few at a time, as the changes around it tell them up to the instant of a tick, and returns every one of the pages: a link that a page
// repeats is repeated in the answer.
func (w *scenarioWorld) pagesOf(k *kit, root graphhistory.Ref, tick, size int) []graphhistory.Link {
	k.t.Helper()
	query := graphhistory.ChangesQuery{
		Root: root, Up: 1, Down: 1, Relationships: nil, Links: true, From: "", To: w.marks[tick], Limit: size, Cursor: "", Allow: w.allow,
	}
	var added, removed []graphhistory.Link
	for range attempts {
		page, err := k.b.Changes(k.ctx, query)
		k.must("Changes", err)
		for _, change := range page.Links {
			switch change.Kind {
			case graphhistory.ChangeAdded:
				added = append(added, change.Link)
			case graphhistory.ChangeRemoved:
				removed = append(removed, change.Link)
			case graphhistory.ChangeModified:
			}
		}
		if page.Next == "" {
			return slices.DeleteFunc(added, func(link graphhistory.Link) bool {
				return slices.ContainsFunc(removed, func(gone graphhistory.Link) bool { return sameLink(&gone, &link) })
			})
		}
		query.Cursor = page.Next
	}
	k.t.Fatalf("the changes around a resource did not end in %d pages", attempts)
	return nil
}

// sameLink reports whether two links that keys made are one link: the same two resources, joined by the same rule on the same value.
func sameLink(a, b *graphhistory.Link) bool {
	return a.Source == b.Source && a.Target == b.Target && a.Via != nil && b.Via != nil && a.Via.Rule == b.Via.Rule && a.Via.Value == b.Via.Value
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

// neighbourhoodAround reads the neighbourhood of a resource a level either way as of an instant, with the links that keys make and what lies beyond the list.
func (k *kit) neighbourhoodAround(allow []graphhistory.Population, root graphhistory.Ref, at graphhistory.Instant, beyond bool) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: at, Up: 1, Down: 1, Relationships: nil, Links: true, Beyond: beyond, MaxNodes: 0, Allow: allow,
	})
	k.must("Neighbourhood", err)
	return result
}
