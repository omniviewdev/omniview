package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live graph history: the signal. A window that shows the history of a connection reads it again when the history changed, and on no other
// cause, so the host tells it. The history is the one source of truth and the signal carries none of it: three flags, the plugin and the
// connection, and no instant, no count, no resource and no population. A window that hears one reads again, with its own admission and its own
// limits, as it does for every read.
//
// WHAT RAISES EACH FLAG.
//   - data: a population that one of the connection's own sources observes now was committed (the sink's EventCommitted, intersected with what the
//     sources observe at the moment the host hears of it), what the connection observes changed, a source of the connection took a listing (the
//     commit of its snapshot may have been heard while it observed nothing, and a listing that ends as it began changes no type or scope, so it is
//     told on its own and says nothing of Info), or maintenance changed what a read of it returns (a removal of details of a type it observes, the
//     start of an expiry pass).
//   - recording: what Info says of the connection changed: it connected or stopped, recording was turned on or off, a kind began to record, was
//     interrupted or was refused, its environment was named or closed, the history was cleared, an older-details question appeared or moved, the
//     history failed, its start moved (the first write of its environment, the first after a clearing, an expiry pass), the figures of its size
//     changed at the end of an expiry pass or a compaction, or the person chose another promptness.
//   - record: what the host's record says of the connection changed, which is what ListOlderDetails and ListClearable read: a question about
//     older details, how far its removal has gone, and a clearing and how far it has gone.
//
// WHO HEARS. Nobody is told what nobody asked for. A window takes an interest (Subscribe) in one connection, or in every connection's recording and
// record alone (the Settings window), and a connection with no interest costs the host one comparison per hook. Events are a global broadcast
// (every window, and every plugin's code in it, receives every event): what the interest decides is whether the host raises the signal and does the
// work for it, never who may hear it, which is why the payload holds nothing a window may not already know. A signal about a connection is raised
// for its own reach only: a commit counts for a connection when one of the connection's own sources observes the population (the reach rule of
// GraphIngest.reach), and a commit that no connection observes raises nothing.
//
// WHEN. One signal at most every graphHistorySignalInterval for a connection: the first after a quiet interval goes out at once, what comes while the
// interval runs is merged (the flags are or-ed) and goes out together when it ends. The state of a connection is three flags, so nothing queues and
// nothing overflows; a seam notice that names more than a notice may hold says Overflow for an environment, and every connection that observes
// something of that environment hears data. What a connection's own hooks watch (its sources, its plan, what Info says of it) is compared when those
// hooks poke, at most once for each interval, whatever the other connections do; what all connections share (the settings, the host's record) is
// compared for all of them together, at most once for each interval as well, and a connection that was compared less than an interval ago waits for
// the end of its own interval, so that what is shared moves no connection's signal earlier. One goroutine, the pump, makes every emit, so the events
// of one connection leave in order and the sink's goroutines never wait for an event to be delivered.
//
// THE LEAK, AND WHY THERE IS NONE BEYOND A READ. A signal's payload is the connection's own id and three flags. When it is raised depends on that
// connection's own state and on commits to populations in its reach, and on nothing else, with these exceptions, each of which says nothing a
// person who can read the connection could not already read or see in the host: an overflow of an environment the connection observes part of (one
// bit: more populations than a notice holds were committed in it at once, which is a relist of a whole system); a pass of expiry (told when the
// first step deletes something or moves the history start, and again when a pass of more than one step ends, to every window that follows anything: it says that some history
// is older than the retention, which the retention itself, a setting, says to everyone), a step of the removal of details (the host's own activity
// list says it runs, to every window); the person's promptness (a setting). The time at which a change of the
// connection's own state is found and told depends on that connection's own pokes and last signal alone: another connection's activity does not move
// it, because each connection is compared in an interval of its own. The two things compared for every connection together, the settings and the
// host's record, are the exception that the record makes visible: a question about older details of one connection, which the Settings window lists
// for every connection, may hold the next such comparison back by up to an interval for the record flag of another. The one thing the connections
// share besides is the pump and the sink's commit notices, whose cost is the same for every connection and not a function of any one population.

const (
	// graphHistorySignalInterval is the least time between two signals of one connection: a quarter of a second, four a second at most.
	// It is the span of the history's own live commits (a busy population is committed about four times a second) and the Graph page's
	// floor between two refreshes, so a faster signal would only be merged again, and it keeps what a busy cluster costs every open window
	// to about 600 bytes a second for each connection.
	graphHistorySignalInterval = 250 * time.Millisecond
	// maxGraphHistoryInterestsPerOwner bounds what one window can ask the host to follow: a window shows a few connections, and a page that
	// leaves interests behind meets this bound only through the eviction of the interests of its earlier loads.
	maxGraphHistoryInterestsPerOwner = 64
	// maxGraphHistoryRetiredOwners is how many windows that were retired the registry remembers, so that a call of theirs that was still
	// running cannot take an interest afterwards.
	maxGraphHistoryRetiredOwners = 256
	// maxGraphHistoryLoad is the longest identifier of a page load.
	maxGraphHistoryLoad = 64
	// maxGraphHistoryWrittenEnvironments bounds what the signals remember of the environments that were written to: a host with more forgets them
	// all, which tells the windows once more that the history of an environment began.
	maxGraphHistoryWrittenEnvironments = 4096
	// maxGraphHistoryLostPending bounds the interests that were let go of for room and are not told yet: the pump tells them together, at most once
	// for each interval, and a host that lets go of more in an interval says so in one word instead (graphHistoryLostEverything).
	maxGraphHistoryLostPending = 256
	// graphHistoryLostEverything is what Lost holds when the host let go of more interests than the pump names in one signal: any interest of any
	// page may be one of them. It is no identifier of an interest, which is a UUID.
	graphHistoryLostEverything = "*"
)

