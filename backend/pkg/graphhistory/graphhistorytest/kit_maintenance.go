package graphhistorytest

import (
	"context"
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// otherEnvironment ensures a second environment of the history, apart from the one of the kit.
func (k *kit) otherEnvironment() graphhistory.Environment {
	k.t.Helper()
	environment, err := k.b.EnsureEnvironment(k.ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: kitUIDScheme, Value: "other", Strong: true, Exclusive: false}}, DisplayName: "other",
	})
	k.must("EnsureEnvironment", err)
	return environment
}

// horizonOf is the history start that Info says of an environment, and the empty instant when it says none.
func (k *kit) horizonOf(environment graphhistory.Environment) graphhistory.Instant {
	k.t.Helper()
	info, err := k.b.Info(k.ctx)
	k.must("Info", err)
	for _, horizon := range info.Horizons {
		if horizon.Environment == environment {
			return horizon.HistoryStart
		}
	}
	return ""
}

// typeCounts reads how many resources the catalog counts of each type of the allowed populations.
func (k *kit) typeCounts(allow []graphhistory.Population) map[string]int {
	k.t.Helper()
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	counts := make(map[string]int, len(catalog.Types))
	for _, entry := range catalog.Types {
		counts[entry.Name] = entry.Count
	}
	return counts
}

// namingReads runs, for a resource of a population, the reads that name an environment, and returns what each of them answered with.
func (k *kit) namingReads(allow []graphhistory.Population, population graphhistory.Population, name string) map[string]error {
	k.t.Helper()
	root := ref(population, name)
	_, history := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: root, From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow})
	_, neighbourhood := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{Root: root, At: "", Up: 1, Down: 1, Relationships: nil, MaxNodes: 0, Allow: allow})
	_, changes := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
		Root: root, Up: 1, Down: 1, Relationships: nil, From: "", To: "", Limit: 0, Cursor: "", Allow: allow,
	})
	_, find := k.b.Find(k.ctx, graphhistory.FindQuery{
		Environment: population.Environment, Type: population.Type, Scope: population.Scope, Prefix: "", At: "", Limit: 0, Cursor: "", Allow: allow,
		IncludeRemoved: false,
	})
	_, coverage := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{
		Environment: population.Environment, Units: []graphhistory.Unit{unit(population.Type)}, Type: "", From: "", To: "", Allow: allow,
	})
	return map[string]error{"History": history, "Neighbourhood": neighbourhood, "Changes": changes, "Find": find, "Coverage": coverage}
}

// wantHidden says that every read that names an environment answers as it does for one that the history does not hold, for each resource of
// a population that is given by name.
func (k *kit) wantHidden(allow []graphhistory.Population, population graphhistory.Population, names []string) {
	k.t.Helper()
	for _, name := range names {
		for read, err := range k.namingReads(allow, population, name) {
			if !notFound(err) {
				k.t.Errorf("a %s of %s, in an environment that a pass is clearing, was answered with %v, and not as one that is not found", read, name, err)
			}
		}
	}
}

func sentenceMaintenanceExpire(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0, nameW1)
	k.settle()
	// The widgets are not observed for a while, and listed again: this gap is of the history that the expiry deletes.
	k.must("Reset", k.b.Reset(a, graphhistory.ResetStopped))
	k.settle()
	k.snapshot(a, nameW0, nameW1)
	k.settle()
	early := k.b.Clock()
	k.pass()
	k.change(a, nameW0, "2")
	k.settle()
	k.give(a, nil, remove("", nameW1))
	k.settle()
	horizon := k.b.Clock()
	k.pass()
	k.change(a, nameW0, "3")
	k.settle()
	if started := k.horizonOf(k.env); started == "" || micros(t, "the history start", started) >= micros(t, "the horizon", horizon) {
		t.Fatalf("the history of the environment starts at %q, which is not before the horizon %s", started, horizon)
	}

	// The first call raises the history start to the horizon: from then on what ended at or before it does not exist for a read, whether or
	// not the pass has deleted it yet.
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	request := graphhistory.ExpireRequest{Horizon: horizon, MaxRows: 1}
	var result graphhistory.ExpireResult
	removed := 0
	for range attempts {
		var err error
		result, err = k.b.Expire(ctx, request)
		k.must("Expire", err)
		if result.Removed > request.MaxRows {
			t.Errorf("a step of an expiry that may do %d rows of work did %d", request.MaxRows, result.Removed)
		}
		removed += result.Removed
		wantList(t, "the revisions of a resource while its history expires", revisions(k.history(allow, a, nameW0).Versions), []string{"3", "2"})
		if !result.More {
			break
		}
	}
	if result.More {
		t.Fatalf("an expiry did not finish")
	}
	// The first version of w-0 and the only version of w-1 ended before the horizon: a pass that finishes has deleted them, and not only hidden them.
	const endedBeforeTheHorizon = 2
	if removed < endedBeforeTheHorizon {
		t.Errorf("an expiry that finished removed %d rows, and not at least the %d versions that ended before its horizon", removed, endedBeforeTheHorizon)
	}
	if result.HistoryStart != horizon {
		t.Errorf("an expiry says the history starts at %q, and not at its horizon %q", result.HistoryStart, horizon)
	}
	if started := k.horizonOf(k.env); started != horizon {
		t.Errorf("Info says the history of the environment starts at %q after an expiry, and not at its horizon %q", started, horizon)
	}

	k.wantExpiredHistoryGone(allow, a, early, horizon)
}

