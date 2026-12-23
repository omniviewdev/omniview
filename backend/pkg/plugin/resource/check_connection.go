package resource

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How long a connection whose catalog could not be read is left before it is read again.
const checkCatalogRetry = 10 * time.Second

// checkConnection is one connected connection. Its goroutine alone computes its table and tells the engine of it, and
// its successor starts to after it has ended.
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

	// retired is set once the connection stops.
	retired bool
	// narrowed counts the times the connection narrowed. An answer asked before the last one is of what was.
	narrowed uint64
	// stale says the catalog is to be read, and reading that a read is under way.
	stale, reading bool
	// seen is the newest revision that a source session observed.
	seen string
	// catalog is what the table is computed from, nil while none is held: unread then says why, empty for one not read
	// yet, and denied that the connection is refused, so that nothing read of it holds.
	catalog *resourcev2.Catalog
	unread  CheckCoverageReason
	denied  bool
	// retry says the last read failed, and is to be made again after a while.
	retry bool
	// applied says the table was computed from the catalog held.
	applied  bool
	observed *checks.Connection
	table    map[string]*checkEntry
	// pending holds the types with a transition since the last badge wake.
	pending map[string]struct{}
}

// checkEntry is one row of the table: a type the checks want, and the follower that reads it or why none does.
type checkEntry struct {
	spec     checkSpec
	follower *checkFollower
	reason   CheckCoverageReason
	// read says a follower published under this entry's sensitivity, so that there may be findings of it.
	read bool
}

// checkSpec is what a type's follower is made from. A follower is kept while it does not change.
type checkSpec struct {
	target      resourcev2.ReadTarget
	environment []resourcev2.EnvironmentIdentity
	history     *resourcev2.HistoryPolicy
}

func (s checkSpec) sensitive() bool { return s.history != nil && s.history.Sensitive }

// checkWant is what the checks want of one type: how to follow it, or why it cannot be.
type checkWant struct {
	spec   checkSpec
	reason CheckCoverageReason
}

