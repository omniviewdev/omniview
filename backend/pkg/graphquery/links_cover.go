package graphquery

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// completeLinks joins the keys of the nodes of an answer that the history does not join, when the read is of now, and says how far to trust the links of the answer. A read of another
// instant has no live end to join: the live index holds what is now, and what the history does not record is told as left out.
func (c *call) completeLinks(ctx context.Context, j *joiner) error {
	if j.atNow {
		if err := j.join(ctx); err != nil {
			return err
		}
	}
	j.finish()
	j.coverage()
	return ctx.Err()
}

// coverage uses the same admitted connections as the join. A timeout is reported even if it occurred after observation.
// Left and Dropped from the index are connection-wide and type-wide totals, not counts of admitted resources. Neither is passed on.
func (j *joiner) coverage() {
	j.c.linkCoverage(&j.hood.Coverage, j.atNow, j.seam)
	for _, connection := range j.c.reach.Connections() {
		if types := j.whole[connection.Key]; len(types) > 0 {
			j.hood.Coverage.Listed = append(j.hood.Coverage.Listed, Listed{Plugin: connection.Plugin, Connection: connection.Connection, Types: types})
		}
	}
}

// linkCoverage says how far to trust the links of an answer that follows links, for the connections of its reach alone: the types whose keys the index does not know as of now (read at now), or
// the types that are live only (read at another instant, which has no live end), and the connections that stalled. seam says that the history made the answer, so that a connection it did not
// read is not named twice.
func (c *call) linkCoverage(coverage *Coverage, atNow, seam bool) {
	l := c.link
	now := c.hub.watches.clock.Now()
	var total int
	for _, connection := range c.reach.Connections() {
		key := connection.Key
		if l.walk.Stalled(key) {
			coverage.Partial = true
			if seam && connection.Reason != access.Reads && !l.linkedOnly(key) {
				continue // skipped already named this connection before a stub lookup encountered its backoff.
			}
			coverage.Skipped = append(coverage.Skipped, Skipped{Plugin: key.Plugin, Connection: key.Connection, Reason: SkipNotObserved})
			continue
		}
		if connection.Reason != access.Reads && connection.Reason != access.NeverRecorded {
			continue
		}
		held := l.src.Indexing(key.Plugin, key.Connection, c.person && atNow && l.used[key])
		types := asJoined(l.indexed[key], held.Types)
		for i := range types {
			if c.tell(coverage, atNow, key, &types[i], now) {
				total++
			}
		}
	}
	if total > MaxUnobserved {
		coverage.IndexingTotal = total
	}
}

// rootProof is what a linked read that follows links knows of one root of its answer, of which [joiner.countIsExact] says whether its count is exact.
type rootProof struct {
	root  *Resource
	types []string
	// unobserved are the populations that the history did not observe.
	unobserved []Population
	found      *linkedEnds
	// live says that the root is recorded by no history: the hub joined all that holds its values from the index.
	live bool
	// unjoined says, of a recorded root, that the history may not have joined by the rules in force.
	unjoined bool
	// listed are the recorded holders that the history listed the root with, by the value of the capped side that joined them.
	listed map[matchKey][]graphhistory.Ref
}

// countIsExact is the one proof that a count of a root of a linked read that follows links is exact; a count that it does not prove is a lower bound. It is asked of the root that was joined
// last, at the instant of now, which did not change while it was read.
func (j *joiner) countIsExact(proof *rootProof) bool {
	// The hub cut nothing, and it added no live end to what the history counted.
	if proof.found.cut || proof.found.more || (!proof.live && len(proof.found.ends) > 0) {
		return false
	}
	if !j.knowsKeys(proof.root) {
		return false
	}
	if !proof.live && j.leftOut(proof) {
		return false
	}
	// Nothing is linked to a root that holds no key. That no rule in force takes a key of a root anywhere proves nothing: the plugin that brings the rule may not be planned yet.
	if len(j.keys) == 0 {
		return true
	}
	if proof.unjoined || slices.ContainsFunc(proof.types, func(typ string) bool { return !j.countedByHistory(typ, proof) }) {
		return false
	}
	for i := range j.l.bearing {
		if !j.knowsBearing(&j.l.bearing[i], proof) {
			return false
		}
	}
	return proof.live || !j.mayHaveFilledCap(proof.listed)
}

