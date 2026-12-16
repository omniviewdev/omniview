package graphhistorytest

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The size that the reference gives what it holds, in bytes: a fixed cost for each row and the length of the text it keeps. It is a measure of the
// history and not of memory, and it is the same for every environment, so that what two environments hold compares.
const (
	identityOverhead = 48
	versionOverhead  = 64
	edgeOverhead     = 48
	keyOverhead      = 32
)

func identityBytes(ref graphhistory.Ref) int64 {
	return identityOverhead + int64(len(ref.Environment)+len(ref.Type)+len(ref.Scope)+len(ref.Name))
}

func versionBytes(v *version) int64 {
	size := versionOverhead + int64(len(v.incarnation)+len(v.attributes)+len(v.revision))
	for key, value := range v.labels {
		size += int64(len(key) + len(value))
	}
	for _, key := range v.withheld {
		size += int64(len(key))
	}
	return size
}

func edgeBytes(e *edge) int64 {
	return edgeOverhead + int64(len(e.relationship)+len(e.label)+len(e.origin)+len(e.attributes)) + identityBytes(e.target)
}

func keyBytes(k *keyInterval) int64 {
	return keyOverhead + int64(len(k.key.Kind)+len(k.key.Value)+len(k.key.Relationship))
}

// usedBytes is how much the history holds of an environment: the identities of its resources, their versions and the relationships and keys they
// carry, those that ended and those that go on.
func (g *graph) usedBytes(environment graphhistory.Environment) int64 {
	var used int64
	for ref, res := range g.resources {
		if ref.Environment != environment {
			continue
		}
		used += identityBytes(ref)
		for _, v := range res.versions {
			used += versionBytes(v)
		}
	}
	for holder, set := range g.out {
		if holder.Environment == environment {
			for _, held := range set.all {
				used += edgeBytes(held)
				if g.is(mutEdgeAttributesNotCounted) {
					// A reference that is broken to count the attributes of an edge against no cap holds them for nothing.
					used -= int64(len(held.attributes))
				}
			}
		}
	}
	for holder, set := range g.keys {
		if holder.Environment == environment {
			for _, held := range set.all {
				used += keyBytes(held)
			}
		}
	}
	return used
}

// endOf returns the instant at which the oldest interval of an environment that has ended did, or the newest when newest is set, and zero when no
// interval has ended: what is left is live state, which a cap never deletes.
func (g *graph) endOf(environment graphhistory.Environment, newest bool) int64 {
	var found int64
	for _, end := range g.endsOf(environment) {
		if end != 0 && (found == 0 || (newest && end > found) || (!newest && end < found)) {
			found = end
		}
	}
	return found
}

// endsOf lists the instants at which the versions, relationships and keys of an environment ended, and zero for each that goes on.
func (g *graph) endsOf(environment graphhistory.Environment) []int64 {
	var ends []int64
	for ref, res := range g.resources {
		if ref.Environment == environment {
			for _, v := range res.versions {
				ends = append(ends, v.to)
			}
		}
	}
	for holder, set := range g.out {
		if holder.Environment == environment {
			for _, held := range set.all {
				ends = append(ends, held.to)
			}
		}
	}
	for holder, set := range g.keys {
		if holder.Environment == environment {
			for _, held := range set.all {
				ends = append(ends, held.to)
			}
		}
	}
	return ends
}

// liveOnly deletes what an environment holds that is live: a reference that is broken to give way to its cap when nothing is left to expire does it.
func (g *graph) liveOnly(environment graphhistory.Environment) {
	for _, ref := range slices.SortedFunc(maps.Keys(g.resources), compareRefs) {
		if ref.Environment != environment {
			continue
		}
		res := g.resources[ref]
		res.versions = nil
		if set := g.out[ref]; set != nil {
			for _, held := range slices.Clone(set.all) {
				g.drop(held)
			}
		}
		if set := g.keys[ref]; set != nil {
			for _, held := range slices.Clone(set.all) {
				g.dropKey(held)
			}
		}
		g.release(res)
	}
}

