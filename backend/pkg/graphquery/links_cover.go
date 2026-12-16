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

// coverage says how far the links of the answer are to be trusted, for the connections the caller may read and for no other: the types whose keys the live index does not know as of now,
// what the host left out of the keys of their resources, and, for a read of another instant than now, the types whose live ends it could not join. A connection the caller may not read is not
// named, whatever the index holds of it, and no count of it is told.
func (j *joiner) coverage() {
	now := j.c.hub.watches.clock.Now()
	var total int
	for _, key := range j.readable() {
		held := j.l.src.Indexing(key.Plugin, key.Connection, j.c.person && j.atNow)
		for i := range held.Types {
			if !j.atNow {
				j.leave(key, &held.Types[i])
			} else if j.tell(key, &held.Types[i], now) {
				total++
			}
		}
		if j.atNow {
			j.leftOf(key, held.Left)
		}
	}
	if total > MaxUnobserved {
		j.hood.Coverage.IndexingTotal = total
	}
}

// readable lists the connections of the index that the caller may read, once each and in order.
func (j *joiner) readable() []access.Key {
	var connections []access.Key
	for _, state := range j.l.src.States(nil) {
		key := access.Key{Plugin: state.Plugin, Connection: state.Connection}
		if len(connections) > 0 && connections[len(connections)-1] == key {
			continue
		}
		if j.c.hub.policy.Permits(j.c.principal, key) {
			connections = append(connections, key)
		}
	}
	return connections
}

// tell says how the index knows a type of a connection, when that is worth telling, up to the cap on what a coverage lists, and whether it was.
func (j *joiner) tell(key access.Key, state *links.TypeState, now time.Time) bool {
	entry, told := indexingOf(key.Connection, state, links.Stale(*state, now))
	if told && len(j.hood.Coverage.Indexing) < MaxUnobserved {
		j.hood.Coverage.Indexing = append(j.hood.Coverage.Indexing, entry)
	}
	return told
}

// leftOf says what the host left out of the keys of a connection's resources, up to the cap on what a coverage lists.
func (j *joiner) leftOf(key access.Key, left []KeyLeft) {
	for _, one := range left {
		if len(j.hood.Coverage.KeysLeft) < MaxUnobserved {
			j.hood.Coverage.KeysLeft = append(j.hood.Coverage.KeysLeft, KeysLeft{Connection: key.Connection, Kind: one.Kind, Reason: one.Reason, Count: one.Count})
		}
	}
}

// leave says that a type that the history does not record has live ends that a read of another instant left out: its resources exist only as the connection shows them now.
func (j *joiner) leave(key access.Key, state *links.TypeState) {
	route := resourcev2.AccessRoute{Connection: key.Connection}
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: state.Type, Scope: nil, ID: ""}, Incarnation: nil}
	if _, why := j.c.reach.Ref(key.Plugin, route, reference); why == access.Reads || why == access.Unlisted {
		return
	}
	if len(j.hood.Coverage.Left) < MaxUnobserved {
		j.hood.Coverage.Left = append(j.hood.Coverage.Left, LeftOut{Connection: key.Connection, Type: state.Type})
	}
}

// indexingOf says how the index knows one type of a connection, and whether that is worth telling: a type that is kept current by updates and was listed, with nothing left out for want of
// room, is known as of now and is not told. One that is polled is told with the time it was listed, so that a window can say what the links are as of.
func indexingOf(connection string, state *links.TypeState, stale bool) (Indexing, bool) {
	entry := Indexing{
		Connection: connection, Type: state.Type, State: indexStateOf(state.Phase), Polled: state.Polled, Stale: stale, ListedAt: instantOf(state.ListedAt), Dropped: state.Dropped,
	}
	return entry, state.Phase != links.Indexed || state.Polled || state.Dropped > 0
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