// EventGraphHistoryChanged says that something a read of the history of one connection returns, or what the host says of it, changed, so that a
// window that shows it reads again (GraphHistoryChangedPayload). It carries flags and never data.
const EventGraphHistoryChanged = "resource/graph-history/changed"

// GraphHistoryChangedPayload is what EventGraphHistoryChanged carries: which connection, and which of three things changed. Never an instant, a
// count, a resource or a population. A window that hears it reads again what the flags name, once for however many events it heard. A payload with
// no connection names interests that were let go of and no change (see Lost).
type GraphHistoryChangedPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	// Data says that something a read of the connection's history returns changed: a population the connection observes was committed, what it
	// observes changed, or maintenance changed what a read returns. It is never set on a signal that only an interest in recording asked for.
	Data bool `json:"data"`
	// Recording says that what Info says of the connection changed.
	Recording bool `json:"recording"`
	// Record says that what the host's record says of the connection changed: the questions about older details, how far their
	// removal has gone, and the clearings of its history.
	Record bool `json:"record"`
	// Lost names the interests the host let go of because a newer page load of the same window needed the room, by the identifiers it made when it
	// granted them. A page that holds one of them is no longer told of changes through it, and says so; a page that holds none does nothing. The
	// identifiers are the host's: each is used once and none is made again, so a window cannot name an interest by making an identifier up, and a
	// named one says nothing a window could use, since the host lets go of an interest only for the window it was granted to. "*" says that the host
	// let go of more than it names in one signal, so that any interest may be one of them.
	Lost []string `json:"lost,omitempty"`
}

// signalFlags are the things a signal says changed.
type signalFlags uint8

const (
	signalData signalFlags = 1 << iota
	signalRecording
	signalRecord
)

// signalDigest is what a state of the host says of a connection, made small enough to remember and compare.
type signalDigest [sha256.Size]byte

// signalDigestOf makes the digest of values, which are compared by their JSON.
func signalDigestOf(values ...any) signalDigest {
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, value := range values {
		// A value that cannot be encoded is the same for every state that has it, so it hides no change that another encoding would show.
		_ = encoder.Encode(value)
	}
	var sum signalDigest
	hash.Sum(sum[:0])
	return sum
}

// connectionDigests are the three things the pump compares for a connection.
type connectionDigests struct {
	// reach is what the connection's sources observe: the types, the environments and the scopes of the listings the history took.
	reach signalDigest
	// recording is what Info says of the connection, and what the host says of every connection's Info at once (the epoch).
	recording signalDigest
	// record is what the host's record says of the connection.
	record signalDigest
}

// signalInterest is a window's interest in one connection, or in the recording of every connection.
type signalInterest struct {
	id    string
	owner string
	// load is the page load that took it: the interests of a load are let go together.
	load   string
	key    ingestConnectionKey
	global bool
	data   bool
	order  uint64
	// seen is when its page load was last heard from, counted as order is: by the last call of the page that carried the load's identifier, which is a
	// Subscribe of it or the letting go of one of its interests. A page that makes such calls is there; the load heard from longest ago is the likeliest
	// to be gone.
	seen uint64
}

// signalConn is what the pump holds for a connection somebody follows, or that was followed a moment ago.
type signalConn struct {
	// data is the interests that want data, and all the interests of the connection, whatever they want.
	data, all int
	// pending are the flags that wait for the interval to end.
	pending signalFlags
	// last is when the last signal went out: the zero time when none did.
	last time.Time
	// digests are what the host said of the connection the last time it was looked at.
	digests connectionDigests
	// dirty says that what the hooks of this connection watch may have changed since it was compared, and compared is when it was. A connection is
	// compared at most once for each interval, however often its hooks poke, and no other connection's pokes count against it: when a change of
	// one connection is found depends on that connection's own pokes and on nothing else.
	dirty    bool
	compared time.Time
}

// newSignalConn is a connection the pump did not hold before, with the digests it starts from.
func newSignalConn(digests connectionDigests) *signalConn {
	return &signalConn{data: 0, all: 0, pending: 0, last: time.Time{}, digests: digests, dirty: false, compared: time.Time{}}
}

// unseenDigests are what a connection says before the pump has looked at it: whatever it says then is new to a window that follows every connection.
func unseenDigests() connectionDigests {
	return connectionDigests{reach: signalDigest{}, recording: signalDigest{}, record: signalDigest{}}
}

