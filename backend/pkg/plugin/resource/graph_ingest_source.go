package resource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

const (
	// graphIngestBackoffFloor and graphIngestBackoffCeiling bound the wait before a source tries again: it doubles with each
	// failure, from the first to the second.
	graphIngestBackoffFloor   = time.Second
	graphIngestBackoffCeiling = time.Minute
	// graphIngestBackoffSteps is the number of doublings after which the wait is the longest.
	graphIngestBackoffSteps = 6
	// graphIngestBatch is how many resources one frame carries to the history.
	graphIngestBatch = 512
)

var (
	// errIngestRelist means the history cannot take what the source sent and the type must be listed again.
	errIngestRelist = errors.New("the history asked for the type to be listed again")
	// errIngestCatalogChanged means the catalog of the connection is not the one the source was planned from.
	errIngestCatalogChanged = errors.New("the catalog of the connection changed")
	// errIngestNewUnit means a member named a scope the source has not listed, so the type is listed again.
	errIngestNewUnit = errors.New("a member names a scope that was not listed")
	// errIngestAwaitsTurn says that another source is writing a listing of the type (see [GraphIngest.takeListingTurn]).
	errIngestAwaitsTurn = errors.New("another listing of the type is being written")
)

// ingestAction says what a source does after it ended.
type ingestAction uint8

const (
	// ingestRetry: wait, and open the interest again.
	ingestRetry ingestAction = iota + 1
	// ingestPark: the source ends, and the next decision of its connection starts it again.
	ingestPark
	// ingestStop: the source ends and nothing more is recorded.
	ingestStop
)

// ingestSource follows one type of one connection: it holds a standing read interest in the source session of the type,
// lists the type to the history as a snapshot, and then sends the changes the session reports. Everything it writes
// to the history it writes from its own goroutine, one frame after another, so a unit it writes has one writer.
type ingestSource struct {
	conn     *ingestConnection
	typ      ingestType
	env      graphhistory.Environment
	revision string
	// origins are the origins of the declarations of the type, and claimed those every resource names: the origins of the
	// declarations and the ones dropped since, whose edges close.
	origins []string
	claimed []string
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	relist  chan struct{}
	// revisited wakes the source when members were added to revisits, and revisits are the keys of the members that the index
	// of the connection says select something else than they were last recorded to: they are recorded again, whether or not
	// they changed.
	revisited  chan struct{}
	revisiting sync.Mutex
	revisits   map[string]struct{}

	mu         sync.Mutex
	stopReason graphhistory.ResetReason

	// What a source tells the others that ask: whether it is trying again after an interruption, whether the plugin refused it, and what it
	// observes now (see [ingestObserved]). They are the only fields besides the ones above that another goroutine reads.
	retrying atomic.Bool
	// refused says that the last end of the source was the plugin's refusal to let the host read the type: it answered FORBIDDEN or UNAUTHORIZED, or the
	// access was retired. A source that ended for any other reason, or that has not ended, is not refused.
	refused atomic.Bool
	// parked says that this source ended with such a refusal, and askedAgain that another is to be begun for its type: a decision of the connection keeps it as it is
	// until then, so that what was refused is asked again only as ask_refused.go says.
	parked, askedAgain atomic.Bool
	// askedMeanwhile says that it was asked for while this source had no answer of the plugin: a refusal that then comes is asked again.
	askedMeanwhile atomic.Bool
	watching       sync.Mutex
	observed       ingestObserved

	// What follows belongs to the goroutine of the source.
	baseline  bool
	watermark sourceReadWatermark
	attempt   string
	// members is what the source last sent for each member it recorded, by address key: enough to name a removal and to tell
	// a change that makes a version from one that does not. A reset ends coverage and no fact, so it leaves members as they
	// are: the history still holds those resources, and the listing after it sends them as they were unless something a
	// version is made of differs. A listing replaces it, and it goes with the source: a source that starts afresh knows
	// nothing of what the history holds, and its first listing sends the facts kept as last known as they are then.
	members map[string]ingestMember
	units   map[string]bool
	// turn is closed when the listing that the source last found being written by another ends (see [GraphIngest.takeListingTurn]).
	turn <-chan struct{}
	// ended is the reason that the units were reset for when the source last ended or began again (see [ingestSource.leaveKeys]).
	ended graphhistory.ResetReason
	// keysExhaustive says that the session enumerated everything when the feed of keys was last given a listing, and keysSaid is what the session had said by then of how much it lists.
	keysExhaustive bool
	keysSaid       *sourceMemberProvenance
	// vouched are the scopes that a session which lists only part of the type has named a member of since it said so, and none while it lists everything. A session that goes on holds what it
	// listed before, also of a scope that it cannot read any more, and does not say which that is: the feed of keys is given the members of these scopes alone.
	vouched map[string]bool
	// succeeds says that the source takes the place of another of its type in the same connection, whose keys it takes over.
	succeeds bool
	failures int
	// leftOut counts the members that a pass could not name to the history, and left out.
	leftOut int
	// cut counts the edges that a pass left out because a member holds no more than maxGraphIngestEdges, and the facts of links that it left out because an edge holds no more than the history keeps of one.
	cut ingestCut
	// keys reads the keys of the members of the type, and is none for a type that declares none, or whose declarations the SDK refuses to read (which a catalog it admitted does not make). hasher
	// makes the hash of a value of a sensitive kind, and is none when the host holds no key custody.
	keys   *graphextract.KeyReader
	hasher GraphKeyHasher
	// keyReady says that the hasher had its key the last time the source asked, so that a source that has one asks no more. Only the goroutine of the source reads and writes it.
	keyReady bool
	// doc is scratch for the source goroutine, released after each member.
	doc graphextract.Doc
	// passMarks counts the values that the pass left out of the keys of the members it projected: the goroutine of the source writes it, and reportLeftOut folds it into keyMarks.
	passMarks graphextract.KeyMarks
	// keyMu guards keyMarks, which the coverage of the connection reads from another goroutine, and nothing else: it is a leaf lock.
	keyMu sync.Mutex
	// keyMarks counts the values left out of the keys of the members since the type was last listed.
	keyMarks graphextract.KeyMarks
	// session numbers the source among the sources that followed types of the ingest, in the order they began: the feed of keys is told it with every call, so that it never takes the end of
	// a source for the end of the one that replaced it.
	session uint64
	// listing says that a list of a polled type is under way or asked for, and not yet begun: the connect list is under way from the moment the source is made. A request to list again
	// that comes while it is set joins that list and makes none (see [ingestSource.busy]).
	listing atomic.Bool
	// listed says that the first list of the type has ended, written or refused (see [ingestSource.listingEnded]).
	listed atomic.Bool
	// The source's lock guards the next time a read may ask for a failed poll again.
	pollRetry time.Time
	pollDelay time.Duration
}

func newIngestSource(conn *ingestConnection, t ingestType, environment graphhistory.Environment, revision string, retired []string) *ingestSource {
	ctx, cancel := context.WithCancel(conn.ctx)
	origins := t.origins()
	claimed := slices.Clone(origins)
	for _, origin := range retired {
		if len(claimed) >= maxGraphIngestOrigins {
			break
		}
		if !slices.Contains(claimed, origin) {
			claimed = append(claimed, origin)
		}
	}
	slices.Sort(claimed)
	source := &ingestSource{
		conn: conn, typ: t, env: environment, revision: revision, origins: origins, claimed: claimed, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), relist: make(chan struct{}, 1), revisited: make(chan struct{}, 1), revisiting: sync.Mutex{}, revisits: nil, mu: sync.Mutex{}, stopReason: "",
		baseline: false, watermark: sourceReadWatermark{epoch: "", revision: 0}, attempt: "", members: make(map[string]ingestMember), units: make(map[string]bool), ended: "", keysExhaustive: false, keysSaid: nil, vouched: nil, succeeds: false, failures: 0,
		retrying: atomic.Bool{}, watching: sync.Mutex{}, observed: ingestObserved{asked: 0, following: false, units: nil, writing: nil, whole: false, action: graphActionSource{interest: nil, binding: "", identity: nil}}, leftOut: 0,
		refused: atomic.Bool{}, cut: ingestCut{edges: 0, facts: 0}, keys: nil, hasher: nil, keyReady: false, doc: graphextract.Doc{}, passMarks: nil, keyMu: sync.Mutex{}, keyMarks: nil,
		session: conn.sourceSession(), listing: atomic.Bool{}, listed: atomic.Bool{}, pollRetry: time.Time{}, pollDelay: 0,
	}
	// A polled type is listed as soon as its source runs, which is the list of its connecting.
	source.listing.Store(t.polled)
	source.followKeys()
	return source
}

