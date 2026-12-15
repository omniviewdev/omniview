package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The state feed: what the host says of the history of a connection, told to the registry of watches. A window that follows the state of a connection, or of every connection (the
// Settings pages), is told when what Info says of the connection changed (recording) or what the host's record says of it changed (record), and reads again. The registry decides who is told
// and when; this file finds what changed, which no commit of the history says: the digests of what the host says are compared, and a difference is told to the registry by
// [graphquery.Upkeep.StateChanged].
//
//   - recording: what Info says of the connection changed: it connected or stopped, recording was turned on or off, a kind began to record, was interrupted or was refused, its
//     environment was named or closed, the history was cleared, an older-details question appeared or moved, the history failed, its start moved (the first write of its environment,
//     the first after a clearing, an expiry pass), the figures of its size changed at the end of an expiry pass or a compaction, or the person chose another promptness.
//   - record: what the host's record says of the connection changed, which is what ListOlderDetails and ListClearable read: a question about older details, how far its removal has
//     gone, and a clearing and how far it has gone.
//
// WHEN IT RUNS. Nothing runs for a history nobody follows: a hook asks the registry whether a state watch follows the connection, and returns when none does. A connection is compared
// when its own hooks poke it, at most once for each interval (graphquery.WatchInterval): the first change after a quiet interval is found at once, and the changes that come while the
// interval runs are found together when it ends, however many hooks poked meanwhile (a relist of every type of a connection pokes once for each listing). What every connection shares (the
// settings, the host's record) is compared for all of them together, at most once for each interval as well, and a connection that was compared less than an interval ago waits for the
// end of its own interval, so that what is shared moves no connection's time. One goroutine does it, started by the first state watch.
//
// WHAT IT SAYS. The registry tells a watch of what it follows and of nothing else, and checks that a window that follows every connection may read the connection a change is about. The
// time at which a change of a connection's own state is found depends on that connection's own pokes alone: another connection's activity does not move it, because each connection is
// compared in an interval of its own. The two things compared for every connection together, the settings and the host's record, are the exception that the record makes visible: a
// question about older details of one connection, which the Settings window lists for every connection, may hold the next comparison back by up to an interval for the record flag of
// another.

// maxGraphWatchWrittenEnvironments bounds what the feed remembers of the environments that were written to: a host with more forgets them all, which tells the windows once more that the
// history of an environment began.
const maxGraphWatchWrittenEnvironments = 4096

// stateDigest is what a state of the host says of a connection, made small enough to remember and compare.
type stateDigest [sha256.Size]byte

// stateDigestOf makes the digest of values, which are compared by their JSON.
func stateDigestOf(values ...any) stateDigest {
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, value := range values {
		// A value that cannot be encoded is the same for every state that has it, so it hides no change that another encoding would show.
		_ = encoder.Encode(value)
	}
	var sum stateDigest
	hash.Sum(sum[:0])
	return sum
}

// connectionDigests are the three things the feed compares for a connection.
type connectionDigests struct {
	// reach is what the connection's sources observe: the types, the environments and the scopes of the listings the history took.
	reach stateDigest
	// recording is what Info says of the connection, and what the host says of every connection's Info at once (the epoch).
	recording stateDigest
	// record is what the host's record says of the connection.
	record stateDigest
}

// unseenDigests are what a connection says before the feed has looked at it: whatever it says then is new to a window that follows every connection.
func unseenDigests() connectionDigests {
	return connectionDigests{reach: stateDigest{}, recording: stateDigest{}, record: stateDigest{}}
}

// stateConn is what the feed holds for a connection that a state watch follows.
type stateConn struct {
	// digests are what the host said of the connection the last time it was looked at.
	digests connectionDigests
	// dirty says that what the hooks of this connection watch may have changed since it was compared, and compared is when it was. A connection is compared at most once for each
	// interval, however often its hooks poke, and no other connection's pokes count against it.
	dirty    bool
	compared time.Time
}

// graphWatchState is the feed of the state of the connections. Its mutex is a leaf lock: it is never held across a call into the ingest, the details record or the registry's
// hooks that could call back.
type graphWatchState struct {
	g      *GraphIngest
	upkeep *graphquery.Upkeep
	clock  ingestClock
	// wake wakes the pump: something may have changed.
	wake chan struct{}
	// ctx ends the pump. It is not the ingest's: a history that failed ends the work of the ingest, and the windows are still told that it did.
	ctx    context.Context
	cancel context.CancelFunc
	// dirtyAll says that the state of every connection may have changed since the pump last compared them: the settings, the host's record, a plugin that stopped.
	dirtyAll atomic.Bool
	// epoch changes when what Info says of every connection changes at once: the history's promptness, its failure, its start.
	epoch atomic.Uint64
	// passes counts the comparisons of the state of the host that the pump made: the cost of the feed when something pokes it often. turns counts the times the pump looked at what it had to
	// compare, whether or not it found anything.
	passes atomic.Uint64
	turns  atomic.Uint64

	mu    sync.Mutex
	conns map[ingestConnectionKey]*stateConn
	// started says that the pump runs. It is guarded by the ingest's mutex, which Shutdown holds when it ends the pump's wait group.
	started bool
	// written are the environments a commit was heard of since a state watch was taken or since the history of the environment was cleared: the first commit of one is when the
	// history start that Info says of it began.
	written map[graphhistory.Environment]struct{}
}

func newGraphWatchState(g *GraphIngest, upkeep *graphquery.Upkeep, clock ingestClock) *graphWatchState {
	ctx, cancel := context.WithCancel(context.Background())
	return &graphWatchState{
		g: g, upkeep: upkeep, clock: clock, wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, dirtyAll: atomic.Bool{}, epoch: atomic.Uint64{}, passes: atomic.Uint64{}, turns: atomic.Uint64{},
		mu: sync.Mutex{}, conns: make(map[ingestConnectionKey]*stateConn), started: false, written: make(map[graphhistory.Environment]struct{}),
	}
}

// stop ends the pump. Nothing is told afterwards.
func (s *graphWatchState) stop() {
	if s != nil {
		s.cancel()
	}
}

// wakeUp wakes the pump. It never waits.
func (s *graphWatchState) wakeUp() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// pokeAll says that the state of every connection may have changed: the settings, the host's record, a plugin that stopped. It never waits and takes no lock, so any hook may call it,
// under any lock; the pump finds out what changed.
func (s *graphWatchState) pokeAll() {
	if s == nil || !s.upkeep.StateWatched() {
		return
	}
	s.dirtyAll.Store(true)
	s.wakeUp()
}

// pokeConn says that the state of one connection may have changed: what its sources observe, or what Info says of it. It never waits, and holds the leaf lock of the feed only to mark a
// flag, so any hook may call it, under any lock; the pump finds out what changed. A connection that no watch follows costs a lookup. A connection that the feed does not hold yet is held
// from nothing when a watch follows every connection and create says so: whatever it says is new to that watch.
func (s *graphWatchState) pokeConn(key ingestConnectionKey, create bool) {
	if s == nil || !s.upkeep.StateWatched() {
		return
	}
	s.mu.Lock()
	conn := s.conns[key]
	if conn == nil && create && s.upkeep.StateFollowed(key.pluginID, key.connection) {
		conn = &stateConn{digests: unseenDigests(), dirty: false, compared: time.Time{}}
		s.conns[key] = conn
	}
	if conn != nil {
		conn.dirty = true
	}
	s.mu.Unlock()
	if conn != nil {
		s.wakeUp()
	}
}

// infoChanged says that what Info says of every connection changed at once.
func (s *graphWatchState) infoChanged() {
	if s == nil {
		return
	}
	s.epoch.Add(1)
	s.pokeAll()
}

// committed says that populations were committed, or that more than a notice names were in the environments of overflow: the seam's EventCommitted. A connection that a state watch
// follows and that observes part of an environment that nothing was heard of before, since a watch was taken or since its history was cleared, is told that what Info says of it
// changed: the history start of an environment is the instant of its first write, and a window that follows the recording alone is never told of it by a change of data. It runs on
// the goroutine of the sink, and only reads what the ingest holds.
func (s *graphWatchState) committed(populations []graphhistory.Population, overflow []graphhistory.Environment) {
	if s == nil || !s.upkeep.StateWatched() {
		return
	}
	if len(populations) > graphhistory.MaxAllow {
		// The seam says at most MaxAllow: a notice with more is read as the overflow of the environments it names.
		overflow = append(slices.Clone(overflow), populationEnvironments(populations)...)
		populations = nil
	}
	s.mu.Lock()
	fresh := s.firstWrittenLocked(populations, overflow)
	var following []ingestConnectionKey
	if len(fresh) > 0 {
		following = slices.Collect(maps.Keys(s.conns))
	}
	s.mu.Unlock()
	for _, key := range following {
		held := s.g.connection(key.pluginID, key.connection)
		if held != nil && reaches(s.g.observedOf(held), nil, fresh) {
			s.upkeep.StateChanged(key.pluginID, key.connection, graphquery.StateFlags{Recording: true, Record: false})
		}
	}
}

// firstWrittenLocked remembers the environments of a notice and returns those that nothing was heard of before. Whoever holds mu calls it.
func (s *graphWatchState) firstWrittenLocked(populations []graphhistory.Population, overflow []graphhistory.Environment) []graphhistory.Environment {
	var fresh []graphhistory.Environment
	note := func(environment graphhistory.Environment) {
		if _, known := s.written[environment]; known {
			return
		}
		if len(s.written) >= maxGraphWatchWrittenEnvironments {
			clear(s.written)
		}
		s.written[environment] = struct{}{}
		fresh = append(fresh, environment)
	}
	for _, population := range populations {
		note(population.Environment)
	}
	for _, environment := range overflow {
		note(environment)
	}
	return fresh
}

// environmentCleared says that the history of an environment was cleared: the first commit after it begins a history again.
func (s *graphWatchState) environmentCleared(environment graphhistory.Environment) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.written, environment)
	s.mu.Unlock()
}

