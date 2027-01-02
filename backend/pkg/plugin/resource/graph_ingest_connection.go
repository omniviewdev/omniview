package resource

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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

// graphIngestPlanRetry is how long a connection waits before it plans again after it could not.
const graphIngestPlanRetry = 10 * time.Second

var errIngestCatalogIncomplete = errors.New("the catalog of the connection is not complete")

// ingestConnection is the ingest's work for one connected connection. One goroutine decides, whenever something
// changed, what is recorded of it: whether recording is on, which types of its catalog take part in a recorded
// relationship, and which of them the ingest already follows. Everything it does it does without a lock, and its
// decisions never run twice at once.
type ingestConnection struct {
	ingest *GraphIngest
	key    ingestConnectionKey
	ctx    context.Context
	cancel context.CancelFunc
	poke   chan struct{}

	// refreshMu orders concurrent refresh requests through selection and hand-off. It is never taken by the planner or a source.
	refreshMu sync.Mutex
	// kept is what persons asked for and that waits for the interval to end, nil when nothing does. refreshMu guards it.
	kept *keptRefresh
	// mu guards the fields below. A source registration may take the ingest's registry lock, the record of details' lock or the settings', never the reverse.
	mu       sync.Mutex
	revision string
	// outdated says that a session read a catalog of another revision than the one the connection planned from, and that no plan
	// from the new catalog has taken the place of the old since, or that they read another one while the plan in place was made: what the sources of the old plan observe is not known to be what
	// the catalog says now.
	outdated bool
	// read is the revision of the catalog that a session read last since the plan under way was begun, empty when none did, and readOthers says that they read
	// more than one. A plan of another revision is outdated when it is made.
	read       string
	readOthers bool
	sources    map[string]*ingestSource
	// environments holds the handle the sink answered for each environment spec of the connection, so that the sink is
	// asked once and not at every decision.
	environments map[string]graphhistory.Environment
	// retired holds, for each type, the origins of declarations that were dropped since it was last recorded, so that the
	// edges of those declarations close.
	retired map[string][]string
	// index answers the selectors of the connection's types: it holds the labels of the members that selectors select, and the
	// selectors, and it says which holders to record again when what they select changed. The sources of the types feed it,
	// each its own type, and it has a lock of its own, which is a leaf.
	index *graphextract.Index
	// plan and handles are what the connection decided last: the types it records, why it records no other, and the
	// environment the history named for each. They say what a read may reach and what Info tells a window.
	plan    ingestPlan
	handles map[string]graphhistory.Environment
	// removing is set while a person removes the connection: what its sources read is then refused, which is the end of the removal and no warning.
	removing atomic.Bool
	// planned is set once the connection has tried to decide what it follows, whether it could or not.
	planned atomic.Bool
	// noting is held while a decision of the connection tells the record of the details what it decided, and by the removal while it takes the connection out of
	// the record: a decision that was under way when the connection was removed is finished with the record before the removal forgets the connection, or finds the
	// connection ended and writes nothing, so it never puts back what the removal forgot.
	noting sync.Mutex
	// unsureMu guards unsure, which holds the types whose keys the feed holds as last seen and no source vouches for, each with what ends its wait (see [ingestConnection.keysUnsure]). It is taken with no other lock held, and
	// held across no call but the one that settles the feed.
	unsureMu sync.Mutex
	unsure   map[string]chan struct{}
}

// newConnection prepares the work for a connection. The caller starts it.
func (g *GraphIngest) newConnection(key ingestConnectionKey) *ingestConnection {
	ctx, cancel := context.WithCancel(g.ctx)
	return &ingestConnection{
		ingest: g, key: key, ctx: ctx, cancel: cancel, poke: make(chan struct{}, 1), refreshMu: sync.Mutex{}, kept: nil, mu: sync.Mutex{}, revision: "", outdated: false, read: "", readOthers: false,
		sources: make(map[string]*ingestSource), environments: make(map[string]graphhistory.Environment), retired: make(map[string][]string),
		index: graphextract.NewIndex(),
		plan:  ingestPlan{revision: "", types: nil, skipped: nil, unrecorded: nil, names: nil, connectionKeys: nil, keysWithheld: 0, keyOnly: nil, contribution: nil}, handles: nil, removing: atomic.Bool{}, planned: atomic.Bool{}, noting: sync.Mutex{},
		unsureMu: sync.Mutex{}, unsure: make(map[string]chan struct{}),
	}
}