// wantExpiredHistoryGone says what the reads of a history that was expired hold of the history that went. A resource of which every version expired is not found, as
// one that was never recorded is. A read of an instant before the history starts holds nothing, and says so. A window that reaches before it holds the changes after
// it, and none at or before.
func (k *kit) wantExpiredHistoryGone(allow []graphhistory.Population, a graphhistory.Population, early, horizon graphhistory.Instant) {
	k.t.Helper()
	if _, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(a, nameW1), From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow}); !notFound(err) {
		k.t.Errorf("the history of a resource of which every version expired was answered with %v, and not as one that is not found", err)
	}
	earlier := findOf(typeWidgets, "")
	earlier.At = early
	found := k.find(allow, earlier)
	if len(found.Matches) != 0 || !found.Coverage.BeforeHistoryStart {
		k.t.Errorf("a find of an instant before the history starts holds %d matches, and says before the history start %t", len(found.Matches), found.Coverage.BeforeHistoryStart)
	}
	wantKinds(k.t, "a window that reaches before the history start", k.changes(allow, ref(a, nameW0), 0, 0, "", "", 0, ""), map[string]string{nameW0: changeModified})
	k.wantReachAfterExpiry(allow, a, early, horizon)
}

// wantReachAfterExpiry says what the reads of a history that was expired say of how far they reach. A gap in the observation of a population before the history
// starts went with the history that expired, so a read from the start of the history says nothing of it; a read from an instant before the start says that it
// reaches before it; and a find that asks for what was removed reaches back without a bound, so it says so, whether or not a resource was left out, and a find that
// does not ask never reaches before the instant it reads.
func (k *kit) wantReachAfterExpiry(allow []graphhistory.Population, a graphhistory.Population, early, horizon graphhistory.Instant) {
	k.t.Helper()
	w0 := ref(a, nameW0)
	if whole := k.history(allow, a, nameW0).Coverage; whole.Partial || whole.BeforeHistoryStart {
		k.t.Errorf("a history from the start of the history says that it is partial, or reaches before the start, for a gap that expired: %+v", whole)
	}
	reaching, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: w0, From: early, To: "", Limit: pageSize, Cursor: "", Allow: allow})
	k.must("History", err)
	if !reaching.Coverage.BeforeHistoryStart || reaching.Coverage.Partial {
		k.t.Errorf("a history from an instant before the history starts does not say so, or says that it is partial: %+v", reaching.Coverage)
	}
	if window := k.changes(allow, w0, 0, 0, "", "", 0, "").Coverage; window.Partial || window.BeforeHistoryStart {
		k.t.Errorf("changes from the start of the history say that they are partial, or reach before the start, for a gap that expired: %+v", window)
	}
	asked := findOf(typeWidgets, "")
	asked.IncludeRemoved = true
	if removed := k.find(allow, asked).Coverage; !removed.BeforeHistoryStart || removed.HistoryStart != horizon {
		k.t.Errorf("a find that asks for what was removed does not say that it reaches before the history start, %s: %+v", horizon, removed)
	}
	if plain := k.find(allow, findOf(typeWidgets, "")).Coverage; plain.BeforeHistoryStart {
		k.t.Errorf("a find that asks for what exists says that it reaches before the history start: %+v", plain)
	}
}