// populationEnvironments lists the environments of populations, each once.
func populationEnvironments(populations []graphhistory.Population) []graphhistory.Environment {
	found := make(map[graphhistory.Environment]struct{})
	for _, population := range populations {
		found[population.Environment] = struct{}{}
	}
	return slices.Sorted(maps.Keys(found))
}

// reaches reports whether a connection that observes these types (see GraphIngest.observedOf) observes a population of the list, or part of an environment of overflow. A population
// with no scope is every scope of its type, and a listing with no scope is every scope: they meet when the type and the environment are the same, whichever scope the other names.
func reaches(observed []ingestReached, populations []graphhistory.Population, overflow []graphhistory.Environment) bool {
	type observedKey struct {
		environment graphhistory.Environment
		typ         string
	}
	units := make(map[observedKey][]string, len(observed))
	for _, reached := range observed {
		if slices.Contains(overflow, reached.environment) {
			return true
		}
		units[observedKey{environment: reached.environment, typ: reached.typ}] = reached.units
	}
	for _, population := range populations {
		held, found := units[observedKey{environment: population.Environment, typ: population.Type}]
		if found && (population.Scope == "" || slices.Contains(held, "") || slices.Contains(held, population.Scope)) {
			return true
		}
	}
	return false
}

// adopt takes the baseline of a state watch that is about to be taken: what the host says of the connection it names, or of every connection, so that nothing that was already so is told.
// A connection that the feed already holds keeps the digests it has, which are the latest. The pump starts with the first. It is called before the watch is taken, and settle or
// touch after.
func (s *graphWatchState) adopt(state *graphquery.WatchState) {
	var named []ingestConnectionKey
	all := state.Connection == ""
	if !all {
		named = []ingestConnectionKey{{pluginID: state.PluginID, connection: state.Connection}}
	}
	baseline := s.g.digestsFor(named, all, s.epoch.Load())
	s.ensureRunning()
	s.mu.Lock()
	for key, digests := range baseline {
		if s.conns[key] == nil {
			s.conns[key] = &stateConn{digests: digests, dirty: false, compared: time.Time{}}
		}
	}
	s.mu.Unlock()
}