// graphKeysUnsureBound is how long keys that no source vouches for stay as they were last seen: from the first listing that failed or was not whole, or from the loss of the session, until a whole
// listing. It is long enough for a server that restarts or a region that is throttled, and short enough for what it may hide: a listing that is not whole does not say whether the person lost
// access to what it leaves out.
const graphKeysUnsureBound = 10 * time.Minute

// graphKeysUnsureLook is how often a wait looks at the time of day: the timers of the runtime stand still while the machine sleeps, and what was seen the evening before is not to be shown for the
// rest of the wait in the morning.
const graphKeysUnsureLook = 10 * time.Second

// keysUnsure says that what the feed of keys holds of a type is not known to be there any more. Unless a whole listing comes before the bound is over, the feed then lets go of what was not seen
// again. The bound runs from the first time this is said: neither another listing that is not whole nor another source of the type starts it anew. The wait is the connection's and not the
// source's, so that it ends also when no source comes back. It is called by a source or by the planner, whose work the ingest counts.
func (c *ingestConnection) keysUnsure(typ string) {
	c.unsureMu.Lock()
	defer c.unsureMu.Unlock()
	if c.unsure[typ] != nil {
		return
	}
	sure := make(chan struct{})
	c.unsure[typ] = sure
	since := c.ingest.clock.Now()
	c.ingest.work.Go(func() {
		for {
			select {
			case <-sure:
				return
			case <-c.ctx.Done():
				return
			case <-c.ingest.clock.After(graphKeysUnsureLook):
			}
			// By the time of day, which goes on in a sleep, and by the runtime's own clock, which nobody sets back.
			if now := c.ingest.clock.Now(); now.Round(0).Sub(since.Round(0)) < graphKeysUnsureBound && now.Sub(since) < graphKeysUnsureBound {
				continue
			}
			// Held while the feed settles, which waits for nothing: a whole listing that ends now ends this wait or finds it over, so that what is seen last after it is given a wait of its own.
			c.unsureMu.Lock()
			defer c.unsureMu.Unlock()
			if c.unsure[typ] != sure {
				return
			}
			delete(c.unsure, typ)
			if feed := c.ingest.keyFeed(); feed != nil {
				feed.Settle(c.key.pluginID, c.key.connection, typ)
			}
			return
		}
	})
}

// keysSure ends the wait of a type: a whole listing of it ended, or its keys were forgotten.
func (c *ingestConnection) keysSure(typ string) {
	c.unsureMu.Lock()
	defer c.unsureMu.Unlock()
	if sure := c.unsure[typ]; sure != nil {
		close(sure)
		delete(c.unsure, typ)
	}
}

// dispatch tells the sources of the holders that the index marked that what they select changed: each records those members again.
// It never waits, and it takes no lock but the leaf locks of the connection and of the sources.
func (c *ingestConnection) dispatch() {
	holders := c.index.Drain()
	for start := 0; start < len(holders); {
		end := start
		for end < len(holders) && holders[end].Type == holders[start].Type {
			end++
		}
		c.mu.Lock()
		source := c.sources[holders[start].Type]
		c.mu.Unlock()
		if source != nil {
			source.revisit(holders[start:end])
		}
		start = end
	}
}

// askRefused marks the types whose source ended refused, so that the next decision begins another source for each, and says whether there is any that was refused.
// One whose answer is still on its way is marked too: it is asked again if that answer is a refusal (see [ingestSource.finish]).
func (c *ingestConnection) askRefused() bool {
	refused := false
	for _, source := range c.running() {
		// Noted before the source is looked at: it says that it is parked before it reads the note, so that one of the two sees the other.
		if !source.following() {
			source.askedMeanwhile.Store(true)
		}
		if source.parked.Load() {
			source.askedAgain.Store(true)
		}
		// Also the successor of a refused one, which waits for its answer.
		refused = refused || source.refused.Load()
	}
	return refused
}