// followKeys makes the reader of the keys the type declares, and takes what hashes the values of sensitive kinds. It runs when the source starts, before its goroutine does, so that a type is
// read with the same declarations for as long as the source lasts: a catalog that declares them another way makes another plan and another source.
func (s *ingestSource) followKeys() {
	if !s.typ.keys.declared() {
		return
	}
	s.hasher = s.conn.ingest.keyPolicy().hasherOrNone()
	reader, err := s.typ.keys.reader(s.hasher)
	if err != nil {
		s.conn.ingest.log.Warnw(s.ctx, "graph history could not read the keys a plugin declares", "pluginID", s.conn.key.pluginID, "connection_id", s.conn.key.connection,
			"type", s.typ.typ, "errorClass", telemetryutil.ErrorClass(err))
		return
	}
	s.keys = reader
}

// prepareKeys makes ready the key that hashes the values of sensitive kinds, when the type has any, and for no other type: it asks the custody, which never waits for a person, and waits for it no longer than
// [graphKeyPrepareBound], and it asks no more once the key is held. A custody that has none leaves the values withheld, and the coverage says so (see [graphextract.KeyWithheld]); the next pass asks again.
func (s *ingestSource) prepareKeys(ctx context.Context) {
	if s.keys == nil || s.hasher == nil || len(s.typ.keys.sensitive) == 0 || s.keyReady {
		return
	}
	s.keyReady = prepareKeyHasher(ctx, s.conn.ingest.clock, s.hasher)
}

// keyMarksNow returns what was left out of the keys of the members of the type since it was last listed.
func (s *ingestSource) keyMarksNow() graphextract.KeyMarks {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	var marks graphextract.KeyMarks
	marks.Merge(s.keyMarks)
	return marks
}

// followFeed tells the feed of keys that the source follows its type, before it lists it, so that the feed knows the type is one it has not heard of yet.
func (s *ingestSource) followFeed() {
	feed := s.keyFeed()
	switch {
	case feed == nil:
	case s.succeeds:
		// Until it has listed the type, what is held is what the source before it saw.
		feed.Follow(s.keySource(), s.typ.asks)
		s.conn.keysUnsure(s.typ.typ)
	default:
		feed.Follow(s.keySource(), nil)
	}
}

// forgetKeys tells the feed of keys that the type of the connection is no longer followed.
func (s *ingestSource) forgetKeys() {
	if feed := s.keyFeed(); feed != nil {
		feed.Forget(s.keySource())
		s.conn.keysSure(s.typ.typ)
	}
}

// suspendKeys tells the feed of keys that the source does not vouch for the type until it has listed it again.
func (s *ingestSource) suspendKeys() {
	if feed := s.keyFeed(); feed != nil {
		feed.Suspend(s.keySource())
		s.conn.keysUnsure(s.typ.typ)
	}
}

// leaveKeys forgets the keys as the goroutine of the source ends, but for a source that ended because what it was planned from changed: its connection hands them to the source that takes its
// place, or forgets them (see [ingestConnection.sync]). A source that the plugin refused never leaves any: what a person may not read any more goes at once.
func (s *ingestSource) leaveKeys() {
	if s.ended != graphhistory.ResetBindingChanged {
		s.forgetKeys()
	}
}

// keyFeed returns the feed that the keys of the type go to, which is none unless the type declares keys and something takes them.
func (s *ingestSource) keyFeed() graphextract.KeyFeed {
	if s.session == 0 || !s.typ.keys.declared() {
		return nil
	}
	return s.conn.ingest.keyFeed()
}

func (s *ingestSource) keySource() graphextract.KeySource {
	return graphextract.KeySource{Plugin: s.conn.key.pluginID, Connection: s.conn.key.connection, Type: s.typ.typ, Session: s.session, Polled: s.typ.polled}
}

// revisit says that the members the holders name select something else than they were recorded to, and are to be recorded again.
// It never waits.
func (s *ingestSource) revisit(holders []graphextract.Holder) {
	s.revisiting.Lock()
	if s.revisits == nil {
		s.revisits = make(map[string]struct{}, len(holders))
	}
	for _, holder := range holders {
		s.revisits[holder.Key] = struct{}{}
	}
	s.revisiting.Unlock()
	select {
	case s.revisited <- struct{}{}:
	default:
	}
}

// takeRevisits returns the keys of the members that are to be recorded again, and forgets them.
func (s *ingestSource) takeRevisits() map[string]struct{} {
	s.revisiting.Lock()
	defer s.revisiting.Unlock()
	taken := s.revisits
	s.revisits = nil
	return taken
}

// withRevisits adds the members that are to be recorded again to the keys of the members that changed, each once.
func (s *ingestSource) withRevisits(keys []string) []string {
	revisits := s.takeRevisits()
	for _, key := range keys {
		delete(revisits, key)
	}
	return append(keys, slices.Sorted(maps.Keys(revisits))...)
}

// forgetIndex drops what the index of the connection holds for the type, as the source of the type ends.
func (s *ingestSource) forgetIndex() {
	if s.typ.indexed() {
		s.conn.index.Forget(s.typ.typ)
	}
}

// uncover says that the source no longer vouches for the members of its type that the index of the connection holds: it does not
// observe the type, or its session lists only part of it, so that a member may be gone that the index still holds, or be there and
// unknown to it. A selector that selects among them is answered by none, and claims none of its edges, until the type is listed
// again: the history keeps what it holds of them. It marks no holder, because a holder that was recorded again now would say nothing.
func (s *ingestSource) uncover() {
	if s.typ.candidate {
		s.conn.index.Cover(s.typ.typ, graphextract.Coverage{All: false, Scopes: nil})
	}
}

func (s *ingestSource) alive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// end tells the source to end, with the reason its units are reset for, and does not wait: it writes no frame after the one it may be writing but the resets.
// It tells no window: the source does as it ends.
func (s *ingestSource) end(reason graphhistory.ResetReason) {
	s.mu.Lock()
	if s.stopReason == "" {
		s.stopReason = reason
	}
	s.mu.Unlock()
	s.cancel()
}

// stop ends the source, with the reason its units are reset for, and waits until it has reset them. The keys it fed are forgotten, unless what it was planned from changed: the caller then
// says what becomes of them.
func (s *ingestSource) stop(reason graphhistory.ResetReason) {
	s.end(reason)
	s.changed()
	<-s.done
	if reason != graphhistory.ResetBindingChanged {
		s.forgetKeys()
	}
}

// changed says that what the source observes, or what it is doing with its type, changed: the windows that follow the connection are told. It
// never waits and takes no lock.
func (s *ingestSource) changed() {
	if s.conn != nil {
		s.conn.ingest.stateChangedOf(s.conn.key)
	}
}

// setRetrying says whether the source is trying again after an interruption.
func (s *ingestSource) setRetrying(retrying bool) {
	if s.retrying.Swap(retrying) != retrying {
		s.changed()
	}
}

