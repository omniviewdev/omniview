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
// A list that failed is not tried again by the host. A connection is asked at most once in [links.RefreshInterval] whoever asks. What a person asks for inside the interval is kept and runs
// once when it ends; nothing else is asked for on a timer.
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
	for _, held := range g.held() {
		held.refreshMu.Lock()
		held.kept = nil
		held.refreshMu.Unlock()
	}
	g.each(func(source *ingestSource) { source.cancel() })
}

// GraphRefreshOutcome says what a request to list the keys of a connection again did.
type GraphRefreshOutcome string

// The outcomes of a request to list again. They are declared together, in one block, because the binding generator orders the members of an enum by where they are declared.
const (
	// GraphRefreshStarted means that a list was asked for: the connection lists the types of its keys that no list is under way for.
	GraphRefreshStarted GraphRefreshOutcome = "started"
	// GraphRefreshJoined means that a list that has been asked for and has not begun answers the request too: no other is made.
	GraphRefreshJoined GraphRefreshOutcome = "joined"
	// GraphRefreshScheduled means that the request is kept: the connection was asked to list less than an interval ago, or a list that began before the request is under way and may not hold
	// what the person wants to see. RetryAt says when the connection lists what is kept.
	GraphRefreshScheduled GraphRefreshOutcome = "scheduled"
	// GraphRefreshNone means that there is nothing to list: the connection is not connected, or none of the types asked for is polled and bears keys.
	GraphRefreshNone GraphRefreshOutcome = "none"
)

// GraphRefreshLinksResult is what a request to list the keys of a connection again answers: what was done, and, for a request that is kept, when it runs. It says nothing of what the
// index holds.
type GraphRefreshLinksResult struct {
	Outcome GraphRefreshOutcome `json:"outcome"`
	// RetryAt is the instant a request that is kept runs, and empty otherwise.
	RetryAt graphquery.Instant `json:"retryAt"`
}

// maxWidenedTypes is how many types may hold a kind of key, or point at one type, for a refresh of a type to go on to the others through it. A kind that more types hold (an ARN, which nearly
// every type of a cloud has) says little of which of them matter, and to list them all is to read a whole connection, in each of its regions, for one resource.
const maxWidenedTypes = 8

// keptRefresh is what persons asked a connection to list again and that waits for the interval to end.
type keptRefresh struct {
	types map[string]struct{}
	at    time.Time
}

// RefreshLinks asks the connection to list the types of its keys that are polled again, for a person who asked. Where types are named, they are the ones asked for, with the types that hold
// what a named type refers to: something that was made since the last list, and that a resource points to, is there after it. written says that a person's action changed something of the types:
// the types that point at them are asked for too, since what an action changes need not be of the type it is on. It never waits for a list.
//
// A connection is asked at most once in an interval, and no request is lost: one that comes inside the interval, or while a list that began before it is under way, is kept. The connection
// keeps one set of types, which each request adds to, and lists them once when the interval ends.
func (g *GraphIngest) RefreshLinks(pluginID, connection string, types []string, written bool) GraphRefreshLinksResult {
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
	var idle, late, begins []*ingestSource
	joined := false
	for _, source := range held.refreshable(types, written) {
		switch {
		case !source.busy():
			idle = append(idle, source)
		case len(source.relist) == 0:
			late = append(late, source)
		default:
			joined = true
		}
	}
	switch {
	case len(idle)+len(late) > 0:
	case joined:
		return GraphRefreshLinksResult{Outcome: GraphRefreshJoined, RetryAt: ""}
	default:
		return none
	}
	if held.kept == nil {
		now := g.clock.Now()
		// Retirement forgets the throttle under this same lock. A selection made before a disconnect must not spend the next connection's interval, and no work begins once the ingest stops.
		g.mu.Lock()
		if g.connections[held.key] != held || g.keys.off || g.stopped {
			g.mu.Unlock()
			return none
		}
		at, taken := g.linkIndex.refreshes.Take(pluginID, connection, now)
		if taken {
			at = now.Add(links.RefreshInterval)
			begins, idle = idle, nil
		}
		if len(idle)+len(late) > 0 {
			held.keepRefresh(at, now)
		}
		g.mu.Unlock()
		for _, source := range begins {
			source.listAgain()
		}
	}
	if held.kept == nil {
		return GraphRefreshLinksResult{Outcome: GraphRefreshStarted, RetryAt: ""}
	}
	for _, source := range slices.Concat(idle, late) {
		held.kept.types[source.typ.typ] = struct{}{}
	}
	return GraphRefreshLinksResult{Outcome: GraphRefreshScheduled, RetryAt: graphquery.Instant(graphhistory.InstantOf(held.kept.at))}
}

// refreshable returns the sources that a refresh of the types may ask to list again: the polled ones of these types, and the polled ones that hold a value of a kind that one of these types,
// polled or not, refers to. Of types that were written, also the polled ones that point at one of them, by a relationship they declare or by a kind that it holds. Nothing is reached through what
// more than [maxWidenedTypes] types share. All polled ones without a type.
func (c *ingestConnection) refreshable(types []string, written bool) []*ingestSource {
	sources := c.running()
	shared := countShared(sources)
	held, pointed := make(map[string]struct{}), make(map[string]struct{})
	for _, source := range sources {
		if slices.Contains(types, source.typ.typ) {
			shared.widen(&source.typ, held, pointed)
		}
	}
	if !written {
		clear(pointed)
	}
	return slices.DeleteFunc(sources, func(source *ingestSource) bool {
		if !source.polledKeys() {
			return true
		}
		if len(types) == 0 || slices.Contains(types, source.typ.typ) {
			return false
		}
		holds, refers := source.typ.keys.sides()
		return !meets(holds, held) && !meets(refers, pointed) && (!written || !shared.pointsAt(&source.typ, types))
	})
}