// wake asks the connection to decide again. It never waits.
func (c *ingestConnection) wake() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// revisionChanged says that a catalog of another revision than the planned one was read, and marks the plan outdated until a plan
// replaces it. It keeps every revision that is told, the planned one too, for the plan that is being made.
func (c *ingestConnection) revisionChanged(revision string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readOthers = c.readOthers || c.read != "" && c.read != revision
	c.read = revision
	changed := c.revision != "" && c.revision != revision
	if changed {
		c.outdated = true
		c.ingest.stateChangedOf(c.key)
	}
	return changed
}

// planOutdated says whether a catalog change was seen and no plan from it has been made since.
func (c *ingestConnection) planOutdated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outdated
}

// forgetEnvironments drops the handles the sink gave, so that they are asked for again.
func (c *ingestConnection) forgetEnvironments() {
	c.mu.Lock()
	clear(c.environments)
	c.mu.Unlock()
	c.wake()
}

// environmentHandles returns the handle of each environment the sink gave the connection, which is the environments that it has named and that the history has
// not forgotten.
func (c *ingestConnection) environmentHandles() []graphhistory.Environment {
	c.mu.Lock()
	defer c.mu.Unlock()
	handles := make([]graphhistory.Environment, 0, len(c.environments))
	for _, handle := range c.environments {
		handles = append(handles, handle)
	}
	return handles
}

// running returns the sources the connection holds.
func (c *ingestConnection) running() []*ingestSource {
	c.mu.Lock()
	defer c.mu.Unlock()
	sources := make([]*ingestSource, 0, len(c.sources))
	for _, source := range c.sources {
		sources = append(sources, source)
	}
	return sources
}

func (c *ingestConnection) run() {
	defer c.ingest.work.Done()
	defer c.ingest.ended(c)
	defer c.stopAll(graphhistory.ResetStopped)
	for {
		retry := c.reconcile()
		if !c.planned.Swap(true) {
			c.ingest.stateChangedOf(c.key)
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.poke:
		case <-retry:
		}
	}
}

// reconcile brings what the ingest follows of the connection in line with what should be recorded of it now, and with what should be kept of its keys. It returns
// a channel that fires when it should be tried again, or nil.
//
// A connection follows two sets of types: the types it records, while its recording is on, and the types that bear keys, while something takes their keys besides the history (the feed of the host's
// live key index). A connection left out of recording follows only the types that bear keys. Switching off the history as a whole ends both sets.
func (c *ingestConnection) reconcile() <-chan time.Time {
	g := c.ingest
	recording := g.settings.Enabled(c.key.pluginID, c.key.connection)
	indexing := g.keyFeed() != nil && g.settings.Active()
	if !recording && !indexing {
		c.stopAll(graphhistory.ResetStopped)
		return nil
	}
	if !recording {
		// What was recorded ends as it does when nothing is followed: the units it wrote are reset as stopped, and the types that bear keys go on for their keys alone.
		c.stopRecorded(graphhistory.ResetStopped)
	}
	c.mu.Lock()
	c.read, c.readOthers = "", false
	c.mu.Unlock()
	route := resourcev2.AccessRoute{Connection: c.key.connection}
	plan, err := g.loadPlan(c.ctx, c.key.pluginID, route)
	if err != nil {
		return c.retryLater("graph history could not plan a connection", err)
	}
	// The plugin may have taken long to answer. Nothing of a connection that is not recorded any more is named to the history or noted: the switch asked for the next decision.
	if recording && !g.settings.Enabled(c.key.pluginID, c.key.connection) {
		return nil
	}
	run := plan.running(recording, indexing)
	var environments map[string]graphhistory.Environment
	if recording {
		if environments, err = c.ensureEnvironments(run); err != nil {
			return c.retryLater("graph history could not name an environment", err)
		}
		c.noteDetails(run, environments)
	}
	c.sync(run, environments)
	g.ruleSet.send(g.ctx)
	return nil
}

