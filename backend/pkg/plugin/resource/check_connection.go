package resource

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How long a connection whose catalog could not be read is left before it is read again.
const checkCatalogRetry = 10 * time.Second

// maxCheckTypes is the most types of one connection that the checks follow. Each is a standing source session, which
// keeps the bodies of its members for as long as the connection is connected, as the sessions of the history are.
const maxCheckTypes = maxGraphIngestTypes

// checkConnection is one connected connection. Its goroutine alone computes its table and tells the engine of it; its
// successor's goroutine starts after it has ended. What narrows ends the followers from the goroutine of the event.
//
// An epoch is what may be done until the next narrowing: its context is cancelled by it. Whatever waits (a catalog
// read, an open, a pass) is asked under it or under a child of it, and whatever has an effect asks stands, after its
// last wait, whether the context it was asked under still allows it.
type checkConnection struct {
	host *CheckHost
	key  ingestConnectionKey
	// generation is the plugin generation that connected it.
	generation *pluginState
	ctx        context.Context
	cancel     context.CancelFunc
	poke       chan struct{}
	done       chan struct{}
	after      *checkConnection

	// What follows is guarded by host.mu.

	epoch      context.Context
	closeEpoch context.CancelFunc
	// stale says the catalog is to be read. reading is the epoch that a read is under way for: a later epoch reads for
	// itself and waits for no earlier call.
	stale   bool
	reading context.Context
	// seen is the newest revision that a source session observed, or that was read since.
	seen     string
	state    checkCatalog
	observed *checks.Connection
	table    map[string]*checkEntry
	// known holds, for each type that was read, what it was read under, until what was found on it is withdrawn.
	known map[string]checkSpec
	// authorities holds, for each type that was published under keys that hold the authority it was read from, that
	// authority: it is part of what the type was read under.
	authorities map[string]string
	// settings counts the changes of the settings that reached the connection.
	settings uint64
	// told is the coverage that was last announced, which only the connection's goroutine reads.
	told string
	// schemas holds, for each type whose bodies were read, the schema they were admitted and withheld by.
	schemas map[string]checkSchema
	// pending holds the types with a transition since the last badge wake.
	pending map[string]struct{}
	// lenders are the other plugins whose manifests ask something of the connection's, ordered, and refused holds why
	// each type that a check of one targets is not lent to it. lentBy is the catalog the loans were made from.
	// lendingSeq counts the changes of what is lent, and lentSeq is the one the loans were made at.
	lenders []string
	refused map[checkLoanKey]access.LendingReason

	// lent are the loans of the types that are lent to the plugins that have checks for them, and unrun the lent checks
	// that do not run on such a type.
	lent                map[checkLoanKey]*checks.Loan
	unrun               []CheckNotRun
	lentBy              *resourcev2.Catalog
	lendingSeq, lentSeq uint64
}

// checkCatalog is what a connection knows of its catalog.
type checkCatalog struct {
	// catalog is what the table is computed from, nil while none is held: unread then says why, empty for one not read
	// yet, and denied that the connection is refused, so that nothing read of it holds.
	catalog *resourcev2.Catalog
	unread  CheckCoverageReason
	denied  bool
	// retry says the last read failed, and is to be made again after a while.
	retry bool
	// applied says the table was computed from the catalog held.
	applied bool
}

// checkEntry is one row of the table: a type the checks want, and the follower that reads it or why none does.
type checkEntry struct {
	spec     checkSpec
	follower *checkFollower
	reason   CheckCoverageReason
}

// checkSpec is what a type's follower is made from. A follower is kept while it does not change.
type checkSpec struct {
	target      resourcev2.ReadTarget
	environment []resourcev2.EnvironmentIdentity
	history     *resourcev2.HistoryPolicy
}

func (s checkSpec) sensitive() bool { return s.history != nil && s.history.Sensitive }