func (s *ingestSource) reasonOfStop() graphhistory.ResetReason {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopReason == "" {
		return graphhistory.ResetStopped
	}
	return s.stopReason
}

// covers says whether the population the history names is one this source writes: its environment and type, and a scope the source
// lists. A type written whole has one population, of no scope, so a population of a scope is one that another source writes; the
// scopes of a type written by scope are those of the last whole listing, and every scope while the source has none.
func (s *ingestSource) covers(population graphhistory.Population) bool {
	if !s.typ.recorded() || population.Environment != s.env || population.Type != s.typ.typ {
		return false
	}
	if s.typ.scopes.mode == ingestScopeWhole {
		return population.Scope == ""
	}
	s.watching.Lock()
	defer s.watching.Unlock()
	return len(s.observed.units) == 0 || slices.Contains(s.observed.units, population.Scope) || slices.Contains(s.observed.writing, population.Scope)
}

// relistSoon asks the source to list the type again as soon as it can, because the history asked. It never waits. What the
// source observed ends at once, and not when it next looks: the history no longer holds the baseline that a read of the
// connection rests on, and a listing that is being written now is outdated too (see [ingestSource.listingTaken]).
func (s *ingestSource) relistSoon() {
	// What the history asks is asked of the sources that write to it.
	if !s.typ.recorded() {
		return
	}
	s.watching.Lock()
	s.observed.asked++
	s.observed.following, s.observed.units = false, nil
	s.watching.Unlock()
	s.changed()
	if s.typ.polled {
		s.listAgain()
		return
	}
	select {
	case s.relist <- struct{}{}:
	default:
	}
}

// ingestObserved is what a source observes of its type now, which is all a read of the history asks of it. A source observes the
// scopes of its type that it holds a complete listing of, which the history took, and only until something outdates the listing: the
// session fails or loses its place, or says that it now lists only part of the type, the source is reset or ended, or the history
// asks for the type to be listed again. While the plan of its connection is outdated it observes nothing (see
// [ingestConnection.planOutdated]). What another connection recorded of the same environment is no part of it.
type ingestObserved struct {
	// asked counts the requests of the history to list the type again.
	asked uint64
	// following says that the source holds a listing the history took, and that no request has come since it began.
	following bool
	// units are the scopes of the type whose listing was complete, sorted and never changed: the populations the source may be
	// read for. None when the listing was not complete: a session that could not enumerate everything says so, and a
	// scope a source did not list is a scope it does not observe.
	units []string
	// writing are the scopes of the listing that is being written, or was last: the history may ask for one that the members
	// name first and no listing before held.
	writing []string
	// whole says that the session enumerated everything it was asked to and no row it listed was uncertain: the listing is not
	// partial. A source that follows its type from a listing that was partial observes none of it.
	whole bool
	// action is the admission of the native interest this listing was taken from.
	action graphActionSource
}

// requested returns how many times the history asked for the type to be listed again. A listing that begins now is outdated by
// every request that comes after this number was read.
func (s *ingestSource) requested() uint64 {
	s.watching.Lock()
	defer s.watching.Unlock()
	return s.observed.asked
}

// listingTaken says that the history took a listing begun when the given number of requests had been made, whether the session
// listed everything it was asked to, and the units it was complete for, none when it was not. A listing that a request outdated
// while it was written observes nothing: the type is listed again. A listing taken changed what the history holds of the type even when the
// source observes what it observed, so it tells the windows that read the connection's data on its own ([GraphIngest.stateChangedOf]): what a
// comparison of the connection finds is its types and scopes, which a relist that ends as it began does not change.
func (s *ingestSource) listingTaken(asked uint64, units []string, whole bool) {
	s.watching.Lock()
	if s.observed.asked != asked {
		s.watching.Unlock()
		return
	}
	s.observed.following, s.observed.units, s.observed.whole = true, units, whole
	s.watching.Unlock()
	if s.conn != nil {
		s.conn.ingest.stateChangedOf(s.conn.key)
	}
}

// observeAgain adds to the scopes that the source observes one that it lists again: the last listing left it out, for no member named it, and it was whole, so that the scope was empty. It is said
// before the members are, so that whoever finds one finds its scope.
func (s *ingestSource) observeAgain(unit string) {
	s.watching.Lock()
	defer s.watching.Unlock()
	if !s.observed.following || !s.observed.whole {
		return
	}
	if at, held := slices.BinarySearch(s.observed.units, unit); !held {
		s.observed.units = slices.Insert(slices.Clone(s.observed.units), at, unit)
	}
}

// unobserved says that the source observes nothing: it was reset, or it ended.
func (s *ingestSource) unobserved() {
	s.watching.Lock()
	s.observed.following, s.observed.units = false, nil
	s.watching.Unlock()
	s.changed()
}

// following says whether the source holds a listing of its type that the history took and nothing has outdated.
func (s *ingestSource) following() bool {
	s.watching.Lock()
	defer s.watching.Unlock()
	return s.observed.following
}

// listedWhole says whether the listing the source follows its type from was not partial.
func (s *ingestSource) listedWhole() bool {
	s.watching.Lock()
	defer s.watching.Unlock()
	return s.observed.whole
}

// observing returns the scopes of its type that the source observes now, and false when it observes none: it is not following
// from a listing that was complete, it has ended or is ending, or its connection has stopped. The list is never changed.
func (s *ingestSource) observing() ([]string, bool) {
	// A type that is followed for its keys alone is no history to read: nothing of it is recorded.
	if !s.typ.recorded() || !s.alive() || s.ctx.Err() != nil {
		return nil, false
	}
	s.watching.Lock()
	defer s.watching.Unlock()
	return s.observed.units, s.observed.following && len(s.observed.units) > 0
}

func (s *ingestSource) population(unit string) graphhistory.Population {
	return graphhistory.Population{Environment: s.env, Type: s.typ.typ, Scope: unit}
}

// unitOf returns the population a scope of the type is written in, and false for a scope the source does not record.
func (s *ingestSource) unitOf(scope string) (string, bool) {
	switch s.typ.scopes.mode {
	case ingestScopeWhole:
		return "", true
	case ingestScopeFinite:
		_, found := slices.BinarySearch(s.typ.scopes.keys, scope)
		return scope, found
	case ingestScopeMember:
		return scope, true
	}
	return "", false
}

func (s *ingestSource) delay() time.Duration {
	return min(graphIngestBackoffFloor<<min(s.failures, graphIngestBackoffSteps), graphIngestBackoffCeiling)
}

func (s *ingestSource) run() {
	g := s.conn.ingest
	defer g.work.Done()
	defer g.stateChangedOf(s.conn.key)
	defer close(s.done)
	defer s.forgetIndex()
	defer s.leaveKeys()
	defer g.stopAwaiting(s)
	s.followFeed()
	// One that is begun for a type that was refused waits for its turn.
	if s.refused.Load() && !g.ctrl.sources.waitTurn(s.ctx, 0, askedTurns(s.conn.key.pluginID, s.conn.key.connection)) {
		s.listing.Store(false)
		s.finish(s.ctx.Err())
		return
	}
	if s.typ.polled {
		s.poll()
		return
	}
	for {
		// Before the session is asked for, so that what is kept covers all of the time its list is taken over.
		g.awaitListing(s, true)
		interest, err := s.acquire()
		if err == nil {
			err = s.follow(interest)
			s.unbindActionSource()
			g.ctrl.sources.releaseInterest(interest)
		}
		// What ends an interest before it listed the type ended its first list.
		if s.ctx.Err() == nil {
			s.listingEnded()
		}
		if s.finish(err) != ingestRetry {
			return
		}
		s.failures++
		s.setRetrying(true)
		select {
		case <-s.ctx.Done():
			s.finish(s.ctx.Err())
			return
		case <-g.clock.After(s.delay()):
		}
	}
}

