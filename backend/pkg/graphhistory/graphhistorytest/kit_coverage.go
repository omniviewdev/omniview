package graphhistorytest

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func errorIs(err, target error) bool { return errors.Is(err, target) }

// coverageOf reads the coverage of the units of the kit's environment for a window.
func (k *kit) coverageOf(allow []graphhistory.Population, units ...graphhistory.Unit) graphhistory.CoverageResult {
	k.t.Helper()
	result, err := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{Environment: k.env, Units: units, Type: "", From: "", To: "", Allow: allow})
	k.must("Coverage", err)
	return result
}

// unit names the population of a type, every scope of it.
func unit(typ string) graphhistory.Unit { return graphhistory.Unit{Type: typ, Scope: ""} }

func sentenceCoverageGaps(t T, harness Harness) {
	k := start(t, harness)
	gadgets, widgets := k.pop("gadgets"), k.pop(typeWidgets)
	allow := []graphhistory.Population{gadgets, widgets, k.pop("never-listed")}
	// The environment is recorded before the widgets are: the time before the widgets were first listed is before their history, and no
	// gap in it.
	k.snapshot(gadgets, nameG0)
	k.settle()
	k.snapshot(widgets, nameW0)
	k.settle()

	observed := k.coverageOf(allow, unit(typeWidgets))
	if len(observed.Populations) != 1 {
		t.Fatalf("a population that is observed has %d entries of coverage, and not 1", len(observed.Populations))
	}
	entry := observed.Populations[0]
	if entry.Population != widgets || entry.FirstObserved == "" || entry.ObservedSince != entry.FirstObserved || len(entry.Gaps) != 0 || observed.Coverage.Partial {
		t.Errorf("a population that was observed since it was first listed is not observed since then, with no gap: %+v, partial %t", entry, observed.Coverage.Partial)
	}
	micros(t, "FirstObserved", entry.FirstObserved)
	first := entry.FirstObserved

	// A reset ends the observation: the population is not observed now, and the time since is a gap that goes on.
	k.must("Reset", k.b.Reset(widgets, graphhistory.ResetStopped))
	k.settle()
	stopped := k.coverageOf(allow, unit(typeWidgets))
	if len(stopped.Populations) != 1 || stopped.Populations[0].ObservedSince != "" || stopped.Populations[0].FirstObserved != first ||
		len(stopped.Populations[0].Gaps) != 1 {
		t.Errorf("a population whose observation ended is not unobserved now with one gap that began then: %+v", stopped.Populations)
	} else if micros(t, "the start of the gap", stopped.Populations[0].Gaps[0].From) < micros(t, "FirstObserved", first) {
		t.Errorf("the gap of a population began at %s, before it was first observed at %s", stopped.Populations[0].Gaps[0].From, first)
	}
	if !stopped.Coverage.Partial || !slices.Contains(stopped.Coverage.Unobserved, widgets) || stopped.Coverage.UnobservedTotal != 1 {
		t.Errorf("the coverage of a read that names a population that is not observed does not say so: %+v", stopped.Coverage)
	}

	// A complete listing observes it again, and the gap is closed by it.
	k.snapshot(widgets, nameW0)
	k.settle()
	again := k.coverageOf(allow, unit(typeWidgets)).Populations[0]
	if again.FirstObserved != first || again.ObservedSince == "" || again.ObservedSince == first || len(again.Gaps) != 1 ||
		micros(t, "the end of the gap", again.Gaps[0].To) > micros(t, "ObservedSince", again.ObservedSince) ||
		micros(t, "the start of the gap", again.Gaps[0].From) >= micros(t, "the end of the gap", again.Gaps[0].To) {
		t.Errorf("a population that was observed again is not observed since then, with one closed gap before: %+v", again)
	}

	// A population that was never observed has no entry, and discovery lists the populations that are observed now.
	if never := k.coverageOf(allow, unit("never-listed")); len(never.Populations) != 0 {
		t.Errorf("a unit that was never observed has %d entries of coverage", len(never.Populations))
	}
	discovered, err := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{Environment: k.env, Units: nil, Type: "", From: "", To: "", Allow: allow})
	k.must("Coverage", err)
	var found []graphhistory.Population
	for _, population := range discovered.Populations {
		found = append(found, population.Population)
	}
	slices.SortFunc(found, comparePopulations)
	if !slices.Equal(found, []graphhistory.Population{gadgets, widgets}) {
		t.Errorf("discovery found %v, and not the two populations that are observed", found)
	}
}