// checkTable is the one place that says what the checks read of a catalog, for what the loaded packs want of it. A type
// is followable when it has a default representation and one source of updates, whose scope is what is read. A sensitive
// type is read only when a check names it exactly.
func checkTable(catalog resourcev2.Catalog, patterns []string) map[string]checkWant {
	want := make(map[string]checkWant)
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		exact := slices.Contains(patterns, descriptor.Type)
		if !exact && !slices.ContainsFunc(patterns, func(pattern string) bool { return checkPatternMatches(pattern, descriptor.Type) }) {
			continue
		}
		capability, advertised := ingestCapabilityOf(*descriptor, resourcev2.OperationSourceUpdates)
		w := checkWant{spec: checkSpec{
			target: resourcev2.ReadTarget{
				Route: resourcev2.AccessRoute{Connection: ""}, Provider: "", Authority: "", Type: descriptor.Type, Scope: capability.Scope,
				Representation: descriptor.DefaultRepresentation,
			},
			environment: descriptor.Environment, history: ingestPolicyOf(descriptor.History),
		}, reason: ""}
		if (w.spec.sensitive() && !exact) || advertised != 1 || descriptor.DefaultRepresentation == "" || descriptor.Type == "" {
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

func checkPatternMatches(pattern, typ string) bool {
	return pattern == "*" || pattern == typ || (strings.HasSuffix(pattern, "/*") && strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*")))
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
	id := fmt.Sprintf("%d:%s%d:%s%s", len(key.pluginID), key.pluginID, len(key.connection), key.connection, provider)
	return checks.Connection{ID: id, Provider: provider}
}

func newCheckConnection(h *CheckHost, key ingestConnectionKey, generation *pluginState, after *checkConnection) *checkConnection {
	ctx, cancel := context.WithCancel(h.ctx)
	//nolint:exhaustruct // A connection starts with nothing read of it, and its catalog to be read.
	return &checkConnection{
		host: h, key: key, generation: generation, ctx: ctx, cancel: cancel, poke: make(chan struct{}, 1), done: make(chan struct{}),
		after: after, stale: true,
	}
}

func (c *checkConnection) wake() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// narrowLocked ends every follower, at once. host.mu is held.
func (c *checkConnection) narrowLocked() {
	c.narrowed++
	for _, entry := range c.table {
		entry.end(CheckCoverageWaiting)
	}
}

// offLocked narrows a connection that checks no longer read, and lets go of its catalog. host.mu is held.
func (c *checkConnection) offLocked() {
	c.narrowLocked()
	c.catalog, c.unread, c.denied, c.applied, c.stale = nil, "", false, false, true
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
		if c.reconcile() && retry == nil {
			retry = h.clock.After(checkCatalogRetry)
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.poke:
		case <-retry:
			retry = nil
			h.mu.Lock()
			c.stale = true
			h.mu.Unlock()
		}
	}
}

// reconcile computes the table from what holds now. It reports whether the catalog is to be read again after a while.
func (c *checkConnection) reconcile() bool {
	h := c.host
	if !h.enabled(c.key) {
		h.mu.Lock()
		c.offLocked()
		h.mu.Unlock()
		c.withdraw()
		return false
	}
	h.mu.Lock()
	if c.stale && !c.reading && !c.retired {
		c.stale, c.reading, c.seen = false, true, ""
		go c.read(c.narrowed)
	}
	// What the table is computed from is taken in one hold, the count of narrowings with it: a later narrowing voids it.
	catalog, unread, denied, asked, retry := c.catalog, c.unread, c.denied, c.narrowed, c.retry
	c.retry = false
	h.mu.Unlock()
	switch {
	case catalog != nil:
		c.apply(catalog, asked)
	case unread != "":
		c.lose(unread)
		if denied {
			c.withdraw()
		}
	default:
		// Nothing is followed until the catalog is read, so nothing that was found is confirmed.
		c.lose(CheckCoverageWaiting)
	}
	return retry
}

// read reads the catalog, off the connection's goroutine: a plugin may take for ever to answer.
func (c *checkConnection) read(asked uint64) {
	h := c.host
	_, catalog, err := h.ctrl.routeCatalog(invocation.HostContext(c.ctx), c.key.pluginID, resourcev2.AccessRoute{Connection: c.key.connection})
	if err != nil && c.ctx.Err() == nil {
		h.log.Warnw(c.ctx, "checks could not read the catalog of a connection", "pluginID", c.key.pluginID, "connection_id", c.key.connection, "errorClass", telemetryutil.ErrorClass(err))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c.reading = false
	switch {
	case c.retired:
		return
	case c.narrowed != asked:
		// Asked before the connection last narrowed: the answer is of what was.
		c.stale = true
	case err != nil:
		c.narrowLocked()
		c.catalog, c.unread, c.denied, c.applied, c.retry = nil, checkCoverageOf(err), checkRefused(err), false, true
	case catalog.Coverage.Kind != readCoverageComplete:
		c.narrowLocked()
		c.catalog, c.unread, c.denied, c.applied, c.retry = nil, CheckCoverageIncomplete, false, false, true
	default:
		c.catalog, c.unread, c.denied = &catalog, "", false
		// A newer revision was observed while this one was being read.
		c.stale = c.stale || c.seen != "" && c.seen != catalog.Revision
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
	c.observed, c.pending, c.applied = nil, nil, false
	for _, entry := range c.table {
		entry.end(entry.reason)
		entry.read = false
	}
	h.mu.Unlock()
	if observed == nil {
		return
	}
	h.feed.drop(*observed)
	h.engine.Forget(observed.ID)
	h.feed.undescribe(*observed)
	h.mu.Lock()
	delete(h.ids, observed.ID)
	h.mu.Unlock()
	h.findingsChanged(c.key)
}

// apply brings the engine and the table in line with a catalog that is held, unless the connection narrowed after asked.
func (c *checkConnection) apply(catalog *resourcev2.Catalog, asked uint64) {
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
	want := checkTable(*catalog, h.feed.patterns(connection))

	h.mu.Lock()
	if c.retired || c.narrowed != asked {
		// What narrowed it has woken the goroutine.
		h.mu.Unlock()
		return
	}
	change := c.retableLocked(connection, catalog, want)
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
		return true
	}
	h.mu.Lock()
	h.ids[connection.ID] = c.key
	c.observed = &connection
	h.mu.Unlock()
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
	// ended are the types that are not followed, and tightened those of which what was found may not be kept.
	ended, tightened []string
}

// retableLocked makes what the checks want the table of the connection, keeping the followers that would be made the same
// again. host.mu is held.
func (c *checkConnection) retableLocked(connection checks.Connection, catalog *resourcev2.Catalog, want map[string]checkWant) tableChange {
	var change tableChange
	table := make(map[string]*checkEntry, len(want))
	for typ, w := range want {
		held := c.table[typ]
		if held.keeps(w) {
			table[typ] = held
			continue
		}
		entry := &checkEntry{spec: w.spec, follower: nil, reason: w.reason, read: false}
		if w.reason == "" {
			entry.follower, entry.reason, entry.read = newCheckFollower(c, connection, typ, w.spec), CheckCoverageWaiting, true
			change.start = append(change.start, entry.follower)
		} else {
			change.ended = append(change.ended, typ)
		}
		table[typ] = entry
		if held == nil {
			continue
		}
		held.end(held.reason)
		if held.tightenedBy(w) {
			change.tightened = append(change.tightened, typ)
		}
	}
	for typ, held := range c.table {
		if _, kept := table[typ]; kept {
			continue
		}
		held.end(held.reason)
		change.ended = append(change.ended, typ)
		if held.read && (held.spec.sensitive() || sensitiveType(catalog, typ)) {
			change.tightened = append(change.tightened, typ)
		}
	}
	c.table, c.applied = table, true
	return change
}

// keeps says the follower of the entry is the one that would be made for what is wanted.
func (e *checkEntry) keeps(w checkWant) bool {
	return e != nil && e.follower != nil && w.reason == "" && !e.follower.parked() && reflect.DeepEqual(e.spec, w.spec)
}

// tightenedBy says what was found under the entry may not be kept under what is wanted now: the type declares something
// else of what may be kept of it, or it is sensitive and no longer read.
func (e *checkEntry) tightenedBy(w checkWant) bool {
	redeclared := w.spec.target.Type != "" && !reflect.DeepEqual(e.spec.history, w.spec.history)
	return e.read && (redeclared || w.spec.sensitive() && w.reason != "")
}

// carryOut ends and starts what a new table asks, with no lock held.
func (c *checkConnection) carryOut(connection checks.Connection, change tableChange) {
	h := c.host
	slices.Sort(change.ended)
	for _, typ := range change.ended {
		h.feed.retire(connection, typ)
	}
	for _, f := range change.start {
		// What a predecessor published is not confirmed until this one has listed.
		f.writer = h.feed.claim(connection, f.typ)
		f.writer.reset()
	}
	// What was found while a type read otherwise is not kept.
	slices.Sort(change.tightened)
	for _, typ := range change.tightened {
		h.engine.WithdrawType(connection.ID, typ)
	}
	for _, f := range change.start {
		go f.run()
	}
}

func sensitiveType(catalog *resourcev2.Catalog, typ string) bool {
	return slices.ContainsFunc(catalog.Types, func(d resourcev2.ResourceType) bool {
		return d.Type == typ && d.History != nil && d.History.Sensitive
	})
}