// touch says that a state watch was taken after its baseline: what changed between the baseline and the watch was not told, since nothing followed, so the pump compares once against it.
func (s *graphWatchState) touch(state *graphquery.WatchState) {
	if state.Connection == "" {
		s.dirtyAll.Store(true)
	} else {
		s.mu.Lock()
		if conn := s.conns[ingestConnectionKey{pluginID: state.PluginID, connection: state.Connection}]; conn != nil {
			conn.dirty = true
		}
		s.mu.Unlock()
	}
	s.wakeUp()
}

// settle lets go of what a state watch that was refused was given a baseline for.
func (s *graphWatchState) settle() {
	s.prune(s.upkeep.StateInterest())
}

// prune lets go of the connections no state watch follows.
func (s *graphWatchState) prune(interest graphquery.StateInterest) {
	if interest.All {
		return
	}
	followed := make(map[ingestConnectionKey]struct{}, len(interest.Connections))
	for _, each := range interest.Connections {
		followed[ingestConnectionKey{pluginID: each.Plugin, connection: each.Connection}] = struct{}{}
	}
	s.mu.Lock()
	for key := range s.conns {
		if _, found := followed[key]; !found {
			delete(s.conns, key)
		}
	}
	s.mu.Unlock()
}

// ensureRunning starts the pump when the first state watch is taken. Nothing runs before: a history nobody follows has no goroutine.
func (s *graphWatchState) ensureRunning() {
	g := s.g
	g.mu.Lock()
	if g.stopped || s.started {
		g.mu.Unlock()
		return
	}
	s.started = true
	g.work.Add(1)
	g.mu.Unlock()
	go s.run()
}