func sentenceCoverageReads(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0 := ref(widgets, nameW0)
	k.snapshot(widgets, nameW0)
	k.settle()
	first := k.coverageOf(allow, unit(typeWidgets)).Populations[0].FirstObserved
	k.change(widgets, nameW0, "2")
	k.settle()

	// While the population is observed no read depends on a population that was not.
	steady := k.changes(allow, w0, 0, 0, first, "", 0, "")
	if steady.Coverage.Partial || steady.Coverage.BeforeHistoryStart {
		t.Errorf("a read of what is observed throughout says that it is partial: %+v", steady.Coverage)
	}

	k.must("Reset", k.b.Reset(widgets, graphhistory.ResetStopped))
	k.settle()
	if hood := k.neighbourhood(allow, w0, 0, 0); !hood.Coverage.Partial || !slices.Contains(hood.Coverage.Unobserved, widgets) {
		t.Errorf("a neighbourhood of a resource whose population is not observed says that it is not partial: %+v", hood.Coverage)
	}
	// The largest instant that there is is a read as of a time after the observation ended, and says so as any other does.
	const largest = graphhistory.Instant("9223372036854775807")
	latest := findOf(typeWidgets, "")
	latest.At = largest
	if hood, window, found := k.neighbourhoodAt(allow, w0, largest, 0, 0), k.changes(allow, w0, 0, 0, "", largest, 0, ""), k.find(allow, latest); !hood.Coverage.Partial ||
		!window.Coverage.Partial || !found.Coverage.Partial {
		t.Errorf("reads as of the largest instant of a population that is not observed say that they are not partial: %+v, %+v, %+v", hood.Coverage, window.Coverage, found.Coverage)
	}
	// A window that begins after the largest instant holds no instant, so it judges none: the gap in the observation lies before it, and is not its gap.
	if beyond, feed := k.changes(allow, w0, 0, 0, largest, "", 0, ""), k.feed(allow, allow, largest, ""); beyond.Coverage.Partial || feed.Coverage.Partial {
		t.Errorf("a window that begins at the largest instant says that it is partial for a gap before it: %+v, %+v", beyond.Coverage, feed.Coverage)
	}
	k.snapshot(widgets, nameW0)
	k.settle()

	// A read over the period in which the population was not observed is partial, and one over the period after it is not: an empty answer
	// is told from a gap by it.
	spanning := k.changes(allow, w0, 0, 0, first, "", 0, "")
	if !spanning.Coverage.Partial || !slices.Contains(spanning.Coverage.Unobserved, widgets) || spanning.Coverage.UnobservedTotal != 1 {
		t.Errorf("changes over a gap in the observation of the population do not say that they are partial: %+v", spanning.Coverage)
	}
	history := k.history(allow, widgets, nameW0)
	if len(history.Versions) == 0 {
		t.Fatalf("the history of a resource is empty")
	}
	after := k.changes(allow, w0, 0, 0, k.coverageOf(allow, unit(typeWidgets)).Populations[0].ObservedSince, "", 0, "")
	if after.Coverage.Partial {
		t.Errorf("changes over the period after a gap say that they are partial: %+v", after.Coverage)
	}
	if hood := k.neighbourhood(allow, w0, 0, 0); hood.Coverage.Partial {
		t.Errorf("a neighbourhood of a resource whose population is observed again says that it is partial: %+v", hood.Coverage)
	}

	// A window that reaches before the history started says so, and where the history starts.
	reaching := k.changes(allow, w0, 0, 0, "1", "", 0, "")
	if !reaching.Coverage.BeforeHistoryStart || reaching.Coverage.HistoryStart == "" {
		t.Errorf("changes of a window that began before the history did do not say so: %+v", reaching.Coverage)
	}
}

func sentenceCoverageOfAScope(t T, harness Harness) {
	k := start(t, harness)
	recorded := k.pop(typeWidgets)
	inside := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("a")}
	allow := []graphhistory.Population{inside}
	w0 := ref(inside, nameW0)
	// The widgets of two scopes are recorded for every scope of their type, and the list holds one of the scopes.
	k.list(recorded, upsert(inside.Scope, nameW0, "1"), upsert(scopeOf("b"), nameW1, "1"))
	k.settle()
	k.must("Reset", k.b.Reset(recorded, graphhistory.ResetStopped))
	k.settle()
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)

	// The scope that the list holds has the observation of the whole, so every read of it says that it is partial, for that scope and for no other.
	for read, coverage := range map[string]graphhistory.Coverage{
		"history": k.history(allow, inside, nameW0).Coverage, "neighbourhood": k.neighbourhood(allow, w0, 0, 0).Coverage,
		"find": k.find(allow, findOf(typeWidgets, "")).Coverage, "window of changes": k.changes(allow, w0, 0, 0, "", "", 0, "").Coverage, "catalog": catalog.Coverage,
	} {
		if !coverage.Partial || coverage.UnobservedTotal != 1 || !slices.Equal(coverage.Unobserved, []graphhistory.Population{inside}) {
			t.Errorf("a %s whose list holds one scope of a population that is not observed says %+v, and not that it is partial for that scope alone", read, coverage)
		}
	}
	statement, err := k.statement(allow, "MATCH (w:widgets) RETURN w.name", 0)
	k.must("Statement", err)
	if meta := k.read(statement).Meta; !meta.Partial || meta.UnobservedTotal != 1 || len(meta.Unobserved) != 1 || meta.Unobserved[0]["scope"] != inside.Scope {
		t.Errorf("a statement whose list holds one scope of a population that is not observed says %+v, and not that it is partial for that scope alone", meta)
	}
}

