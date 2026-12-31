package resource

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// SetConnectionChangeHook is native composition only, not a frontend capability.
// Registration occurs before plugin loading. The profile lock of a plugin serializes
// its mutation transactions, and connection starts and stops are serialized per connection
// (see beginConnectionCall), so a route cannot be unblocked by an earlier
// overlapping change.
func (l *connectionLife) SetConnectionChangeHook(begin func(pluginID, connectionID string) func()) {
	l.nativeHooks.mu.Lock()
	defer l.nativeHooks.mu.Unlock()
	l.nativeHooks.change = begin
}

// OnConnectionRemoved adds a host-only observer of the connections that the host stops holding: a removal, and a reset that leaves no connection of the id. A
// change of a connection, a rename among them, is not told, nor is one that a watched source stops listing, whose bindings the host keeps too. removed is called once
// the removal is committed and before the profile lock lets a connection be made under the id again, so it does no I/O and waits for nothing; what it answers is
// called with no lock of the host held, and writes what it must. Registration occurs before plugin loading.
func (l *connectionLife) OnConnectionRemoved(removed func(pluginID, connectionID string) func() error) {
	l.connectionRemovedHooks = append(l.connectionRemovedHooks, removed)
}

// AddConnectionChangeHook registers a host-only cancellation observer.
// Registration occurs before plugin loading; callbacks run before resource locks.
func (c *controller) AddConnectionChangeHook(begin func(pluginID, connectionID string)) {
	c.connectionRetireHook = begin
}

func (c *controller) retireConnectionCalls(pluginID, connectionID string) {
	if c.connectionRetireHook != nil {
		c.connectionRetireHook(pluginID, connectionID)
	}
}

// routeRetirements are source retirements that the change hook has not been told of yet. A retirement is made under pluginsMu, and
// the hook never runs under a resource lock, so the routes are queued and one goroutine at a time tells the hook, in order.
type routeRetirements struct {
	mu       sync.Mutex
	pending  []authorityConnection
	draining bool
}

// queueRouteRetirement tells the change hook, after the caller's locks, that the source of connection retired: a native rediscovery,
// a watched removal, a profile change or a stop. What waits on the route (a borrowing call, a question to the person) ends with it.
func (c *controller) queueRouteRetirement(pluginID, connection string) {
	if c.connectionRetireHook == nil {
		return
	}
	c.retirements.mu.Lock()
	c.retirements.pending = append(c.retirements.pending, authorityConnection{pluginID, connection})
	start := !c.retirements.draining
	c.retirements.draining = true
	c.retirements.mu.Unlock()
	if start {
		go c.drainRouteRetirements()
	}
}

func (c *controller) drainRouteRetirements() {
	for {
		c.retirements.mu.Lock()
		if len(c.retirements.pending) == 0 {
			c.retirements.draining = false
			c.retirements.mu.Unlock()
			return
		}
		next := c.retirements.pending[0]
		c.retirements.pending = c.retirements.pending[1:]
		c.retirements.mu.Unlock()
		c.retireConnectionCalls(next.plugin, next.connection)
	}
}

// nativeHooks is what native composition installs: the credential sources (connection_life_credentials.go) and the connection change hook. Its
// mutex is a leaf: they are called with it free.
type nativeHooks struct {
	mu          sync.RWMutex
	change      func(pluginID, connectionID string) func()
	credentials CredentialSources
}

func (hooks *nativeHooks) installed() (CredentialSources, func(pluginID, connectionID string) func()) {
	hooks.mu.RLock()
	defer hooks.mu.RUnlock()
	return hooks.credentials, hooks.change
}

// Caller holds the plugin's profile lock: StartConnection and StopConnection call
// this before releaseProfiles, and every transaction calls it from
// beginConfigurationChanges. Callbacks must never run under pluginsMu. The release
// function it returns is a captured value, never a read of the field again, and a
// start or stop runs it after the profile lock is released but before its
// connection is released.
func (l *connectionLife) beginMetricConnectionChange(pluginID, connectionID string) func() {
	_, begin := l.nativeHooks.installed()
	if begin == nil {
		return nil
	}
	return begin(pluginID, connectionID)
}