// retryLater logs why a decision could not be made and says when to try again. A history that is gone ends the ingest.
func (c *ingestConnection) retryLater(message string, err error) <-chan time.Time {
	g := c.ingest
	switch {
	case c.ctx.Err() != nil:
		return nil
	case errors.Is(err, graphhistory.ErrClosed) || errors.Is(err, graphhistory.ErrUnavailable):
		g.fail(err)
		return nil
	}
	g.log.Warnw(c.ctx, message, "pluginID", c.key.pluginID, "connection_id", c.key.connection, "errorClass", telemetryutil.ErrorClass(err))
	return g.clock.After(graphIngestPlanRetry)
}

// planningReadKey marks the context of the read of a catalog that a plan is made from.
type planningReadKey struct{}

// loadPlan reads the catalog of a connection and the relationships its plugin declares, and decides what to record.
func (g *GraphIngest) loadPlan(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (ingestPlan, error) {
	var none ingestPlan
	c := g.ctrl
	ctx = context.WithValue(invocation.HostContext(ctx), planningReadKey{}, true)
	admission, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return none, err
	}
	if catalog.Coverage.Kind != readCoverageComplete {
		return none, errIngestCatalogIncomplete
	}
	provider, generation, work, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, &admission.catalogAdmission)
	if err != nil {
		return none, err
	}
	defer cleanup()
	features, err := c.providerFeatures(work, pluginID, provider)
	if err != nil {
		return none, err
	}
	declared := make(map[string][]resourcev2.RelationshipDescriptor, len(catalog.Types))
	if relations, ok := provider.(resourcev2.RelationshipProvider); ok && features.Has(resourcev2.FeatureRelationships) {
		for _, descriptor := range catalog.Types {
			admitted, admitErr := c.admit(work, "resource.GetRelationships", invocation.Target{Provider: pluginID, Connection: route.Connection, ResourceType: descriptor.Type, Object: "", Action: "", Scope: nil})
			if admitErr != nil {
				return none, admitErr
			}
			declarations, relationsErr := relations.GetRelationships(resourcev2.WithCatalogRevision(admitted, catalog.Revision), route, descriptor.Type)
			if relationsErr != nil {
				return none, relationsErr
			}
			if len(declarations) <= resourcev2.MaxRelationshipTargets {
				declared[descriptor.Type] = declarations
			}
		}
	}
	if currentErr := c.currentGeneration(work, pluginID, generation); currentErr != nil {
		return none, currentErr
	}
	declared, refused := graphextract.Admit(pluginID, declared)
	var refusedLinks []resourcev2.RelationshipType
	catalog.Types, refusedLinks = graphextract.AdmitLinks(pluginID, catalog.Types)
	plan := planIngest(catalog, declared, maxGraphIngestTypes)
	// Ask once per plan, and only when it could record link facts. A provider
	// that does not distinguish attributed edges must see the bare links
	// before deduplication and before the member digest is computed.
	for i := range plan.types {
		if len(plan.types[i].reader.Links.Facts) == 0 {
			continue
		}
		info, infoErr := g.sink.Info(ctx)
		if contextErr := ctx.Err(); contextErr != nil {
			return none, contextErr
		}
		if infoErr != nil {
			g.log.Warnw(ctx, "graph history left out link facts because its capabilities were unavailable", "pluginID", pluginID, "connection_id", route.Connection, "errorClass", telemetryutil.ErrorClass(infoErr))
		}
		if infoErr != nil || !info.Available || !info.EdgeAttributes {
			for j := range plan.types {
				plan.types[j].reader.Links.Facts = nil
			}
		}
		break
	}
	plan.refuse(refused)
	plan.refuse(refusedLinks)
	// A connection whose declarations the SDK refuses has no key: it is recorded with the host's connections all the same, and what it reaches is not told.
	policy := g.keyPolicy()
	keys, withheld, keysErr := connectionKeysOf(pluginID, catalog, policy, func() graphextract.KeyHasher { return policy.prepared(ctx, g.clock) })
	if keysErr != nil {
		g.log.Warnw(ctx, "graph history left out the keys of a connection whose declarations are not valid", "pluginID", pluginID, "connection_id", route.Connection, "errorClass", telemetryutil.ErrorClass(keysErr))
	}
	plan.connectionKeys, plan.keysWithheld = keys, withheld
	typeKeys, contribution, typeKeysErr := ingestKeysOf(pluginID, catalog, policy)
	if typeKeysErr != nil {
		return none, typeKeysErr
	}
	plan.bearKeys(catalog, typeKeys, contribution, maxGraphIngestTypes)
	// The admitted catalog names the provider, which need not be the plugin ID.
	// A change of provider must replace the old source even if its type is otherwise unchanged.
	for i := range plan.types {
		plan.types[i].target.Provider = catalog.Provider
	}
	return plan, nil
}