// leftOut says whether a type that was asked for is one that the connection of the root does not record though a declared relationship names it: the history then counted none of those
// relationships. A live walk reads them itself.
func (j *joiner) leftOut(proof *rootProof) bool {
	return slices.ContainsFunc(j.l.bearing, func(one KeyBearing) bool {
		return one.Plugin == proof.root.PluginID && one.Connection == proof.root.Route.Connection &&
			slices.ContainsFunc(proof.types, func(typ string) bool { return slices.Contains(one.LeftOut, typ) })
	})
}

// countedByHistory says of a type of the host's own, of which nothing but the history says that a list is whole, that the history counted it, or that the caller may not read the host's: it did only for a recorded root whose
// reach observes the type. A type of any other source is none of its business.
func (j *joiner) countedByHistory(typ string, proof *rootProof) bool {
	host := access.HostKey()
	if !strings.HasPrefix(typ, hostgraph.Prefix) ||
		!slices.ContainsFunc(j.c.reach.Connections(), func(one access.Connection) bool { return one.Key == host && one.Reason != access.NotPermitted }) {
		return true
	}
	return !proof.live && j.c.reach.Observes(host, typ)
}

// knowsKeys says whether what a root holds is known: the index lists its type whole, or the host says that its type declares no key. The host's own resources are in no index.
func (j *joiner) knowsKeys(root *Resource) bool {
	key := access.Key{Plugin: root.PluginID, Connection: root.Route.Connection}
	typ := root.Reference.Address.Type
	if key == access.HostKey() || j.l.walk.Stalled(key) {
		return false
	}
	if slices.ContainsFunc(j.l.indexed[key], func(state links.TypeState) bool { return state.Type == typ }) {
		return j.listedWhole(key, typ)
	}
	return slices.ContainsFunc(j.l.bearing, func(one KeyBearing) bool {
		return one.Plugin == key.Plugin && one.Connection == key.Connection && one.Planned && !slices.Contains(one.Types, typ)
	})
}

// knowsBearing says whether every resource of a connection that could be linked to the root is known: each type that bears keys, and was asked for, is either recorded and was observed in
// every scope, so that the history lists it, or lives only in the index and is listed whole there. The hub reads the holders of a live root from the index, of every type, the recorded ones
// included; and it reads from it whether the recorded holders of a value fill the cap, whatever their type.
func (j *joiner) knowsBearing(one *KeyBearing, proof *rootProof) bool {
	key := access.Key{Plugin: one.Plugin, Connection: one.Connection}
	if !one.Planned || j.l.walk.Stalled(key) {
		return false
	}
	return !slices.ContainsFunc(one.Types, func(typ string) bool { return !j.knowsType(key, typ, proof) })
}

// knowsType is [joiner.knowsBearing] of one type that bears keys.
func (j *joiner) knowsType(key access.Key, typ string, proof *rootProof) bool {
	asked := slices.Contains(proof.types, typ)
	if !j.c.reach.Observes(key, typ) {
		return (!asked && !proof.live) || (j.l.livesInIndex(key, typ) && j.listedWhole(key, typ))
	}
	if (asked || proof.live) && !j.c.reach.ObservesWhole(key, typ) {
		return false
	}
	if asked && slices.ContainsFunc(proof.unobserved, func(pop Population) bool { return pop.Connection == key.Connection && pop.Type == typ }) {
		return false
	}
	// The holders of a recorded type are read from the index for a live root, and to say whether they fill the cap.
	return (!proof.live && len(j.capped) == 0) || j.listedWhole(key, typ)
}

// listedWhole says whether the index knows every resource of a type that bears a key, as it did when the read began.
func (j *joiner) listedWhole(key access.Key, typ string) bool {
	return slices.ContainsFunc(j.l.indexed[key], func(state links.TypeState) bool {
		return state.Type == typ && state.Complete()
	})
}

// livesInIndex says whether a type of a connection is followed for its keys alone.
func (l *linkCall) livesInIndex(key access.Key, typ string) bool {
	return l.hasLive(key) && slices.Contains(l.live[key], typ)
}

// mayHaveFilledCap says whether a value that the root joined on the capped side has as many recorded holders that the caller reads as the cap: the history may then have left some out,
// which it says to no one. A holder that admission refuses takes a place of the history's cap and is not counted here, since a count that told of it would tell of the refusal.
func (j *joiner) mayHaveFilledCap(listed map[matchKey][]graphhistory.Ref) bool {
	return slices.ContainsFunc(j.capped, func(value cappedValue) bool {
		holders := slices.Clone(j.values[value.ends].recorded)
		for _, ref := range listed[value.listed] {
			if !slices.Contains(holders, ref) {
				holders = append(holders, ref)
			}
		}
		return len(holders) >= graphhistory.MaxLinksPerReference
	})
}