// beginConfigurationChanges blocks acquisition and publication before source
// mutation. Retired epochs/authorities are never restored, including rollback.
// Caller holds the plugin's profile lock through the returned release and the whole transaction.
//
//nolint:gocognit // The steps of the block, in the order in which they are undone.
func (l *connectionLife) beginConfigurationChanges(ctx context.Context, pluginID string, generation *pluginState, routes, retire []string) (func(), error) {
	l.generations.pluginsMu.Lock()
	if err := l.generations.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		l.generations.pluginsMu.Unlock()
		return nil, err
	}
	for _, route := range routes {
		if route == "" {
			l.generations.pluginsMu.Unlock()
			return nil, resourcev2.NewError("INVALID_REQUEST", "Connection configuration requires an explicit route.")
		}
	}
	if len(routes) > maxAuthorityBindings {
		l.generations.pluginsMu.Unlock()
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Connection configuration change limit reached.")
	}
	// A serialized Load may replay its overlay inside the same transaction.
	// Only newly blocked routes belong to this release; inner replay cannot
	// release its caller's fence. The profile lock excludes independent transactions.
	fresh := make([]string, 0, len(routes))
	if len(routes) != 0 && generation.sourceChanging == nil {
		generation.sourceChanging = make(map[string]bool, len(routes))
	}
	for _, route := range routes {
		if !generation.sourceChanging[route] {
			generation.sourceChanging[route] = true
			fresh = append(fresh, route)
		}
	}
	if len(retire) != 0 {
		if err := l.catalogs.invalidateProfileRoutesLocked(pluginID, retire); err != nil {
			for _, route := range fresh {
				delete(generation.sourceChanging, route)
			}
			l.generations.pluginsMu.Unlock()
			return nil, err
		}
	}
	l.generations.pluginsMu.Unlock()
	// The caller applies the change to the plugin next, and a replaced or removed profile retires the sources the plugin
	// holds for it. Their references are revoked in the host first (connection_life_credentials.go): both kinds of transaction, a
	// profile change and the replay of the overlay, begin here. The profile lock is held; pluginsMu is not.
	l.revokeCredentialSources(pluginID, retire)
	if len(fresh) == 0 {
		return nil, nil
	}
	var releases []func()
	if _, begin := l.nativeHooks.installed(); begin != nil {
		releases = make([]func(), 0, len(fresh))
		for _, route := range fresh {
			if release := begin(pluginID, route); release != nil {
				releases = append(releases, release)
			}
		}
	}
	return func() {
		l.generations.pluginsMu.Lock()
		for _, route := range fresh {
			delete(generation.sourceChanging, route)
		}
		l.generations.pluginsMu.Unlock()
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}, nil
}

// Plan the exact effective overlay before native mutation. Display-only edits
// block transient publication but retain authority; endpoint/auth or membership
// changes retire the existing source epoch.
func profileConnectionChanges(current, native []types.Connection, next desiredConnectionState) (routes, retire []string) {
	before := make(map[string]types.Connection, len(current))
	after := make(map[string]types.Connection, len(native)+len(next.Profiles))
	for _, connection := range current {
		before[connection.ID] = connection
	}
	for _, connection := range native {
		after[connection.ID] = connection
	}
	for _, connection := range next.overlay().Upserts {
		if connection.GetSensitiveData() == nil {
			for _, candidate := range native {
				if resourcev2.SameConnectionClientConfig(profileConfig(connection).connection(), profileConfig(candidate).connection()) {
					connection.SetSensitiveData(candidate.GetSensitiveData())
					break
				}
			}
		}
		after[connection.ID] = connection
	}
	for _, id := range next.DisabledIDs {
		delete(after, id)
	}
	for id, previous := range before {
		connection, exists := after[id]
		if !exists || !resourcev2.SameConnectionClientConfig(previous, connection) {
			routes = append(routes, id)
			retire = append(retire, id)
		} else if !reflect.DeepEqual(profileConfig(previous), profileConfig(connection)) {
			routes = append(routes, id)
		}
	}
	for id := range after {
		if _, exists := before[id]; !exists {
			routes = append(routes, id)
			retire = append(retire, id)
		}
	}
	return routes, retire
}

// listingTimeout is how long a plugin has to say what its connections are, all reads of one transaction together. It is asked
// under its profile lock, which its own starts, stops and profile changes wait for, so one that does not answer is given up,
// and asked again later (listingPace).
const listingTimeout = 30 * time.Second

// listingStartWait is how long the start of a plugin waits for its first list, which the application's first window waits for.
const listingStartWait = time.Second

// A plugin that is asked again is given listingLonger times as long as the time before, and listingPatience times the first wait at most.
const (
	listingLonger   = 2
	listingPatience = 10
)

// errListingTimeout is a plugin that did not say what its connections are in time. That says nothing about what it lists, so
// the list that the host holds stays.
var errListingTimeout = resourcev2.NewError("TIMEOUT", "The plugin did not list its connections in time.")

type (
	listingWaitKey   struct{}
	listingBudgetKey struct{}
)