// run is the pump: it compares what the host says of the connections a state watch follows with what it said, and tells the registry what changed. A connection is compared when its
// own hooks poked it, at most once for each interval; what every connection shares is compared for all of them, at most once for each interval as well, and takes nothing from the
// interval of any connection.
func (s *graphWatchState) run() {
	g := s.g
	defer g.work.Done()
	var comparedAll, deadline time.Time
	var due <-chan time.Time
	for {
		now := s.clock.Now()
		wait := s.reconcileShared(now, &comparedAll)
		if next := s.reconcileDue(now); next > 0 && (wait == 0 || next < wait) {
			wait = next
		}
		// One timer is kept while the next comparison is not nearer than it was: a storm of hooks wakes the pump many times, and each wake need not start a timer of its own.
		if at := now.Add(wait); wait > 0 && (due == nil || at.Before(deadline)) {
			due, deadline = s.clock.After(wait), at
		}
		s.turns.Add(1)
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		case <-due:
			due = nil
		}
	}
}

// reconcileShared compares what every connection shares when something poked it and its interval has passed, and answers how long until it may be compared otherwise: zero when it was,
// or when nothing poked it.
func (s *graphWatchState) reconcileShared(now time.Time, compared *time.Time) time.Duration {
	if !s.dirtyAll.Load() {
		return 0
	}
	if since := now.Sub(*compared); !compared.IsZero() && since < graphquery.WatchInterval {
		return graphquery.WatchInterval - since
	}
	*compared = now
	s.reconcileAll(now)
	return 0
}

// reconcileDue finds what changed in the connections whose hooks poked and that were not compared within the interval, and tells it. It answers how long until the next connection that
// waits for its interval may be compared, zero when none waits.
func (s *graphWatchState) reconcileDue(now time.Time) time.Duration {
	var ready []ingestConnectionKey
	var next time.Duration
	s.mu.Lock()
	for key, conn := range s.conns {
		if !conn.dirty {
			continue
		}
		if since := now.Sub(conn.compared); conn.compared.IsZero() || since >= graphquery.WatchInterval {
			// The flag goes before the state is read, so that a poke that comes after the read is compared next time and not lost.
			conn.dirty, conn.compared = false, now
			ready = append(ready, key)
		} else if left := graphquery.WatchInterval - since; next == 0 || left < next {
			next = left
		}
	}
	s.mu.Unlock()
	if len(ready) == 0 {
		return next
	}
	s.passes.Add(1)
	interest := s.upkeep.StateInterest()
	known := s.g.digestsFor(ready, false, s.epoch.Load())
	s.tell(s.compare(known, interest))
	return next
}

// reconcileAll finds what changed in the state of every connection a state watch follows, and tells it. A connection that was compared within its own interval is not compared now: it is
// marked to be, when its interval ends, as if its own hooks had poked, so that a change of what every connection shares does not tell one of them earlier than its own changes would be.
func (s *graphWatchState) reconcileAll(now time.Time) {
	if !s.dirtyAll.Swap(false) {
		return
	}
	s.passes.Add(1)
	interest := s.upkeep.StateInterest()
	s.prune(interest)
	s.mu.Lock()
	wanted, waiting := s.dueLocked(now)
	s.mu.Unlock()
	if len(wanted) == 0 && !interest.All {
		return
	}
	known := s.g.digestsFor(wanted, interest.All, s.epoch.Load())
	for key := range waiting {
		delete(known, key)
	}
	s.tell(s.compare(known, interest))
}

// dueLocked says which of the connections the feed holds may be compared now, and which wait for their interval: the second are marked to be compared when it ends. The flag of a
// connection that is compared goes before the state is read, so that a poke that comes after the read is compared next time and not lost.
func (s *graphWatchState) dueLocked(now time.Time) ([]ingestConnectionKey, map[ingestConnectionKey]struct{}) {
	wanted := make([]ingestConnectionKey, 0, len(s.conns))
	var waiting map[ingestConnectionKey]struct{}
	for key, conn := range s.conns {
		if !conn.compared.IsZero() && now.Sub(conn.compared) < graphquery.WatchInterval {
			conn.dirty = true
			if waiting == nil {
				waiting = make(map[ingestConnectionKey]struct{})
			}
			waiting[key] = struct{}{}
			continue
		}
		conn.dirty, conn.compared = false, now
		wanted = append(wanted, key)
	}
	return wanted, waiting
}