func sentenceMaintenanceQueued(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0)
	k.settle()
	// Two revisions are queued, and the horizon of an expiry is later than both of them.
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	k.pass()
	k.change(a, nameW0, "2")
	k.pass()
	k.change(a, nameW0, "3")
	horizon := k.b.Clock()
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	for range attempts {
		result, err := k.b.Expire(ctx, graphhistory.ExpireRequest{Horizon: horizon, MaxRows: 0})
		k.must("Expire", err)
		if !result.More {
			break
		}
	}

	// What ended at or before the horizon is not read, whenever it was written: the frames that were queued before it are written after, and are refused, or
	// written and expired, and the version that goes on past the horizon is kept.
	k.flush()
	for _, version := range k.history(allow, a, nameW0).Versions {
		if version.To != "" && micros(t, "the end of a version", version.To) <= micros(t, "the horizon", horizon) {
			t.Errorf("a version that ended at %s, before the horizon %s of an expiry, is read after the frames that were queued when the expiry took it were written", version.To, horizon)
		}
	}
}

func sentenceMaintenanceClear(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	other := k.otherEnvironment()
	b := graphhistory.Population{Environment: other, Type: typeWidgets, Scope: ""}
	allow := []graphhistory.Population{a, b}
	names := []string{nameW0, nameW1, nameW2}
	k.snapshot(a, names...)
	k.snapshot(b, nameW0)
	k.settle()
	spared := k.horizonOf(other)
	if k.horizonOf(k.env) == "" || spared == "" {
		t.Fatalf("an environment that was recorded has no history start in Info")
	}

	// While the pass is under way the environment reads as one that the history does not hold: a read that names it is not found, nothing of
	// it is counted, and Info tells neither a history start nor the usage of it. The other environment is read as before.
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	request := graphhistory.ClearRequest{Environment: k.env, Before: "", MaxRows: 1, Abandon: false}
	finished, under := false, 0
	for range attempts {
		result, err := k.b.Clear(ctx, request)
		k.must("Clear", err)
		if result.Removed > request.MaxRows {
			t.Errorf("a step of a clear that may do %d rows of work did %d", request.MaxRows, result.Removed)
		}
		request.Before = result.Before
		if finished = !result.More; finished {
			break
		}
		under++
		k.wantUnderPass(allow, a, b, names, spared)
	}
	if !finished || under == 0 {
		t.Fatalf("a clear of an environment of several rows did not take several steps of one row, or did not finish: %d steps under way", under)
	}
	fence := request.Before

	// After the last call the environment is held again and holds nothing recorded before the fence: its history starts at the fence.
	k.wantNone(allow, a, names)
	if started, kept := k.horizonOf(k.env), k.horizonOf(other); started != fence || kept != spared {
		t.Errorf("after a clear the history starts at %s in the cleared environment and at %s in the other, and not at the fence %s and as it did, %s",
			started, kept, fence, spared)
	}
	if counts := k.typeCounts(allow); !maps.Equal(counts, map[string]int{typeWidgets: 1}) {
		t.Errorf("the catalog counts %v after an environment was cleared, and not the one resource of the other", counts)
	}

	// What is recorded next is the first of a history that begins at the fence, and what was cleared does not come back.
	k.pass()
	k.snapshot(a, nameW3)
	k.settle()
	if got := k.history(allow, a, nameW3).Versions; len(got) != 1 || micros(t, "the start of a version", got[0].From) <= micros(t, "the fence", fence) {
		t.Errorf("what was recorded after a clear did not begin after its fence %s: %v", fence, got)
	}
	k.wantNone(allow, a, names)
	if started := k.horizonOf(k.env); started != fence {
		t.Errorf("a resource that was recorded after a clear moved the history start from the fence %s to %s", fence, started)
	}
}

// wantUnderPass says what the history shows while a pass clears the environment of the population a: the environment is not there for a read,
// nothing of it is counted, and Info tells neither a history start nor the usage of it, and the environment of the population b is as it was.
func (k *kit) wantUnderPass(allow []graphhistory.Population, a, b graphhistory.Population, names []string, spared graphhistory.Instant) {
	k.t.Helper()
	k.wantHidden(allow, a, names)
	if counts := k.typeCounts(allow); !maps.Equal(counts, map[string]int{typeWidgets: 1}) {
		k.t.Errorf("the catalog counts %v while an environment is being cleared, and not the one resource of the other", counts)
	}
	if shown := k.horizonOf(a.Environment); shown != "" {
		k.t.Errorf("Info says the history of an environment that is being cleared starts at %s", shown)
	}
	if usage, listed := k.listedUsage(a.Environment); listed {
		k.t.Errorf("Info lists the usage of an environment that is being cleared: %+v", usage)
	}
	if kept := k.horizonOf(b.Environment); kept != spared {
		k.t.Errorf("a pass over one environment moved the history start of another, from %s to %s", spared, kept)
	}
	if _, listed := k.listedUsage(b.Environment); !listed {
		k.t.Errorf("a pass over one environment took another out of the usage that Info lists")
	}
	untouched, err := k.b.Find(k.ctx, graphhistory.FindQuery{
		Environment: b.Environment, Type: typeWidgets, Scope: "", Prefix: "", At: "", Limit: 0, Cursor: "", Allow: []graphhistory.Population{b}, IncludeRemoved: false,
	})
	k.must("Find", err)
	wantList(k.t, "the widgets of the environment that is not cleared", matchNames(untouched.Matches), []string{matchW0})
}

