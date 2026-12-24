package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Lineage and release membership must resolve whatever views are open. Every
// source session names the controller types its members link to, and a session
// that reads a connection names the connection's release types (types that
// declare "member" links). The demand keeps one source of each named type open
// for each owner that reads the session, as that owner, through the ordinary
// source acquisition and boundary, and releases it when no session the owner
// reads names it any more. A session is shared by the owners of an audience, but
// what each of them may read is its own: the host is asked about the owner's own
// principal, and an owner that is refused a type is not held a source of it open
// because another owner of the session may read it. A demanded source is
// scoped like the session that names it: controllers and releases live where
// the resources they control do, so a view of one namespace demands that
// namespace's owners and asks a person restricted to it for nothing more. A
// demanded source shares the session of an identical view, so a type a window
// already reads costs nothing.

// visualDemandRefresh re-reads a snapshot-only demanded source (releases have no
// live updates) while no view reads it.
const visualDemandRefresh = time.Minute

// visualDemandRetry is when a session whose route catalog could not be read is
// reconciled again; its held demands stay meanwhile.
const visualDemandRetry = 5 * time.Second

const demandOperation = viewdata.OperationOpen

// demandKey names one demanded source: a type read for one owner on one
// route, in one scope (the canonical JSON of the scope).
type demandKey struct {
	owner      string
	plugin     string
	connection string
	typ        string
	scope      string
}

type demandEntry struct {
	refs     int
	interest *sourceInterest
	opening  bool
	// refreshing is the session whose refresh this entry counts in (a snapshot-only source), nil for a source that follows.
	refreshing *sourceSession
}

// demandInterestKey marks the context of an interest that keeps a linked source open.
type demandInterestKey struct{}

// skipVisualDemandKey marks an interest that needs facts but does not display rows. A linked source opened for a real reader still follows links itself, even
// when that reader joined a snapshot opened first by the one-off read.
type skipVisualDemandKey struct{}

func (i *sourceInterest) wantsVisualDemand() bool {
	return i.demand || i.ctx.Value(skipVisualDemandKey{}) == nil
}

// demandRefresher re-reads one snapshot-only linked source: one timer for the session, however many owners keep it open.
type demandRefresher struct {
	timer  *time.Timer
	owners int
}

// demandWant is what a demanded source is opened with: the scope of the type,
// and the context of the owner it is read for, which carries the owner's
// principal.
type demandWant struct {
	scope resourcev2.QueryScope
	base  context.Context
}

// demandName is one type a session names, with the scope it is demanded in: the session's own.
type demandName struct {
	typ     string
	scope   resourcev2.QueryScope
	encoded string // the canonical JSON of the scope
}

// demandWork says what a queued session is to be reconciled for.
type demandWork uint8

const (
	// demandNames: what the session names may have changed (its members' links, its first membership, its end, a retry). It takes the catalog of its route.
	demandNames demandWork = 1 << iota
	// demandReaders: an owner joined or left the session. What it names is what it named, so moving what is held takes no read of the plugin: a window that closes
	// costs the plugin nothing.
	demandReaders
)

type visualDemand struct {
	c        *controller
	retry    time.Duration
	mu       sync.Mutex
	entries  map[demandKey]*demandEntry
	sessions map[*sourceSession]map[demandKey]bool
	names    map[*sourceSession][]demandName // what each session named when it was last reconciled
	// refreshers re-read the snapshot-only sources that no view reads, one for each source session.
	refreshers map[*sourceSession]*demandRefresher
	retries    map[*sourceSession]*time.Timer
	dirty      []*sourceSession
	queued     map[*sourceSession]demandWork
	running    bool
	stopped    bool
}

func newVisualDemand(c *controller) *visualDemand {
	return &visualDemand{c: c, retry: visualDemandRetry, mu: sync.Mutex{}, entries: map[demandKey]*demandEntry{}, sessions: map[*sourceSession]map[demandKey]bool{},
		names: map[*sourceSession][]demandName{}, refreshers: map[*sourceSession]*demandRefresher{}, retries: map[*sourceSession]*time.Timer{}, dirty: nil, queued: map[*sourceSession]demandWork{}, running: false, stopped: false}
}

