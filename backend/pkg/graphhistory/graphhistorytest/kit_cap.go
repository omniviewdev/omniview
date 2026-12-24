package graphhistorytest

import (
	"errors"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	// capVersions is how many revisions the sentences about the size cap give one resource, and firstRevision the number of the first: two digits
	// for all of them, so that what the history holds of the resource at its last revision is as large in every environment.
	capVersions   = 40
	firstRevision = 10
	// capWrites is how many revisions are written to an environment that is at its cap.
	capWrites = 10
	// capRoom is the factor by which a cap that the history fits is larger than what the history holds, and capHalf the divisor that takes a cap halfway
	// between the history of one version and the history of all of them.
	capRoom = 2
	capHalf = 2
	// capHuge is a size that no history holds, which a cap is never.
	capHuge = 1 << 40
)

// listedUsage says what Info lists of an environment against its cap, and whether it lists the environment at all.
func (k *kit) listedUsage(environment graphhistory.Environment) (graphhistory.EnvironmentUsage, bool) {
	k.t.Helper()
	info, err := k.b.Info(k.ctx)
	k.must("Info", err)
	for _, usage := range info.Environments {
		if usage.Environment == environment {
			return usage, true
		}
	}
	return graphhistory.EnvironmentUsage{Environment: environment, UsedBytes: 0, CapBytes: 0, OverCap: false}, false
}

// usage says what the history holds of an environment against its cap: nothing and no cap for an environment that Info does not list.
func (k *kit) usage(environment graphhistory.Environment) graphhistory.EnvironmentUsage {
	k.t.Helper()
	usage, _ := k.listedUsage(environment)
	return usage
}

func (k *kit) setCap(environment graphhistory.Environment, bytes int64) error {
	k.t.Helper()
	return k.b.SetCap(k.ctx, graphhistory.CapRequest{Environment: environment, Bytes: bytes})
}

// revisionLabel is the revision that the sentences about the size cap give a resource at its i-th change.
func revisionLabel(i int) string { return strconv.Itoa(firstRevision + i) }

// revisionsOf returns the revisions that the history holds of a resource, newest first, and the coverage of the answer.
func (k *kit) revisionsOf(population graphhistory.Population, name string) ([]int, graphhistory.Coverage) {
	k.t.Helper()
	result, err := k.b.History(k.ctx, graphhistory.HistoryQuery{
		Node: ref(population, name), From: "", To: "", Limit: graphhistory.MaxHistoryVersions, Cursor: "", Allow: []graphhistory.Population{population},
	})
	k.must("History", err)
	revisions := make([]int, len(result.Versions))
	for i, version := range result.Versions {
		revision, parseErr := strconv.Atoi(version.Labels[labelRev])
		k.must("the revision of a version", parseErr)
		revisions[i] = revision
	}
	return revisions, result.Coverage
}

// capWorld is three environments that hold the same resource through the same revisions, except that the last holds one: the one the sentences cap, one
// they leave alone, and one that tells what the resource at its last revision comes to by itself, which is as little as the history of the first can be
// made to hold.
type capWorld struct {
	k                      *kit
	capped, control, alone graphhistory.Population
}

func (k *kit) capWorld() *capWorld {
	world := &capWorld{
		k: k, capped: k.pop(typeWidgets),
		control: graphhistory.Population{Environment: k.environment("control"), Type: typeWidgets, Scope: ""},
		alone:   graphhistory.Population{Environment: k.environment("alone"), Type: typeWidgets, Scope: ""},
	}
	for i := range capVersions {
		k.give(world.capped, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(i))})
		k.give(world.control, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(i))})
		k.pass()
	}
	k.give(world.alone, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(capVersions-1))})
	k.flush()
	return world
}

func sentenceCapExpiresTheOldestFirst(t T, harness Harness) {
	w := start(t, harness).capWorld()
	k := w.k
	full, alone := k.usage(w.capped.Environment).UsedBytes, k.usage(w.alone.Environment).UsedBytes
	if full <= alone || alone == 0 {
		t.Fatalf("an environment that holds %d versions of a resource holds %d, and one that holds one version holds %d: usage does not grow with history", capVersions, full, alone)
	}
	before, started := k.revisionsOf(w.capped, nameW0)
	untouched := k.usage(w.control.Environment).UsedBytes
	limit := alone + (full-alone)/capHalf
	// What was recorded is told before the cap is set, so that what is told after it is the cap's.
	k.eventually("the commits to be told", func() bool { return k.events.namedSince(0, w.capped) })
	k.quiet()
	mark := k.events.count()
	k.must("SetCap", k.setCap(w.capped.Environment, limit))
	k.eventually("the history of the environment to fit its cap", func() bool { return k.usage(w.capped.Environment).UsedBytes <= limit })
	if usage := k.usage(w.capped.Environment); usage.CapBytes != limit || usage.OverCap {
		t.Errorf("an environment that holds what its cap allows says it holds %d against a cap of %d, or that it is over it: %+v", usage.UsedBytes, limit, usage)
	}

	// What is left is the newest of the history, with no gap: the oldest of it went, and the history starts later.
	left, coverage := k.revisionsOf(w.capped, nameW0)
	if len(left) == 0 || len(left) >= len(before) || left[0] != firstRevision+capVersions-1 {
		t.Fatalf("a history that gave way to its cap holds the revisions %v of %v, and not the newest of them", left, before)
	}
	if len(left) < capHalf {
		t.Errorf("a history that gave way to its cap, which half of it fits, holds nothing but its live state: %v", left)
	}
	for i := 1; i < len(left); i++ {
		if left[i] != left[i-1]-1 {
			t.Errorf("a history that gave way to its cap does not hold the newest revisions without a gap: %v", left)
			break
		}
	}
	if compareInstants(coverage.HistoryStart, started.HistoryStart) <= 0 {
		t.Errorf("the history of an environment that expired for its cap starts at %s, which is not later than %s", coverage.HistoryStart, started.HistoryStart)
	}
	k.eventually("the expiry to be told", func() bool { return k.events.namedSince(mark, w.capped) })

	// Another environment is as it was, and so is the one that has no cap.
	if kept, _ := k.revisionsOf(w.control, nameW0); len(kept) != capVersions || k.usage(w.control.Environment).UsedBytes != untouched {
		t.Errorf("an environment with no cap lost history to the cap of another: %d versions, %d bytes, and it held %d", len(kept), k.usage(w.control.Environment).UsedBytes, untouched)
	}

	// A write is never refused, and the history gives way again for it.
	for i := range capWrites {
		if err := k.b.Update(w.capped, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(capVersions+i))}, nil); err != nil {
			t.Fatalf("a write to an environment at its cap was answered with %v", err)
		}
		k.pass()
	}
	k.flush()
	k.eventually("the history to fit its cap again", func() bool { return k.usage(w.capped.Environment).UsedBytes <= limit })
	if newest, _ := k.revisionsOf(w.capped, nameW0); len(newest) == 0 || newest[0] != firstRevision+capVersions+capWrites-1 {
		t.Errorf("the newest write to an environment at its cap is not what its history holds: %v", newest)
	}
}

