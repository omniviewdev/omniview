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

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The state feed: what the host says of the history of a connection, told to the registry of watches. A window that follows the state of a connection, or of every connection (the
// Settings pages), is told when what Info says of the connection changed (recording) or what the host's record says of it changed (record), and reads again. The registry decides who is told
// and when. The feed samples the host once per pass; [graphquery.Upkeep.CompareState] compares each watch's permitted projection with that watch's own baseline.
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

// stateConn holds only a source's comparison clock. A deferred shared comparison waits for that clock,
// but never starts an interval of its own. The digests live on watches, not on these clocks.
type stateConn struct {
	dirty, deferred bool
	compared        time.Time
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
	// joined schedules the comparison owed to newly admitted watches alone, independently of both clocks.
	joined atomic.Bool
	// epoch changes when what Info says of every connection changes at once: the history's promptness, its failure, its start.
	epoch atomic.Uint64
	// passes counts the comparisons of the state of the host that the pump made: the cost of the feed when something pokes it often.
	passes atomic.Uint64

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
		g: g, upkeep: upkeep, clock: clock, wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, dirtyAll: atomic.Bool{}, joined: atomic.Bool{}, epoch: atomic.Uint64{}, passes: atomic.Uint64{},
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

// pokeConn schedules one connection. A clock is needed only while its source has work or its interval is running.
func (s *graphWatchState) pokeConn(key ingestConnectionKey) {
	if s == nil || !s.upkeep.StateWatched() {
		return
	}
	s.mu.Lock()
	conn := s.conns[key]
	if conn == nil && s.upkeep.StateFollowed(key.pluginID, key.connection) {
		conn = new(stateConn)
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
	s.mu.Unlock()
	if len(fresh) == 0 {
		return
	}
	enabled := s.g.settings.Recording()
	for _, held := range s.g.held() {
		key := held.key
		if !s.upkeep.StateFollowed(key.pluginID, key.connection) || !enabled(key.pluginID, key.connection) {
			continue
		}
		if slices.ContainsFunc(s.g.observedOf(held), func(o ingestReached) bool { return slices.Contains(fresh, o.environment) }) {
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

// touch compares a newly admitted watch with its own baseline, including changes during admission.
func (s *graphWatchState) touch() {
	s.ensureRunning()
	s.joined.Store(true)
	s.wakeUp()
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
		if s.joined.Swap(false) {
			s.upkeep.CompareAdmissions()
		}
		now := s.clock.Now()
		wait := s.reconcileShared(now, &comparedAll)
		if next := s.reconcileDue(now); next > 0 && (wait == 0 || next < wait) {
			wait = next
		}
		// One timer is kept while the next comparison is not nearer than it was: a storm of hooks wakes the pump many times, and each wake need not start a timer of its own.
		if at := now.Add(wait); wait > 0 && (due == nil || at.Before(deadline)) {
			due, deadline = s.clock.After(wait), at
		}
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
	var ready []graphquery.WatchedConnection
	var next time.Duration
	s.mu.Lock()
	for key, conn := range s.conns {
		since := now.Sub(conn.compared)
		if !conn.dirty && !conn.deferred {
			if since >= graphquery.WatchInterval {
				delete(s.conns, key)
			}
			continue
		}
		if !conn.compared.IsZero() && since < graphquery.WatchInterval {
			if left := graphquery.WatchInterval - since; next == 0 || left < next {
				next = left
			}
			continue
		}
		// Clear before reading: a poke arriving during the read must be compared next time.
		if conn.dirty {
			conn.compared = now
		}
		conn.dirty, conn.deferred = false, false
		ready = append(ready, graphquery.WatchedConnection{Plugin: key.pluginID, Connection: key.connection})
	}
	s.mu.Unlock()
	if len(ready) != 0 {
		s.passes.Add(1)
		s.upkeep.CompareState(graphquery.StateInterest{All: false, Connections: ready}, nil)
	}
	return next
}

// reconcileAll does not charge a shared comparison against any source's clock. A recent source
// still waits for its own interval, so the shared pass can neither delay nor advance its next change.
func (s *graphWatchState) reconcileAll(now time.Time) {
	if !s.dirtyAll.Swap(false) {
		return
	}
	s.passes.Add(1)
	interest := s.upkeep.StateInterest()
	var deferred map[access.Key]struct{}
	s.mu.Lock()
	for key, conn := range s.conns {
		if !conn.compared.IsZero() && now.Sub(conn.compared) < graphquery.WatchInterval {
			conn.deferred = true
			if deferred == nil {
				deferred = make(map[access.Key]struct{})
			}
			deferred[access.Key{Plugin: key.pluginID, Connection: key.connection}] = struct{}{}
		}
	}
	s.mu.Unlock()
	s.upkeep.CompareState(interest, deferred)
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

// sharedDigest separates the facts of a connection from the other connections named alongside it.
// Each Also list belongs to a particular type (or to the clearing, at index -1). A hidden sharer
// contributes nothing, not even a count or the position at which it appeared in the list.
type sharedDigest struct {
	base stateDigest
	also []stateSharers
}

type stateSharers struct {
	index int
	names []GraphHistoryCoveredConnection
}

// separate takes the sharers out of a freshly built view before hashing its common part.
func (d *sharedDigest) separate(index int, also *[]GraphHistoryCoveredConnection) {
	if len(*also) != 0 {
		d.also = append(d.also, stateSharers{index: index, names: *also})
	}
	*also = nil
}

func (d *sharedDigest) project(permits func(access.Key) bool) stateDigest {
	sum := d.base
	for _, group := range d.also {
		for _, other := range group.names {
			if permits(access.Key{Plugin: other.PluginID, Connection: other.Connection}) {
				sum = stateDigestOf(sum, group.index, other)
			}
		}
	}
	return sum
}

// connectionState is a single pass's view. A name supplied by a watch alone is not a new connection
// for Settings: only the ingest and the host's record can put it there.
type connectionState struct {
	known             bool
	recording, record sharedDigest
}

func (s *connectionState) project(every bool, permits func(access.Key) bool) graphquery.StateDigest {
	if every && !s.known {
		var empty graphquery.StateDigest
		return empty
	}
	return graphquery.StateDigest{Recording: s.recording.project(permits), Record: s.record.project(permits)}
}

// watchSnapshot reads local state only. The registry calls it after reserving a watch and once per comparison,
// and projects the same immutable sample for all followers. It never asks a plugin for its catalog.
func (g *GraphIngest) watchSnapshot(interest graphquery.StateInterest, deferred map[access.Key]struct{}) map[access.Key]graphquery.StateProjection {
	states := make(map[access.Key]*connectionState, len(interest.Connections))
	add := func(key access.Key, known bool) *connectionState {
		if _, waiting := deferred[key]; waiting {
			return nil
		}
		state := states[key]
		if state == nil {
			state = new(connectionState)
			states[key] = state
		}
		state.known = state.known || known
		return state
	}
	for _, named := range interest.Connections {
		add(access.Key{Plugin: named.Plugin, Connection: named.Connection}, false)
	}
	if interest.All {
		for _, held := range g.held() {
			add(access.Key{Plugin: held.key.pluginID, Connection: held.key.connection}, true)
		}
	}
	if len(states) == 0 && !interest.All {
		return nil
	}
	g.sampleRecord(func(key access.Key) *connectionState {
		if !interest.All && states[key] == nil {
			return nil
		}
		return add(key, true)
	})

	epoch, paused := g.watchFeed().state.epoch.Load(), g.stoppedForRoom()
	enabled, depth := g.settings.Recording(), g.settings.NeighbourhoodDepth()
	snapshot := make(map[access.Key]graphquery.StateProjection, len(states))
	for key, state := range states {
		state.sampleRecording(g, key, enabled(key.Plugin, key.Connection), depth, epoch, paused)
		snapshot[key] = state.project
	}
	return snapshot
}

func (g *GraphIngest) sampleRecord(record func(access.Key) *connectionState) {
	for _, older := range g.details.listing() {
		if state := record(access.Key{Plugin: older.PluginID, Connection: older.Connection}); state != nil {
			for i := range older.Types {
				state.record.separate(i, &older.Types[i].Also)
			}
			state.record.base = stateDigestOf(older)
		}
	}
	for _, clearing := range g.details.clearListing() {
		if state := record(access.Key{Plugin: clearing.PluginID, Connection: clearing.Connection}); state != nil {
			state.record.separate(-1, &clearing.Also)
			state.record.base = stateDigestOf(state.record.base, clearing)
		}
	}
}

func (s *connectionState) sampleRecording(g *GraphIngest, key access.Key, enabled bool, depth int, epoch uint64, paused bool) {
	var observed []ingestReached
	if held := g.connection(key.Plugin, key.Connection); held != nil {
		s.known = true
		observed = g.observedOf(held)
	}
	// The file is shared. Neither its maintenance nor a disk pause is a fact about a name
	// that observes no history, even if the caller could read that connection were it open.
	if !enabled || len(observed) == 0 {
		epoch, paused = 0, false
	}
	recording := g.recording(key.Plugin, key.Connection)
	for i := range recording.Types {
		if older := recording.Types[i].OlderDetails; older != nil {
			s.recording.separate(i, &older.Also)
		}
	}
	s.recording.base = stateDigestOf(reachKey(observed), epoch, paused, enabled, depth, recording)
}