// visualLinkDeltaLocked counts the controller types a member's links name as
// it replaces old (session lock held).
func (s *sourceSession) visualLinkDeltaLocked(existed bool, old sourceMember, next *sourceMember) {
	var before, after *derived.FactSet
	if existed {
		before = old.facts
	}
	if next != nil {
		after = next.facts
	}
	s.visualFactsDeltaLocked(before, after)
}

func (s *sourceSession) visualFactsDeltaLocked(before, after *derived.FactSet) {
	if s.visuals != nil && before != after {
		s.countVisualLinks(before, -1)
		s.countVisualLinks(after, 1)
	}
}

func (s *sourceSession) countVisualLinks(facts *derived.FactSet, delta int) {
	for _, link := range facts.Links() {
		if link.Relation != resourcev2.LinkRelationOwns || link.Direction != resourcev2.EdgeIncoming || link.Target.Provider != s.target.Provider || link.Target.Type == s.target.Type {
			continue
		}
		if s.visualLinks == nil {
			s.visualLinks = map[string]int{}
		}
		count := s.visualLinks[link.Target.Type] + delta
		if count <= 0 {
			delete(s.visualLinks, link.Target.Type)
			s.visualLinksChanged = true
		} else {
			if count == delta {
				s.visualLinksChanged = true
			}
			s.visualLinks[link.Target.Type] = count
		}
	}
}

// observe queues a session whose named types may have changed, or that has
// not been seen yet (session lock held; never blocks).
func (vd *visualDemand) observe(s *sourceSession) {
	if vd == nil || (!s.visualLinksChanged && s.visualDemandSeen) {
		return
	}
	s.visualLinksChanged, s.visualDemandSeen = false, true
	vd.enqueue(s, demandNames)
}

// readersChanged queues a session an owner joined or left, so that the owner's
// demands are opened, or released with it (session or coordinator lock held;
// never blocks).
func (vd *visualDemand) readersChanged(s *sourceSession) {
	if vd == nil {
		return
	}
	vd.enqueue(s, demandReaders)
}

// forget queues a session whose membership ended (session lock held).
func (vd *visualDemand) forget(s *sourceSession) {
	if vd == nil {
		return
	}
	clear(s.visualLinks)
	s.visualLinksChanged = false
	vd.enqueue(s, demandNames)
}

func (vd *visualDemand) enqueue(s *sourceSession, work demandWork) {
	vd.mu.Lock()
	defer vd.mu.Unlock()
	if vd.stopped {
		return
	}
	if pending, queued := vd.queued[s]; queued {
		vd.queued[s] = pending | work
		return
	}
	vd.queued[s] = work
	vd.dirty = append(vd.dirty, s)
	if !vd.running {
		vd.running = true
		go vd.run()
	}
}

// retryLater reconciles s again after visualDemandRetry, once.
func (vd *visualDemand) retryLater(s *sourceSession) {
	vd.mu.Lock()
	defer vd.mu.Unlock()
	if vd.stopped || vd.retries[s] != nil {
		return
	}
	vd.retries[s] = time.AfterFunc(vd.retry, func() {
		vd.mu.Lock()
		delete(vd.retries, s)
		vd.mu.Unlock()
		vd.enqueue(s, demandNames)
	})
}

func (vd *visualDemand) stop() {
	if vd == nil {
		return
	}
	vd.mu.Lock()
	vd.stopped = true
	var held []*sourceInterest
	for key, entry := range vd.entries {
		if entry.interest != nil {
			held = append(held, entry.interest)
		}
		delete(vd.entries, key)
	}
	for s, refresher := range vd.refreshers {
		refresher.timer.Stop()
		delete(vd.refreshers, s)
	}
	for s, timer := range vd.retries {
		timer.Stop()
		delete(vd.retries, s)
	}
	vd.mu.Unlock()
	vd.c.sources.releaseInterests(held)
}

func (vd *visualDemand) run() {
	for {
		vd.mu.Lock()
		if vd.stopped || len(vd.dirty) == 0 {
			vd.running = false
			vd.mu.Unlock()
			return
		}
		s := vd.dirty[0]
		vd.dirty = vd.dirty[1:]
		work := vd.queued[s]
		delete(vd.queued, s)
		vd.mu.Unlock()
		vd.reconcile(s, work)
	}
}