// namePending names in the coverage of an answer of now what of the types asked for is not known yet: a connection that the host has made no plan of, and a type that a connection plans, does
// not observe and does not follow in the index. It says whether it named a type: a count of the answer is then no more than a lower bound.
func (c *call) namePending(coverage *Coverage, types []string) bool {
	named := false
	for _, one := range c.link.bearing {
		if one.Planned {
			continue
		}
		coverage.Partial = true
		skipped := Skipped{Plugin: one.Plugin, Connection: one.Connection, Reason: SkipNotObserved}
		if !slices.Contains(coverage.Skipped, skipped) {
			coverage.Skipped = append(coverage.Skipped, skipped)
		}
	}
	for _, connection := range c.reach.Connections() {
		if connection.Reason == access.NotPermitted {
			continue
		}
		for _, unobserved := range connection.Unobserved {
			pop := Population{Connection: connection.Connection, Type: unobserved.Type, Scope: ""}
			if !slices.Contains(types, unobserved.Type) || c.link.livesInIndex(connection.Key, unobserved.Type) {
				continue
			}
			named = true
			if containsPopulation(coverage.Unobserved, pop) {
				continue
			}
			coverage.Partial = true
			coverage.UnobservedTotal++
			if len(coverage.Unobserved) < MaxUnobserved {
				coverage.Unobserved = append(coverage.Unobserved, pop)
			}
		}
	}
	return named
}

// asJoined is what the join of an answer knew of each type of a connection: a type that the index did not know all of when the read began its join is told as it was then, and one
// that it did not know at all as being listed. A listing that ends while the read is under way was joined by nothing.
func asJoined(then, now []links.TypeState) []links.TypeState {
	types := slices.Clone(now)
	for i := range types {
		k := slices.IndexFunc(then, func(state links.TypeState) bool { return state.Type == types[i].Type })
		switch {
		case k < 0:
			if types[i].Phase == links.Indexed {
				types[i].Phase = links.Listing
			}
		case !then[k].Complete():
			types[i] = then[k]
		}
	}
	for _, state := range then {
		if !slices.ContainsFunc(now, func(held links.TypeState) bool { return held.Type == state.Type }) {
			types = append(types, state)
		}
	}
	return types
}

// tell reports only types that the reach observes or the host explicitly follows for keys alone.
func (c *call) tell(coverage *Coverage, atNow bool, key access.Key, state *links.TypeState, now time.Time) bool {
	l := c.link
	route := resourcev2.AccessRoute{Connection: key.Connection}
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: state.Type, Scope: nil, ID: ""}, Incarnation: nil}
	_, why := c.reach.Ref(key.Plugin, route, reference)
	live := why == access.NeverRecorded && l.livesInIndex(key, state.Type)
	// A recorded type that the history does not read just now, of which the index shows what was seen last.
	held := why == access.NotObserved && state.Shown() && awaited(c.reach, key, state.Type)
	if !live && !held && why != access.Reads && why != access.Unlisted {
		return false
	}
	if !atNow {
		if live && len(coverage.Left) < MaxUnobserved {
			coverage.Left = append(coverage.Left, LeftOut{Plugin: key.Plugin, Connection: key.Connection, Type: state.Type})
		}
		return false
	}
	if state.Phase == links.Indexed && state.Whole && !state.Polled {
		return false
	}
	if len(coverage.Indexing) < MaxUnobserved {
		coverage.Indexing = append(coverage.Indexing, Indexing{
			Plugin: key.Plugin, Connection: key.Connection, Type: state.Type, State: indexStateOf(state), Polled: state.Polled,
			Stale: links.Stale(*state, now), ListedAt: instantOf(state.ListedAt), Dropped: 0,
		})
	}
	return true
}

// indexStateOf is how the state of a type is told. A list that ended and was not whole is told as one that failed, which the window words as a list that failed or left some out.
func indexStateOf(state *links.TypeState) IndexState {
	switch state.Phase {
	case links.Cold:
		return IndexCold
	case links.Listing:
		return IndexListing
	case links.Indexed:
		if !state.Whole {
			return IndexFailed
		}
		return IndexIndexed
	case links.Failed:
		return IndexFailed
	}
	return IndexCold
}
