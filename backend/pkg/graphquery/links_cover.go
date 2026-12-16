package graphquery

import (
	"context"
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
	now := j.c.hub.watches.clock.Now()
	coverage := &j.hood.Coverage
	var total int
	for _, connection := range j.c.reach.Connections() {
		key := connection.Key
		if j.l.walk.Stalled(key) {
			coverage.Partial = true
			if j.seam && connection.Reason != access.Reads && !j.l.linkedOnly(key) {
				continue // skipped already named this connection before a stub lookup encountered its backoff.
			}
			coverage.Skipped = append(coverage.Skipped, Skipped{Plugin: key.Plugin, Connection: key.Connection, Reason: SkipNotObserved})
			continue
		}
		if len(j.l.indexed[key]) == 0 || (connection.Reason != access.Reads && connection.Reason != access.NeverRecorded) {
			continue
		}
		held := j.l.src.Indexing(key.Plugin, key.Connection, j.c.person && j.atNow && j.l.used[key])
		for i := range held.Types {
			if j.tell(key, &held.Types[i], now) {
				total++
			}
		}
	}
	if total > MaxUnobserved {
		coverage.IndexingTotal = total
	}
}

// tell reports only types that the reach observes or the host explicitly follows for keys alone.
func (j *joiner) tell(key access.Key, state *links.TypeState, now time.Time) bool {
	route := resourcev2.AccessRoute{Connection: key.Connection}
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: state.Type, Scope: nil, ID: ""}, Incarnation: nil}
	_, why := j.c.reach.Ref(key.Plugin, route, reference)
	live := why == access.NeverRecorded && j.l.hasLive(key)
	if live {
		_, live = j.l.live[key][state.Type]
	}
	if !live && why != access.Reads && why != access.Unlisted {
		return false
	}
	coverage := &j.hood.Coverage
	if !j.atNow {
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