// reconcile moves one session's demands to what it names now. When the route
// catalog cannot be read, the session keeps what it holds and is reconciled
// again later.
func (vd *visualDemand) reconcile(s *sourceSession, work demandWork) {
	subject := demandSubjectOf(s)
	if subject.unseen && !subject.closed {
		return // observe queues the session when it commits its first membership
	}
	var names []demandName // none once closed
	if !subject.closed {
		var err error
		if names, err = vd.namesOf(s, subject, work); err != nil {
			vd.retryLater(s)
			return
		}
	}
	desired := demandWants(subject, names)
	vd.mu.Lock()
	if vd.stopped {
		vd.mu.Unlock()
		return
	}
	if subject.closed {
		if timer := vd.retries[s]; timer != nil {
			timer.Stop()
			delete(vd.retries, s)
		}
		delete(vd.names, s)
	} else {
		vd.names[s] = names
	}
	acquire, released := vd.moveLocked(s, desired)
	vd.mu.Unlock()
	vd.c.sources.releaseInterests(released)
	for _, key := range acquire {
		vd.acquire(key, desired[key])
	}
}

// demandSubject is what reconcile reads of a session under its lock.
type demandSubject struct {
	closed bool
	unseen bool            // no membership has been committed yet
	base   context.Context // the session's own, to read its route's catalog; nil once closed
	// readers are the owners that need linked sources; none once closed.
	readers  []demandReader
	plugin   string
	route    resourcev2.AccessRoute
	provider string
	own      string
	scope    resourcev2.QueryScope
	linked   []string
	release  bool // the session reads a release type
}

// demandReader is an owner that reads a session, with the context its demands are opened under: the context of the owner's first interest, whose principal is the
// owner's, without the observation the call that made the interest was pinned to, and without its cancellation.
type demandReader struct {
	owner string
	base  context.Context
}

func demandSubjectOf(s *sourceSession) demandSubject {
	s.mu.Lock()
	defer s.mu.Unlock()
	subject := demandSubject{closed: s.closed, unseen: !s.visualDemandSeen, base: nil, readers: nil, plugin: s.pluginID, route: s.target.Route,
		provider: s.target.Provider, own: s.target.Type, scope: s.target.Scope, linked: make([]string, 0, len(s.visualLinks)), release: false}
	for typ := range s.visualLinks {
		subject.linked = append(subject.linked, typ)
	}
	if !subject.closed {
		subject.base = context.WithoutCancel(s.ctx)
		binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
		subject.release = slices.Contains(binding.Descriptor.Links, resourcev2.LinkRelationMemberOf)
		owners := s.ownerSet()
		subject.readers = make([]demandReader, 0, len(owners))
		for owner, held := range owners {
			if held.visualReaders > 0 {
				subject.readers = append(subject.readers, demandReader{owner: owner, base: context.WithValue(context.WithoutCancel(held.ctx), observationKey{}, nil)})
			}
		}
		// No reader needs links: release any demands without asking for the catalog. A new reader queues the session again.
		subject.closed = len(subject.readers) == 0
	}
	return subject
}

// namesOf is what an open session names: from the catalog of its route when what it names may have changed, and otherwise what it named when it was last reconciled,
// which an owner that joins or leaves does not change.
func (vd *visualDemand) namesOf(s *sourceSession, subject demandSubject, work demandWork) ([]demandName, error) {
	if work&demandNames == 0 {
		vd.mu.Lock()
		names, named := vd.names[s]
		vd.mu.Unlock()
		if named {
			return names, nil
		}
	}
	return vd.named(subject)
}

// demandWants is every demand an open session names, for each owner that reads it.
func demandWants(subject demandSubject, names []demandName) map[demandKey]demandWant {
	wants := make(map[demandKey]demandWant, len(names)*len(subject.readers))
	for _, name := range names {
		for _, reader := range subject.readers {
			wants[demandKey{owner: reader.owner, plugin: subject.plugin, connection: subject.route.Connection, typ: name.typ, scope: name.encoded}] = demandWant{scope: name.scope, base: reader.base}
		}
	}
	return wants
}