// listingBudget is what the reads of one transaction may wait for its plugin: whole, of which left is not used yet.
type listingBudget struct{ whole, left time.Duration }

// wait is how long ctx gives a plugin to list its connections.
func (locks *profileLocks) wait(ctx context.Context) time.Duration {
	if patient, ok := ctx.Value(listingWaitKey{}).(time.Duration); ok {
		return patient
	}
	return cmp.Or(locks.listingWait, listingTimeout)
}

// budgeted is ctx for one transaction, whose reads wait for the plugin no longer than wait together.
func (locks *profileLocks) budgeted(ctx context.Context) context.Context {
	whole := locks.wait(ctx)
	return context.WithValue(ctx, listingBudgetKey{}, &listingBudget{whole: whole, left: whole})
}

// listing asks a plugin for connections with list, and waits no longer than ctx has left for it.
func (locks *profileLocks) listing(ctx context.Context, list func(context.Context) ([]types.Connection, error)) ([]types.Connection, error) {
	budget, ok := ctx.Value(listingBudgetKey{}).(*listingBudget)
	if !ok {
		budget = &listingBudget{whole: locks.wait(ctx), left: locks.wait(ctx)}
	}
	waiting, cancel := context.WithTimeout(ctx, budget.left)
	defer cancel()
	deadline, _ := waiting.Deadline()
	asked := time.Now()
	connections, err := list(waiting)
	budget.left -= time.Since(asked)
	// By the clock: a plugin that was told the deadline can report it before the timer of the host has fired.
	if err != nil && ctx.Err() == nil && !time.Now().Before(deadline) {
		return nil, errListingTimeout
	}
	return connections, err
}

// listingPace paces the asking again of a plugin that did not list in time: each time after a longer pause, and with longer to
// answer, so that one that is only slow is heard too.
type listingPace struct{ first, last time.Duration }

// try makes one ask of a plugin that is asked again, with ctx. It gives way to who wants the plugin's profile lock (patiently),
// and says whether it did: it is then made again as it was.
func (pace *listingPace) try(ctx context.Context, ask func(context.Context) error) (bool, error) {
	asking, done := patiently(ctx)
	defer done()
	err := ask(asking)
	return err != nil && errors.Is(context.Cause(asking), errGaveWay), err
}

// firstList is an asking of a plugin's process for its first list of connections. A person's load that comes while it runs
// waits for it: it is the same question. ranOut says that it was a person's load that ran out of time, to be read once over is
// closed.
type firstList struct {
	over   chan struct{}
	ranOut bool
}

// ended says that asking is over.
func (s *pluginState) ended(asking *firstList, ranOut bool) {
	asking.ranOut = ranOut
	s.asking.CompareAndSwap(asking, nil)
	close(asking.over)
}

// waitedKey marks a context as of a load for a first list, or of an ask for one that is made again, and holds the *pluginState
// that had none.
type waitedKey struct{}

// loadForPerson is how a person's load reads the list of the plugin with load.
func loadForPerson(
	l *connectionLife, load func(context.Context, string) ([]types.Connection, error),
) func(context.Context, string) ([]types.Connection, error) {
	return func(ctx context.Context, pluginID string) ([]types.Connection, error) {
		l.generations.pluginsMu.RLock()
		state := l.generations.plugins[pluginID]
		l.generations.pluginsMu.RUnlock()
		// A load from inside a start of the plugin waits for no ask: the ask waits for that start, and load refuses it.
		if inside := insideConnectionCall(ctx); state == nil || state.listed.Load() || inside != nil && inside.plugin == pluginID {
			return load(ctx, pluginID)
		}
		return state.firstListFor(ctx, l.profileLocks.wait(ctx),
			func(ctx context.Context) ([]types.Connection, error) { return load(ctx, pluginID) },
			func() []types.Connection { return l.connectionBook.getConnections(pluginID) })
	}
}