// checkWant is what the checks want of one type: how to follow it, or why it cannot be.
// checkDecision is what a follower was decided from. A follower that was refused is asked again once one of them is
// another: a catalog read since (a reconnect, a revision, a retry), other types wanted by the checks, or other
// settings. A wake that changes none of them asks nothing.
type checkDecision struct {
	catalog  *resourcev2.Catalog
	patterns string
	settings uint64
}

func checkDecisionOf(catalog *resourcev2.Catalog, patterns []string, settings uint64) checkDecision {
	wanted := slices.Clone(patterns)
	slices.Sort(wanted)
	return checkDecision{catalog: catalog, patterns: strings.Join(slices.Compact(wanted), "\n"), settings: settings}
}

type checkWant struct {
	spec   checkSpec
	reason CheckCoverageReason
	// body says a check on the type reads bodies, and representation is the revision of the one that is followed.
	body           bool
	representation string
}

// checkTable is the one place that says what the checks read of a catalog, for what the loaded packs want of it. A type
// is followable when it has a default representation and one source of updates, whose scope is what is read. A sensitive
// type is read only when a check names it exactly.
func checkTable(catalog resourcev2.Catalog, patterns, bodies []string) map[string]checkWant {
	want := make(map[string]checkWant)
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		exact := slices.Contains(patterns, descriptor.Type)
		if !exact && !slices.ContainsFunc(patterns, func(pattern string) bool { return checkPatternMatches(pattern, descriptor.Type) }) {
			continue
		}
		spec, followable := checkSpecOf(descriptor)
		w := checkWant{
			spec: spec, reason: "", representation: "",
			body: slices.ContainsFunc(bodies, func(pattern string) bool { return checkPatternMatches(pattern, descriptor.Type) }),
		}
		for _, representation := range descriptor.Representations {
			if representation.ID == descriptor.DefaultRepresentation {
				w.representation = representation.Revision
			}
		}
		if (spec.sensitive() && !exact) || !followable {
			w.reason = CheckCoverageUnsupported
		}
		want[descriptor.Type] = w
	}
	// A type that a check names and the catalog does not have is not read either.
	for _, pattern := range patterns {
		if _, listed := want[pattern]; !listed && pattern != "*" && !strings.HasSuffix(pattern, "/*") {
			//nolint:exhaustruct // There is nothing to follow.
			want[pattern] = checkWant{reason: CheckCoverageUnsupported}
		}
	}
	return want
}

// limitCheckTypes keeps the first maxCheckTypes of the types that are to be followed, those that a check names before
// those that a pattern selects, and each of them by name. The others say that they are over the limit.
func limitCheckTypes(want map[string]checkWant, patterns []string) {
	var named, selected []string
	for _, typ := range slices.Sorted(maps.Keys(want)) {
		switch {
		case want[typ].reason != "":
		case slices.Contains(patterns, typ):
			named = append(named, typ)
		default:
			selected = append(selected, typ)
		}
	}
	follow := slices.Concat(named, selected)
	for _, typ := range follow[min(len(follow), maxCheckTypes):] {
		over := want[typ]
		over.reason = CheckCoverageOverLimit
		want[typ] = over
	}
}

// checkSpecOf is what a type of a catalog is read under, and whether it can be followed.
func checkSpecOf(descriptor *resourcev2.ResourceType) (checkSpec, bool) {
	capability, advertised := ingestCapabilityOf(*descriptor, resourcev2.OperationSourceUpdates)
	return checkSpec{
		target: resourcev2.ReadTarget{
			Route: resourcev2.AccessRoute{Connection: ""}, Provider: "", Authority: "", Type: descriptor.Type, Scope: capability.Scope,
			Representation: descriptor.DefaultRepresentation,
		},
		environment: descriptor.Environment, history: ingestPolicyOf(descriptor.History),
	}, advertised == 1 && descriptor.DefaultRepresentation != "" && descriptor.Type != ""
}

