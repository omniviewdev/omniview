package graphhistorytest

import (
	"errors"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// populationChanges reads a page of the changes of populations in a window.
func (k *kit) populationChanges(
	allow, populations []graphhistory.Population, from, to graphhistory.Instant, limit int, cursor string,
) (graphhistory.ChangesResult, error) {
	k.t.Helper()
	return k.b.PopulationChanges(k.ctx, graphhistory.PopulationChangesQuery{Populations: populations, From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow})
}

// feed reads every change of populations in a window, in one page.
func (k *kit) feed(allow, populations []graphhistory.Population, from, to graphhistory.Instant) graphhistory.ChangesResult {
	k.t.Helper()
	result, err := k.populationChanges(allow, populations, from, to, graphhistory.MaxChangeEntries, "")
	k.must("PopulationChanges", err)
	return result
}

// feedPages follows the cursor of a feed to its end, with the page size given, and returns the pages.
func (k *kit) feedPages(allow, populations []graphhistory.Population, from, to graphhistory.Instant, limit int) []graphhistory.ChangesResult {
	k.t.Helper()
	var pages []graphhistory.ChangesResult
	cursor := ""
	for range attempts {
		page, err := k.populationChanges(allow, populations, from, to, limit, cursor)
		k.must("PopulationChanges", err)
		pages = append(pages, page)
		if cursor = page.Next; cursor == "" {
			return pages
		}
	}
	k.t.Fatalf("a feed of changes did not end in %d pages", attempts)
	return pages
}

// keyChanges reads a page of the keys that began and ended in a window.
func (k *kit) keyChanges(allow []graphhistory.Population, kinds []string, from, to graphhistory.Instant, limit int, cursor string) graphhistory.KeyChangesResult {
	k.t.Helper()
	result, err := k.b.KeyChanges(k.ctx, graphhistory.KeyChangesQuery{Kinds: kinds, From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow})
	k.must("KeyChanges", err)
	return result
}

// feedWorld is two populations and what is given to them in turn, each step settled: the resource w-0 and the key it holds, a gadget that holds a
// relationship to it, and then the changes of the widgets over time. marks[i] is an instant after the i-th step and before the next.
type feedWorld struct {
	k                *kit
	widgets, gadgets graphhistory.Population
	allow            []graphhistory.Population
	marks            []graphhistory.Instant
}

func (k *kit) feedWorld() *feedWorld {
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	world := &feedWorld{k: k, widgets: widgets, gadgets: gadgets, allow: []graphhistory.Population{widgets, gadgets}, marks: nil}
	w0 := ref(widgets, nameW0)
	// Both populations are listed, with nothing in them, so that they are observed from the start of the history.
	k.list(widgets)
	k.list(gadgets)
	for _, step := range []struct {
		population graphhistory.Population
		upserts    []graphhistory.Upsert
		removes    []graphhistory.Remove
	}{
		{widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1)), upsert("", nameW1, "1")}, nil},
		{gadgets, []graphhistory.Upsert{linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse))}, nil},
		{widgets, []graphhistory.Upsert{keyed("", nameW2, "1")}, nil},
		{widgets, []graphhistory.Upsert{keyed("", nameW0, "2", held(kindID, valueV1))}, nil},
		{widgets, nil, []graphhistory.Remove{remove("", nameW1)}},
		{widgets, []graphhistory.Upsert{keyed("", nameW3, "1")}, nil},
	} {
		k.give(step.population, step.upserts, step.removes...)
		world.marks = append(world.marks, k.mark())
	}
	return world
}