func sentenceCatalogCounts(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"), upsert("", "w-2", "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse), edgeTo(w1, "uses", graphhistory.SenseForward)))
	k.settle()
	k.give(widgets, nil, remove("", "w-2"))
	k.settle()

	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	want := func(entries []graphhistory.CatalogEntry) map[string]int {
		counts := make(map[string]int, len(entries))
		for _, entry := range entries {
			counts[entry.Name] = entry.Count
		}
		return counts
	}
	for what, listed := range map[string]struct {
		entries []graphhistory.CatalogEntry
		counts  map[string]int
	}{
		"the types":         {catalog.Types, map[string]int{typeGadgets: 1, typeWidgets: widgetsRecorded}},
		"the relationships": {catalog.Relationships, map[string]int{relOwns: 1, relUses: 1}},
		"the label keys":    {catalog.LabelKeys, map[string]int{labelRev: labelledResources}},
	} {
		// A name is listed once, so that the entries are as many as the names, which a map of them cannot say.
		if len(listed.entries) != len(listed.counts) || !maps.Equal(want(listed.entries), listed.counts) {
			t.Errorf("%s of the catalog are %v, and not %v: it counts what the populations hold now, each name once", what, listed.entries, listed.counts)
		}
	}
	if !slices.IsSortedFunc(catalog.Types, func(a, b graphhistory.CatalogEntry) int { return strings.Compare(a.Name, b.Name) }) {
		t.Errorf("the types of the catalog are not in order of name: %v", catalog.Types)
	}
}

func sentenceSettledEveryReadKeepsOn(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0 := ref(widgets, nameW0)
	k.snapshot(widgets, nameW0)
	k.flush()
	reads := map[string]func() graphhistory.Instant{
		"History": func() graphhistory.Instant { return k.history(allow, widgets, nameW0).Settled },
		"Neighbourhood": func() graphhistory.Instant {
			return k.neighbourhood(allow, w0, 1, 1).Settled
		},
		"Find":    func() graphhistory.Instant { return k.find(allow, findOf(typeWidgets, "w")).Settled },
		"Count":   func() graphhistory.Instant { return k.counts(allow, "").Settled },
		"Tally":   func() graphhistory.Instant { return k.tally(tallyQuery(allow, w0)).Settled },
		"Linked":  func() graphhistory.Instant { return k.linked(linkedQuery(allow, []graphhistory.Ref{w0}, typeWidgets)).Settled },
		"Changes": func() graphhistory.Instant { return k.changes(allow, w0, 0, 0, "", "", 0, "").Settled },
		"Coverage": func() graphhistory.Instant {
			return k.coverageOf(allow, unit(typeWidgets)).Settled
		},
		"Catalog": func() graphhistory.Instant {
			catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
			k.must("Catalog", err)
			return catalog.Settled
		},
		"Statement": func() graphhistory.Instant {
			result, err := k.statement(allow, "MATCH (w:widgets) RETURN w.name", 0)
			k.must("Statement", err)
			return result.Settled
		},
		"Path": func() graphhistory.Instant {
			return k.path(graphhistory.PathQuery{
				From: w0, To: w0, Direction: graphhistory.PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Allow: allow,
			}).Settled
		},
		"Diff": func() graphhistory.Instant {
			return k.diff(allow, w0, graphhistory.InstantFromMicros(1), "", false).Settled
		},
		"PopulationChanges": func() graphhistory.Instant {
			return k.feed(allow, []graphhistory.Population{widgets}, "", "").Settled
		},
		"KeyChanges": func() graphhistory.Instant { return k.keyChanges(allow, nil, "", "", 0, "").Settled },
		"PopulationActionRuns": func() graphhistory.Instant {
			runs, err := k.b.PopulationActionRuns(k.ctx, runsOf([]graphhistory.Population{widgets}, allow))
			k.must("PopulationActionRuns", err)
			return runs.Settled
		},
	}
	// The instant never goes back from one call to the next for one list, whichever read gives it: one instant is kept for every read.
	var previous graphhistory.Instant
	var gaveIt string
	for revision := 2; revision <= 8; revision++ {
		k.pass()
		k.change(widgets, nameW0, string(rune('0'+revision)))
		if revision%2 == 0 {
			k.flush()
		}
		for _, name := range slices.Sorted(maps.Keys(reads)) {
			settled := reads[name]()
			clock := k.b.Clock()
			if settled == "" {
				continue
			}
			at := micros(t, "the Settled of "+name, settled)
			if clock != "" && at > micros(t, "the clock", clock) {
				t.Errorf("%s says it is complete up to %s, which is later than the clock of the sink, %s", name, settled, clock)
			}
			if previous != "" && at < micros(t, "the earlier Settled", previous) {
				t.Errorf("the instant of %s went back from %s, which %s gave, to %s for one list", name, previous, gaveIt, settled)
			}
			previous, gaveIt = settled, name
		}
	}
}
