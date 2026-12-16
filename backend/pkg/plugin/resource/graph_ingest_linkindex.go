package resource

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/links"
)

// The host's live key index is filled by the ingest: a source that follows a type that declares keys tells it what it lists and what changes, whether or not the type is recorded
// ([GraphIngest.SetLinks]). An update source keeps it current by its updates. A polled source lists its type when its connection connects, and the index is as old as that list, until one
// of three things asks for another: a person's refresh ([GraphIngest.RefreshLinks]), and a person's read that finds a polled type older than [links.MaxAge] ([GraphIngest.LinkIndexing]).
// Nothing asks on a timer, and a list that failed is not tried again by the host. Both ways go through one function ([GraphIngest.relistKeys]): a connection is asked at most once in
// [links.RefreshInterval] whoever asks, and a request that comes while a list of the type is under way or asked for joins it.
//
// What the ingest holds of it is small: the index it was given, and the throttle that spaces the lists it asks for. Nothing of it is a service of a window: the hub reads the index through
// [links.Reader], and a window asks only for a refresh, which tells it what was done and nothing of what the index holds.

// ingestLinks is what the ingest holds of the live key index it keeps current.
type ingestLinks struct {
	index atomic.Pointer[links.Index]
	// switchMu serializes changes of the global switch while the retiring sessions are being forgotten.
	switchMu sync.Mutex
	// refreshes spaces the lists that a refresh, or a read that found a type stale, asks a connection for.
	refreshes *links.Throttle
}

func newIngestLinks() ingestLinks {
	return ingestLinks{index: atomic.Pointer[links.Index]{}, switchMu: sync.Mutex{}, refreshes: links.NewThrottle(links.RefreshInterval)}
}

// SetLinks gives the ingest the host's live key index: it is made the feed of keys (see [GraphIngest.SetKeyFeed]), so that every type that declares keys is followed for them whether or not
// it is recorded, and the ingest reads from it what it knows of each type. It is set once, when the host is wired, before a connection is ready.
func (g *GraphIngest) SetLinks(index *links.Index) {
	if previous := g.linkIndex.index.Swap(index); previous != nil && previous != index {
		previous.OnChange(nil)
	}
	if index == nil {
		g.SetKeyFeed(nil)
		return
	}
	// The handler is set before the feed, so that a change that the first frame makes is told: the registry's watches follow what the index changes from then on (see [GraphIngest.linksChanged]).
	index.OnChange(g.linksChanged)
	g.SetKeyFeed(index)
}

// linksChanged is the handler of the index's changes ([links.Index.OnChange]), set by [GraphIngest.SetLinks]: the index is not bound to a window, so what its change says goes to the registry of watches as the
// connection, the kinds of the keys that began or ended, and whether the phase of a list changed (see [GraphIngest.watchLinksChanged]), and nothing else of it. It is here, with the other code that fills the
// index, and not in the feed of the watches, which holds no type of the index.
func (g *GraphIngest) linksChanged(change links.Change) {
	g.watchLinksChanged(change.Plugin, change.Connection, change.Kinds, change.State)
}

// applyLinkSwitch closes registration before forgetting the index. A planner already reading a catalog cannot issue another session
// while the switch is off, and frames already in flight cannot repopulate the index. The planners own the final resets and cleanup.
func (g *GraphIngest) applyLinkSwitch() {
	g.linkIndex.switchMu.Lock()
	defer g.linkIndex.switchMu.Unlock()
	off := !g.settings.Active()
	g.mu.Lock()
	g.keys.off = off
	through := g.keys.sessions
	g.mu.Unlock()
	if !off {
		return
	}
	if index := g.linkIndex.index.Load(); index != nil {
		index.ForgetAll(through)
	}
	g.each(func(source *ingestSource) { source.cancel() })
}

// GraphRefreshOutcome says what a request to list the keys of a connection again did.
type GraphRefreshOutcome string

// The outcomes of a request to list again. They are declared together, in one block, because the binding generator orders the members of an enum by where they are declared.
const (
	// GraphRefreshStarted means that a list was asked for: the connection lists the types of its keys that no list is under way for.
	GraphRefreshStarted GraphRefreshOutcome = "started"
	// GraphRefreshJoined means that a list of the connection is under way, or asked for, and the request is one with it: no other is made.
	GraphRefreshJoined GraphRefreshOutcome = "joined"
	// GraphRefreshRefused means that the connection was asked to list less than an interval ago: nothing was asked, and RetryAt says when it may be.
	GraphRefreshRefused GraphRefreshOutcome = "refused"
	// GraphRefreshNone means that there is nothing to list: the connection is not connected, or none of its types is polled and bears keys, or none is stale.
	GraphRefreshNone GraphRefreshOutcome = "none"
)

// GraphRefreshLinksResult is what a request to list the keys of a connection again answers: what was done, and, for a refusal, when the request may come again. It says nothing of what the
// index holds.
type GraphRefreshLinksResult struct {
	Outcome GraphRefreshOutcome `json:"outcome"`
	// RetryAt is the instant a refused request may be made again, and empty otherwise.
	RetryAt graphquery.Instant `json:"retryAt"`
}

// RefreshLinks asks the connection to list the types of its keys that are polled again, for a person who asked: the types whose list is not under way, once in an interval. It never waits
// for a list, and a list that it asks for is made by the sources of the connection as they list when their connection connects.
func (g *GraphIngest) RefreshLinks(pluginID, connection string) GraphRefreshLinksResult {
	return g.relistKeys(pluginID, connection, false)
}