// graphHistorySignals keeps the interests of the windows and raises the signals. Its mutex is a leaf lock: it is never held across a call into the
// ingest, the details record or the emitter.
type graphHistorySignals struct {
	g     *GraphIngest
	emit  func(GraphHistoryChangedPayload)
	clock ingestClock
	// wake wakes the pump: something is pending, or something may have changed.
	wake chan struct{}
	// ctx ends the pump. It is not the ingest's: a history that failed ends the work of the ingest, and the windows are still told that it did.
	ctx    context.Context
	cancel context.CancelFunc
	// dirtyAll says that the state of every connection may have changed since the pump last compared them: the settings, the host's record, a plugin
	// that stopped. What the hooks of one connection watch is marked on that connection (signalConn.dirty), so that the pokes of one never hold back
	// the comparison of another.
	dirtyAll atomic.Bool
	// listening is the number of interests held. At zero every hook returns at once: nothing runs for a history nobody follows.
	listening atomic.Int64
	// epoch changes when what Info says of every connection changes at once: the history's promptness, its failure, its start.
	epoch atomic.Uint64
	// passes counts the comparisons of the state of the host that the pump made: the cost of the signals when something pokes them often.
	passes atomic.Uint64

	mu        sync.Mutex
	interests map[string]*signalInterest
	conns     map[ingestConnectionKey]*signalConn
	// global is the number of interests in every connection's recording and record.
	global int
	seq    uint64
	// retired are the owners whose scope the realm retired, newest last: a call of theirs that was still running cannot take an interest.
	retired []string
	// started says that the pump runs. It is guarded by the ingest's mutex, which Shutdown holds when it ends the pump's wait group.
	started bool
	// written are the environments a commit was heard of since the host started or since the history of the environment was cleared: the first
	// commit of one is when the history start that Info says of it began.
	written map[graphhistory.Environment]struct{}
	// lost are the identifiers of the interests that were let go of to make room for a newer load of the same window, and are not told yet; lostAt is
	// when they were last told.
	lost   []string
	lostAt time.Time
}

func newGraphHistorySignals(g *GraphIngest, clock ingestClock, emit func(GraphHistoryChangedPayload)) *graphHistorySignals {
	ctx, cancel := context.WithCancel(context.Background())
	return &graphHistorySignals{
		g: g, emit: emit, clock: clock, wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, dirtyAll: atomic.Bool{}, listening: atomic.Int64{}, epoch: atomic.Uint64{}, passes: atomic.Uint64{},
		mu: sync.Mutex{}, interests: make(map[string]*signalInterest), conns: make(map[ingestConnectionKey]*signalConn), global: 0, seq: 0, retired: nil, started: false, written: make(map[graphhistory.Environment]struct{}), lost: nil, lostAt: time.Time{},
	}
}

// stop ends the pump. Nothing is raised afterwards.
func (s *graphHistorySignals) stop() {
	if s != nil {
		s.cancel()
	}
}

// wakeUp wakes the pump. It never waits.
func (s *graphHistorySignals) wakeUp() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// pokeAll says that the state of every connection may have changed: the settings, the host's record, a plugin that stopped. It never waits and
// takes no lock, so any hook may call it, under any lock; the pump finds out what changed.
func (s *graphHistorySignals) pokeAll() {
	if s == nil || s.listening.Load() == 0 {
		return
	}
	s.dirtyAll.Store(true)
	s.wakeUp()
}