func sentenceFeedHoldsThePopulationsItNames(t T, harness Harness) {
	w := start(t, harness).feedWorld()
	widgets := w.k.feed(w.allow, []graphhistory.Population{w.widgets}, "", "")
	wantList(t, "the resources that the feed of the widgets tells", nodeEntries(widgets.Nodes), []string{
		"added w-0", "added w-1", entryAddedW2, "added w-3", entryModifiedW0, entryRemovedW1,
	})
	wantList(t, "the relationships that the feed of the widgets tells", linkEntries(widgets.Links), []string{})
	wantList(t, "the keys that the feed of the widgets tells", keyEntries(widgets.Keys), []string{entryW0HoldsKey})
	gadgets := w.k.feed(w.allow, []graphhistory.Population{w.gadgets}, "", "")
	wantList(t, "the resources that the feed of the gadgets tells", nodeEntries(gadgets.Nodes), []string{"added g-0"})
	wantList(t, "the relationships that the feed of the gadgets tells, which the gadget holds", linkEntries(gadgets.Links), []string{"added g-0 -owns-> w-0 (inverse)"})
	both := w.k.feed(w.allow, []graphhistory.Population{w.gadgets, w.widgets, w.widgets}, "", "")
	if len(both.Nodes) != len(widgets.Nodes)+len(gadgets.Nodes) || len(both.Links) != 1 || len(both.Keys) != 1 {
		t.Errorf("the feed of two populations does not hold what the feeds of each of them hold: %v %v %v", nodeEntries(both.Nodes), linkEntries(both.Links), keyEntries(both.Keys))
	}
	if both.Coverage.Partial || both.Truncation.Truncated || micros(t, "the Settled of a feed", both.Settled) == 0 {
		t.Errorf("a feed of populations that were observed throughout says it is partial, cut, or settled at no instant: %+v", both)
	}
	for what, query := range map[string]graphhistory.PopulationChangesQuery{
		"no population": {Populations: nil, From: "", To: "", Limit: 0, Cursor: "", Allow: w.allow},
		"a window that does not start before it ends": {
			Populations: []graphhistory.Population{w.widgets}, From: w.marks[2], To: w.marks[1], Limit: 0, Cursor: "", Allow: w.allow,
		},
	} {
		if _, err := w.k.b.PopulationChanges(w.k.ctx, query); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("a feed with %s was answered with %v, and not as one that is not valid", what, err)
		}
	}
}

func sentenceFeedPagesAndWindows(t T, harness Harness) {
	w := start(t, harness).feedWorld()
	populations := []graphhistory.Population{w.widgets}
	whole := w.k.feed(w.allow, populations, "", "")
	if len(whole.Nodes) < fewestPages || !slices.IsSortedFunc(whole.Nodes, func(a, b graphhistory.NodeChange) int { return compareInstants(a.At, b.At) }) {
		t.Fatalf("the changes of a feed are not in order of time: %v", nodeEntries(whole.Nodes))
	}
	// The pages of a feed hold the changes of its window once each, and the last has no cursor.
	var paged []string
	for _, page := range w.k.feedPages(w.allow, populations, "", "", pageOfTwo) {
		if len(page.Nodes)+len(page.Links)+len(page.Keys) > pageOfTwo {
			t.Errorf("a page of two entries holds %d", len(page.Nodes)+len(page.Links)+len(page.Keys))
		}
		paged = append(paged, nodeEntries(page.Nodes)...)
		paged = append(paged, keyEntries(page.Keys)...)
	}
	slices.Sort(paged)
	want := append(nodeEntries(whole.Nodes), keyEntries(whole.Keys)...)
	slices.Sort(want)
	wantList(t, "the pages of a feed, followed to the last", paged, want)

	// A change at an instant is in one window and not in the one that follows.
	boundary := whole.Nodes[twoLevels].At
	earlier := w.k.feed(w.allow, populations, "", boundary)
	later := w.k.feed(w.allow, populations, boundary, "")
	tiled := append(nodeEntries(earlier.Nodes), nodeEntries(later.Nodes)...)
	slices.Sort(tiled)
	wantList(t, "the changes of two windows that follow each other", tiled, nodeEntries(whole.Nodes))
	if !slices.ContainsFunc(earlier.Nodes, func(change graphhistory.NodeChange) bool { return change.At == boundary }) {
		t.Errorf("the change at the end of a window is not in it")
	}
	if slices.ContainsFunc(later.Nodes, func(change graphhistory.NodeChange) bool { return change.At == boundary }) {
		t.Errorf("the change at the start of a window is in it")
	}

	// A window that begins where the answer before it was complete up to misses nothing and repeats nothing.
	first := w.k.feed(w.allow, populations, "", "")
	w.k.give(w.widgets, []graphhistory.Upsert{keyed("", "w-4", "1")})
	w.k.settle()
	next := w.k.feed(w.allow, populations, first.Settled, "")
	wantList(t, "the changes after the instant that an answer was complete up to", nodeEntries(next.Nodes), []string{"added w-4"})
}