// ingestEnvironment is one environment of a connection: the fingerprints its types declare, and the handle the sink
// gave for them.
type ingestEnvironment struct {
	fingerprints []resourcev2.EnvironmentIdentity
	handle       graphhistory.Environment
}

// ensureEnvironments names the environments of the types of the plan to the sink, once for each: types that declare the
// same environment share one. It answers the handle of each type. An environment that is new to the connection is given its size cap before anything is
// written into it, and a connection that cannot have the cap given records nothing into the environment until it can: the plan is tried again, as when the
// sink does not take the environment.
func (c *ingestConnection) ensureEnvironments(plan ingestPlan) (map[string]graphhistory.Environment, error) {
	var groups []*ingestEnvironment
	member := make(map[string]*ingestEnvironment, len(plan.types))
	for _, t := range plan.types {
		var joined *ingestEnvironment
		for _, group := range groups {
			if resourcev2.SameEnvironment(group.fingerprints, t.environment) {
				joined = group
				break
			}
		}
		if joined == nil {
			joined = &ingestEnvironment{fingerprints: nil, handle: ""}
			groups = append(groups, joined)
		}
		joined.fingerprints = append(joined.fingerprints, t.environment...)
		member[t.typ] = joined
	}
	for _, group := range groups {
		spec := c.environmentSpec(group.fingerprints)
		if err := spec.Validate(); err != nil {
			return nil, err
		}
		key := fmt.Sprint(spec)
		c.mu.Lock()
		handle, known := c.environments[key]
		c.mu.Unlock()
		if !known {
			var err error
			if handle, err = c.ingest.sink.EnsureEnvironment(c.ctx, spec); err != nil {
				return nil, err
			}
			// The handle is held while the cap is given, so that a change of the limit that comes meanwhile gives its cap to this environment too.
			c.mu.Lock()
			c.environments[key] = handle
			c.mu.Unlock()
			if err = c.ingest.capEnvironment(c.ctx, handle); err != nil {
				c.mu.Lock()
				delete(c.environments, key)
				c.mu.Unlock()
				// An environment that the history does not hold, because it is being cleared, has no cap to give: it is named again when the clearing is
				// over, and no source writes into it before.
				if !errors.Is(err, graphhistory.ErrNotFound) {
					return nil, err
				}
			}
		}
		group.handle = handle
	}
	handles := make(map[string]graphhistory.Environment, len(member))
	for typ, group := range member {
		handles[typ] = group.handle
	}
	return handles, nil
}

// environmentSpec names an environment to the sink by the fingerprints its types declare (see [ingestFingerprints]). Its
// display name is the one the person gave the connection, as much of it as the history holds.
func (c *ingestConnection) environmentSpec(identities []resourcev2.EnvironmentIdentity) graphhistory.EnvironmentSpec {
	name := c.ingest.ctrl.displayedName(c.key.pluginID, c.key.connection, c.key.connection)
	return graphhistory.EnvironmentSpec{Fingerprints: ingestFingerprints(c.key.pluginID, identities), DisplayName: clampText(name, graphhistory.MaxNameBytes)}
}