// sharedKinds is how many types hold a kind, how many refer to it, and how many declare a relationship to a type.
type sharedKinds struct {
	holding, referring, declaring map[string]int
}

func countShared(sources []*ingestSource) sharedKinds {
	shared := sharedKinds{holding: make(map[string]int), referring: make(map[string]int), declaring: make(map[string]int)}
	for _, source := range sources {
		holds, refers := source.typ.keys.sides()
		for kind := range holds {
			shared.holding[kind]++
		}
		for kind := range refers {
			shared.referring[kind]++
		}
		for target := range source.typ.targets() {
			shared.declaring[target]++
		}
	}
	return shared
}

// widen adds the kinds that the type refers to, and those that it holds and others refer to, but for what too many types share.
func (s sharedKinds) widen(typ *ingestType, held, pointed map[string]struct{}) {
	holds, refers := typ.keys.sides()
	for kind := range refers {
		if s.holding[kind] <= maxWidenedTypes {
			held[kind] = struct{}{}
		}
	}
	for kind := range holds {
		if s.holding[kind] <= maxWidenedTypes && s.referring[kind] <= maxWidenedTypes {
			pointed[kind] = struct{}{}
		}
	}
}

// pointsAt says whether the type declares a relationship to one of the types, but for one that too many types point at.
func (s sharedKinds) pointsAt(typ *ingestType, types []string) bool {
	for target := range typ.targets() {
		if slices.Contains(types, target) && s.declaring[target] <= maxWidenedTypes {
			return true
		}
	}
	return false
}

// sides returns the kinds that the type holds a value of, and the kinds that it refers to.
func (k ingestKeys) sides() (map[string]struct{}, map[string]struct{}) {
	holds, refers := make(map[string]struct{}), make(map[string]struct{})
	for i := range k.fields {
		if field := &k.fields[i]; field.Relationship == "" {
			holds[field.Kind] = struct{}{}
		} else {
			refers[field.Kind] = struct{}{}
		}
	}
	return holds, refers
}

// targets returns the other types that the type declares a recorded relationship to.
func (t *ingestType) targets() map[string]struct{} {
	targets := make(map[string]struct{})
	for i := range t.reader.Rules {
		if target := t.reader.Rules[i].Target; target != t.typ {
			targets[target] = struct{}{}
		}
	}
	return targets
}

// meets says whether two sets have a member in common.
func meets(a, b map[string]struct{}) bool {
	for member := range a {
		if _, both := b[member]; both {
			return true
		}
	}
	return false
}

// keepRefresh begins the wait for the interval to end. The caller holds refreshMu and the ingest's lock, under which it found that the ingest has not stopped.
func (c *ingestConnection) keepRefresh(at, now time.Time) {
	kept := &keptRefresh{types: make(map[string]struct{}), at: at}
	c.kept = kept
	due := c.ingest.clock.After(at.Sub(now))
	c.ingest.work.Go(func() {
		select {
		case <-c.ctx.Done():
		case <-due:
			c.runKept(kept)
		}
	})
}

// runKept lists what was kept, once. A list of one of the types that is under way is followed by another.
func (c *ingestConnection) runKept(kept *keptRefresh) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.kept != kept {
		return
	}
	c.kept = nil
	g := c.ingest
	now := g.clock.Now()
	g.mu.Lock()
	gone := g.connections[c.key] != c || g.keys.off || g.stopped
	if !gone {
		g.linkIndex.refreshes.Take(c.key.pluginID, c.key.connection, now)
	}
	g.mu.Unlock()
	if gone {
		return
	}
	for _, source := range c.running() {
		if _, wanted := kept.types[source.typ.typ]; wanted && source.polledKeys() {
			source.listAgain()
		}
	}
}

// relistStale asks the polled types of a connection that bear keys and are stale to list again, for a person's read. It is asked for nothing inside the interval, and keeps nothing: the next
// read finds what is stale again. What a person asked for and is kept goes first.
func (g *GraphIngest) relistStale(pluginID, connection string) {
	held := g.connection(pluginID, connection)
	if held == nil {
		return
	}
	held.refreshMu.Lock()
	defer held.refreshMu.Unlock()
	if held.kept != nil {
		return
	}
	now := g.clock.Now()
	index := g.linkIndex.index.Load()
	stale := slices.DeleteFunc(held.refreshable(nil, false), func(source *ingestSource) bool { return source.busy() || !g.keysStale(index, source, now) })
	if len(stale) == 0 {
		return
	}
	g.mu.Lock()
	taken := false
	if g.connections[held.key] == held && !g.keys.off && !g.stopped {
		_, taken = g.linkIndex.refreshes.Take(pluginID, connection, now)
	}
	g.mu.Unlock()
	if taken {
		for _, source := range stale {
			source.listAgain()
		}
	}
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
		g.relistStale(pluginID, connection)
	}
	return types
}