// wantNone says that the history holds none of the resources of a population that are given by name, which is what a read of one that was
// cleared answers.
func (k *kit) wantNone(allow []graphhistory.Population, population graphhistory.Population, names []string) {
	k.t.Helper()
	for _, name := range names {
		if _, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(population, name), From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow}); !notFound(err) {
			k.t.Errorf("the history of %s, which a clear removed, was answered with %v, and not as one that is not found", name, err)
		}
	}
}

func sentenceMaintenanceAbandon(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	names := []string{nameW0, nameW1, nameW2}
	k.snapshot(a, names...)
	k.settle()
	started := k.horizonOf(k.env)

	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	step, err := k.b.Clear(ctx, graphhistory.ClearRequest{Environment: k.env, Before: "", MaxRows: 1, Abandon: false})
	k.must("Clear", err)
	if !step.More {
		t.Fatalf("a clear of an environment of several rows ended in a step of one row")
	}
	k.wantHidden(allow, a, names)

	// A call that abandons the pass takes no step and ends it: from then on the environment is held again, what the step removed stays removed,
	// and the rest is there. The history of the environment starts no later than it did.
	abandoned, err := k.b.Clear(ctx, graphhistory.ClearRequest{Environment: k.env, Before: step.Before, MaxRows: 0, Abandon: true})
	k.must("Clear (abandon)", err)
	if abandoned.Removed != 0 || abandoned.More {
		t.Errorf("a call that abandons a pass took a step, or says that more is left: %+v", abandoned)
	}
	if abandoned.Before != step.Before {
		t.Errorf("a call that abandons a pass says it ended the pass of %q, and not the pass of %q that it abandoned", abandoned.Before, step.Before)
	}
	left := len(k.find(allow, findOf(typeWidgets, "")).Matches)
	if left > len(names) || left < len(names)-step.Removed {
		t.Errorf("an abandoned pass that removed %d rows left %d of %d resources", step.Removed, left, len(names))
	}
	if now := k.horizonOf(k.env); now == "" || micros(t, "the history start", now) > micros(t, "the history start before the pass", started) {
		t.Errorf("an abandoned pass moved the history start from %s to %s", started, now)
	}
	k.wantRunsAfterAbandon()
}

// wantRunsAfterAbandon says that what an abandoned pass did not remove is there, and what it removed is not: an environment of two action runs
// and no graph rows has nothing else for a step of one row to take, so the step takes a run, or none, and the pass ends with the others.
func (k *kit) wantRunsAfterAbandon() {
	k.t.Helper()
	const runs = 2
	other := k.otherEnvironment()
	nodes := graphhistory.Population{Environment: other, Type: "nodes", Scope: ""}
	target := targetLink(nodes, "worker", "node-uid")
	for i := range runs {
		run := k.actionRun(numbered("run", i), "failed", target)
		run.Environment = other
		k.must("record an action run", k.recordAction(run))
		k.pass()
	}
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	step, err := k.b.Clear(ctx, graphhistory.ClearRequest{Environment: other, Before: "", MaxRows: 1, Abandon: false})
	k.must("Clear", err)
	if !step.More {
		k.t.Fatalf("a clear of an environment of two action runs ended in a step of one row")
	}
	_, err = k.b.Clear(ctx, graphhistory.ClearRequest{Environment: other, Before: step.Before, MaxRows: 0, Abandon: true})
	k.must("Clear (abandon)", err)
	if left := len(k.actionPage(actionQuery(target, nodes)).Runs); left != runs-step.Removed {
		k.t.Errorf("an abandoned pass that removed %d of %d action runs left %d", step.Removed, runs, left)
	}
}