// relistKeys is the one way a list of the keys of a connection is asked for after it connected. It asks the sources of its polled types that bear keys, and no others, to list again: all
// of them for a person's refresh, and the ones that are stale for a read. A source whose list is under way, or asked for, is joined and asked for nothing, and the rest are asked once in an
// interval for the whole connection, whoever asks; a request that comes before the interval is over is refused, and says when it may come again.
func (g *GraphIngest) relistKeys(pluginID, connection string, onlyStale bool) GraphRefreshLinksResult {
	none := GraphRefreshLinksResult{Outcome: GraphRefreshNone, RetryAt: ""}
	if g == nil || !g.settings.Active() {
		return none
	}
	held := g.connection(pluginID, connection)
	if held == nil {
		return none
	}
	held.refreshMu.Lock()
	defer held.refreshMu.Unlock()
	now := g.clock.Now()
	index := g.linkIndex.index.Load()
	var idle []*ingestSource
	joined := false
	for _, source := range held.running() {
		switch {
		case !source.polledKeys():
		case source.busy():
			joined = true
		case !onlyStale || g.keysStale(index, source, now):
			idle = append(idle, source)
		}
	}
	if len(idle) > 0 {
		// Retirement forgets the throttle under this same lock. A selection made before a disconnect must not spend the next connection's interval.
		g.mu.Lock()
		if g.connections[held.key] != held || g.keys.off || g.stopped {
			g.mu.Unlock()
			return none
		}
		retry, taken := g.linkIndex.refreshes.Take(pluginID, connection, now)
		g.mu.Unlock()
		switch {
		case taken:
			for _, source := range idle {
				source.listAgain()
			}
			return GraphRefreshLinksResult{Outcome: GraphRefreshStarted, RetryAt: ""}
		case !joined:
			return GraphRefreshLinksResult{Outcome: GraphRefreshRefused, RetryAt: graphquery.Instant(graphhistory.InstantOf(retry))}
		}
	}
	if joined {
		return GraphRefreshLinksResult{Outcome: GraphRefreshJoined, RetryAt: ""}
	}
	return none
}

// polledKeys says that the source lists a type that is polled and bears keys, which the feed of keys is told of: the type a refresh may ask to be listed again.
func (s *ingestSource) polledKeys() bool {
	return s.typ.polled && s.keyFeed() != nil && s.alive()
}

// recordPoll backs off automatic relists independently for each failed type. An explicit refresh still uses the connection throttle.
func (s *ingestSource) recordPoll(err error) {
	if s.keyFeed() == nil {
		return
	}
	now := s.conn.ingest.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.pollRetry, s.pollDelay = time.Time{}, 0
		return
	}
	s.pollDelay = min(links.MaxAge, max(links.RefreshInterval, s.pollDelay+s.pollDelay))
	s.pollRetry = now.Add(s.pollDelay)
}

// keysStale says that a read of a person should ask for the type to be listed again, from what the index knows of it. A source the index has not heard of, or no index at all, says
// nothing of the age of the list.
func (g *GraphIngest) keysStale(index *links.Index, source *ingestSource, now time.Time) bool {
	if index == nil {
		return false
	}
	source.mu.Lock()
	retry := source.pollRetry
	source.mu.Unlock()
	if now.Before(retry) {
		return false
	}
	state, known := index.State(source.conn.key.pluginID, source.conn.key.connection, source.typ.typ)
	return known && links.Stale(state, now)
}

// GraphLinkIndexing says what the live key index knows of the keys of one connection, which a read that joins links says how far to trust them by: each type that bears keys with its phase,
// the time it was listed, and what was left out for want of room, and what the host left out of the keys it read.
type GraphLinkIndexing struct {
	// Types are the types of the connection that the ingest follows for their keys, sorted by type. A type that the index has not heard of is cold: its keys are not known yet.
	Types []links.TypeState
	// Left is what the ingest left out of the keys of the connection's resources, and why, with the custody that cannot hash a value of a sensitive kind said as it is (see
	// [GraphKeyCoverage.Withheld]).
	Left GraphKeyCoverage
}

// LinkIndexing says what the live key index knows of a connection now. When a person reads, it also asks, once, for the polled types of the connection that are older than
// [links.MaxAge] to be listed again, so that the answer is from the index as it is, with the time it is as of, and what the list changes when it lands is told by the change of the index
// and not waited for. A read that is not a person's asks for nothing.
func (g *GraphIngest) LinkIndexing(pluginID, connection string, person bool) GraphLinkIndexing {
	var result GraphLinkIndexing
	result.Types = g.linkTypes(pluginID, connection, person)
	if result.Types != nil {
		result.Left = g.KeyCoverage(pluginID, connection)
	}
	return result
}

// linkTypes is the part the hub can report without collecting totals over resources it may not read.
func (g *GraphIngest) linkTypes(pluginID, connection string, person bool) []links.TypeState {
	index := g.linkIndex.index.Load()
	held := g.connection(pluginID, connection)
	if held == nil || index == nil || !g.settings.Active() {
		return nil
	}
	sources := held.running()
	types := make([]links.TypeState, 0, len(sources))
	for _, source := range sources {
		if source.keyFeed() == nil {
			continue
		}
		state, known := index.State(pluginID, connection, source.typ.typ)
		if !known {
			state = links.TypeState{Plugin: pluginID, Connection: connection, Type: source.typ.typ, Phase: links.Cold, Polled: source.typ.polled, ListedAt: time.Time{}, Whole: false, Resources: 0, Dropped: 0}
		}
		types = append(types, state)
	}
	slices.SortFunc(types, func(a, b links.TypeState) int { return cmp.Compare(a.Type, b.Type) })
	if person {
		g.relistKeys(pluginID, connection, true)
	}
	return types
}