// The updates that the interest of a source asks of the session of its type: a type with a source of updates requires them, and a polled type asks for none.
const (
	ingestUpdatesRequired = "required"
	ingestUpdatesNone     = "none"
)

// acquire opens the interest in the session of the type, as the host opens the interests of a connection's own policy.
func (s *ingestSource) acquire() (*sourceInterest, error) {
	// A type that has a source of updates is followed through it. One that has none is listed: its session lists the type once and ends, and is asked for no updates.
	updates := ingestUpdatesRequired
	if s.typ.polled {
		updates = ingestUpdatesNone
	}
	interest, catalog, err := s.conn.ingest.ctrl.followSource(s.ctx, sourceFollow{
		pluginID: s.conn.key.pluginID, connection: s.conn.key.connection, typ: s.typ.typ, target: s.typ.target,
		revision: s.revision, updates: updates,
	})
	if err != nil {
		return nil, err
	}
	if !s.typ.polled {
		s.bindActionSource(catalog, interest)
	}
	return interest, nil
}

// listingEnded says that the first list of the type has ended. When it was the last one under way of the types of the connection that make keys, the views that follow links are read once more: what they read as the
// connection became ready named nothing of it, and a link into it is heard by no watch of theirs until a read finds it.
func (s *ingestSource) listingEnded() {
	if s.listed.Swap(true) || !s.typ.keys.declared() {
		return
	}
	if views := s.conn.ingest.views.Load(); views != nil && s.conn.keysListed() {
		views.connectionReady()
	}
}

// keysListed says that no type of the connection that makes keys is on its first list.
func (c *ingestConnection) keysListed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, source := range c.sources {
		if source.typ.keys.declared() && !source.listed.Load() {
			return false
		}
	}
	return true
}

// ingestPass is what a pass over the interest leaves the source in.
type ingestPass struct {
	watermark sourceReadWatermark
	attempt   string
	baseline  bool
}

// follow reads the interest whenever it says something changed, and returns the error that ended it.
func (s *ingestSource) follow(interest *sourceInterest) error {
	changed := interest.changes()
	ctx := invocation.HostContext(s.ctx)
	for {
		s.prepareKeys(ctx)
		var next ingestPass
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			next, passErr = s.pass(ctx, snapshot)
			return passErr
		})
		s.reportLeftOut()
		s.conn.dispatch()
		var wait <-chan time.Time
		var turn <-chan struct{}
		switch {
		case errors.Is(err, errIngestAwaitsTurn):
			turn = s.turn
		case errors.Is(err, errIngestRelist):
			if errors.Is(err, graphhistory.ErrInvalid) {
				// The host holds its frames to the bounds of the history before it sends them, so a refusal for a bound breaks
				// that, and the same frame would be refused again: the class says so and the wait paces the next try.
				s.conn.ingest.log.Errorw(s.ctx, "graph history refused a frame the host holds to its bounds", "pluginID", s.conn.key.pluginID,
					"connection_id", s.conn.key.connection, "type", s.typ.typ, "errorClass", telemetryutil.ErrorClass(err))
			}
			s.reset(graphhistory.ResetOverflow)
			s.setRetrying(true)
			s.failures++
			wait = s.conn.ingest.clock.After(s.delay())
		case err != nil:
			return err
		default:
			s.baseline, s.watermark, s.attempt = next.baseline, next.watermark, next.attempt
			if next.baseline {
				s.failures = 0
				s.setRetrying(false)
				s.listingEnded()
				// What was asked for is answered.
				s.askedMeanwhile.Store(false)
			}
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.relist:
			s.conn.ingest.awaitListing(s, false)
			s.baseline = false
		case <-s.revisited:
		case <-wait:
		case <-turn:
		case _, open := <-changed:
			if !open {
				return ingestReadEnd(interest)
			}
		}
	}
}

func ingestReadEnd(interest *sourceInterest) error {
	if end := interest.readEnd(); end != nil {
		return end
	}
	return errSourceReadClosed
}

// pass reads what the session holds now into the history: the type listed whole when the source has no listing, and
// the changes since the last pass otherwise. It runs inside a view, so it keeps no lock and waits for none.
func (s *ingestSource) pass(ctx context.Context, snapshot *sourceReadSnapshot) (ingestPass, error) {
	var none ingestPass
	if err := snapshot.err(); err != nil {
		if errors.Is(err, errSourceReadTransition) || !errors.Is(err, errSourceReadResetRequired) {
			return none, err
		}
		s.reset(graphhistory.ResetContinuityLost)
		return none, nil
	}
	if snapshot.state == sourceStateOpening || snapshot.state == sourceStateSnapshotting {
		return ingestPass{watermark: s.watermark, attempt: s.attempt, baseline: s.baseline}, nil
	}
	coverage := snapshot.coverage()
	if !snapshot.freshness().synchronized {
		s.reset(graphhistory.ResetContinuityLost)
		return none, nil
	}
	if s.baseline && coverage.attempt != s.attempt {
		s.reset(graphhistory.ResetContinuityLost)
	}
	if s.baseline && coverage.state != readCoverageComplete && s.listedWhole() {
		// The session now says that it lists only part of the type, as a plugin reports a credential that lost access. What the
		// connection reads of the type rested on a listing that was whole and is not any more: the source observes none of it, and
		// goes on recording what it sees. Coverage that returns to complete is believed again with the next listing. The index goes
		// first, so that whoever finds the type incomplete finds no selector answered from it.
		s.uncover()
		for unit := range s.units {
			s.conn.ingest.dropCoverage(s.population(unit), s)
		}
		s.listingTaken(s.requested(), nil, false)
	}
	if s.baseline {
		exhaustive := coverage.state == readCoverageComplete
		// The session said something else of how much of the type it lists. One that lists everything as before says nothing new by it.
		moved := snapshot.coverageRef != s.keysSaid && (!exhaustive || !s.keysExhaustive)
		var err error
		if moved {
			if !exhaustive {
				s.suspendKeys()
			}
			err = s.vouch(ctx, snapshot, exhaustive)
		}
		if err == nil {
			err = s.changes(ctx, snapshot)
		}
		if err == nil && moved {
			// The changes are told: the feed of keys is given what the session vouches for now, and the history nothing.
			err = s.listKeys(ctx, snapshot, exhaustive)
		}
		switch {
		case err == nil:
			return ingestPass{watermark: snapshot.revision(), attempt: s.attempt, baseline: true}, nil
		case errors.Is(err, errSourceReadTransition):
			return none, err
		case errors.Is(err, errSourceReadResetRequired):
			s.reset(graphhistory.ResetOverflow)
		case errors.Is(err, errIngestNewUnit):
			// A scope the listing did not have: list the type again, with no break in what the history knows.
		default:
			return none, err
		}
	}
	if err := s.list(ctx, snapshot, coverage.state == readCoverageComplete); err != nil {
		return none, err
	}
	return ingestPass{watermark: snapshot.revision(), attempt: coverage.attempt, baseline: true}, nil
}

// ingestListing writes the listing of a type to the history, when the type is recorded, and to the feed of keys, when the type declares keys and something takes them: a unit at a time, in parts of a
// bounded size, the same frames to both.
type ingestListing struct {
	source  *ingestSource
	begun   map[string]bool
	pending map[string][]graphhistory.Upsert
	// feed is the feed of keys, and none when nothing takes them. keyed holds the keys of the members of the parts that are not written yet: the history owns what it is given and may repair it in place,
	// so the feed is given copies made before.
	feed  graphextract.KeyFeed
	keyed map[string][]graphextract.KeyMember
}