func sentenceKeyFeedTellsTheKeys(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1), held(kindOther, valueV2))})
	first := k.mark()
	k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1))})
	k.give(gadgets, []graphhistory.Upsert{keyed("", nameG0, "1", referring(kindID, valueV1))})
	k.settle()

	wantList(t, "the keys that began and ended", keyEntries(k.keyChanges(allow, nil, "", "", 0, "").Keys), []string{
		entryG0UsesKey, entryW0HoldsKey, entryW0HoldsOther, entryW0LosesOther,
	})
	wantList(t, "the keys of one kind", keyEntries(k.keyChanges(allow, []string{kindOther}, "", "", 0, "").Keys), []string{
		entryW0HoldsOther, entryW0LosesOther,
	})
	wantList(t, "the keys of a kind that was held and one that was referred to", keyEntries(k.keyChanges(allow, []string{kindID}, "", "", 0, "").Keys), []string{
		entryG0UsesKey, entryW0HoldsKey,
	})
	wantList(t, "the keys of a window that begins after the first of them", keyEntries(k.keyChanges(allow, nil, first, "", 0, "").Keys), []string{
		entryG0UsesKey, entryW0LosesOther,
	})

	wantList(t, "the keys of a window that ends at the first of them", keyEntries(k.keyChanges(allow, nil, "", first, 0, "").Keys), []string{
		entryW0HoldsKey, entryW0HoldsOther,
	})

	// The pages hold every key of the window once, in order of time.
	var paged []graphhistory.KeyChange
	cursor := ""
	for range attempts {
		page := k.keyChanges(allow, nil, "", "", 1, cursor)
		if len(page.Keys) > 1 || micros(t, "the Settled of a read of keys", page.Settled) == 0 {
			t.Errorf("a page of one key holds %d, or is settled at no instant", len(page.Keys))
		}
		paged = append(paged, page.Keys...)
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	wantList(t, "the pages of a read of keys, followed to the last", keyEntries(paged), keyEntries(k.keyChanges(allow, nil, "", "", 0, "").Keys))
	if !slices.IsSortedFunc(paged, func(a, b graphhistory.KeyChange) int { return compareInstants(a.At, b.At) }) {
		t.Errorf("the keys that began and ended are not in order of time: %v", paged)
	}
	tooMany := make([]string, graphhistory.MaxKeyKinds+1)
	for i := range tooMany {
		tooMany[i] = kindID + strconv.Itoa(i)
	}
	if _, err := k.b.KeyChanges(k.ctx, graphhistory.KeyChangesQuery{Kinds: tooMany, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a read of the keys of more kinds than the bound was answered with %v, and not as one that is not valid", err)
	}
}

func sentenceCommittedCarriesAnInstant(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0)
	k.eventually("the population to be named", func() bool { return k.events.namedSince(0, a) })
	k.quiet()
	mark := k.events.count()
	k.pass()
	k.change(a, nameW0, "2")
	k.eventually("the change to be named", func() bool { return k.events.namedSince(mark, a) })
	clock := micros(t, "the clock", k.b.Clock())
	changed := k.history(allow, a, nameW0).Versions[0].From
	for _, event := range k.events.since(mark) {
		if event.Kind != graphhistory.EventCommitted || !names(event, a) {
			continue
		}
		at := micros(t, "the instant of an event", event.At)
		if event.At == "" || at > clock {
			t.Errorf("an event says it is complete up to %q, which is no instant of the history, or is later than its clock %d", event.At, clock)
			continue
		}
		// A read of the window that ends at the instant of the event holds the change that the event names.
		feed := k.feed(allow, []graphhistory.Population{a}, "", event.At)
		if !slices.ContainsFunc(feed.Nodes, func(change graphhistory.NodeChange) bool {
			return change.Kind == graphhistory.ChangeModified && change.At == changed
		}) {
			t.Errorf("the window that ends at the instant of an event, %s, does not hold the change that it names, made at %s", event.At, changed)
		}
	}
}

