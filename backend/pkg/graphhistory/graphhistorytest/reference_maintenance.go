package graphhistorytest

import (
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// hiddenLocked reports whether no read answers from an environment: a pass that clears it is under way, and until it ends or is abandoned
// the environment reads as one that the history does not hold. A reference that is broken to answer during a pass never says so.
func (r *Reference) hiddenLocked(handle graphhistory.Environment) bool {
	return r.actions.clears[handle].active != 0 && !r.is(mutClearReadsDuringPass)
}

// reachableLocked returns the populations of an allow list that a read may reach: those of an environment that is being cleared are not
// there for it. It returns the list itself when the read reaches all of it.
func (r *Reference) reachableLocked(allow []graphhistory.Population) []graphhistory.Population {
	hidden := func(population graphhistory.Population) bool { return r.hiddenLocked(population.Environment) }
	if len(r.actions.clears) == 0 || !slices.ContainsFunc(allow, hidden) {
		return allow
	}
	return slices.DeleteFunc(slices.Clone(allow), hidden)
}

// horizonsLocked lists the history start of each environment that holds history and is not being cleared, in order of environment.
func (r *Reference) horizonsLocked() []graphhistory.Horizon {
	var horizons []graphhistory.Horizon
	for _, handle := range r.graph.sortedEnvironments() {
		if start := r.graph.environments[handle].start; start != 0 && !r.hiddenLocked(handle) {
			horizons = append(horizons, graphhistory.Horizon{Environment: handle, HistoryStart: instant(start)})
		}
	}
	return horizons
}

// historyStartLocked is the earliest instant the history answers for an environment that is not being cleared, and the empty instant while it
// holds none.
func (r *Reference) historyStartLocked() graphhistory.Instant {
	var first int64
	for handle, env := range r.graph.environments {
		if env.start != 0 && !r.hiddenLocked(handle) && (first == 0 || env.start < first) {
			first = env.start
		}
	}
	return instant(first)
}

// discardLocked drops what the sink holds for an environment that a pass begins to clear: the frames that are not committed, and the
// listings that are open. A sink takes no frame for an environment that is being cleared, so it holds nothing for it.
func (r *Reference) discardLocked(handle graphhistory.Environment) {
	kept := r.held[:0]
	for i := range r.held {
		if r.held[i].population.Environment != handle {
			kept = append(kept, r.held[i])
		}
	}
	clear(r.held[len(kept):])
	r.held = kept
	for id := range r.named {
		if id.Environment == handle {
			delete(r.named, id)
			delete(r.staged, id)
		}
	}
}

// begin makes the history of an environment that a pass cleared start at the fence of the pass. The history holds nothing of the environment
// at or before the fence, and a read that reaches before it says so.
func (g *graph) begin(handle graphhistory.Environment, fence int64) {
	env := g.environments[handle]
	env.start, env.cut = max(env.start, fence), max(env.cut, fence)
}

// expire takes the horizon of an expiry: what ended at or before it is deleted, the resources that are left with nothing are released, and
// no environment that holds history starts before it. It returns how many rows it deleted. The periods in which a population was observed
// are kept, so that the first instant it was observed stays what the history says it is. An expiry that names an environment touches that one
// alone, as the size cap of an environment does; with none it touches every environment, as the host's expiry by age does.
func (g *graph) expire(horizon int64, only graphhistory.Environment) int {
	within := func(ref graphhistory.Ref) bool { return only == "" || ref.Environment == only }
	deleted := g.expireVersions(horizon, within) + g.expireEdges(horizon, within) + g.expireKeys(horizon, within)
	for ref, res := range g.resources {
		if within(ref) && len(res.versions) == 0 && g.holdsNoEdge(ref) && g.holdsNoKey(ref) {
			g.release(res)
			deleted++
		}
	}
	for handle, env := range g.environments {
		if only != "" && handle != only {
			continue
		}
		env.cut = max(env.cut, horizon)
		if env.start != 0 {
			env.start = max(env.start, horizon)
		}
	}
	return deleted
}

// expireVersions deletes the versions of the resources that within names that ended at or before a horizon, and returns how many.
func (g *graph) expireVersions(horizon int64, within func(graphhistory.Ref) bool) int {
	deleted := 0
	for _, res := range g.resources {
		if !within(res.ref) {
			continue
		}
		before := len(res.versions)
		res.versions = slices.DeleteFunc(res.versions, func(v *version) bool { return v.to != 0 && v.to <= horizon })
		deleted += before - len(res.versions)
	}
	return deleted
}

// expireEdges deletes the relationships held by the resources that within names that ended at or before a horizon, and returns how many.
func (g *graph) expireEdges(horizon int64, within func(graphhistory.Ref) bool) int {
	deleted := 0
	for holder, set := range g.out {
		if !within(holder) {
			continue
		}
		var expired []*edge
		set.all = slices.DeleteFunc(set.all, func(held *edge) bool {
			gone := held.to != 0 && held.to <= horizon
			if gone {
				expired = append(expired, held)
			}
			return gone
		})
		for _, held := range expired {
			g.forget(held)
		}
		deleted += len(expired)
	}
	return deleted
}

// expireKeys deletes the keys of the resources that within names that ended at or before a horizon, and returns how many.
func (g *graph) expireKeys(horizon int64, within func(graphhistory.Ref) bool) int {
	var expired []*keyInterval
	for holder, set := range g.keys {
		if !within(holder) {
			continue
		}
		set.all = slices.DeleteFunc(set.all, func(held *keyInterval) bool {
			gone := held.to != 0 && held.to <= horizon
			if gone {
				expired = append(expired, held)
			}
			return gone
		})
	}
	for _, held := range expired {
		g.forgetKey(held)
	}
	return len(expired)
}

// holdsNoEdge reports whether a resource holds no relationship that the history keeps.
func (g *graph) holdsNoEdge(ref graphhistory.Ref) bool {
	set := g.out[ref]
	return set == nil || len(set.all) == 0
}

// forget takes an edge out of the relationships that point at its target.
func (g *graph) forget(held *edge) {
	g.in[held.target] = slices.DeleteFunc(g.in[held.target], func(known *edge) bool { return known == held })
	if len(g.in[held.target]) == 0 {
		delete(g.in, held.target)
	}
}

// drop deletes a relationship that its holder kept, current or not.
func (g *graph) drop(held *edge) {
	if set := g.out[held.holder]; set != nil {
		set.all = slices.DeleteFunc(set.all, func(known *edge) bool { return known == held })
		for key, live := range set.live {
			if live == held {
				delete(set.live, key)
			}
		}
	}
	g.forget(held)
}

// release deletes the identity of a resource that holds no version and no relationship.
func (g *graph) release(res *resource) {
	delete(g.resources, res.ref)
	delete(g.out, res.ref)
	delete(g.keys, res.ref)
	if index := g.types[typeKey{environment: res.ref.Environment, typ: res.ref.Type}]; index != nil {
		index.resources = slices.DeleteFunc(index.resources, func(known *resource) bool { return known == res })
	}
}

// clear deletes, at most limit rows of them, what the history recorded of an environment that began before a fence, and says whether any is
// left. A step takes the relationships before the versions of the resources at their ends, so that nothing that is left refers to what a step
// removed, then the periods in which the populations were observed, and the identities that are left with nothing last. What began at or
// after the fence stays.
func (g *graph) clear(handle graphhistory.Environment, fence int64, limit int) (int, bool) {
	rows := g.clearRows(handle, fence)
	done := min(limit, len(rows))
	for _, drop := range rows[:done] {
		drop()
	}
	return done, len(rows) > done
}

// clearRows lists what a pass over an environment deletes, one function for each row, in the order a step takes them.
func (g *graph) clearRows(handle graphhistory.Environment, fence int64) []func() {
	var edges, versions, identities []func()
	for _, ref := range slices.SortedFunc(maps.Keys(g.resources), compareRefs) {
		if ref.Environment != handle {
			continue
		}
		res := g.resources[ref]
		heldEdges, edgeStays := g.edgeRows(ref, fence)
		heldKeys, keyStays := g.keyRows(ref, fence)
		heldVersions, versionStays := versionRows(res, fence)
		edges, versions = append(edges, heldEdges...), append(versions, heldVersions...)
		edges = append(edges, heldKeys...)
		if !edgeStays && !keyStays && !versionStays {
			identities = append(identities, func() { g.release(res) })
		}
	}
	return slices.Concat(edges, versions, g.runRows(handle, fence), identities)
}

// edgeRows lists the deletions of the relationships that a resource holds and that began before a fence, and says whether one that began at or
// after it is left.
func (g *graph) edgeRows(ref graphhistory.Ref, fence int64) ([]func(), bool) {
	var rows []func()
	stays := false
	if set := g.out[ref]; set != nil {
		for _, held := range set.all {
			if held.from < fence {
				rows = append(rows, func() { g.drop(held) })
			} else {
				stays = true
			}
		}
	}
	return rows, stays
}

// keyRows lists the deletions of the keys that a resource carried and that began before a fence, and says whether one that began at or after it is
// left.
func (g *graph) keyRows(ref graphhistory.Ref, fence int64) ([]func(), bool) {
	var rows []func()
	stays := false
	if set := g.keys[ref]; set != nil {
		for _, held := range set.all {
			if held.from < fence {
				rows = append(rows, func() { g.dropKey(held) })
			} else {
				stays = true
			}
		}
	}
	return rows, stays
}

// versionRows lists the deletions of the versions of a resource that began before a fence, and says whether one that began at or after it is
// left.
func versionRows(res *resource, fence int64) ([]func(), bool) {
	var rows []func()
	stays := false
	for _, v := range res.versions {
		if v.from < fence {
			rows = append(rows, func() {
				res.versions = slices.DeleteFunc(res.versions, func(known *version) bool { return known == v })
			})
		} else {
			stays = true
		}
	}
	return rows, stays
}

// runRows lists the deletions of the periods, in the populations of an environment, in which a population was observed that began before a
// fence.
func (g *graph) runRows(handle graphhistory.Environment, fence int64) []func() {
	var rows []func()
	for _, id := range slices.SortedFunc(maps.Keys(g.populations), comparePopulations) {
		if id.Environment != handle {
			continue
		}
		observed := g.populations[id]
		for _, run := range observed.runs {
			if run.from < fence {
				rows = append(rows, func() {
					observed.runs = slices.DeleteFunc(observed.runs, func(known interval) bool { return known == run })
				})
			}
		}
	}
	return rows
}