// begin starts the listing of a unit.
func (l *ingestListing) begin(unit string) error {
	if l.begun[unit] {
		return nil
	}
	s := l.source
	// Before the history is given the scope, so that what it asks of it is asked of this source.
	s.watching.Lock()
	s.observed.writing = append(s.observed.writing, unit)
	s.watching.Unlock()
	if s.typ.recorded() {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if err := s.sinkError(s.conn.ingest.sink.BeginSnapshot(s.population(unit))); err != nil {
			return err
		}
	}
	if l.feed != nil {
		l.feed.Begin(s.keySource(), unit)
	}
	l.begun[unit] = true
	s.units[unit] = true
	return nil
}

func (l *ingestListing) add(unit string, upsert graphhistory.Upsert) error {
	if err := l.begin(unit); err != nil {
		return err
	}
	if l.feed != nil && l.source.vouches(upsert.Scope) {
		l.keyed[unit] = append(l.keyed[unit], keyMemberOf(&upsert))
	}
	l.pending[unit] = append(l.pending[unit], upsert)
	if len(l.pending[unit]) < graphIngestBatch {
		return nil
	}
	return l.flush(unit)
}

func (l *ingestListing) flush(unit string) error {
	s := l.source
	part, keyed := l.pending[unit], l.keyed[unit]
	if len(part) == 0 {
		return nil
	}
	l.pending[unit], l.keyed[unit] = nil, nil
	if s.typ.recorded() {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if err := s.sinkError(s.conn.ingest.writePart(s, s.population(unit), part)); err != nil {
			return err
		}
	}
	if l.feed != nil {
		l.feed.Part(s.keySource(), unit, keyed)
	}
	return nil
}

// end writes what is left to the history, and closes every unit: one is complete only when the listing was whole and the units of the type are all the listing names.
func (l *ingestListing) end(whole bool) error {
	s := l.source
	complete := whole && s.typ.scopes.mode != ingestScopeMember
	// What was created since the list began is not in it, and its end would close it.
	for _, upsert := range s.conn.ingest.unlisted(s) {
		if unit, listed := s.unitOf(upsert.Scope); listed && l.begun[unit] {
			l.pending[unit] = append(l.pending[unit], upsert)
		}
	}
	for _, unit := range slices.Sorted(maps.Keys(l.begun)) {
		if err := l.flush(unit); err != nil {
			return err
		}
		if s.typ.recorded() {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			// Before the history is given the end, so that no other source resets the population in between and takes the coverage it opens.
			if complete {
				s.conn.ingest.holdCoverage(s.population(unit), s)
			} else {
				s.conn.ingest.dropCoverage(s.population(unit), s)
			}
			if err := s.sinkError(s.conn.ingest.sink.EndSnapshot(s.population(unit), complete)); err != nil {
				return err
			}
		}
		delete(l.begun, unit)
	}
	return nil
}