func sentenceCapNeverDeletesLiveState(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	for i := range capVersions {
		k.give(widgets, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(i)), upsert("", nameW1, revisionLabel(i))})
		k.pass()
	}
	k.flush()
	used := k.usage(k.env).UsedBytes

	// A cap that the live state alone is over leaves nothing but the live state, says so, and does not refuse what is written next.
	k.must("SetCap", k.setCap(k.env, 1))
	k.eventually("the environment to say it is over its cap", func() bool { return k.usage(k.env).OverCap })
	usage := k.usage(k.env)
	if usage.CapBytes != 1 || usage.UsedBytes >= used || usage.UsedBytes <= usage.CapBytes {
		t.Errorf("an environment whose live state is over its cap says %+v, and it held %d before", usage, used)
	}
	for _, name := range []string{nameW0, nameW1} {
		if left, _ := k.revisionsOf(widgets, name); len(left) != 1 || left[0] != firstRevision+capVersions-1 {
			t.Errorf("what an environment kept of %s when its live state is over its cap is %v, and not its live state alone", name, left)
		}
	}
	if err := k.b.Update(widgets, []graphhistory.Upsert{upsert("", "w-2", "1")}, nil); err != nil {
		t.Fatalf("a write to an environment that is over its cap was answered with %v", err)
	}
	k.flush()
	wantList(t, "the resources of an environment that is over its cap", matchNames(k.find(allow, findOf(typeWidgets, "")).Matches), []string{matchW0, matchW1, matchW2})

	// A cap that the live state fits clears it, and a cap of zero removes it.
	k.must("SetCap", k.setCap(k.env, k.usage(k.env).UsedBytes*capRoom))
	if usage = k.usage(k.env); usage.OverCap || usage.CapBytes == 0 {
		t.Errorf("an environment that holds less than its cap says it is over it, or has no cap: %+v", usage)
	}
	k.must("SetCap", k.setCap(k.env, 0))
	if usage = k.usage(k.env); usage.OverCap || usage.CapBytes != 0 {
		t.Errorf("an environment whose cap was removed says it has one: %+v", usage)
	}
}

func sentenceCapIsAnEnvironmentsToSet(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	k.snapshot(widgets, nameW0)
	k.flush()
	k.eventually("the population to be named", func() bool { return k.events.namedSince(0, widgets) })
	k.quiet()
	for what, request := range map[string]graphhistory.CapRequest{
		"no environment":                   {Environment: "", Bytes: 1},
		"a negative size":                  {Environment: k.env, Bytes: -1},
		"a size that is huge and negative": {Environment: k.env, Bytes: -capHuge},
	} {
		if err := k.b.SetCap(k.ctx, request); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("a cap with %s was answered with %v, and not as one that is not valid", what, err)
		}
	}
	if err := k.setCap("never-ensured", 1); !errors.Is(err, graphhistory.ErrNotFound) {
		t.Errorf("a cap for an environment that was never ensured was answered with %v, and not as one that is not found", err)
	}
	if usage := k.usage(k.env); usage.CapBytes != 0 || usage.UsedBytes == 0 || usage.OverCap {
		t.Errorf("an environment that holds history and has no cap says %+v", usage)
	}

	// The cap is reported against the usage, and a cap that the history fits expires nothing.
	limit := k.usage(k.env).UsedBytes * capRoom
	mark := k.events.count()
	k.must("SetCap", k.setCap(k.env, limit))
	if usage := k.usage(k.env); usage.CapBytes != limit || usage.OverCap {
		t.Errorf("a cap that was set is reported as %+v", usage)
	}
	k.quiet()
	if k.events.namedSince(mark, widgets) {
		t.Errorf("a cap that expired nothing was told as a change")
	}
}
