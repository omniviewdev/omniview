package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	refused  atomic.Bool
	watching sync.Mutex
	observed ingestObserved

	// What follows belongs to the goroutine of the source.
	baseline  bool
	watermark sourceReadWatermark
	attempt   string
	// members is what the source last sent for each member it recorded, by address key: enough to name a removal and to tell
	// a change that makes a version from one that does not. A reset ends coverage and no fact, so it leaves members as they
	// are: the history still holds those resources, and the listing after it sends them as they were unless something a
	// version is made of differs. A listing replaces it, and it goes with the source: a source that starts afresh knows
	// nothing of what the history holds, and its first listing sends the facts kept as last known as they are then.
	members  map[string]ingestMember
	units    map[string]bool
	failures int
	// leftOut counts the members that a pass could not name to the history, and left out.
	leftOut int
	// cut counts the edges that a pass left out because a member holds no more than maxGraphIngestEdges.
	cut int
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
	return &ingestSource{
		conn: conn, typ: t, env: environment, revision: revision, origins: origins, claimed: claimed, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), relist: make(chan struct{}, 1), revisited: make(chan struct{}, 1), revisiting: sync.Mutex{}, revisits: nil, mu: sync.Mutex{}, stopReason: "",
		baseline: false, watermark: sourceReadWatermark{epoch: "", revision: 0}, attempt: "", members: make(map[string]ingestMember), units: make(map[string]bool), failures: 0,
		retrying: atomic.Bool{}, watching: sync.Mutex{}, observed: ingestObserved{asked: 0, following: false, units: nil, whole: false}, leftOut: 0,
		refused: atomic.Bool{}, cut: 0,
	}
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

// stop ends the source, with the reason its units are reset for, and waits until it has reset them.
func (s *ingestSource) stop(reason graphhistory.ResetReason) {
	s.mu.Lock()
	if s.stopReason == "" {
		s.stopReason = reason
	}
	s.mu.Unlock()
	s.cancel()
	s.changed()
	<-s.done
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
	if population.Environment != s.env || population.Type != s.typ.typ {
		return false
	}
	if s.typ.scopes.mode == ingestScopeWhole {
		return population.Scope == ""
	}
	s.watching.Lock()
	defer s.watching.Unlock()
	return len(s.observed.units) == 0 || slices.Contains(s.observed.units, population.Scope)
}