// named is every type an open session names: each type of its route's catalog
// its members link to and, unless it reads a release type itself, each release
// type, scoped like the session.
func (vd *visualDemand) named(subject demandSubject) ([]demandName, error) {
	_, catalog, err := vd.c.routeCatalog(subject.base, subject.plugin, subject.route)
	if err != nil {
		return nil, err
	}
	var names []demandName
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		if catalog.Provider != subject.provider || descriptor.Type == subject.own ||
			(!slices.Contains(subject.linked, descriptor.Type) && (subject.release || !slices.Contains(descriptor.Links, resourcev2.LinkRelationMemberOf))) {
			continue
		}
		demanded, scopeErr := demandScope(*descriptor, subject.scope)
		if scopeErr != nil {
			continue
		}
		encoded, _ := json.Marshal(demanded) // strings and string slices only
		names = append(names, demandName{typ: descriptor.Type, scope: demanded, encoded: string(encoded)})
	}
	return names, nil
}

// moveLocked moves a session's held demands to desired. It returns the keys
// whose source must open and the interests no session demands any more.
func (vd *visualDemand) moveLocked(s *sourceSession, desired map[demandKey]demandWant) ([]demandKey, []*sourceInterest) {
	held := vd.sessions[s]
	var acquire []demandKey
	var released []*sourceInterest
	for key := range held {
		if _, kept := desired[key]; !kept {
			if interest := vd.unref(key); interest != nil {
				released = append(released, interest)
			}
		}
	}
	keys := make(map[demandKey]bool, len(desired))
	for key := range desired {
		keys[key] = true
		if !held[key] && vd.ref(key) {
			acquire = append(acquire, key)
		}
	}
	if len(keys) == 0 {
		delete(vd.sessions, s)
	} else {
		vd.sessions[s] = keys
	}
	return acquire, released
}

// ref adds one reference and reports whether the source must open: a demand
// whose source did not open is tried again when a session names it anew.
func (vd *visualDemand) ref(key demandKey) bool {
	entry := vd.entries[key]
	if entry == nil {
		entry = &demandEntry{refs: 0, interest: nil, opening: false, refreshing: nil}
		vd.entries[key] = entry
	}
	entry.refs++
	if entry.interest != nil || entry.opening {
		return false
	}
	entry.opening = true
	return true
}

// demandScope scopes a demanded type like the session that names it: each of
// the type's query dimensions the session constrains keeps the session's
// constraint (values sorted), the others are any.
func demandScope(descriptor resourcev2.ResourceType, session resourcev2.QueryScope) (resourcev2.QueryScope, error) {
	var supplied resourcev2.QueryScope
	for _, constraint := range session {
		if constraint.Match == resourcev2.ScopeAny || !slices.ContainsFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool {
			return d.Name == constraint.Dimension
		}) {
			continue
		}
		if constraint.Values != nil {
			values := slices.Clone(*constraint.Values)
			slices.Sort(values)
			constraint.Values = &values
		}
		supplied = append(supplied, constraint)
	}
	return normalizeQueryScope(descriptor, supplied)
}

// unref drops one reference and returns the interest to release at zero.
func (vd *visualDemand) unref(key demandKey) *sourceInterest {
	entry := vd.entries[key]
	if entry == nil {
		return nil
	}
	if entry.refs--; entry.refs > 0 {
		return nil
	}
	delete(vd.entries, key)
	vd.releaseRefreshLocked(entry)
	return entry.interest
}

// holdRefreshLocked counts the entry among the owners of the session's refresh, and starts the one timer with the first.
func (vd *visualDemand) holdRefreshLocked(entry *demandEntry, s *sourceSession) {
	refresher := vd.refreshers[s]
	if refresher == nil {
		refresher = &demandRefresher{timer: time.AfterFunc(visualDemandRefresh, func() { vd.refresh(s) }), owners: 0}
		vd.refreshers[s] = refresher
	}
	refresher.owners++
	entry.refreshing = s
}

// releaseRefreshLocked takes the entry out of the owners of the session's refresh, and stops the timer with the last.
func (vd *visualDemand) releaseRefreshLocked(entry *demandEntry) {
	s := entry.refreshing
	if s == nil {
		return
	}
	entry.refreshing = nil
	if refresher := vd.refreshers[s]; refresher != nil {
		if refresher.owners--; refresher.owners <= 0 {
			refresher.timer.Stop()
			delete(vd.refreshers, s)
		}
	}
}

