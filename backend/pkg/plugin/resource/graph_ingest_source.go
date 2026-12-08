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

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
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

	mu         sync.Mutex
	stopReason graphhistory.ResetReason

	// What a source tells the others that ask: whether it follows its type, whether it is trying again after an interruption, and
	// the units it has written. They are the only fields besides the ones above that another goroutine reads.
	following atomic.Bool
	retrying  atomic.Bool
	published atomic.Pointer[[]string]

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
		done: make(chan struct{}), relist: make(chan struct{}, 1), mu: sync.Mutex{}, stopReason: "",
		baseline: false, watermark: sourceReadWatermark{epoch: "", revision: 0}, attempt: "", members: make(map[string]ingestMember), units: make(map[string]bool), failures: 0,
		following: atomic.Bool{}, retrying: atomic.Bool{}, published: atomic.Pointer[[]string]{}, leftOut: 0,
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
	<-s.done
}

func (s *ingestSource) reasonOfStop() graphhistory.ResetReason {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopReason == "" {
		return graphhistory.ResetStopped
	}
	return s.stopReason
}

func (s *ingestSource) covers(population graphhistory.Population) bool {
	return population.Environment == s.env && population.Type == s.typ.typ
}

// relistSoon asks the source to list the type again as soon as it can. It never waits.
func (s *ingestSource) relistSoon() {
	select {
	case s.relist <- struct{}{}:
	default:
	}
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
	defer close(s.done)
	for {
		interest, err := s.acquire()
		if err == nil {
			err = s.follow(interest)
			g.ctrl.sources.releaseInterest(interest)
		}
		if s.finish(err) != ingestRetry {
			return
		}
		s.failures++
		s.retrying.Store(true)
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
			s.retrying.Store(true)
			s.failures++
			wait = s.conn.ingest.clock.After(s.delay())
		case err != nil:
			return err
		default:
			s.baseline, s.watermark, s.attempt = next.baseline, next.watermark, next.attempt
			if next.baseline {
				s.failures = 0
				s.following.Store(true)
				s.retrying.Store(false)
				s.publishUnits()
			}
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.relist:
			s.baseline = false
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
	return listing.end(complete && !uncertain)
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
	if len(s.typ.declarations) == 0 {
		upsert.EdgeOrigins = slices.Clone(s.claimed)
		return nil
	}
	if member.header.coverage.Kind != readCoverageComplete {
		return nil
	}
	raw, err := s.conn.ingest.ctrl.ingestBody(member)
	if errors.Is(err, errSourceReadLimit) {
		return err
	}
	if err == nil {
		s.typ.attach(upsert, s.env, raw, s.claimed)
	}
	return nil
}

// reportLeftOut says, once for a pass, how many members it could not name to the history.
func (s *ingestSource) reportLeftOut() {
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
	if err = s.collectUpserts(ctx, snapshot, upserted, updates); err != nil {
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
// reset ends coverage and no fact, and the resources are still the last state that was seen.
func (s *ingestSource) reset(reason graphhistory.ResetReason) {
	for _, unit := range slices.Sorted(maps.Keys(s.units)) {
		if err := s.conn.ingest.sink.Reset(s.population(unit), reason); err != nil {
			s.conn.ingest.log.Warnw(context.Background(), "graph history could not take a reset", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	clear(s.units)
	s.baseline, s.attempt, s.watermark = false, "", sourceReadWatermark{epoch: "", revision: 0}
	s.following.Store(false)
	s.publishUnits()
}

// finish resets what the source wrote, for the reason it ended, and says what to do next.
func (s *ingestSource) finish(err error) ingestAction {
	reason, action := s.classify(err)
	s.reset(reason)
	switch {
	case s.ctx.Err() != nil:
	case action == ingestStop:
		s.conn.ingest.fail(err)
	default:
		s.conn.ingest.log.Warnw(s.ctx, "graph history stopped following a type", "pluginID", s.conn.key.pluginID, "connectionID", s.conn.key.connection,
			"type", s.typ.typ, "errorClass", telemetryutil.ErrorClass(err))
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

// publishUnits makes the units the source has written known to the ones that ask, as a list that is never changed.
func (s *ingestSource) publishUnits() {
	units := slices.Sorted(maps.Keys(s.units))
	s.published.Store(&units)
}

// unitKeys returns the units the source has written and not reset, sorted.
func (s *ingestSource) unitKeys() []string {
	if units := s.published.Load(); units != nil {
		return *units
	}
	return nil
}

// status says what the source is doing with its type.
func (s *ingestSource) status() GraphHistoryTypeState {
	switch {
	case !s.alive():
		return GraphHistoryTypeStopped
	case s.following.Load():
		return GraphHistoryTypeRecording
	case s.retrying.Load():
		return GraphHistoryTypeInterrupted
	}
	return GraphHistoryTypeStarting
}
