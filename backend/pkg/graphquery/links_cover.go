package graphquery

import (
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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

// asJoined is what the join of an answer knew of each type of a connection: a type that the index knew less of when the read began its join than it does now is told as it was then, and one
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
		case then[k].Phase != links.Indexed:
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
	live := why == access.NeverRecorded && l.hasLive(key)
	if live {
		_, live = l.live[key][state.Type]
	}
	if !live && why != access.Reads && why != access.Unlisted {
		return false
	}
	if !atNow {
		if live && len(coverage.Left) < MaxUnobserved {
			coverage.Left = append(coverage.Left, LeftOut{Plugin: key.Plugin, Connection: key.Connection, Type: state.Type})
		}
		return false
	}
	if state.Phase == links.Indexed && !state.Polled {
		return false
	}
	if len(coverage.Indexing) < MaxUnobserved {
		coverage.Indexing = append(coverage.Indexing, Indexing{
			Plugin: key.Plugin, Connection: key.Connection, Type: state.Type, State: indexStateOf(state.Phase), Polled: state.Polled,
			Stale: links.Stale(*state, now), ListedAt: instantOf(state.ListedAt), Dropped: 0,
		})
	}
	return true
}

func indexStateOf(phase links.Phase) IndexState {
	switch phase {
	case links.Cold:
		return IndexCold
	case links.Listing:
		return IndexListing
	case links.Indexed:
		return IndexIndexed
	case links.Failed:
		return IndexFailed
	}
	return IndexCold
}