// stateTold is what changed in the state of one connection.
type stateTold struct {
	key   ingestConnectionKey
	flags graphquery.StateFlags
}

// compare says what changed in the state of the connections since the digests the feed had, and remembers the new ones. A connection that no state watch names is met only for a watch
// that follows every connection, and starts from nothing: whatever it says is new to that watch.
func (s *graphWatchState) compare(known map[ingestConnectionKey]connectionDigests, interest graphquery.StateInterest) []stateTold {
	named := make(map[ingestConnectionKey]struct{}, len(interest.Connections))
	for _, each := range interest.Connections {
		named[ingestConnectionKey{pluginID: each.Plugin, connection: each.Connection}] = struct{}{}
	}
	var told []stateTold
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, digests := range known {
		if _, followed := named[key]; !followed && !interest.All {
			delete(s.conns, key)
			continue
		}
		conn := s.conns[key]
		if conn == nil {
			conn = &stateConn{digests: unseenDigests(), dirty: false, compared: time.Time{}}
			s.conns[key] = conn
		}
		var flags graphquery.StateFlags
		flags.Recording = digests.reach != conn.digests.reach || digests.recording != conn.digests.recording
		flags.Record = digests.record != conn.digests.record
		conn.digests = digests
		if flags.Recording || flags.Record {
			told = append(told, stateTold{key: key, flags: flags})
		}
	}
	return told
}

// tell gives the registry what changed. It holds no lock of the feed.
func (s *graphWatchState) tell(told []stateTold) {
	for _, each := range told {
		s.upkeep.StateChanged(each.key.pluginID, each.key.connection, each.flags)
	}
}

// reachKey writes what a connection observes as text, in the order observedTypes gives it: the types, their environments and the scopes of the listings the history took. A listing
// taken again that ends as it began is no change of it.
func reachKey(observed []ingestReached) string {
	var text strings.Builder
	for _, reached := range observed {
		text.WriteString(reached.typ)
		text.WriteByte(0)
		text.WriteString(string(reached.environment))
		for _, unit := range reached.units {
			text.WriteByte(0)
			text.WriteString(unit)
		}
		text.WriteByte('\n')
	}
	return text.String()
}

// digestsFor says what the host says now of the connections a state is wanted for: the keys that are named and, for the watch that follows every connection, every connection the ingest
// holds and the record knows. The record is read once, so a watch that follows all of them does not read it for each.
func (g *GraphIngest) digestsFor(named []ingestConnectionKey, all bool, epoch uint64) map[ingestConnectionKey]connectionDigests {
	records := g.recordDigests()
	keys := make(map[ingestConnectionKey]struct{}, len(named))
	for _, key := range named {
		keys[key] = struct{}{}
	}
	if all {
		for _, held := range g.held() {
			keys[held.key] = struct{}{}
		}
		for known := range records {
			keys[known] = struct{}{}
		}
	}
	digests := make(map[ingestConnectionKey]connectionDigests, len(keys))
	for each := range keys {
		var observed []ingestReached
		if held := g.connection(each.pluginID, each.connection); held != nil {
			observed = g.observedOf(held)
		}
		digests[each] = connectionDigests{
			reach:     stateDigestOf(reachKey(observed)),
			recording: stateDigestOf(epoch, g.settings.Enabled(each.pluginID, each.connection), g.settings.NeighbourhoodDepth(), g.recording(each.pluginID, each.connection)),
			record:    records[each],
		}
	}
	return digests
}

// recordDigests says, for every connection the host's record has something to say of, what it says: the older-details questions and the clearing.
func (g *GraphIngest) recordDigests() map[ingestConnectionKey]stateDigest {
	parts := make(map[ingestConnectionKey][]any)
	for _, older := range g.details.listing() {
		key := ingestConnectionKey{pluginID: older.PluginID, connection: older.Connection}
		parts[key] = append(parts[key], older)
	}
	for _, clearing := range g.details.clearListing() {
		key := ingestConnectionKey{pluginID: clearing.PluginID, connection: clearing.Connection}
		parts[key] = append(parts[key], clearing)
	}
	digests := make(map[ingestConnectionKey]stateDigest, len(parts))
	for key, values := range parts {
		digests[key] = stateDigestOf(values...)
	}
	return digests
}