// sync starts a source for each type of the plan that has none, and ends the sources of types that left the plan or
// whose plan changed. A type that is replaced is ended before its successor begins, so that a unit has one writer. A type whose history
// is being cleared has none: its source ends, and what it wrote is reset as stopped, and none begins until the clearing has ended and
// the connection decides again. No source that records begins once the recording of the connection is off, whenever the plan was made.
func (c *ingestConnection) sync(plan ingestPlan, environments map[string]graphhistory.Environment) {
	defer c.ingest.stateChangedOf(c.key)
	c.mu.Lock()
	// Of another catalog than the plan before it, or the first of the connection.
	revised, wasOutdated := c.revision != plan.revision, c.outdated
	// The plan is published with its rules in force, in one step: a connection that is read as planned adds no rule later, which a read takes as proof that nothing it did not join is linked.
	c.ingest.ruleSet.set(c.key, plan.contribution)
	c.revision, c.outdated = plan.revision, c.readOthers || c.read != "" && c.read != plan.revision
	if c.outdated {
		// The session that read the other catalog asked for a plan only if it was not the one that was in place then.
		c.wake()
	}
	c.plan, c.handles = plan, environments
	defer c.ingest.hostChangedFor(c.key.pluginID)
	held := make(map[string]*ingestSource, len(c.sources))
	for typ, source := range c.sources {
		held[typ] = source
	}
	c.mu.Unlock()
	if views := c.ingest.views.Load(); views != nil && (revised || wasOutdated) {
		// Once its sources are begun, below.
		defer views.connectionReady()
	}
	if wasOutdated {
		// A commit of what the connection's sources wrote may have been heard while the plan was outdated, when the connection observed nothing and the
		// notice reached nobody. A plan that keeps every source lists nothing again, and changes no type or scope, so nothing else tells the windows that
		// read the connection's data.
		c.ingest.stateChangedOf(c.key)
	}
	wanted := make(map[string]ingestType, len(plan.types)+len(plan.keyOnly))
	for _, t := range plan.types {
		wanted[t.typ] = t
	}
	for _, t := range plan.keyOnly {
		wanted[t.typ] = t
	}
	// The keys that a replaced source fed stay for the one that takes its place, and go when none does.
	left := make(map[string]*ingestSource)
	defer func() {
		for _, source := range left {
			source.forgetKeys()
		}
	}()
	for typ, source := range held {
		if c.ingest.clearing(environments[typ]) || c.ingest.clearing(source.env) {
			source.stop(graphhistory.ResetStopped)
			c.mu.Lock()
			delete(c.sources, typ)
			// What the source claimed has nothing left to close: the history holds none of it.
			delete(c.retired, typ)
			c.mu.Unlock()
			delete(wanted, typ)
			continue
		}
		next, keep := wanted[typ]
		if keep && (source.alive() || source.parked.Load()) && !source.askedAgain.Load() && source.ctx.Err() == nil && source.sameAs(next, environments[typ]) {
			delete(wanted, typ)
			continue
		}
		source.stop(graphhistory.ResetBindingChanged)
		// Of the same cluster or account alone: what the connection reached before is none of what it reaches now.
		if was, is := source.typ.environment, next.environment; keep && next.keys.declared() && (resourcev2.SameEnvironment(was, is) || reflect.DeepEqual(was, is)) {
			left[typ] = source
		} else {
			source.forgetKeys()
		}
		c.mu.Lock()
		delete(c.sources, typ)
		c.retired[typ] = ingestRetired(c.retired[typ], source, next, keep)
		c.mu.Unlock()
	}
	for typ, t := range wanted {
		if c.ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		// A source is registered only while its history is not being cleared, and one that records only while the connection is recorded.
		// A clearing and the switch end the sources they find registered: a choice that comes between the two is found by one or the other.
		if c.ingest.clearing(environments[typ]) || t.recorded() && !c.ingest.settings.Enabled(c.key.pluginID, c.key.connection) {
			c.mu.Unlock()
			continue
		}
		source := newIngestSource(c, t, environments[typ], plan.revision, c.retired[typ])
		if source.session == 0 {
			c.mu.Unlock()
			source.cancel()
			return
		}
		if old := held[typ]; old != nil && old.refused.Load() {
			// Asked again after a refusal: it stays refused until the source says otherwise.
			source.refused.Store(true)
		}
		source.succeeds = left[typ] != nil
		delete(left, typ)
		c.sources[typ] = source
		c.mu.Unlock()
		c.ingest.work.Add(1)
		go source.run()
	}
}