// populationRuns reads a page of the runs that link the resources of populations in a window.
func (k *kit) populationRuns(query graphhistory.PopulationActionRunsQuery) graphhistory.PopulationActionRunsResult {
	k.t.Helper()
	page, err := k.b.PopulationActionRuns(k.ctx, query)
	k.must("PopulationActionRuns", err)
	k.must("population action page validation", page.Validate(query))
	return page
}

func runsOf(populations []graphhistory.Population, allow []graphhistory.Population) graphhistory.PopulationActionRunsQuery {
	return graphhistory.PopulationActionRunsQuery{Populations: populations, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}
}

func runIDs(page graphhistory.PopulationActionRunsResult) []string {
	ids := make([]string, len(page.Runs))
	for i, run := range page.Runs {
		ids[i] = run.RunID
	}
	return ids
}

func sentenceActionPopulationsReturnTheirRuns(t T, harness Harness) {
	k := start(t, harness)
	nodes, pods := k.pop("nodes"), k.pop("pods")
	allow := []graphhistory.Population{nodes, pods}
	node := targetLink(nodes, "worker", "node-uid")
	pod := graphhistory.ActionLink{
		Node: ref(pods, "web"), Incarnation: "pod-uid", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionUncertain,
	}
	for _, run := range []struct {
		id    string
		links []graphhistory.ActionLink
	}{{nameR1, []graphhistory.ActionLink{node, pod}}, {nameR2, []graphhistory.ActionLink{pod}}, {runThree, []graphhistory.ActionLink{node}}} {
		k.must("record "+run.id, k.recordAction(k.actionRun(run.id, "succeeded", run.links...)))
		k.pass()
	}

	onlyPods := k.populationRuns(runsOf([]graphhistory.Population{pods}, allow))
	wantList(t, "the runs that link the pods, oldest first", runIDs(onlyPods), []string{nameR1, nameR2})
	if len(onlyPods.Runs) > 0 && !slices.Equal(onlyPods.Runs[0].Links, []graphhistory.ActionLink{pod}) {
		t.Errorf("a run is returned with the links of populations that the read did not name: %+v", onlyPods.Runs[0].Links)
	}
	both := k.populationRuns(runsOf([]graphhistory.Population{pods, nodes}, allow))
	wantList(t, "the runs that link the pods or the nodes, oldest first", runIDs(both), []string{nameR1, nameR2, runThree})
	if len(both.Runs) > 0 && len(both.Runs[0].Links) != linksOfOwner {
		t.Errorf("a run is returned with %d of the 2 links to the resources of the populations that the read named", len(both.Runs[0].Links))
	}
	if micros(t, "the Settled of a read of runs", both.Settled) == 0 {
		t.Errorf("a read of runs is settled at no instant")
	}

	// The pages hold every run of the window once, in order of time, and a cursor is good for the read that gave it.
	query := runsOf([]graphhistory.Population{pods, nodes}, allow)
	query.Limit = 1
	var ids []string
	for range attempts {
		page := k.populationRuns(query)
		ids = append(ids, runIDs(page)...)
		if query.Cursor = page.Next; query.Cursor == "" {
			break
		}
		if len(ids) == 1 {
			other := runsOf([]graphhistory.Population{pods}, allow)
			other.Limit, other.Cursor = 1, query.Cursor
			if _, err := k.b.PopulationActionRuns(k.ctx, other); !errors.Is(err, graphhistory.ErrInvalid) {
				t.Errorf("a cursor was taken for a read of other populations: %v", err)
			}
		}
	}
	wantList(t, "the pages of a read of runs, followed to the last", ids, []string{nameR1, nameR2, runThree})
}