// pokeConn says that the state of one connection may have changed: what its sources observe, or what Info says of it. It never waits, and holds the
// leaf lock of the signals only to mark a flag, so any hook may call it, under any lock; the pump finds out what changed. A connection that nobody
// follows costs a lookup.
func (s *graphHistorySignals) pokeConn(key ingestConnectionKey) {
	if s == nil || s.listening.Load() == 0 {
		return
	}
	s.mu.Lock()
	conn := s.conns[key]
	if conn == nil && s.global > 0 {
		conn = newSignalConn(unseenDigests())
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

// listed says that a source of a connection took a listing of its type, or that a plan that kept every source replaced an outdated one: what the
// history holds of the type changed by the listing, and the notice of its commit may have been heard while the connection observed nothing of it, when
// it counted for the connection not at all. The connection is marked for data and compared, since the types and scopes it observes may have changed
// too; a listing that ends as it began changes none, and says nothing of Info.
func (s *graphHistorySignals) listed(key ingestConnectionKey) {
	if s == nil || s.listening.Load() == 0 {
		return
	}
	s.mu.Lock()
	conn := s.conns[key]
	if conn != nil {
		s.markLocked(conn, signalData)
		conn.dirty = true
	}
	s.mu.Unlock()
	if conn != nil {
		s.wakeUp()
	}
}

// infoChanged says that what Info says of every connection changed at once.
func (s *graphHistorySignals) infoChanged() {
	if s == nil {
		return
	}
	s.epoch.Add(1)
	s.pokeAll()
}

// historyMoved says that maintenance changed what a read of any history returns and where it starts: the expiry of old history. Every
// connection that follows data reads again, and what Info says of the history start changes for all of them.
func (s *graphHistorySignals) historyMoved() {
	if s == nil || s.listening.Load() == 0 {
		return
	}
	s.mu.Lock()
	for _, conn := range s.conns {
		s.markLocked(conn, signalData)
	}
	s.mu.Unlock()
	s.infoChanged()
	s.wakeUp()
}

// committed says that populations were committed, or that more than a notice names were in the environments of overflow: the seam's EventCommitted.
// Every connection that follows data and observes one of them now reads again. A connection that follows anything and observes part of an
// environment that nothing was heard of before, since the host started or since its history was cleared, is told that what Info says of it
// changed: the history start of an environment is the instant of its first write, and a page that follows the recording alone would never be told
// of it by the commit of a population. It runs on the goroutine of the sink, and only reads what the ingest holds and marks flags.
func (s *graphHistorySignals) committed(populations []graphhistory.Population, overflow []graphhistory.Environment) {
	s.changedBy(populations, overflow, true)
}

// maintained says that maintenance changed what a read of some populations returns: every connection that follows data and observes one of them
// reads again.
func (s *graphHistorySignals) maintained(populations []graphhistory.Population) {
	s.changedBy(populations, nil, false)
}

// noticeFollower is a connection that a notice of the sink may concern: one that follows data, and one that follows anything while an environment is written to for the first time.
type noticeFollower struct {
	key         ingestConnectionKey
	data, start bool
}

// changedBy marks the connections that observe the populations, or part of an environment of overflow, for data, and, for a notice of the sink, the
// connections that observe part of an environment that was written to for the first time for recording.
func (s *graphHistorySignals) changedBy(populations []graphhistory.Population, overflow []graphhistory.Environment, written bool) {
	if s == nil || s.listening.Load() == 0 {
		return
	}
	if len(populations) > graphhistory.MaxAllow {
		// The seam says at most MaxAllow: a notice with more is read as the overflow of the environments it names.
		overflow = append(slices.Clone(overflow), populationEnvironments(populations)...)
		populations = nil
	}
	s.mu.Lock()
	var fresh []graphhistory.Environment
	if written {
		fresh = s.firstWrittenLocked(populations, overflow)
	}
	following := make([]noticeFollower, 0, len(s.conns))
	for key, conn := range s.conns {
		data, start := conn.data > 0, len(fresh) > 0 && (conn.all > 0 || s.global > 0)
		if data || start {
			following = append(following, noticeFollower{key: key, data: data, start: start})
		}
	}
	s.mu.Unlock()
	marks := s.marksOf(following, populations, overflow, fresh)
	if len(marks) == 0 {
		return
	}
	s.mu.Lock()
	for key, flags := range marks {
		if conn := s.conns[key]; conn != nil {
			s.markLocked(conn, flags)
		}
	}
	s.mu.Unlock()
	s.wakeUp()
}

// marksOf says, for each connection of a notice, what the notice changed for it: data when it observes one of the populations or part of an environment
// of overflow, and recording when it observes part of an environment that was written to for the first time.
func (s *graphHistorySignals) marksOf(following []noticeFollower, populations []graphhistory.Population, overflow, fresh []graphhistory.Environment) map[ingestConnectionKey]signalFlags {
	marks := make(map[ingestConnectionKey]signalFlags, len(following))
	for _, each := range following {
		held := s.g.connection(each.key.pluginID, each.key.connection)
		if held == nil {
			continue
		}
		observed := s.g.observedOf(held)
		var flags signalFlags
		if each.data && reaches(observed, populations, overflow) {
			flags |= signalData
		}
		if each.start && reaches(observed, nil, fresh) {
			flags |= signalRecording
		}
		if flags != 0 {
			marks[each.key] = flags
		}
	}
	return marks
}

// firstWrittenLocked remembers the environments of a notice and returns those that nothing was heard of before. Whoever holds mu calls it.
func (s *graphHistorySignals) firstWrittenLocked(populations []graphhistory.Population, overflow []graphhistory.Environment) []graphhistory.Environment {
	var fresh []graphhistory.Environment
	note := func(environment graphhistory.Environment) {
		if _, known := s.written[environment]; known {
			return
		}
		if len(s.written) >= maxGraphHistoryWrittenEnvironments {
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
func (s *graphHistorySignals) environmentCleared(environment graphhistory.Environment) {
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

// reaches reports whether a connection that observes these types (see GraphIngest.observedOf) observes a population of the list, or part of an
// environment of overflow. A population with no scope is every scope of its type, and a listing with no scope is every scope: they meet when the
// type and the environment are the same, whichever scope the other names.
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

// markLocked puts flags among what waits to go out, for the flags somebody follows: data when an interest wants it, and the others when an
// interest in the connection, or in every connection's recording, does. Whoever holds mu calls it.
func (s *graphHistorySignals) markLocked(conn *signalConn, flags signalFlags) {
	if conn.data == 0 {
		flags &^= signalData
	}
	if conn.all == 0 && s.global == 0 {
		flags &^= signalRecording | signalRecord
	}
	conn.pending |= flags
}

// payloadOf is the signal of a connection for flags.
func payloadOf(key ingestConnectionKey, flags signalFlags) GraphHistoryChangedPayload {
	return GraphHistoryChangedPayload{
		PluginID: key.pluginID, ConnectionID: key.connection,
		Data: flags&signalData != 0, Recording: flags&signalRecording != 0, Record: flags&signalRecord != 0, Lost: nil,
	}
}

// subscribeRequest is what an interest is of.
type subscribeRequest struct {
	key ingestConnectionKey
	// global is an interest in the recording and the record of every connection: the Settings window. It never hears data.
	global bool
	// data says that the window reads the history of the connection and so hears when it changed. Without it only recording and the record are told.
	data bool
	// load is the page load that asks, and replaces the one the same tab had before the page was loaded again, when the page knows it.
	load, replaces string
}

// subscribe takes an interest of the owner and answers its id. It refuses an owner that was retired. A page load that asks names the load it
// replaces (the one the same tab had before it was loaded again), and the interests of that load are let go: a page that is gone without letting go
// leaves none behind. An owner that holds the most interests lets go of the interests of a page load that are all older than every interest of the
// load that asks, which is a load the asking page replaced; it lets go of no load whose interests are as recent as the asker's, which may be as alive,
// and refuses the asker instead. The interests that were let go of for room are told by their identifiers, so that their pages are not left
// believing that they are told of changes.
func (s *graphHistorySignals) subscribe(owner string, request subscribeRequest) (string, error) {
	var named []ingestConnectionKey
	if !request.global {
		named = []ingestConnectionKey{request.key}
	}
	baseline := s.g.digestsFor(named, request.global, s.epoch.Load())
	s.ensureRunning()
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.retired, owner) {
		return "", resourcev2.NewError("NOT_FOUND", "Graph history owner retired.")
	}
	if request.replaces != "" && request.replaces != request.load {
		s.releaseLoadLocked(owner, request.replaces)
	}
	if err := s.makeRoomLocked(owner, request.load); err != nil {
		return "", err
	}
	s.seq++
	interest := &signalInterest{id: uuid.NewString(), owner: owner, load: request.load, key: request.key, global: request.global, data: request.data, order: s.seq, seen: s.seq}
	s.interests[interest.id] = interest
	s.heardFromLocked(owner, request.load)
	s.listening.Add(1)
	s.adoptLocked(interest, baseline)
	// What changed between the baseline and the interest was not marked, since nothing followed; the pump compares once against the baseline.
	if interest.global {
		s.dirtyAll.Store(true)
	} else {
		s.conns[interest.key].dirty = true
	}
	s.wakeUp()
	return interest.id, nil
}

// adoptLocked counts an interest in the state of its connection, which it makes, with the digests of what the host said when it was taken so that
// nothing that was already so is told.
func (s *graphHistorySignals) adoptLocked(interest *signalInterest, baseline map[ingestConnectionKey]connectionDigests) {
	if interest.global {
		s.global++
		for key, digests := range baseline {
			if s.conns[key] == nil {
				s.conns[key] = newSignalConn(digests)
			}
		}
		return
	}
	conn := s.conns[interest.key]
	if conn == nil {
		conn = newSignalConn(baseline[interest.key])
		s.conns[interest.key] = conn
	}
	conn.all++
	if interest.data {
		conn.data++
	}
}

// ownedLocked counts the interests of an owner.
func (s *graphHistorySignals) ownedLocked(owner string) int {
	held := 0
	for _, interest := range s.interests {
		if interest.owner == owner {
			held++
		}
	}
	return held
}

// makeRoomLocked lets go of enough of the owner's interests that one more can be taken. It lets go of a page load only when every interest of it is
// older than every interest the asking load holds (all of them, when it holds none yet): such a load was replaced by the one that asks, as a page that
// is loaded again replaces the load it had. A load whose interests are as recent as the asker's may be as alive, and is kept: the asker is refused.
func (s *graphHistorySignals) makeRoomLocked(owner, load string) error {
	for s.ownedLocked(owner) >= maxGraphHistoryInterestsPerOwner {
		victim, found := s.leastHeardLoadLocked(owner, load)
		if !found {
			return resourcev2.NewError("RESOURCE_LIMIT", "Graph history interest limit reached.")
		}
		s.noteLostLocked(s.releaseLoadLocked(owner, victim))
	}
	return nil
}

// leastHeardLoadLocked picks the page load of the owner to let go of for the asking one: of the loads whose interests are all older than the asker's,
// the one that was heard from longest ago, and of those the one whose newest interest is the oldest. A page that has been gone without saying so has
// made no call since it went; one that is there has asked or let go of something more lately than that, unless it has been idle, in which case it
// asks again when it is told (see Lost). Nothing is asked of a page to prove that it is there: a call that reads the history carries no page load,
// and a keep-alive would be a poll.
func (s *graphHistorySignals) leastHeardLoadLocked(owner, asking string) (string, bool) {
	type heardLoad struct{ newest, heard uint64 }
	others := make(map[string]heardLoad)
	askerOldest := s.seq + 1
	for _, interest := range s.interests {
		switch {
		case interest.owner != owner:
		case interest.load == asking:
			askerOldest = min(askerOldest, interest.order)
		default:
			other := others[interest.load]
			others[interest.load] = heardLoad{newest: max(other.newest, interest.order), heard: max(other.heard, interest.seen)}
		}
	}
	candidates := make([]string, 0, len(others))
	for name, other := range others {
		if other.newest < askerOldest {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	return slices.MinFunc(candidates, func(a, b string) int {
		return cmp.Or(cmp.Compare(others[a].heard, others[b].heard), cmp.Compare(others[a].newest, others[b].newest), cmp.Compare(a, b))
	}), true
}

// heardFromLocked records that a page load was heard from now. Whoever holds mu calls it after counting the call in seq.
func (s *graphHistorySignals) heardFromLocked(owner, load string) {
	for _, interest := range s.interests {
		if interest.owner == owner && interest.load == load {
			interest.seen = s.seq
		}
	}
}

// releaseLoadLocked lets go of every interest the owner took in a page load, and answers their identifiers.
func (s *graphHistorySignals) releaseLoadLocked(owner, load string) []string {
	var released []string
	for _, interest := range s.interests {
		if interest.owner == owner && interest.load == load {
			released = append(released, interest.id)
			s.releaseLocked(interest)
		}
	}
	return released
}

// noteLostLocked remembers interests that were let go of for room, so that the pump tells their pages. More than a signal names collapse into one
// word that says that any interest may be one of them: a page that hears it asks again for everything it holds, which is all it can do.
func (s *graphHistorySignals) noteLostLocked(ids []string) {
	switch {
	case len(s.lost) == 1 && s.lost[0] == graphHistoryLostEverything:
	case len(s.lost)+len(ids) > maxGraphHistoryLostPending:
		s.lost = []string{graphHistoryLostEverything}
	default:
		s.lost = append(s.lost, ids...)
	}
}

// releaseLocked lets go of an interest, once.
func (s *graphHistorySignals) releaseLocked(interest *signalInterest) {
	if s.interests[interest.id] != interest {
		return
	}
	delete(s.interests, interest.id)
	s.listening.Add(-1)
	if interest.global {
		s.global--
		return
	}
	if conn := s.conns[interest.key]; conn != nil {
		conn.all--
		if interest.data {
			conn.data--
		}
	}
}

// targetOf says which connection an interest is of, and whether it is of the recording and the record of every connection. It says that it
// found none for an identifier that is none.
func (s *graphHistorySignals) targetOf(id string) (ingestConnectionKey, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	interest := s.interests[id]
	if interest == nil {
		return ingestConnectionKey{pluginID: "", connection: ""}, false, false
	}
	return interest.key, interest.global, true
}

// unsubscribe lets go of the interest an owner holds. An id that is none, or another window's, is no error and no effect.
func (s *graphHistorySignals) unsubscribe(owner, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if interest := s.interests[id]; interest != nil && interest.owner == owner {
		s.releaseLocked(interest)
		s.seq++
		s.heardFromLocked(owner, interest.load)
	}
}

// retireOwner lets go of every interest of an owner whose scope the realm retired, and keeps it from taking another.
func (s *graphHistorySignals) retireOwner(owner string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.retired, owner) {
		s.retired = append(s.retired, owner)
		if over := len(s.retired) - maxGraphHistoryRetiredOwners; over > 0 {
			s.retired = slices.Delete(s.retired, 0, over)
		}
	}
	for _, interest := range s.interests {
		if interest.owner == owner {
			s.releaseLocked(interest)
		}
	}
}

// interestsOf counts the interests an owner holds. A test reads it; the host has no use for it.
func (s *graphHistorySignals) interestsOf(owner string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ownedLocked(owner)
}

// ensureRunning starts the pump when the first interest is taken. Nothing runs before: a history nobody follows has no goroutine.
func (s *graphHistorySignals) ensureRunning() {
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

// run is the pump: it compares what the host says of the connections somebody follows with what it said, and raises the signals that are due. A
// connection is compared when its own hooks poked it, at most once for each interval: the first change after a quiet interval is found at once, and
// the changes that come while the interval runs are found together when it ends, however many hooks poked meanwhile (a relist of every type of a
// connection pokes once for each listing). What every connection shares (the settings, the host's record) is compared for all of them, at most once
// for each interval as well, and takes nothing from the interval of any connection.
func (s *graphHistorySignals) run() {
	g := s.g
	defer g.work.Done()
	var comparedAll, deadline time.Time
	var due <-chan time.Time
	for {
		now := s.clock.Now()
		again := s.reconcileShared(now, &comparedAll)
		if next := s.reconcileDue(now); next > 0 && (again == 0 || next < again) {
			again = next
		}
		wait := s.drain()
		if again > 0 && (wait == 0 || again < wait) {
			wait = again
		}
		// One timer is kept while the next signal is not nearer than it was: a storm of hooks wakes the pump many times, and each wake need not
		// start a timer of its own.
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

// reconcileShared compares what every connection shares when something poked it and its interval has passed, and answers how long until it may be
// compared otherwise: zero when it was, or when nothing poked it.
func (s *graphHistorySignals) reconcileShared(now time.Time, compared *time.Time) time.Duration {
	if !s.dirtyAll.Load() {
		return 0
	}
	if since := now.Sub(*compared); !compared.IsZero() && since < graphHistorySignalInterval {
		return graphHistorySignalInterval - since
	}
	*compared = now
	s.reconcileAll(now)
	return 0
}

// reconcileDue finds what changed in the connections whose hooks poked and that were not compared within the interval, and marks it. It answers how
// long until the next connection that waits for its interval may be compared, zero when none waits.
func (s *graphHistorySignals) reconcileDue(now time.Time) time.Duration {
	var ready []ingestConnectionKey
	var next time.Duration
	s.mu.Lock()
	for key, conn := range s.conns {
		if !conn.dirty {
			continue
		}
		if since := now.Sub(conn.compared); conn.compared.IsZero() || since >= graphHistorySignalInterval {
			// The flag goes before the state is read, so that a poke that comes after the read is compared next time and not lost.
			conn.dirty, conn.compared = false, now
			ready = append(ready, key)
		} else if left := graphHistorySignalInterval - since; next == 0 || left < next {
			next = left
		}
	}
	s.mu.Unlock()
	if len(ready) == 0 {
		return next
	}
	s.passes.Add(1)
	known := s.g.digestsFor(ready, false, s.epoch.Load())
	s.mu.Lock()
	defer s.mu.Unlock()
	global := s.global > 0
	for key, digests := range known {
		s.compareLocked(key, digests, global)
	}
	return next
}

// reconcileAll finds what changed in the state of every connection somebody follows, and marks it. A connection that was compared within its own
// interval is not compared now: it is marked to be, when its interval ends, as if its own hooks had poked, so that a change of what every connection
// shares does not tell one of them earlier than its own changes would be told.
func (s *graphHistorySignals) reconcileAll(now time.Time) {
	if !s.dirtyAll.Swap(false) {
		return
	}
	s.passes.Add(1)
	s.mu.Lock()
	global := s.global > 0
	wanted, waiting := s.dueLocked(now, global)
	s.mu.Unlock()
	if len(wanted) == 0 && !global {
		return
	}
	known := s.g.digestsFor(wanted, global, s.epoch.Load())
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, digests := range known {
		if _, waits := waiting[key]; !waits {
			s.compareLocked(key, digests, global)
		}
	}
}

// dueLocked says which of the connections somebody follows may be compared now, and which wait for their interval: the second are marked to be compared
// when it ends. A window that follows every connection follows all of them. The flag of a connection that is compared goes before the state is read, so
// that a poke that comes after the read is compared next time and not lost.
func (s *graphHistorySignals) dueLocked(now time.Time, global bool) ([]ingestConnectionKey, map[ingestConnectionKey]struct{}) {
	wanted := make([]ingestConnectionKey, 0, len(s.conns))
	var waiting map[ingestConnectionKey]struct{}
	for key, conn := range s.conns {
		switch {
		case conn.all == 0 && !global:
		case !conn.compared.IsZero() && now.Sub(conn.compared) < graphHistorySignalInterval:
			conn.dirty = true
			if waiting == nil {
				waiting = make(map[ingestConnectionKey]struct{})
			}
			waiting[key] = struct{}{}
		default:
			conn.dirty, conn.compared = false, now
			wanted = append(wanted, key)
		}
	}
	return wanted, waiting
}

// compareLocked marks what changed in the state of one connection since the digests it had. A connection that no interest named is met only for a
// window that follows every connection, and starts from nothing: whatever it says is new to that window.
func (s *graphHistorySignals) compareLocked(key ingestConnectionKey, digests connectionDigests, global bool) {
	conn := s.conns[key]
	if conn == nil {
		if !global {
			return
		}
		conn = newSignalConn(unseenDigests())
		s.conns[key] = conn
	}
	if conn.all == 0 && !global {
		return
	}
	var changed signalFlags
	if digests.reach != conn.digests.reach {
		changed |= signalData | signalRecording
	}
	if digests.recording != conn.digests.recording {
		changed |= signalRecording
	}
	if digests.record != conn.digests.record {
		changed |= signalRecord
	}
	conn.digests = digests
	s.markLocked(conn, changed)
}

// drain raises the signals that are due and answers how long until the next one is, zero when none waits. The first signal after a quiet interval
// goes at once; one that comes sooner waits for the interval to end, and carries everything that was marked meanwhile.
func (s *graphHistorySignals) drain() time.Duration {
	now := s.clock.Now()
	var due []GraphHistoryChangedPayload
	var wait time.Duration
	s.mu.Lock()
	for key, conn := range s.conns {
		next := conn.last.Add(graphHistorySignalInterval)
		switch {
		case conn.pending != 0 && (conn.last.IsZero() || !now.Before(next)):
			due = append(due, payloadOf(key, conn.pending))
			conn.pending, conn.last = 0, now
		case conn.pending != 0:
			if left := next.Sub(now); wait == 0 || left < wait {
				wait = left
			}
		case conn.all == 0 && s.global == 0 && !now.Before(next):
			// Nobody follows it and nothing waits: forget it once the interval that keeps two signals apart has passed.
			delete(s.conns, key)
		}
	}
	if len(s.lost) > 0 {
		if next := s.lostAt.Add(graphHistorySignalInterval); s.lostAt.IsZero() || !now.Before(next) {
			due = append(due, GraphHistoryChangedPayload{PluginID: "", ConnectionID: "", Data: false, Recording: false, Record: false, Lost: s.lost})
			s.lost, s.lostAt = nil, now
		} else if left := next.Sub(now); wait == 0 || left < wait {
			wait = left
		}
	}
	s.mu.Unlock()
	for _, payload := range due {
		s.emit(payload)
	}
	return wait
}

// reachKey writes what a connection observes as text, in the order observedTypes gives it: the types, their environments and the scopes of
// the listings the history took. A listing taken again that ends as it began is no change of it: that is told by [GraphIngest.listed], as a
// change of data alone.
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

// digestsFor says what the host says now of the connections a state is wanted for: the keys that are named and, for the window that follows
// every connection, every connection the ingest holds and the record knows. The record is read once, so a window that follows all of them
// does not read it for each.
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
			reach:     signalDigestOf(reachKey(observed)),
			recording: signalDigestOf(epoch, g.settings.Enabled(each.pluginID, each.connection), g.settings.NeighbourhoodDepth(), g.recording(each.pluginID, each.connection)),
			record:    records[each],
		}
	}
	return digests
}

// recordDigests says, for every connection the host's record has something to say of, what it says: the older-details questions and the clearing.
func (g *GraphIngest) recordDigests() map[ingestConnectionKey]signalDigest {
	parts := make(map[ingestConnectionKey][]any)
	for _, older := range g.details.listing() {
		key := ingestConnectionKey{pluginID: older.PluginID, connection: older.Connection}
		parts[key] = append(parts[key], older)
	}
	for _, clearing := range g.details.clearListing() {
		key := ingestConnectionKey{pluginID: clearing.PluginID, connection: clearing.Connection}
		parts[key] = append(parts[key], clearing)
	}
	digests := make(map[ingestConnectionKey]signalDigest, len(parts))
	for key, values := range parts {
		digests[key] = signalDigestOf(values...)
	}
	return digests
}

// stateChanged says that something the host says of every connection's history may have changed: the settings, the host's record, a plugin that
// stopped. It is called under any lock, and does nothing when no window follows.
func (g *GraphIngest) stateChanged() {
	if g != nil {
		g.signals.pokeAll()
	}
}

// stateChangedOf says that something the host says of one connection's history may have changed: what its sources observe, or what Info records of
// it. It is called wherever one of those can change, under any lock, and does nothing when no window follows the connection.
func (g *GraphIngest) stateChangedOf(key ingestConnectionKey) {
	if g != nil {
		g.signals.pokeConn(key)
		g.watchReachChanged(key)
	}
}

// listed says that a source of the connection took a listing of its type. What the history holds of the type changed by that listing, and the
// notice of its commit may have been heard while the source observed nothing, when it counted for no connection: so the windows that read the
// connection's data read again.
func (g *GraphIngest) listed(key ingestConnectionKey) {
	if g != nil {
		g.signals.listed(key)
		g.watchReachChanged(key)
	}
}

// maintained says that maintenance changed what a read of some populations returns, and that the connections that observe them read again.
func (g *GraphIngest) maintained(populations ...graphhistory.Population) {
	if g != nil {
		g.signals.maintained(populations)
		g.watchMaintained(graphquery.Maintenance{Kind: graphquery.MaintenanceExpired, Populations: populations, Environments: nil})
	}
}

// environmentCleared says that the history of an environment was cleared, so that the first commit after it is told as the beginning of a history.
func (g *GraphIngest) environmentCleared(environment graphhistory.Environment) {
	if g != nil {
		g.signals.environmentCleared(environment)
		g.watchMaintained(graphquery.Maintenance{Kind: graphquery.MaintenanceCleared, Populations: nil, Environments: []graphhistory.Environment{environment}})
	}
}

// historyMoved says that the expiry of old history changed what a read of any history returns.
func (g *GraphIngest) historyMoved() {
	if g != nil {
		g.signals.historyMoved()
		g.watchMaintained(graphquery.Maintenance{Kind: graphquery.MaintenanceExpired, Populations: nil, Environments: nil})
	}
}

// retireInterests lets go of the interests of a window whose scope the realm retired.
func (g *GraphIngest) retireInterests(owner string) {
	if g != nil {
		g.signals.retireOwner(owner)
	}
}

// infoChanged says that what Info says of every connection changed at once: the size of the history after a compaction, the start of it, the
// promptness it runs with.
func (g *GraphIngest) infoChanged() {
	if g != nil {
		g.signals.infoChanged()
	}
}