// sourceSession numbers a source only while its planner owns this connection. A reconnect can replace the planner before cancellation reaches it.
func (c *ingestConnection) sourceSession() uint64 {
	g := c.ingest
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.connections[c.key] != c || g.stopped || g.keys.off || c.ctx.Err() != nil {
		return 0
	}
	g.keys.sessions++
	return g.keys.sessions
}

// stopRecorded ends every source of the connection that records into the history, whatever the history, and waits until each has reset what it wrote. The sources of the types that are followed for their
// keys alone go on.
func (c *ingestConnection) stopRecorded(reason graphhistory.ResetReason) {
	c.mu.Lock()
	var ended []*ingestSource
	for typ, source := range c.sources {
		if source.typ.recorded() {
			ended = append(ended, source)
			delete(c.sources, typ)
		}
	}
	c.mu.Unlock()
	for _, source := range ended {
		source.stop(reason)
	}
	if len(ended) > 0 {
		c.ingest.stateChangedOf(c.key)
	}
}

// stopRecordingIn ends every source of the connection that records into the history, and waits until each has reset what it wrote.
func (c *ingestConnection) stopRecordingIn(environment graphhistory.Environment) {
	defer c.ingest.stateChangedOf(c.key)
	c.mu.Lock()
	var ended []*ingestSource
	for typ, source := range c.sources {
		if source.env == environment {
			ended = append(ended, source)
			delete(c.sources, typ)
			delete(c.retired, typ)
		}
	}
	c.mu.Unlock()
	for _, source := range ended {
		source.stop(graphhistory.ResetStopped)
	}
}

// ingestRetired returns the origins a type still claims after its source ended: the ones it claimed and the ones of an
// earlier source, less those the next plan of the type declares again.
func ingestRetired(earlier []string, ended *ingestSource, next ingestType, keep bool) []string {
	retired := append(slices.Clone(earlier), ended.origins...)
	if keep {
		now := next.origins()
		retired = slices.DeleteFunc(retired, func(origin string) bool { return slices.Contains(now, origin) })
	}
	slices.Sort(retired)
	retired = slices.Compact(retired)
	return retired[:min(len(retired), maxGraphIngestOrigins)]
}

// stopAll ends every source of the connection and waits for them to reset what they wrote.
func (c *ingestConnection) stopAll(reason graphhistory.ResetReason) {
	for _, source := range c.running() {
		source.stop(reason)
	}
	c.mu.Lock()
	clear(c.sources)
	c.plan, c.handles = ingestPlan{revision: "", types: nil, skipped: nil, unrecorded: nil, names: nil, connectionKeys: nil, keysWithheld: 0, keyOnly: nil, contribution: nil}, nil
	c.mu.Unlock()
	c.ingest.stateChangedOf(c.key)
	c.ingest.hostChangedFor(c.key.pluginID)
	// What the catalog of a connection that is not followed declares is no part of the rules in force.
	c.ingest.ruleSet.drop(c.key)
	c.ingest.ruleSet.send(c.ingest.ctx)
}

// sameAs reports whether the source follows the type as the plan describes it now.
func (s *ingestSource) sameAs(next ingestType, environment graphhistory.Environment) bool {
	return s.env == environment && reflect.DeepEqual(s.typ, next)
}