// retired lets go of the entries whose interests were retired with their owner, which the host refuses: the source is no longer kept open for that owner, and is
// tried again when a session names it anew (session, coordinator locks held).
func (vd *visualDemand) retired(interests []*sourceInterest) {
	if vd == nil {
		return
	}
	vd.mu.Lock()
	defer vd.mu.Unlock()
	for _, entry := range vd.entries {
		if entry.interest != nil && slices.Contains(interests, entry.interest) {
			entry.interest = nil
			vd.releaseRefreshLocked(entry)
		}
	}
}

// acquire opens the demanded source for the key's owner, through the same
// boundary and acquisition a view uses.
func (vd *visualDemand) acquire(key demandKey, want demandWant) {
	interest, err := vd.open(want.base, key, want.scope)
	snapshot := false
	if interest != nil {
		s := interest.session
		s.mu.Lock()
		snapshot = s.mode == resourcev2.SourceModeSnapshot
		s.mu.Unlock()
	}
	vd.mu.Lock()
	entry := vd.entries[key]
	if entry != nil {
		entry.opening = false
	}
	if interest != nil && interest.retired.Load() {
		// The owner was retired as the source opened: it is not kept open for it.
		vd.mu.Unlock()
		return
	}
	if entry == nil || entry.refs == 0 || entry.interest != nil || vd.stopped {
		vd.mu.Unlock()
		vd.c.sources.releaseInterest(interest)
		return
	}
	if err != nil {
		vd.mu.Unlock()
		if logger := vd.c.logger; logger != nil {
			logger.Debugw(context.Background(), "visual demand could not open a source",
				"pluginID", key.plugin, "connectionID", key.connection, "resourceType", key.typ, "errorClass", telemetryutil.ErrorClass(err))
		}
		return
	}
	entry.interest = interest
	if snapshot {
		vd.holdRefreshLocked(entry, interest.session)
	}
	vd.mu.Unlock()
}

func (vd *visualDemand) open(base context.Context, key demandKey, scope resourcev2.QueryScope) (*sourceInterest, error) {
	if base == nil {
		return nil, resourcev2.NewError("CANCELLED", "The naming session closed.")
	}
	route := resourcev2.AccessRoute{Connection: key.connection}
	admission, catalog, err := vd.c.routeCatalog(base, key.plugin, route)
	if err != nil {
		return nil, err
	}
	var descriptor *resourcev2.ResourceType
	for i := range catalog.Types {
		if catalog.Types[i].Type == key.typ {
			descriptor = &catalog.Types[i]
			break
		}
	}
	if descriptor == nil || len(descriptor.Representations) == 0 {
		return nil, resourcev2.NewError("UNSUPPORTED", "The type is not readable on this route.")
	}
	representation := descriptor.DefaultRepresentation
	if representation == "" {
		representation = descriptor.Representations[0].ID
	}
	authority, err := vd.c.resolveAuthority(base, key.plugin, route, catalog, admission, key.typ)
	if err != nil {
		return nil, err
	}
	target := resourcev2.ReadTarget{Route: route, Provider: catalog.Provider, Authority: authority.Authority, Type: key.typ,
		Representation: representation, Scope: scope}
	admitted, err := vd.c.admit(context.WithValue(base, demandInterestKey{}, true), demandOperation, readTarget(key.plugin, target))
	if err != nil {
		return nil, err
	}
	return vd.c.sources.acquire(admitted, key.plugin, target, "ifSupported")
}

// refresh re-reads a snapshot-only linked source that no view reads, for the owners that keep it open and that the host still admits: each is asked again before the
// source is read, and the ones it refuses are retired. A source that no owner is left to keep open closes.
func (vd *visualDemand) refresh(s *sourceSession) {
	vd.mu.Lock()
	refresher := vd.refreshers[s]
	if refresher == nil || vd.stopped {
		vd.mu.Unlock()
		return
	}
	refresher.timer = time.AfterFunc(visualDemandRefresh, func() { vd.refresh(s) })
	vd.mu.Unlock()
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if len(s.views) != 0 {
		return
	}
	for _, held := range s.ownerSet() {
		if held.demands > 0 {
			_ = s.refreshBoundLocked(s.ctx)
			return
		}
	}
}