// enforceCapLocked expires the oldest history of an environment, until it holds no more than its cap or holds nothing that has ended. It says
// whether it expired anything.
func (r *Reference) enforceCapLocked(environment graphhistory.Environment) bool {
	limit := r.caps[environment]
	if limit == 0 || r.is(mutCapIgnored) {
		return false
	}
	only := environment
	if r.is(mutCapTouchesOthers) {
		only = ""
	}
	expired := false
	for r.graph.usedBytes(environment) > limit {
		horizon := r.graph.endOf(environment, r.is(mutCapExpiresNewest))
		if horizon == 0 {
			if r.is(mutCapExpiresLive) {
				r.graph.liveOnly(environment)
				expired = true
			}
			break
		}
		r.graph.expire(horizon, only)
		expired = true
	}
	return expired
}

// enforceCapsLocked enforces the cap of every environment that has one, and returns the environments whose history gave way, in order.
func (r *Reference) enforceCapsLocked() []graphhistory.Environment {
	var expired []graphhistory.Environment
	for _, environment := range slices.Sorted(maps.Keys(r.caps)) {
		if r.enforceCapLocked(environment) && !r.is(mutCapSilent) {
			expired = append(expired, environment)
		}
	}
	return expired
}

// capRefusesLocked reports whether a reference that is broken to refuse a write at the cap refuses a frame: the environment holds no room for what
// the frame would add.
func (r *Reference) capRefusesLocked(f *frame) bool {
	limit := r.caps[f.population.Environment]
	if limit == 0 || !r.is(mutCapRefusesWrites) {
		return false
	}
	var added int64
	for i := range f.upserts {
		added += versionBytes(opened(&f.upserts[i], f.upserts[i].Incarnation, 0))
	}
	return r.graph.usedBytes(f.population.Environment)+added > limit
}

// SetCap sets, or removes, the size cap of an environment, and begins the expiry that a cap below what the environment holds asks for.
func (r *Reference) SetCap(ctx context.Context, request graphhistory.CapRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !r.is(mutCapAcceptsInvalid) {
		if err := request.Validate(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return graphhistory.ErrClosed
	}
	if r.graph.environments[request.Environment] == nil && !r.is(mutCapAcceptsInvalid) {
		r.mu.Unlock()
		return graphhistory.ErrNotFound
	}
	if request.Bytes != 0 {
		r.caps[request.Environment] = request.Bytes
	} else if !r.is(mutCapRemovalKeeps) {
		delete(r.caps, request.Environment)
	}
	var done commit
	if r.enforceCapLocked(request.Environment) && !r.is(mutCapSilent) {
		done = commit{populations: nil, overflow: []graphhistory.Environment{request.Environment}, at: r.commitAtLocked(r.tickLocked())}
	}
	r.mu.Unlock()
	r.announce(done)
	return nil
}

// environmentsUsageLocked says what each environment that holds history or has a cap holds against its cap, in order of environment. An environment that a pass
// is clearing is not there, as it is in no horizon: it reads as one that the history does not hold. A reference that is broken to list it lists what is left of it.
func (r *Reference) environmentsUsageLocked() []graphhistory.EnvironmentUsage {
	if r.is(mutCapNotReported) {
		return []graphhistory.EnvironmentUsage{}
	}
	usage := []graphhistory.EnvironmentUsage{}
	for _, handle := range r.graph.sortedEnvironments() {
		if r.hiddenLocked(handle) && !r.is(mutClearListsUsage) {
			continue
		}
		used, limit := r.graph.usedBytes(handle), r.caps[handle]
		if used == 0 && limit == 0 {
			continue
		}
		usage = append(usage, graphhistory.EnvironmentUsage{
			Environment: handle, UsedBytes: used, CapBytes: limit, OverCap: limit != 0 && used > limit && !r.is(mutCapNeverOver),
		})
	}
	return usage
}