// relistSoon asks the source to list the type again as soon as it can, because the history asked. It never waits. What the
// source observed ends at once, and not when it next looks: the history no longer holds the baseline that a read of the
// connection rests on, and a listing that is being written now is outdated too (see [ingestSource.listingTaken]).
func (s *ingestSource) relistSoon() {
	s.watching.Lock()
	s.observed.asked++
	s.observed.following, s.observed.units = false, nil
	s.watching.Unlock()
	s.changed()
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
	if !s.alive() || s.ctx.Err() != nil {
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
	for {
		interest, err := s.acquire()
		if err == nil {
			err = s.follow(interest)
			s.unbindActionSource()
			g.ctrl.sources.releaseInterest(interest)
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

// acquire opens the interest in the session of the type, as the host opens the interests of a connection's own policy.
func (s *ingestSource) acquire() (*sourceInterest, error) {
	c := s.conn.ingest.ctrl
	pluginID := s.conn.key.pluginID
	route := resourcev2.AccessRoute{Connection: s.conn.key.connection}
	_, _, work, cleanup, err := c.operationGeneration(invocation.HostContext(s.ctx), pluginID, route)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	admission, catalog, err := c.routeCatalog(work, pluginID, route)
	if err != nil {
		return nil, err
	}
	if catalog.Revision != s.revision {
		return nil, errIngestCatalogChanged
	}
	authority, err := c.resolveAuthority(work, pluginID, route, catalog, admission, s.typ.typ)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return nil, err
	}
	target := s.typ.target
	target.Route, target.Provider, target.Authority = route, catalog.Provider, authority.Authority
	observed := WithObservation(work, Observation{admission: admission, plugin: pluginID, route: route, digest: sha256.Sum256(encoded), discovery: nil})
	admitted, err := c.admit(observed, "resource.OpenSourceView", readTarget(pluginID, target))
	if err != nil {
		return nil, err
	}
	interest, err := c.sources.acquire(admitted, pluginID, target, "required")
	if err != nil {
		return nil, err
	}
	if err = c.sources.attachReadInterest(interest); err != nil {
		c.sources.releaseInterest(interest)
		return nil, err
	}
	s.bindActionSource(catalog, interest)
	return interest, nil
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
		var next ingestPass
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			next, passErr = s.pass(ctx, snapshot)
			return passErr
		})
		s.reportLeftOut()
		s.conn.dispatch()
		var wait <-chan time.Time
		switch {
		case errors.Is(err, errIngestRelist):
			if errors.Is(err, graphhistory.ErrInvalid) {
				// The host holds its frames to the bounds of the history before it sends them, so a refusal for a bound breaks
				// that, and the same frame would be refused again: the class says so and the wait paces the next try.
				s.conn.ingest.log.Errorw(s.ctx, "graph history refused a frame the host holds to its bounds", "pluginID", s.conn.key.pluginID,
					"connectionID", s.conn.key.connection, "type", s.typ.typ, "errorClass", telemetryutil.ErrorClass(err))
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
			}
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.relist:
			s.baseline = false
		case <-s.revisited:
		case <-wait:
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
		s.listingTaken(s.requested(), nil, false)
	}
	if s.baseline {
		err := s.changes(ctx, snapshot)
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

// ingestListing writes the listing of a type to the history, a unit at a time, in parts of a bounded size.
type ingestListing struct {
	source  *ingestSource
	begun   map[string]bool
	pending map[string][]graphhistory.Upsert
}

// begin starts the listing of a unit.
func (l *ingestListing) begin(unit string) error {
	if l.begun[unit] {
		return nil
	}
	s := l.source
	if err := s.sinkError(s.conn.ingest.sink.BeginSnapshot(s.population(unit))); err != nil {
		return err
	}
	l.begun[unit] = true
	s.units[unit] = true
	return nil
}

func (l *ingestListing) add(unit string, upsert graphhistory.Upsert) error {
	if err := l.begin(unit); err != nil {
		return err
	}
	l.pending[unit] = append(l.pending[unit], upsert)
	if len(l.pending[unit]) < graphIngestBatch {
		return nil
	}
	return l.flush(unit)
}

func (l *ingestListing) flush(unit string) error {
	s := l.source
	part := l.pending[unit]
	if len(part) == 0 {
		return nil
	}
	l.pending[unit] = nil
	return s.sinkError(s.conn.ingest.sink.SnapshotPart(s.population(unit), part))
}

// end writes what is left, and closes every listing: a listing is complete only when the session's enumeration was
// exhaustive and the units of the type are all the listing names.
func (l *ingestListing) end(complete bool) error {
	for _, unit := range slices.Sorted(maps.Keys(l.begun)) {
		if err := l.flush(unit); err != nil {
			return err
		}
		if err := l.source.sinkError(l.source.conn.ingest.sink.EndSnapshot(l.source.population(unit), complete)); err != nil {
			return err
		}
	}
	return nil
}

// list writes the whole type to the history as a snapshot. The listing is complete only when the session says its
// enumeration was exhaustive, the type is not written scope by scope as its members name them, and no member was
// uncertain: a row the session kept as stale is not part of what it listed.
func (s *ingestSource) list(ctx context.Context, snapshot *sourceReadSnapshot, exhaustive bool) error {
	asked := s.requested()
	// A listing reads every member, so the members that were to be recorded again are recorded by it.
	s.takeRevisits()
	if s.typ.indexed() {
		s.conn.index.Begin(s.typ.typ)
	}
	listing := &ingestListing{source: s, begun: make(map[string]bool), pending: make(map[string][]graphhistory.Upsert)}
	next := make(map[string]ingestMember, len(s.members))
	complete := exhaustive && s.typ.scopes.mode != ingestScopeMember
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
	if err = listing.end(complete && !uncertain); err != nil {
		return err
	}
	// A scope of a listing is observed when the session enumerated everything it was asked to and no row was uncertain. The
	// scopes a type is written by member are the ones its members name: such a listing is never complete for the history, and
	// a scope that no member names is one the source did not list.
	whole := exhaustive && !uncertain
	var units []string
	if whole {
		units = slices.Sorted(maps.Keys(listing.begun))
	}
	if s.typ.indexed() {
		s.conn.index.End(s.typ.typ)
		s.conn.index.Cover(s.typ.typ, s.coverage(units))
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
	if err := s.withEdges(&upsert, member); err != nil {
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

// withEdges completes the upsert of a member with the edges of the declarations of its type, read from its body, and
// with the origins the source claims. A member whose body the session does not hold whole claims none, and says nothing of
// its edges.
func (s *ingestSource) withEdges(upsert *graphhistory.Upsert, member sourceMember) error {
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
	read := graphextract.Member{Holder: graphextract.Holder{Type: s.typ.typ, Key: member.header.key}, Provider: member.header.reference.Address.Provider, Body: nil, Links: nil, Keep: nil}
	if member.facts != nil {
		read.Links = member.facts.Links()
	}
	if len(s.typ.reader.Rules) == 0 {
		s.cut += s.typ.attach(upsert, s.env, read, s.conn.index, s.claimed)
		return nil
	}
	raw, err := s.conn.ingest.ctrl.ingestBody(member)
	if errors.Is(err, errSourceReadLimit) {
		return err
	}
	if err == nil {
		read.Body = raw
		s.cut += s.typ.attach(upsert, s.env, read, s.conn.index, s.claimed)
	}
	return nil
}

// reportLeftOut says, once for a pass, how many members it could not name to the history, and how many edges it left out.
func (s *ingestSource) reportLeftOut() {
	if s.cut > 0 {
		s.conn.ingest.log.Warnw(s.ctx, "graph history cut the edges of resources that hold more than it records", "pluginID", s.conn.key.pluginID,
			"connectionID", s.conn.key.connection, "type", s.typ.typ, "count", s.cut, "limit", maxGraphIngestEdges)
		s.cut = 0
	}
	if s.leftOut == 0 {
		return
	}
	s.conn.ingest.log.Warnw(s.ctx, "graph history left out resources it cannot hold", "pluginID", s.conn.key.pluginID,
		"connectionID", s.conn.key.connection, "type", s.typ.typ, "count", s.leftOut)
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
	if err = s.collectUpserts(ctx, snapshot, s.withRevisits(upserted), updates); err != nil {
		return err
	}
	s.collectRemoves(removed, updates)
	for _, unit := range slices.Sorted(maps.Keys(updates)) {
		update := updates[unit]
		if err = s.sinkError(s.conn.ingest.sink.Update(s.population(unit), update.upserts, update.removes)); err != nil {
			return err
		}
	}
	return nil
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

// reset tells the history that the source stopped observing every unit it wrote. What it remembers of the members stays: a
// reset ends coverage and no fact, and the resources are still the last state that was seen. The index of the connection no longer
// answers from them (see [ingestSource.uncover]), before the history is told, so that no selector claims what it selects from
// members that may be gone.
func (s *ingestSource) reset(reason graphhistory.ResetReason) {
	s.uncover()
	for _, unit := range slices.Sorted(maps.Keys(s.units)) {
		if err := s.conn.ingest.sink.Reset(s.population(unit), reason); err != nil {
			s.conn.ingest.log.Warnw(context.Background(), "graph history could not take a reset", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	clear(s.units)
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
	s.refused.Store(reason == graphhistory.ResetAccessLost)
	s.reset(reason)
	switch {
	case s.ctx.Err() != nil:
	case action == ingestStop:
		s.conn.ingest.fail(err)
	default:
		// A person who is removing the connection is why the plugin refuses what the source reads of it: that is the end of the removal, and no warning.
		if !s.conn.removing.Load() {
			s.conn.ingest.log.Warnw(s.ctx, "graph history stopped following a type", "pluginID", s.conn.key.pluginID, "connectionID", s.conn.key.connection,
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
	case s.retrying.Load():
		return GraphHistoryTypeInterrupted
	}
	return GraphHistoryTypeStarting
}