// noteDetails tells the record of the details how the connection is about to record each type, before the sources that do so
// are started or replaced. It must meet a type before the source that records it as the plugin now declares writes anything: a
// sensitive type it has no record of is asked of the history as of the instant it was met, and what the new source writes after
// that is not what the history held before. The instant is the sink's, which stamps the versions, and not the host's.
func (c *ingestConnection) noteDetails(plan ingestPlan, environments map[string]graphhistory.Environment) {
	if c.ingest.details == nil {
		return
	}
	seen := make([]detailsSeen, 0, len(plan.types))
	for _, t := range plan.types {
		seen = append(seen, detailsSeen{typ: t.typ, name: clampText(plan.names[t.typ], graphhistory.MaxNameBytes), environment: environments[t.typ], mode: t.details})
	}
	c.noting.Lock()
	defer c.noting.Unlock()
	// A connection that ended while it decided, as one does when a person removes it, tells the record nothing: the record forgot it, or is about to.
	if c.ctx.Err() != nil {
		return
	}
	c.ingest.details.observe(c.key.pluginID, c.key.connection, seen, c.ingest.recordedNow())
}

// recordedNow is the time the record is told that a plan changed at: what the clock of the sink reads, which stamps the versions of
// the history, so that what the record keeps of when it met a type, and since when a type records details again, compares with the
// instants of the versions whatever the clock of the host says. The clock of the host stands in when the sink cannot say.
func (g *GraphIngest) recordedNow() time.Time {
	if instant := g.sink.Clock(); instant != "" {
		if micros, err := instant.Micros(); err == nil {
			return time.UnixMicro(micros)
		}
	}
	return g.clock.Now()
}

// connectionRemoving says that a person is removing a connection: its sources end with what the plugin then says of a connection it no longer has,
// which is the end of the removal and no warning to write for each type the connection followed.
func (g *GraphIngest) connectionRemoving(pluginID, connection string) {
	if g == nil {
		return
	}
	if held := g.connection(pluginID, connection); held != nil {
		held.removing.Store(true)
	}
}

// connectionKept says that the removal failed: the connection is as it was, and what ends its sources is something to warn of again.
func (g *GraphIngest) connectionKept(pluginID, connection string) {
	if g == nil {
		return
	}
	if held := g.connection(pluginID, connection); held != nil {
		held.removing.Store(false)
	}
}

// connectionRemoved says that a person removed a connection, and what it was called: the record forgets it, so that no question names it, and keeps the
// histories it recorded into, listed under that name, for as long as they are there to clear. One line says that the ingest stopped following it, at the level of
// what happened: a person's choice, and said once the removal is known to have succeeded.
func (g *GraphIngest) connectionRemoved(pluginID, connection, name string) {
	if g == nil {
		return
	}
	if views := g.views.Load(); views != nil {
		views.connectionRemoved(pluginID, connection)
	}
	// A removed connection is not connected: the work of the ingest for it ends. A decision of it that is under way finishes with the record before it is
	// forgotten, or finds the connection ended and writes nothing (see noteDetails), so nothing it decides after the removal takes the connection back.
	held := g.connectionStopped(pluginID, connection)
	if held != nil {
		g.log.Infow(context.Background(), "graph history stopped following a connection that was removed", "pluginID", pluginID, "connectionID", connection)
		held.noting.Lock()
		defer held.noting.Unlock()
	}
	g.details.forget(pluginID, connection, name, g.clock.Now())
}

// sendsDetailsIn reports whether a source of any connection records the details of a type in a history, as of the plan it was started
// from. Two connections to the same cluster record into the same history, so a removal waits for all of them. A type that a connection does
// not follow, and a connection that is not connected, send none.
func (g *GraphIngest) sendsDetailsIn(environment graphhistory.Environment, typ string) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	held := make([]*ingestConnection, 0, len(g.connections))
	for _, connection := range g.connections {
		held = append(held, connection)
	}
	g.mu.Unlock()
	for _, connection := range held {
		_, _, sources := connection.decided()
		if source := sources[typ]; source != nil && source.env == environment && source.typ.details != GraphHistoryDetailsSensitive {
			return true
		}
	}
	return false
}