// firstListFor is a person's load while the first list of the process has not come: all that ask for it are one. It waits for
// the asking that runs, no longer than patience, which is what it would wait for the plugin, and asks with load where that one
// gave way or failed. A person's load that ran out of time is not followed by another. held is the list the host holds, once
// one has come.
func (s *pluginState) firstListFor(
	ctx context.Context, patience time.Duration,
	load func(context.Context) ([]types.Connection, error), held func() []types.Connection,
) ([]types.Connection, error) {
	enough := time.NewTimer(patience)
	defer enough.Stop()
	for !s.listed.Load() && s.ctx.Err() == nil {
		running := s.asking.Load()
		if running == nil {
			mine := &firstList{over: make(chan struct{}), ranOut: false}
			if !s.asking.CompareAndSwap(nil, mine) {
				continue
			}
			connections, err := load(context.WithValue(ctx, waitedKey{}, s))
			s.ended(mine, errors.Is(err, errListingTimeout))
			return connections, err
		}
		select {
		case <-running.over:
			if running.ranOut {
				return nil, errListingTimeout
			}
		case <-s.published: // A list that was had by another way.
		case <-s.ctx.Done():
		case <-enough.C:
			return nil, errListingTimeout
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// Read first: a stop empties the list, which is then no answer.
	connections := held()
	if s.ctx.Err() != nil {
		return nil, resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	return connections, nil
}

// again is how long to pause before the plugin is asked again, and ctx to ask it with.
func (pace *listingPace) again(ctx context.Context) (time.Duration, context.Context) {
	pause := cmp.Or(pace.last, pace.first)
	pace.last = min(listingLonger*pause, listingPatience*pace.first)
	return pause, context.WithValue(ctx, listingWaitKey{}, pace.last)
}

// askAgain runs ask, which did not get a list in time, until it no longer fails for that or ctx ends, and answers how it ended.
// It asks no more once heard is closed, which says that a list was had by another way. An ask that gave way to who wanted the
// plugin's profile lock is made again after the same pause (try).
func (locks *profileLocks) askAgain(ctx context.Context, heard <-chan struct{}, ask func(context.Context) error) error {
	pace := listingPace{first: locks.wait(ctx), last: 0}
	pause, patient := pace.again(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-heard:
			return nil
		case <-time.After(pause):
		}
		gaveWay, err := pace.try(patient, ask)
		switch {
		case gaveWay:
		case errors.Is(err, errListingTimeout):
			pause, patient = pace.again(ctx)
		default:
			return err
		}
	}
}

type keepListKey struct{}

// keepsListOnFailure marks a load whose failure leaves the host's list as it is.
func keepsListOnFailure(ctx context.Context) bool {
	keep, _ := ctx.Value(keepListKey{}).(bool)
	return keep
}

// connectionListChanged tells the writers of the host environment that the list the host holds of a plugin's connections changed without the plugin listing them: a profile that a person saved,
// imported, reset or removed, a load that failed, a connection that was retired. The host environment records what the host lists, so the writers list the plugin again, and a node does not keep
// the keys of a target that its connection no longer points at, or a connection that is gone, until something else lists the plugin. It never waits, and tells nobody when the host has no history.
func (b *connectionBook) connectionListChanged(pluginID string) {
	b.history().hostChangedFor(pluginID)
	b.evidence.tellShown(pluginID)
	b.viewOwners.connectionsChanged()
}

// settleFailedList is what a transaction that failed does to the list of the generation. A plugin that failed may have changed
// what it lists, so the list is emptied. keep is for one that the host gave up waiting for, which said nothing: the list stays,
// and what the transaction took out of held is put back, as far as the plugin still lists it.
func (l *connectionLife) settleFailedList(pluginID string, generation *pluginState, keep bool, held, listed []types.Connection) {
	l.generations.pluginsMu.RLock()
	defer l.generations.pluginsMu.RUnlock()
	// A stop ends the generation before it takes its rows and then the plugin: nothing is put back in between.
	if l.generations.plugins[pluginID] != generation || generation.ctx.Err() != nil {
		return
	}
	l.keepRefusedLogins(pluginID)
	if keep {
		if !l.connectionBook.putBackRows(pluginID, held, listed) {
			return
		}
	} else {
		l.connectionBook.emptyFailedList(pluginID)
		if l.connectionBook.evidence.unread != nil {
			l.connectionBook.evidence.unread(pluginID)
		}
	}
	l.connectionBook.connectionListChanged(pluginID)
}

// keepBaselineLocked adds what the list holds, which a failure is about to empty, to what earlier failures kept and no
// successful listing has replaced yet. A connection that was started between two failures is kept with every client
// configuration it was held with, at most two: two that differ cannot both agree with what is listed next, which retires
// it whatever a third would say. Caller holds connsMu.
func (b *connectionBook) keepBaselineLocked(pluginID string) {
	if len(b.connections[pluginID]) == 0 {
		return
	}
	kept := b.lostConnections[pluginID]
	if kept == nil {
		if b.lostConnections == nil {
			b.lostConnections = make(map[string]map[string][]types.Connection)
		}
		kept = make(map[string][]types.Connection, len(b.connections[pluginID]))
		b.lostConnections[pluginID] = kept
	}
	for _, connection := range b.connections[pluginID] {
		held := kept[connection.ID]
		if len(held) == 0 || len(held) == 1 && !resourcev2.SameConnectionClientConfig(held[0], connection) {
			kept[connection.ID] = append(held, connection)
		}
	}
}

// Native discovery may mutate existing configurations. Fence every admitted
// route before loading, then retire only meaningful changes while still blocked.
//
// A load that fails empties the list the host holds, because the plugin may have changed what it lists; a context that keepsListOnFailure
// leaves the list as it is instead, for a caller that knows the plugin runs on the inventory it had. So does a load that was
// given up, by the host (errListingTimeout) or by its caller: the plugin said nothing.
//
//nolint:gocognit,funlen,gocyclo,cyclop,nonamedreturns // One load in its order, under the profile lock; its deferred steps observe the returned error.
func (l *connectionLife) loadConfiguredConnections(ctx context.Context, pluginID string) (_result []types.Connection, retErr error) {
	lock, err := l.lockProfilesQuiescent(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	// A load for a first list has it where another brought it while this one waited for the lock.
	if state, ok := ctx.Value(waitedKey{}).(*pluginState); ok && state.listed.Load() {
		if connections := l.connectionBook.getConnections(pluginID); state.ctx.Err() == nil {
			lock.release()
			return connections, nil
		}
	}
	ctx = l.profileLocks.budgeted(ctx)
	caller := ctx
	var generation *pluginState
	var release, addedRelease func()
	var before, loaded []types.Connection
	defer func() {
		if retErr != nil && generation != nil {
			switch {
			case errors.Is(retErr, errListingTimeout) || caller.Err() != nil:
				l.settleFailedList(pluginID, generation, true, before, loaded)
				defer l.connectionBook.emitConnectionSync(pluginID)
			case !keepsListOnFailure(ctx):
				l.settleFailedList(pluginID, generation, false, nil, nil)
			}
		}
		if addedRelease != nil {
			addedRelease()
		}
		if release != nil {
			release()
		}
		lock.release()
	}()
	raw, generation, ctx, cleanup, err := l.generations.operationGeneration(ctx, pluginID, resourcev2.AccessRoute{Connection: ""})
	if err != nil {
		return nil, err
	}
	defer cleanup()
	l.keepRefusedLogins(pluginID)
	features, err := l.generations.providerFeatures(ctx, pluginID, raw)
	if err != nil {
		return nil, err
	}
	provider, ok := raw.(resourcev2.ConnectionLifecycle)
	if !ok || !features.Has(resourcev2.FeatureConnections) {
		return nil, resourcev2.NewError("UNSUPPORTED", "Connection lifecycle is not supported.")
	}
	l.connectionBook.connsMu.RLock()
	before = make([]types.Connection, len(l.connectionBook.connections[pluginID]))
	for i, connection := range l.connectionBook.connections[pluginID] {
		before[i] = resourcev2.CloneConnection(connection)
	}
	l.connectionBook.connsMu.RUnlock()
	known := make(map[string]bool, len(before))
	for _, connection := range before {
		known[connection.ID] = true
	}
	// What a failure emptied from the list is fenced too: the publication compares it with what is loaded.
	l.connectionBook.connsMu.RLock()
	for id := range l.connectionBook.lostConnections[pluginID] {
		known[id] = true
	}
	l.connectionBook.connsMu.RUnlock()
	l.generations.pluginsMu.RLock()
	for route := range generation.catalogBindings {
		known[route] = true
	}
	l.generations.pluginsMu.RUnlock()
	routes := make([]string, 0, len(known))
	for route := range known {
		routes = append(routes, route)
	}
	release, err = l.beginConfigurationChanges(ctx, pluginID, generation, routes, nil)
	if err != nil {
		return nil, err
	}
	loaded, err = l.profileLocks.listing(ctx, provider.LoadConnections)
	if err != nil {
		return nil, err
	}
	// The answer of a process that stopped, or was replaced, while it was waited for retires and revokes nothing.
	if err = l.generations.currentGeneration(ctx, pluginID, generation); err != nil {
		return nil, err
	}
	_, retire := profileConnectionChanges(before, loaded, emptyDesiredConnections())
	// A connection whose credential sources were attached under the configuration the plugin lists it with now is not
	// retired because the list lost it (a failed load empties the list while the plugin runs on); one the plugin changed or
	// dropped is, whatever the list said.
	retire = l.credentialRetirements(pluginID, before, loaded, retire)
	if len(retire) != 0 {
		// The plugin discovered these changes itself, so this is as early as the host can know of them, before it
		// publishes anything or starts a connection under them.
		// Before the revocation, which forgets them: a route whose sources were attached for another configuration ends
		// also where the list is the last one again.
		stale := l.staleCredentialAttachments(pluginID, loaded)
		l.revokeCredentialSources(pluginID, retire)
		// A list that failed emptied `before`, so that every connection seems new: routes are retired against what was
		// listed last, and what runs or waits on a connection that is still the same goes on.
		l.connectionBook.connsMu.RLock()
		last := l.connectionBook.lastListedLocked(pluginID, before)
		l.connectionBook.connsMu.RUnlock()
		_, moved := profileConnectionChanges(last, loaded, emptyDesiredConnections())
		ended := slices.DeleteFunc(slices.Clone(retire), func(id string) bool {
			return !slices.Contains(moved, id) && !slices.Contains(stale, id) && !slices.ContainsFunc(before, hasID(id))
		})
		if err = l.catalogs.invalidateProfileRoutes(pluginID, ended); err != nil {
			return nil, err
		}
	}
	// Newly discovered routes had no admitted old source, but may have a cached
	// missing-connection utility result. Clear that result before publication.
	var added []string
	for _, connection := range loaded {
		if !known[connection.ID] {
			known[connection.ID] = true
			added = append(added, connection.ID)
		}
	}
	addedRelease, err = l.beginConfigurationChanges(ctx, pluginID, generation, added, nil)
	if err != nil {
		return nil, err
	}
	effective, err := l.replayConnectionProfilesLocked(ctx, pluginID, loaded)
	if err != nil {
		return nil, err
	}
	_, changed := l.connectionBook.movedConnections(pluginID, effective)
	if err = l.publishListedConnections(ctx, pluginID, generation, l.connectionBook.profileNative.of(pluginID), effective); err != nil {
		return nil, err
	}
	l.tellEndedClients(ctx, pluginID, raw, changed) // What the plugin cannot say, the next read of the connection finds.
	return effective, nil
}

// publishListedConnections publishes, for the caller that holds the profile lock, what a listing that succeeded answered. Every
// publication of such a list goes through here. It is compared first with what the host listed before it, also before a
// failure emptied that list: a connection that is gone is retired as a load retires it, and one that is listed with another
// client configuration has the source of its route retired, as for a native rebinding: what was read or admitted through the
// route is stale, and the connection's lifecycle is left as it was. A connection that the caller has retired already is in
// neither. The credential sources of what is retired here are the caller's to revoke.
func (l *connectionLife) publishListedConnections(ctx context.Context, pluginID string, generation *pluginState, native, listed []types.Connection) error {
	// Before anything hears of the list: nothing is to be started, or told as merely ended, under a target that was not noted.
	l.connectionTargets.noteTargets(pluginID, native, listed)
	dropped, changed := l.connectionBook.movedConnections(pluginID, listed)
	for _, retirement := range []struct {
		routes []string
		remove bool
	}{{dropped, true}, {changed, false}} {
		if len(retirement.routes) == 0 {
			continue
		}
		// Only the generation that is current retires anything: a listener that was replaced must not touch its successor's routes.
		// The check and the invalidation share one write lock so a restart between them cannot retire the new generation's routes.
		l.generations.pluginsMu.Lock()
		if generation == nil || l.generations.plugins[pluginID] != generation || generation.ctx.Err() != nil {
			l.generations.pluginsMu.Unlock()
			return resourcev2.NewError("RESET_REQUIRED", "Provider generation retired during connection publication.")
		}
		err := l.catalogs.invalidateSourceRoutesLocked(pluginID, retirement.routes, retirement.remove)
		l.generations.pluginsMu.Unlock()
		if err != nil {
			return err
		}
	}
	l.connectionBook.tellListed(ctx, pluginID, generation, native, listed)
	if err := l.publishProfileConnections(ctx, pluginID, generation, native, listed); err != nil {
		return err
	}
	l.endMovedConnections(pluginID)
	// As the plugin names them, and as a person named them.
	l.connectionBook.keepKnownNames(ctx, pluginID, slices.Concat(listed, l.connectionBook.displayed(pluginID, listed)))
	if generation.listed.CompareAndSwap(false, true) {
		generation.reading.Store(false)
		if generation.published != nil {
			close(generation.published)
		}
	}
	l.connectionBook.forgetEarlierLists(pluginID)
	l.tellDroppedConnections(ctx, pluginID, listed, dropped)
	return nil
}

// Caller holds the profile lock; generation and publication share the lifecycle fence.
func (l *connectionLife) publishProfileConnections(ctx context.Context, pluginID string, generation *pluginState, native, effective []types.Connection) error {
	l.generations.pluginsMu.RLock()
	defer l.generations.pluginsMu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if generation == nil || l.generations.plugins[pluginID] != generation || generation.ctx.Err() != nil {
		return resourcev2.NewError("RESET_REQUIRED", "Provider generation retired during connection publication.")
	}
	l.connectionBook.setList(pluginID, native, effective)
	l.connectionBook.connectionListChanged(pluginID)
	return nil
}

//nolint:gocognit,funlen // One refresh in its order, under the profile lock.
func (l *connectionLife) refreshWatchedConnections(ctx context.Context, pluginID string, provider resourcev2.ConnectionBrowser, generation *pluginState) ([]types.Connection, error) {
	defer l.inventorySubscriptions.notifyInventory()
	lock, err := l.lockProfilesQuiescent(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	defer lock.release()
	ctx = l.profileLocks.budgeted(ctx)
	held := slices.Clone(l.connectionBook.getConnections(pluginID))
	l.generations.pluginsMu.RLock()
	current := generation != nil && l.generations.plugins[pluginID] == generation && generation.ctx.Err() == nil
	l.generations.pluginsMu.RUnlock()
	if !current {
		return nil, resourcev2.NewError("RESET_REQUIRED", "Connection listener generation retired.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.keepRefusedLogins(pluginID)
	// What the plugin lists itself is read on both sides of the list: a list is published with the one it was made of.
	before, err := l.watchedNative(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	connections, err := l.profileLocks.listing(ctx, provider.ListConnections)
	// A read that was given up, by the host or by its caller, says nothing of what the plugin lists.
	if errors.Is(err, errListingTimeout) || err != nil && ctx.Err() != nil {
		return nil, err
	}
	if err != nil {
		l.connectionBook.keepBaseline(pluginID)
		if publishErr := l.publishProfileConnections(
			ctx,
			pluginID,
			generation,
			l.connectionBook.profileNative.of(pluginID),
			nil,
		); publishErr != nil && l.logger != nil {
			l.logger.Warnw(
				ctx,
				"connection snapshot fallback publication failed",
				"pluginID",
				pluginID,
				"errorClass",
				telemetryutil.ErrorClass(publishErr),
			)
		}
		return nil, err
	}
	native, err := l.watchedNative(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	if before != nil && native != nil && !sameOwnConnections(before, native) {
		return nil, changedWhileRead()
	}
	judged, err := l.followWatchedClaims(ctx, pluginID, generation, native, connections)
	if err != nil {
		// Laying the saved profiles over the list can have retired routes before the list was given up, also by an ask that
		// gave way.
		if errors.Is(err, errListingTimeout) || ctx.Err() != nil {
			l.settleFailedList(pluginID, generation, true, held, connections)
			l.connectionBook.emitConnectionSync(pluginID)
		}
		return nil, err
	}
	defer judged.release()
	native, connections = judged.native, judged.listed
	// The plugin retires the credential sources of a connection whose configuration it changed itself, and nothing else tells
	// the host: the references of the sources the host attached for it are revoked and its routes retired, as for a change the
	// host made, before the new list is published or a connection is started under it. What the sources were attached under is
	// forgotten only once the routes are retired: a refresh that fails to retire them finds the records again at the next one,
	// and retires them then.
	stale := l.staleCredentialAttachments(pluginID, connections)
	if len(stale) != 0 {
		l.revokeSources(pluginID, stale)
		if invalidateErr := l.catalogs.invalidateProfileRoutes(pluginID, stale); invalidateErr != nil {
			return nil, invalidateErr
		}
		l.forgetCredentialAttachments(pluginID, stale)
	}
	_, changed := l.connectionBook.movedConnections(pluginID, connections)
	if err = l.publishListedConnections(ctx, pluginID, generation, native, connections); err != nil {
		return nil, err
	}
	l.connectionBook.emitConnectionSync(pluginID)
	l.tellEndedClients(ctx, pluginID, provider, changed) // As after a load.
	l.scheduleAutoConnect(pluginID, connections, types.ConnectionAutoConnectTriggerConnectionDiscovered)
	return connections, nil
}

// tellDroppedConnections tells, for the caller that holds the profile lock, every window of the connections that the publication before this one listed
// and this one does not: the plugin ends their clients and says nothing of it, so a window would go on reading one. They are told as not found,
// which no page answers by connecting, and as disconnected when a later publication has them again, which a page on screen answers by
// connecting once, unless their client runs. Dropped is what the host held until now and the list lacks, which may never have been published (a start adds what it
// answers). What the publication before listed counts as well: a reload or a profile removal takes a connection out of what the host holds
// before it publishes.
func (l *connectionLife) tellDroppedConnections(ctx context.Context, pluginID string, listed []types.Connection, dropped []string) {
	back, gone := l.connectionBook.notePublished(pluginID, listed, dropped)
	var again []string // Started since they were told as gone, before this list was read. The plugin may have ended these clients too.
	for _, id := range back {
		if l.generations.connectionStarted(pluginID, id) {
			again = append(again, id)
			continue
		}
		l.tellClientEnded(pluginID, id, types.ConnectionStatusDisconnected)
	}
	if len(again) != 0 {
		provider, err := l.generations.getLifecycle(ctx, pluginID)
		if err == nil {
			again = l.tellEndedClients(ctx, pluginID, provider, again)
		}
		for _, id := range again { // Nobody knows whether the client runs: a page connects again.
			l.tellClientEnded(pluginID, id, types.ConnectionStatusDisconnected)
		}
	}
	for _, id := range gone {
		l.tellClientEnded(pluginID, id, types.ConnectionStatusNotFound)
	}
}

// tellEndedClients tells every window of the changed connections whose client the plugin ended. A plugin ends the client of a connection whose
// configuration it changed itself and says nothing of it: without this a window goes on reading a client that is gone, and offers no way to
// connect again. It answers the connections that the plugin said nothing of.
func (l *connectionLife) tellEndedClients(ctx context.Context, pluginID string, provider any, changed []string) []string {
	readiness, ok := provider.(resourcev2.ConnectionReadinessProvider)
	if !ok {
		return changed
	}
	var unanswered []string
	// For all of them together: the plugin is asked under its profile lock.
	reading, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	for _, id := range changed {
		status, err := readiness.GetConnectionStatus(reading, id)
		switch {
		case err != nil:
			unanswered = append(unanswered, id)
		case status.Status == types.ConnectionStatusDisconnected:
			l.tellClientEnded(pluginID, id, status.Status)
		}
	}
	return unanswered
}

// tellClientEnded forgets what the host kept of a connection's client and tells every window that it is gone.
func (l *connectionLife) tellClientEnded(pluginID, connectionID string, status types.ConnectionStatusCode) {
	l.generations.forgetRunningClient(pluginID, connectionID)
	l.connectionBook.healthUntrack(pluginID, connectionID)
	l.checks().connectionStopped(pluginID, connectionID)
	l.connectionBook.emitConnectionStatus(ConnectionStatusPayload{
		PluginID: pluginID, ConnectionID: connectionID, Status: string(status), Name: "", Error: nil, Since: nil,
	})
}

// movedConnections is, for the caller that holds the profile lock, the connections that the host holds, or held before a failure
// emptied the list, and that the new list lacks, which it returns first; and then those that it lists with a client
// configuration that sends reads elsewhere ([resourcev2.SameConnectionClientConfig]) than any the host holds or held. A
// change of how a connection is shown or orchestrated moves nothing. A retirement that removes a connection takes it out
// of both (removeRetiredConnection).
func (b *connectionBook) movedConnections(pluginID string, listed []types.Connection) ([]string, []string) {
	now := make(map[string]int, len(listed))
	for i := range listed {
		now[listed[i].ID] = i
	}
	var dropped, changed []string
	judged := make(map[string]bool)
	judge := func(held types.Connection) {
		if judged[held.ID] {
			return
		}
		if i, still := now[held.ID]; !still {
			dropped = append(dropped, held.ID)
			judged[held.ID] = true
		} else if !resourcev2.SameConnectionClientConfig(held, listed[i]) {
			changed = append(changed, held.ID)
			judged[held.ID] = true
		}
	}
	for _, connection := range b.getConnections(pluginID) {
		judge(connection)
	}
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	lost := b.lostConnections[pluginID]
	for _, id := range slices.Sorted(maps.Keys(lost)) {
		for _, held := range lost[id] {
			judge(held)
		}
	}
	return dropped, changed
}

// RediscoverConnections loads the plugin's connections again, then tells every window and starts the connections that are to start
// on discovery, as the refresh of a watched source does. A discovery that fails leaves the host listing what it listed: the plugin
// runs on the inventory it had, and the windows are told so.
func (l *connectionLife) RediscoverConnections(ctx context.Context, pluginID string) error {
	if _, err := l.loadConnections(ctx, pluginID, true, l.loadConfiguredConnections); err != nil {
		l.connectionBook.emitConnectionSync(pluginID)
		return err
	}
	l.connectionBook.emitConnectionSync(pluginID)
	l.scheduleAutoConnect(pluginID, l.connectionBook.getConnections(pluginID), types.ConnectionAutoConnectTriggerConnectionDiscovered)
	return nil
}