// abandon ends what end did not of the units that another source observes, as a listing that is not whole, which closes nothing: no reset follows for those, which would end it.
// The others are reset by the source that failed (see [ingestSource.resetUnits]).
func (l *ingestListing) abandon() {
	s := l.source
	if !s.typ.recorded() {
		return
	}
	for _, unit := range slices.Sorted(maps.Keys(l.begun)) {
		if !s.conn.ingest.observedBesides(s.population(unit), s) {
			continue
		}
		if err := s.conn.ingest.sink.EndSnapshot(s.population(unit), false); err != nil && !errors.Is(err, graphhistory.ErrRelist) {
			s.conn.ingest.log.Warnw(s.ctx, "graph history could not end a listing", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// endKeys ends a listing in the feed of keys, at the time it was made by the clock of the host. One that was not whole leaves what it did not name as the last that was seen, and the connection
// sees that it does not stay so (see [ingestConnection.keysUnsure]).
func (s *ingestSource) endKeys(snapshot *sourceReadSnapshot, exhaustive, whole bool) {
	feed := s.keyFeed()
	if feed == nil {
		return
	}
	feed.End(s.keySource(), whole, s.conn.ingest.clock.Now())
	s.keysExhaustive, s.keysSaid = exhaustive, snapshot.coverageRef
	if whole {
		s.conn.keysSure(s.typ.typ)
	} else {
		s.conn.keysUnsure(s.typ.typ)
	}
}

// wholeListing is the one rule of when a listing speaks for all of its type, so that what it does not name is not there: the session enumerated everything that it was asked to, none of its rows
// was one that it kept and does not vouch for, and nothing ended the listing before its last member was taken. ended is what the session or the source says of that: it failed, the plugin refused
// it, another took its place, or the listing was cancelled.
func wholeListing(exhaustive, uncertain bool, ended error) bool {
	return exhaustive && !uncertain && ended == nil
}

// listKeys gives the feed of keys what the session holds of the type now, and the history nothing.
func (s *ingestSource) listKeys(ctx context.Context, snapshot *sourceReadSnapshot, exhaustive bool) error {
	feed := s.keyFeed()
	if feed == nil {
		s.keysExhaustive, s.keysSaid = exhaustive, snapshot.coverageRef
		return nil
	}
	s.keyMu.Lock()
	s.keyMarks = nil
	s.keyMu.Unlock()
	s.passMarks = nil
	members := make(map[string][]graphextract.KeyMember)
	for _, unit := range s.listedUnits() {
		feed.Begin(s.keySource(), unit)
		members[unit] = nil
	}
	uncertain := false
	err := snapshot.rangeMembers(ctx, func(row sourceReadMember) error {
		if row.stale {
			uncertain = true
			return nil
		}
		member, err := s.keyMember(row.member)
		if err != nil || member.Name == "" {
			return err
		}
		unit, listed := s.unitOf(member.Scope)
		if !listed {
			return nil
		}
		if _, begun := members[unit]; !begun {
			feed.Begin(s.keySource(), unit)
		}
		members[unit] = append(members[unit], member)
		if len(members[unit]) == graphIngestBatch {
			feed.Part(s.keySource(), unit, members[unit])
			members[unit] = nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	for unit, rest := range members {
		feed.Part(s.keySource(), unit, rest)
	}
	s.endKeys(snapshot, exhaustive, wholeListing(exhaustive, uncertain, snapshot.err()))
	return nil
}

// saidNow says that the session named the member since it last said how much of the type it lists.
func (x *sourceReadSnapshot) saidNow(row sourceReadMember) bool {
	return !row.stale && row.member.ref != nil && row.member.ref.provenance == x.coverageRef
}

// vouch finds the scopes that the session vouches for: every one while it lists everything, and else those that it named a member of since it said how much it lists.
func (s *ingestSource) vouch(ctx context.Context, snapshot *sourceReadSnapshot, exhaustive bool) error {
	s.vouched = nil
	if exhaustive || s.keyFeed() == nil {
		return nil
	}
	s.vouched = make(map[string]bool)
	return snapshot.rangeMembers(ctx, func(row sourceReadMember) error {
		if snapshot.saidNow(row) {
			if upsert, _, _, ok := s.typ.upsertOf(row.member); ok {
				s.vouched[upsert.Scope] = true
			}
		}
		return nil
	})
}

func (s *ingestSource) vouches(scope string) bool { return s.vouched == nil || s.vouched[scope] }

// vouchAgain gives the feed of keys all that the session holds of a scope that it did not vouch for and has named a member of now.
func (s *ingestSource) vouchAgain(snapshot *sourceReadSnapshot, scope string) error {
	s.vouched[scope] = true
	unit, listed := s.unitOf(scope)
	if !listed {
		return nil
	}
	var members []graphextract.KeyMember
	for key, held := range s.members {
		if held.scope != scope {
			continue
		}
		row, err := snapshot.getMember(key)
		if err != nil {
			return err
		}
		if row.member.header != nil && !row.stale {
			var member graphextract.KeyMember
			if member, err = s.keyMember(row.member); err == nil && member.Name != "" {
				members = append(members, member)
			}
		}
		row.member.release()
		if err != nil {
			return err
		}
	}
	for part := range slices.Chunk(members, graphIngestBatch) {
		s.keyFeed().Update(s.keySource(), unit, part, nil)
	}
	return nil
}

// keyMember is a member of the session as the feed of keys is told of it, and one of no name when the history could not name it or the session does not vouch for its scope.
func (s *ingestSource) keyMember(member sourceMember) (graphextract.KeyMember, error) {
	var none graphextract.KeyMember
	upsert, _, _, ok := s.typ.upsertOf(member)
	if !ok || !s.vouches(upsert.Scope) {
		return none, nil
	}
	var body ingestBodyOnce
	defer s.doc.Clear()
	if err := s.withKeys(&upsert, member, &body); err != nil {
		return none, err
	}
	return keyMemberOf(&upsert), nil
}

// keyMemberOf is a member as the feed of keys is told of it, with a copy of the keys it carries.
func keyMemberOf(upsert *graphhistory.Upsert) graphextract.KeyMember {
	return graphextract.KeyMember{Scope: upsert.Scope, Name: upsert.Name, Incarnation: upsert.Incarnation, Keys: slices.Clone(upsert.Keys)}
}

// list writes the whole type to the history as a snapshot. The listing is complete only when the session says its
// enumeration was exhaustive, the type is not written scope by scope as its members name them, and no member was
// uncertain: a row the session kept as stale is not part of what it listed.
func (s *ingestSource) list(ctx context.Context, snapshot *sourceReadSnapshot, exhaustive bool) error {
	if s.typ.recorded() {
		done, busy := s.conn.ingest.takeListingTurn(s.env, s.typ.typ)
		if done == nil {
			s.turn = busy
			return errIngestAwaitsTurn
		}
		defer done()
	}
	asked := s.requested()
	if err := s.vouch(ctx, snapshot, exhaustive); err != nil {
		return err
	}
	s.watching.Lock()
	s.observed.writing = nil
	s.watching.Unlock()
	// A listing reads every member, so the members that were to be recorded again are recorded by it.
	s.takeRevisits()
	if s.typ.indexed() {
		s.conn.index.Begin(s.typ.typ)
	}
	s.keyMu.Lock()
	s.keyMarks = nil
	s.keyMu.Unlock()
	s.passMarks = nil
	listing := &ingestListing{source: s, begun: make(map[string]bool), pending: make(map[string][]graphhistory.Upsert), feed: s.keyFeed(), keyed: make(map[string][]graphextract.KeyMember)}
	// Before the turn is given up.
	defer listing.abandon()
	next := make(map[string]ingestMember, len(s.members))
	uncertain := false
	// A type listed by every scope, or by a list of them, has its units whether or not a member names them: a unit with
	// no member is a complete listing of nothing.
	for _, unit := range s.listedUnits() {
		if err := listing.begin(unit); err != nil {
			return err
		}
	}
	err := snapshot.rangeMembers(ctx, func(row sourceReadMember) error {
		if row.stale {
			uncertain = true
			return nil
		}
		projected, ok, err := s.project(row.member)
		if err != nil || !ok {
			return err
		}
		unit, listed := s.unitOf(projected.member.scope)
		if !listed {
			return nil
		}
		next[row.member.header.key] = projected.member
		return listing.add(unit, projected.upsert)
	})
	if err != nil {
		// What was sent before the listing failed is what the history may hold, so it is what the source remembers.
		maps.Copy(s.members, next)
		return err
	}
	s.members = next
	whole := wholeListing(exhaustive, uncertain, nil)
	// A scope of a listing is observed when the session enumerated everything it was asked to and no row was uncertain. The
	// scopes a type is written by member are the ones its members name: such a listing is never complete for the history, and
	// a scope that no member names is one the source did not list.
	var units []string
	if whole {
		units = slices.Sorted(maps.Keys(listing.begun))
	}
	if err = listing.end(whole); err != nil {
		return err
	}
	// The history closes by what the session held when it was read. What is current is told as such only while the session still stands.
	s.endKeys(snapshot, exhaustive, wholeListing(exhaustive, uncertain, snapshot.err()))
	if s.typ.indexed() {
		s.conn.index.End(s.typ.typ)
		s.conn.index.Cover(s.typ.typ, s.coverage(units))
	}
	// One that was asked to list again while it wrote has another list to write, which is taken after what it has heard.
	if s.requested() == asked {
		s.conn.ingest.stopAwaiting(s)
	} else {
		s.conn.ingest.awaitListing(s, true)
	}
	s.listingTaken(asked, units, whole)
	return nil
}

// coverage says in which scopes of its type the source holds every member now, which is what selectors of other types are
// answered by: the whole type when it was listed whole and written whole, the scopes of the listing when the type is written by
// scope, and none when the listing was partial.
func (s *ingestSource) coverage(units []string) graphextract.Coverage {
	switch {
	case units == nil:
		return graphextract.Coverage{All: false, Scopes: nil}
	case s.typ.scopes.mode == ingestScopeWhole:
		return graphextract.Coverage{All: true, Scopes: nil}
	}
	return graphextract.Coverage{All: false, Scopes: units}
}

// ingestProjected is what the source makes of a member to send it.
type ingestProjected struct {
	upsert graphhistory.Upsert
	member ingestMember
	// repeat says that nothing a version is made of differs from what the source last sent for the member: the history
	// already holds this state, and a change of facts kept as last known is not a change.
	repeat bool
}

// project reads one member into the upsert the history takes, with the edges of the declarations of its type. It reports
// false for a member the history cannot name, and counts it. The history refuses a frame that breaks a bound whole, and
// the type would be listed again for ever, so the projection keeps within the bounds by construction; a member whose
// name or scope is past them is left out.
//
// A member that is a repeat of what the source last sent for it carries the facts kept as last known that were sent then,
// so that a listing that names it again says what the history holds and opens no version for facts that moved since.
func (s *ingestSource) project(member sourceMember) (ingestProjected, bool, error) {
	var none ingestProjected
	upsert, held, changing, ok := s.typ.upsertOf(member)
	if !ok {
		s.leftOut++
		return none, false, nil
	}
	if s.typ.candidate {
		s.conn.index.Put(graphextract.Candidate{Type: s.typ.typ, Scope: upsert.Scope, Name: upsert.Name, Labels: member.labels()})
	}
	if err := s.withBody(&upsert, member); err != nil {
		return none, false, err
	}
	held.digest = digestOf(&upsert, changing)
	projected := ingestProjected{upsert: upsert, member: held, repeat: false}
	if earlier, known := s.members[member.header.key]; known && earlier.digest == held.digest {
		projected.member.latest = earlier.latest
		projected.upsert.Attributes = joinAttributes(changing, earlier.latest)
		projected.repeat = true
	}
	return projected, true, nil
}

// ingestBodyOnce decodes a member only when needed. Both readers use the
// source's document, filled by one scan of the decoded JSON. That JSON is what
// the host encoded itself from the checked value of the member ([controller.ingestBody]),
// and never the bytes of a plugin, so the scan does not validate it again.
type ingestBodyOnce struct {
	err  error
	read bool
}

func (b *ingestBodyOnce) get(s *ingestSource, member sourceMember) ([]byte, error) {
	if !b.read {
		raw, err := s.conn.ingest.ctrl.ingestBody(member)
		b.read, b.err = true, err
		if err == nil {
			s.typ.reader.ScanValid(&s.doc, raw)
		}
	}
	return s.doc.Body(), b.err
}

// withBody completes the upsert of a member with what its body says: the edges of the declarations of its type and the keys it declares.
func (s *ingestSource) withBody(upsert *graphhistory.Upsert, member sourceMember) error {
	var body ingestBodyOnce
	defer s.doc.Clear()
	if err := s.withEdges(upsert, member, &body); err != nil {
		return err
	}
	return s.withKeys(upsert, member, &body)
}

// withKeys completes the upsert of a member with the keys its type declares, read from its body: the complete set, as the history takes it, so that a member that holds none ends the keys it had. A member
// whose body the session does not hold whole has none read, and the pass counts it: its keys end until the member is read whole again. A value that is no key is left out and counted, by kind and reason, and
// no value is in the count.
func (s *ingestSource) withKeys(upsert *graphhistory.Upsert, member sourceMember, body *ingestBodyOnce) error {
	if s.keys == nil {
		return nil
	}
	if member.header.coverage.Kind != readCoverageComplete {
		s.passMarks.Add("", graphextract.KeyUnread)
		return nil
	}
	_, err := body.get(s, member)
	if errors.Is(err, errSourceReadLimit) {
		return err
	}
	if err == nil {
		upsert.Keys = s.keys.ReadDoc(&s.doc, nil, &s.passMarks)
		return nil
	}
	s.passMarks.Add("", graphextract.KeyUnread)
	return nil
}

// withEdges completes the upsert of a member with the edges of the declarations of its type, read from its body, and
// with the origins the source claims. A member whose body the session does not hold whole claims none, and says nothing of
// its edges.
func (s *ingestSource) withEdges(upsert *graphhistory.Upsert, member sourceMember, body *ingestBodyOnce) error {
	if len(s.claimed) == 0 {
		return nil
	}
	if !s.typ.reads() {
		upsert.EdgeOrigins = slices.Clone(s.claimed)
		return nil
	}
	if member.header.coverage.Kind != readCoverageComplete {
		return nil
	}
	read := graphextract.Member{Holder: graphextract.Holder{Type: s.typ.typ, Key: member.header.key}, Provider: member.header.reference.Address.Provider, Body: nil, Links: nil, Keep: nil, Admit: nil}
	if member.facts != nil {
		read.Links = member.facts.Links()
	}
	if len(s.typ.reader.Rules) == 0 {
		s.cut.add(s.typ.attach(upsert, s.env, read, s.conn.index, s.claimed))
		return nil
	}
	raw, err := body.get(s, member)
	if errors.Is(err, errSourceReadLimit) {
		return err
	}
	if err == nil {
		read.Body = raw
		s.cut.add(s.typ.attachDoc(upsert, s.env, read, &s.doc, s.conn.index, s.claimed))
	}
	return nil
}

// reportLeftOut says, once for a pass, how many members it could not name to the history, and how many edges it left out.
func (s *ingestSource) reportLeftOut() {
	if len(s.passMarks) > 0 {
		for _, count := range s.passMarks.Counts() {
			s.conn.ingest.log.Warnw(s.ctx, "graph history left out values that a plugin declares as keys", "pluginID", s.conn.key.pluginID, "connection_id", s.conn.key.connection,
				"type", s.typ.typ, "kind", count.Kind, "reason", string(count.Reason), "count", count.Count)
		}
		s.keyMu.Lock()
		s.keyMarks.Merge(s.passMarks)
		s.keyMu.Unlock()
		s.passMarks = nil
	}
	if s.cut.edges > 0 {
		s.conn.ingest.log.Warnw(s.ctx, "graph history cut the edges of resources that hold more than it records", "pluginID", s.conn.key.pluginID,
			"connection_id", s.conn.key.connection, "type", s.typ.typ, "count", s.cut.edges, "limit", maxGraphIngestEdges)
		s.cut.edges = 0
	}
	if s.cut.facts > 0 {
		s.conn.ingest.log.Warnw(s.ctx, "graph history left out edge facts outside the recording policy", "pluginID", s.conn.key.pluginID,
			"connection_id", s.conn.key.connection, "type", s.typ.typ, "count", s.cut.facts, "limit", graphhistory.MaxEdgeAttributeFacts, "bytes", graphhistory.MaxEdgeAttributesBytes)
		s.cut.facts = 0
	}
	if s.leftOut == 0 {
		return
	}
	s.conn.ingest.log.Warnw(s.ctx, "graph history left out resources it cannot hold", "pluginID", s.conn.key.pluginID,
		"connection_id", s.conn.key.connection, "type", s.typ.typ, "count", s.leftOut)
	s.leftOut = 0
}

// ingestUpdate is the changes of one unit that one pass sends.
type ingestUpdate struct {
	upserts []graphhistory.Upsert
	removes []graphhistory.Remove
}

// changes sends what the session reports changed since the last pass.
func (s *ingestSource) changes(ctx context.Context, snapshot *sourceReadSnapshot) error {
	var upserted, removed []string
	err := snapshot.changed(s.watermark, func(change sourceReadChange) error {
		switch change.cause {
		case sourceReadUpsert:
			upserted = append(upserted, change.addressKey)
		case sourceReadRemoved, sourceReadRetired:
			removed = append(removed, change.addressKey)
		case sourceReadStaled:
			// The session kept the row as the last it knew and cannot vouch for it: the history keeps what it has.
		}
		return nil
	})
	if err != nil {
		return err
	}
	updates := make(map[string]*ingestUpdate)
	// The changes of a pass are told before the type is listed again: a listing need not be whole, and what went would then stay.
	s.collectRemoves(removed, updates)
	unlisted := s.collectUpserts(ctx, snapshot, s.withRevisits(upserted), updates)
	if unlisted != nil && !errors.Is(unlisted, errIngestNewUnit) {
		return unlisted
	}
	feed := s.keyFeed()
	for _, unit := range slices.Sorted(maps.Keys(updates)) {
		update := updates[unit]
		var upserted []graphextract.KeyMember
		var gone []graphextract.KeyGone
		if feed != nil {
			// The history owns what it is given and may repair it in place, so the feed is given copies made before.
			upserted, gone = s.keyMembersOf(update.upserts), keyGoneOf(update.removes)
		}
		if len(update.upserts) > 0 {
			s.observeAgain(unit)
		}
		if s.typ.recorded() {
			if err = s.ctx.Err(); err != nil {
				return err
			}
			if err = s.sinkError(s.conn.ingest.writeUpdate(s, s.population(unit), update.upserts, update.removes)); err != nil {
				return err
			}
		}
		if feed != nil {
			feed.Update(s.keySource(), unit, upserted, gone)
		}
	}
	return unlisted
}

// keyMembersOf lists the members of a frame as the feed of keys is told of them: those of the scopes that the session vouches for, since a member may be in the frame only to be recorded again.
func (s *ingestSource) keyMembersOf(upserts []graphhistory.Upsert) []graphextract.KeyMember {
	members := make([]graphextract.KeyMember, 0, len(upserts))
	for i := range upserts {
		if s.vouches(upserts[i].Scope) {
			members = append(members, keyMemberOf(&upserts[i]))
		}
	}
	return members
}

// keyGoneOf lists the removals of a frame as the feed of keys is told of them.
func keyGoneOf(removes []graphhistory.Remove) []graphextract.KeyGone {
	gone := make([]graphextract.KeyGone, 0, len(removes))
	for _, remove := range removes {
		gone = append(gone, graphextract.KeyGone{Scope: remove.Scope, Name: remove.Name})
	}
	return gone
}

func updateOf(updates map[string]*ingestUpdate, unit string) *ingestUpdate {
	update := updates[unit]
	if update == nil {
		update = &ingestUpdate{upserts: nil, removes: nil}
		updates[unit] = update
	}
	return update
}

// listedUnits returns the units a listing of the type begins before it reads a member: all of them when they are
// known, and none when only the members name them.
func (s *ingestSource) listedUnits() []string {
	switch s.typ.scopes.mode {
	case ingestScopeWhole:
		return []string{""}
	case ingestScopeFinite:
		return s.typ.scopes.keys
	case ingestScopeMember:
		return nil
	}
	return nil
}

// collectUpserts reads the members the session reported as changed. A member that is gone by the time it is read is a
// removal, one that names a scope the source never listed makes the type be listed again, and one that differs from what
// was last sent in nothing a version is made of is not sent: a change of the facts kept as last known is that.
func (s *ingestSource) collectUpserts(ctx context.Context, snapshot *sourceReadSnapshot, keys []string, updates map[string]*ingestUpdate) error {
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := snapshot.getMember(key)
		if err != nil {
			return err
		}
		projected, ok, projectErr := s.projectRow(row)
		saidNow := snapshot.saidNow(row)
		row.member.release()
		switch {
		case projectErr != nil:
			return projectErr
		case row.member.header == nil:
			s.collectRemoves([]string{key}, updates)
		case !ok || row.stale:
			continue
		default:
			unit, listed := s.unitOf(projected.member.scope)
			if !listed {
				continue
			}
			if !s.units[unit] {
				return errIngestNewUnit
			}
			s.members[key] = projected.member
			if saidNow && !s.vouches(projected.member.scope) {
				if err = s.vouchAgain(snapshot, projected.member.scope); err != nil {
					return err
				}
			}
			if projected.repeat {
				continue
			}
			update := updateOf(updates, unit)
			update.upserts = append(update.upserts, projected.upsert)
		}
	}
	return nil
}

func (s *ingestSource) projectRow(row sourceReadMember) (ingestProjected, bool, error) {
	if row.member.header == nil || row.stale {
		var none ingestProjected
		return none, false, nil
	}
	return s.project(row.member)
}

// collectRemoves names the removals of the members that went, from what the source recorded of them: a source reports
// the address key and nothing else, and a member it never recorded is nothing to remove.
func (s *ingestSource) collectRemoves(keys []string, updates map[string]*ingestUpdate) {
	for _, key := range keys {
		held, recorded := s.members[key]
		if !recorded {
			continue
		}
		delete(s.members, key)
		if s.typ.candidate {
			s.conn.index.Remove(s.typ.typ, held.scope, held.name)
		}
		if s.typ.selector {
			s.conn.index.Release(graphextract.Holder{Type: s.typ.typ, Key: key})
		}
		unit, listed := s.unitOf(held.scope)
		if !listed || !s.units[unit] {
			continue
		}
		update := updateOf(updates, unit)
		update.removes = append(update.removes, graphhistory.Remove{Scope: held.scope, Name: held.name, Incarnation: held.incarnation, EventTime: ""})
	}
}

// sinkError turns what the history answered into what the source does about it. A history that asks for a listing
// again, is stopped for want of room, or refuses what was sent, is listed again after a wait. One that is gone ends the
// source.
func (s *ingestSource) sinkError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, graphhistory.ErrRelist), errors.Is(err, graphhistory.ErrStopped), errors.Is(err, graphhistory.ErrInvalid):
		return fmt.Errorf("%w: %w", errIngestRelist, err)
	}
	return err
}

// resetUnits tells the history, when the type is recorded, that the source stopped observing every unit it wrote, and why.
// A reset ends coverage and no fact: the resources are still the last state that was seen. A unit that another source
// observes is not reset (see [GraphIngest.leaveCoverage]).
func (s *ingestSource) resetUnits(reason graphhistory.ResetReason) {
	if s.typ.recorded() {
		for _, unit := range slices.Sorted(maps.Keys(s.units)) {
			s.conn.ingest.leaveCoverage(s.population(unit), s, reason)
		}
	}
	clear(s.units)
}

// reset tells the history that the source stopped observing every unit it wrote. What it remembers of the members stays: a
// reset ends coverage and no fact, and the resources are still the last state that was seen. The index of the connection no longer
// answers from them (see [ingestSource.uncover]), before the history is told, so that no selector claims what it selects from
// members that may be gone.
func (s *ingestSource) reset(reason graphhistory.ResetReason) {
	// What is reset is listed again.
	s.conn.ingest.awaitListing(s, false)
	s.uncover()
	s.suspendKeys()
	s.resetUnits(reason)
	s.baseline, s.attempt, s.watermark = false, "", sourceReadWatermark{epoch: "", revision: 0}
	// A plugin that replaces its native client ends the sessions that followed the old one: the next read of the history takes the
	// binding of the route from the plugin again, which is when the host sees the new client. The binding goes before the source says
	// it observes nothing, so that whoever finds the source not observing finds the binding gone.
	if ctrl := s.conn.ingest.ctrl; ctrl != nil {
		ctrl.dropRouteBinding(s.conn.key.pluginID, s.conn.key.connection)
	}
	s.unobserved()
}

// finish resets what the source wrote, for the reason it ended, and says what to do next.
func (s *ingestSource) finish(err error) ingestAction {
	reason, action := s.classify(err)
	s.ended = reason
	s.refused.Store(reason == graphhistory.ResetAccessLost)
	// Before the source says anything of its end: whoever asks from now on finds it refused.
	s.parked.Store(reason == graphhistory.ResetAccessLost)
	if s.parked.Load() && s.askedMeanwhile.Load() {
		s.askedAgain.Store(true)
		defer s.conn.wake()
	}
	s.reset(reason)
	switch {
	case s.ctx.Err() != nil:
	case action == ingestStop:
		s.conn.ingest.fail(err)
	default:
		// A person who is removing the connection is why the plugin refuses what the source reads of it: that is the end of the removal, and no warning.
		if !s.conn.removing.Load() {
			s.conn.ingest.log.Warnw(s.ctx, "graph history stopped following a type", "pluginID", s.conn.key.pluginID, "connection_id", s.conn.key.connection,
				"type", s.typ.typ, "errorClass", telemetryutil.ErrorClass(err))
		}
		if errors.Is(err, errIngestCatalogChanged) {
			s.conn.wake()
		}
	}
	return action
}

// classify maps what ended a source to the reason its units are reset for. An end the source asked for is a stop; the
// others are what the session said, and each says whether the same interest can be opened again.
func (s *ingestSource) classify(err error) (graphhistory.ResetReason, ingestAction) {
	switch {
	case s.ctx.Err() != nil:
		return s.reasonOfStop(), ingestStop
	case errors.Is(err, graphhistory.ErrClosed), errors.Is(err, graphhistory.ErrUnavailable):
		return graphhistory.ResetStopped, ingestStop
	case errors.Is(err, errIngestCatalogChanged):
		return graphhistory.ResetBindingChanged, ingestPark
	case errors.Is(err, errSourceReadTransition):
		return graphhistory.ResetBindingChanged, ingestRetry
	case errors.Is(err, errSourceReadDenied), sourceReadFailureCode(err) == errorCodeForbidden:
		return graphhistory.ResetAccessLost, ingestPark
	case errors.Is(err, errSourceReadClosed):
		return graphhistory.ResetInvalidated, ingestRetry
	}
	return graphhistory.ResetContinuityLost, ingestRetry
}

// status says what the source is doing with its type. A type is incomplete while the source follows it from a listing that was
// partial: the host records what it sees and the connection reads none of it.
func (s *ingestSource) status() GraphHistoryTypeState {
	switch {
	case !s.alive():
		return GraphHistoryTypeStopped
	case s.following():
		if !s.listedWhole() {
			return GraphHistoryTypeIncomplete
		}

		return GraphHistoryTypeRecording
	case s.refused.Load():
		// Also while it is asked again (askRefused): it is stopped until it is followed.
		return GraphHistoryTypeStopped
	case s.retrying.Load():
		return GraphHistoryTypeInterrupted
	}
	return GraphHistoryTypeStarting
}