func checkPatternMatches(pattern, typ string) bool {
	return pattern == "*" || pattern == typ || (strings.HasSuffix(pattern, "/*") && strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*")))
}

// checkCatalogError is why an answer to a read of a catalog cannot be followed from, which is of the whole connection.
type checkCatalogError struct {
	reason CheckCoverageReason
	// denied says the connection is refused, so that nothing read of it holds.
	denied bool
	err    error
}

func (e *checkCatalogError) Error() string { return "the catalog cannot be used: " + string(e.reason) }
func (e *checkCatalogError) Unwrap() error { return e.err }

// judgeCheckCatalog is the one judgement of an answer to a read of a catalog, for the connection and for the open of a
// follower: nil when it can be followed from.
func judgeCheckCatalog(catalog resourcev2.Catalog, err error) error {
	switch {
	case err != nil:
		return &checkCatalogError{reason: checkCoverageOf(err), denied: checkRefused(err), err: err}
	case catalog.Coverage.Kind != readCoverageComplete:
		return &checkCatalogError{reason: CheckCoverageIncomplete, denied: false, err: nil}
	}
	return nil
}

// checkRefused says a connection is refused for good, so that nothing read of it before holds.
func checkRefused(err error) bool {
	switch resourcev2.ErrorCode(err) {
	case errorCodeForbidden, errorCodeDenied, unauthorizedCode, sourceGrantCode, scopeCodeUnsupported, errorCodeNotFound:
		return true
	}
	return false
}

// The engine partitions by ID alone. Length prefixes keep the namespaces
// separate even when a route contains the separators or the provider name.
func checkConnectionOf(key ingestConnectionKey, provider string) checks.Connection {
	return checks.Connection{ID: CheckConnectionID(key.pluginID, key.connection, provider), Provider: provider}
}

func newCheckConnection(h *CheckHost, key ingestConnectionKey, generation *pluginState, after *checkConnection) *checkConnection {
	ctx, cancel := context.WithCancel(h.ctx)
	//nolint:exhaustruct // A connection starts with nothing read of it, and its catalog to be read.
	c := &checkConnection{
		host: h, key: key, generation: generation, ctx: ctx, cancel: cancel, poke: make(chan struct{}, 1), done: make(chan struct{}),
		after: after, stale: true, known: make(map[string]checkSpec), authorities: make(map[string]string),
		schemas: make(map[string]checkSchema),
	}
	c.epoch, c.closeEpoch = context.WithCancel(ctx)
	return c
}

// stands says that what was asked under ctx may still have its effect: nothing narrowed it since, and the plugin
// generation that connected the connection is not stopping. It is the one test of an effect.
func (c *checkConnection) stands(ctx context.Context) bool {
	return ctx.Err() == nil && c.generation.ctx.Err() == nil
}

func (c *checkConnection) wake() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// narrowLocked ends the epoch, and with it every follower and every call asked under it, at once. host.mu is held.
func (c *checkConnection) narrowLocked() {
	c.closeEpoch()
	c.epoch, c.closeEpoch = context.WithCancel(c.ctx)
	for _, entry := range c.table {
		entry.end(CheckCoverageWaiting)
	}
}

// failedLocked narrows a connection whose catalog could not be had. host.mu is held.
func (c *checkConnection) failedLocked(reason CheckCoverageReason, denied bool) {
	c.narrowLocked()
	c.state = checkCatalog{catalog: nil, unread: reason, denied: denied, retry: true, applied: false}
}

// offLocked narrows a connection that checks no longer read, and lets go of its catalog. host.mu is held.
func (c *checkConnection) offLocked() {
	c.host.fixes.Retired(c.key.pluginID, c.key.connection)
	c.host.dropSignalsLocked(c)
	c.narrowLocked()
	c.state, c.stale = checkCatalog{catalog: nil, unread: "", denied: false, retry: false, applied: false}, true
}

// end ends the follower of an entry, which then says why nothing reads it.
func (e *checkEntry) end(reason CheckCoverageReason) {
	if e.follower != nil {
		e.follower.cancel()
		e.follower = nil
	}
	e.reason = reason
}

func (c *checkConnection) run() {
	h := c.host
	defer h.work.Done()
	defer func() {
		h.mu.Lock()
		if h.ending[c.key] == c {
			delete(h.ending, c.key)
		}
		h.mu.Unlock()
		close(c.done)
	}()
	if c.after != nil {
		// The predecessor is cancelled, and tells the engine it has ended before this one says it began.
		<-c.after.done
		c.after = nil
	}
	defer c.withdraw()
	var retry <-chan time.Time
	for c.ctx.Err() == nil {
		again := c.reconcile()
		c.announce()
		switch {
		case !again:
			// It was read since, or is not to be: the wait for it is dropped.
			retry = nil
		case retry == nil:
			retry = h.clock.After(checkCatalogRetry)
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.poke:
		case <-retry:
			retry = nil
			h.mu.Lock()
			c.stale, c.state.retry = true, false
			h.mu.Unlock()
		}
	}
}

// reconcile computes the table from what holds now. It reports whether the catalog is to be read again after a while.
func (c *checkConnection) reconcile() bool {
	h := c.host
	h.mu.Lock()
	epoch := c.epoch
	h.mu.Unlock()
	on := h.enabled(c.key)
	h.mu.Lock()
	if c.epoch != epoch {
		// Narrowed while it was asked whether checks run, which woke the goroutine: the answer is of what was.
		retry := c.state.retry
		h.mu.Unlock()
		return retry
	}
	if !on {
		c.offLocked()
		h.mu.Unlock()
		c.withdraw()
		return false
	}
	if c.stale && c.reading != c.epoch && c.stands(c.epoch) {
		c.stale, c.reading = false, c.epoch
		go c.read(c.epoch, c.seen)
	}
	// What the table is computed from is taken in one hold, its epoch with it: a later narrowing voids it.
	state, asked := c.state, c.epoch
	h.mu.Unlock()
	// What is taken back is taken back whether or not the catalog can be read now.
	if state.catalog == nil {
		c.relend(asked)
	}
	switch {
	case state.catalog != nil:
		c.apply(asked, state.catalog)
	case state.unread != "":
		c.lose(state.unread)
		if state.denied {
			c.withdraw()
		}
	default:
		// Nothing is followed until the catalog is read, so nothing that was found is confirmed.
		c.lose(CheckCoverageWaiting)
	}
	return state.retry
}

// read reads the catalog, off the connection's goroutine: a plugin may take for ever to answer.
func (c *checkConnection) read(asked context.Context, seen string) {
	h := c.host
	_, catalog, err := h.ctrl.routeCatalog(invocation.HostContext(asked), c.key.pluginID, resourcev2.AccessRoute{Connection: c.key.connection})
	if err != nil && c.stands(asked) {
		h.log.Warnw(c.ctx, "checks could not read the catalog of a connection", "pluginID", c.key.pluginID, "connection_id", c.key.connection, "errorClass", telemetryutil.ErrorClass(err))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.reading == asked {
		c.reading = nil
	}
	var unusable *checkCatalogError
	switch {
	case !c.stands(asked):
		return
	case errors.As(judgeCheckCatalog(catalog, err), &unusable):
		c.failedLocked(unusable.reason, unusable.denied)
	default:
		c.state = checkCatalog{catalog: &catalog, unread: "", denied: false, retry: false, applied: false}
		if c.seen != seen && c.seen != catalog.Revision {
			// A newer revision was observed while this one was being read.
			c.stale = true
		} else {
			c.seen = catalog.Revision
		}
	}
	c.wake()
}

// lose marks what was read of the connection stale: its catalog is not held.
func (c *checkConnection) lose(reason CheckCoverageReason) {
	h := c.host
	h.mu.Lock()
	observed := c.observed
	types := make([]string, 0, len(c.table))
	for typ, entry := range c.table {
		entry.end(reason)
		types = append(types, typ)
	}
	h.mu.Unlock()
	if observed != nil {
		slices.Sort(types)
		for _, typ := range types {
			h.feed.retire(*observed, typ)
		}
	}
}

// withdraw ends the followers and takes the connection from the engine, which withdraws what was found on it.
func (c *checkConnection) withdraw() {
	h := c.host
	h.mu.Lock()
	observed := c.observed
	c.observed, c.pending, c.state.applied = nil, nil, false
	c.lenders, c.refused, c.lent, c.lentBy, c.unrun = nil, nil, nil, nil, nil
	for _, entry := range c.table {
		entry.end(entry.reason)
	}
	clear(c.known)
	clear(c.authorities)
	clear(c.schemas)
	h.mu.Unlock()
	if observed == nil {
		return
	}
	if h.binder != nil {
		h.binder.Stopped(observed.ID)
	}
	h.feed.drop(*observed)
	h.engine.Forget(observed.ID)
	h.feed.undescribe(*observed)
	h.feed.disowned(*observed)
	h.mu.Lock()
	delete(h.ids, observed.ID)
	h.mu.Unlock()
	h.findingsChanged(c.key)
}

// apply brings the engine and the table in line with a catalog that is held, unless the epoch it was taken in ended.
func (c *checkConnection) apply(asked context.Context, catalog *resourcev2.Catalog) {
	h := c.host
	connection := checkConnectionOf(c.key, catalog.Provider)
	h.mu.Lock()
	observed := c.observed
	h.mu.Unlock()
	if observed != nil && *observed != connection {
		c.withdraw()
		observed = nil
	}
	if !c.tell(connection, catalog, observed == nil) {
		return
	}
	h.warnUnserved(c.key.pluginID)
	// Before anything is read: what the checks of other plugins may no longer read is taken back first.
	c.lend(asked, connection, catalog)
	patterns := h.feed.patterns(connection)
	want := checkTable(*catalog, patterns, h.feed.bodyPatterns(connection))
	c.restrict(connection, want)
	// Only now: a type that restrict took out or gave a reason is not followed, and takes no place of the limit.
	limitCheckTypes(want, patterns)

	h.mu.Lock()
	if !c.stands(asked) {
		// What narrowed it has woken the goroutine.
		h.mu.Unlock()
		return
	}
	change := c.retableLocked(connection, catalog, want, checkDecisionOf(catalog, patterns, c.settings))
	h.mu.Unlock()
	c.carryOut(connection, change)
}

// tell gives the engine what a catalog declares of the connection, which it watches from here on. It reports whether it
// does.
func (c *checkConnection) tell(connection checks.Connection, catalog *resourcev2.Catalog, first bool) bool {
	h := c.host
	declared := make(map[string]*eval.Facts, len(catalog.Types))
	for i := range catalog.Types {
		declared[catalog.Types[i].Type] = ingestDeclaredOf(catalog.Types[i])
	}
	changed := h.feed.describe(connection, declared)
	if !first {
		for _, typ := range changed {
			h.feed.redescribed(connection, typ)
		}
		// The catalog was read again: of a connection that was off and is on again, or that was connected again. The
		// signals are read again too, and a source that refused is asked again.
		if h.binder != nil {
			h.binder.Changed(connection.ID)
		}
		return true
	}
	h.mu.Lock()
	h.ids[connection.ID] = c.key
	c.observed = &connection
	h.mu.Unlock()
	h.feed.owned(connection, c.key.pluginID)
	if err := h.engine.Observe(connection); err != nil {
		h.log.Warnw(c.ctx, "checks could not observe a connection", "pluginID", c.key.pluginID, "errorClass", telemetryutil.ErrorClass(err))
		c.withdraw()
		return false
	}
	return true
}

// tableChange is what a new table asks to be done once the lock is let go.
type tableChange struct {
	start []*checkFollower
	// ended are the types that are not followed, and withdrawn those that are not what they were when they were read.
	ended, withdrawn []string
}

// retableLocked makes what the checks want the table of the connection, keeping the followers that would be made the same
// again. host.mu is held.
func (c *checkConnection) retableLocked(connection checks.Connection, catalog *resourcev2.Catalog, want map[string]checkWant, decided checkDecision) tableChange {
	change := tableChange{start: nil, ended: nil, withdrawn: c.changedLocked(catalog)}
	table := make(map[string]*checkEntry, len(want))
	for typ, w := range want {
		held := c.table[typ]
		if held.keeps(w, decided) {
			// The schema that bodies are read under is the one of a revision: another reads it again, and the follower
			// stands.
			if held.follower.asks != nil && held.follower.revision != catalog.Revision {
				held.follower.reread(catalog.Revision, w.representation)
			}
			table[typ] = held
			continue
		}
		entry := &checkEntry{spec: w.spec, follower: nil, reason: w.reason}
		if w.reason == "" {
			entry.follower, entry.reason = newCheckFollower(c, connection, typ, w.spec), CheckCoverageWaiting
			entry.follower.decided = decided
			if held != nil && held.follower != nil && held.follower.reask {
				// Asked again after a refusal: it stays refused until the source says otherwise.
				entry.follower.reason, entry.follower.reasked = CheckCoverageDenied, true
			}
			entry.follower.readsBodies(w, catalog.Revision)
			change.start = append(change.start, entry.follower)
			c.known[typ] = w.spec
		} else {
			change.ended = append(change.ended, typ)
		}
		table[typ] = entry
		if held != nil {
			held.end(held.reason)
		}
	}
	for typ, held := range c.table {
		if _, kept := table[typ]; kept {
			continue
		}
		held.end(held.reason)
		change.ended = append(change.ended, typ)
	}
	c.table, c.state.applied = table, true
	return change
}

// changedLocked returns the types that were read under something else than the catalog declares now, or that left it, and
// forgets what was known of them. What was found on one is withdrawn: its evidence may not be kept, and a subject that
// is outside what is read now is not gone. host.mu is held.
func (c *checkConnection) changedLocked(catalog *resourcev2.Catalog) []string {
	var changed []string
	declared := make(map[string]checkSpec, len(c.known))
	for i := range catalog.Types {
		if _, known := c.known[catalog.Types[i].Type]; known {
			declared[catalog.Types[i].Type], _ = checkSpecOf(&catalog.Types[i])
		}
	}
	for typ, under := range c.known {
		if now, there := declared[typ]; !there || !reflect.DeepEqual(under, now) {
			changed = append(changed, typ)
			delete(c.known, typ)
			delete(c.authorities, typ)
			delete(c.schemas, typ)
		}
	}
	return changed
}

// keeps says the follower of the entry is the one that would be made for what is wanted.
func (e *checkEntry) keeps(w checkWant, decided checkDecision) bool {
	if e == nil || e.follower == nil || w.reason != "" || !reflect.DeepEqual(e.spec, w.spec) || e.follower.body != w.body {
		return false
	}
	return !e.follower.parked() || !e.follower.reask && e.follower.decided == decided
}

// carryOut ends and starts what a new table asks, with no lock held.
func (c *checkConnection) carryOut(connection checks.Connection, change tableChange) {
	h := c.host
	slices.Sort(change.ended)
	for _, typ := range change.ended {
		h.feed.retire(connection, typ)
	}
	for _, f := range change.start {
		f.writer = h.feed.claim(connection, f.typ, f.stands)
		f.writer.bodies = f.body
	}
	slices.Sort(change.withdrawn)
	for _, typ := range change.withdrawn {
		h.engine.WithdrawType(connection.ID, typ, nil)
	}
	for _, f := range change.start {
		go f.run()
	}
}