func sentenceActionPopulationsHaveAWindow(t T, harness Harness) {
	k := start(t, harness)
	pods := k.pop("pods")
	allow := []graphhistory.Population{pods}
	pod := targetLink(pods, "web", "pod-uid")
	for _, id := range []string{nameR1, nameR2, runThree} {
		k.must("record "+id, k.recordAction(k.actionRun(id, "succeeded", pod)))
		k.pass()
	}
	// A run says when it was recorded, and the window holds the instant that it was recorded at.
	runs := k.populationRuns(runsOf([]graphhistory.Population{pods}, allow)).Runs
	if len(runs) != threeVersions || runs[0].Recorded == "" {
		t.Fatalf("the runs that were recorded are %d, and a run does not say when it was recorded: %+v", len(runs), runs)
	}
	window := runsOf([]graphhistory.Population{pods}, allow)
	window.From = runs[0].Recorded
	wantList(t, "the runs after the instant the first was recorded", runIDs(k.populationRuns(window)), []string{nameR2, runThree})
	window.To = runs[1].Recorded
	wantList(t, "the runs after the instant the first was recorded, and up to the second", runIDs(k.populationRuns(window)), []string{nameR2})
	window.From = runs[1].Recorded
	window.To = runs[0].Recorded
	if _, err := k.b.PopulationActionRuns(k.ctx, window); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a window that does not start before it ends was answered with %v, and not as one that is not valid", err)
	}
}

func sentenceActionPopulationsAreWindowedByTheirRecording(t T, harness Harness) {
	k := start(t, harness)
	pods := k.pop("pods")
	allow := []graphhistory.Population{pods}
	populations := []graphhistory.Population{pods}
	pod := targetLink(pods, "web", "pod-uid")
	k.list(pods, upsert("", "web", "1"))
	k.settle()

	// The host stamps when a run finished from its own clock, and a worker records it later: the run that is recorded last is the one that finished first.
	early := k.actionRun(nameR1, "succeeded", pod)
	k.pass()
	first := k.actionRun(nameR2, "succeeded", pod)
	k.must("record "+first.RunID, k.recordAction(first))
	k.pass()
	window := k.populationRuns(runsOf(populations, allow))
	wantList(t, "the runs recorded so far", runIDs(window), []string{nameR2})
	if len(window.Runs) == 0 {
		// The window of a read that names no end ends at the instant its answer is complete up to, so an answer that is complete up to before the run holds none.
		t.Fatalf("an answer that is complete up to %s holds no run, though one was recorded for its list before it was read", window.Settled)
	}
	recorded := micros(t, "the instant the first run was recorded", window.Runs[0].Recorded)
	settled := micros(t, "the Settled of the read of runs", window.Settled)
	if recorded == 0 || settled < recorded {
		t.Errorf("an answer that holds a run recorded at %d is complete up to %d, which is before it", recorded, settled)
	}

	// The run that finished first is recorded when the window that ended at the Settled of the answer has gone by, and belongs to the window that follows.
	k.eventually("the commit of the first run to be told", func() bool { return k.events.namedSince(0, pods) })
	k.quiet()
	mark := k.events.count()
	k.must("record "+early.RunID, k.recordAction(early))
	k.pass()
	followed := runsOf(populations, allow)
	followed.From = window.Settled
	following := k.populationRuns(followed)
	wantList(t, "the runs of the window that begins where the answer was complete up to", runIDs(following), []string{nameR1})
	if len(following.Runs) == 1 {
		if got := micros(t, "the instant a run that finished early was recorded", following.Runs[0].Recorded); got <= settled {
			t.Errorf("a run that was recorded after the Settled of an answer, %d, says it was recorded at %d, which is not after it", settled, got)
		}
	}
	ended := runsOf(populations, allow)
	ended.To = window.Settled
	wantList(t, "the runs of the window that ends where the answer was complete up to", runIDs(k.populationRuns(ended)), []string{nameR2})
	wantList(t, "the runs of both windows, in order of the commits and not of the times they finished", runIDs(k.populationRuns(runsOf(populations, allow))), []string{nameR2, nameR1})

	// The commit of the run is told, and a window that ends at the instant that the event says holds it.
	k.eventually("the commit of the run to be told", func() bool { return k.events.namedSince(mark, pods) })
	for _, event := range k.events.since(mark) {
		if !names(event, pods) || micros(t, "the instant of an event", event.At) <= settled {
			continue
		}
		told := runsOf(populations, allow)
		told.To = event.At
		told.From = window.Settled
		if !slices.Contains(runIDs(k.populationRuns(told)), nameR1) {
			t.Errorf("the window that ends at %s, the instant that the event of the commit of a run says it is complete up to, does not hold the run", event.At)
		}
	}
}
