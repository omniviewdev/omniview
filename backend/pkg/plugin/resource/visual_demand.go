package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Lineage and release membership must resolve whatever views are open. Every
// source session names the controller types its members link to, and a session
// that reads a connection names the connection's release types (types that
// declare "member" links). The demand keeps one source of each named type open
// for the same principal, through the ordinary source acquisition and boundary,
// and releases it when no session names it any more. A demanded source is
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

const demandOperation = "resource.OpenSourceView"

// demandKey names one demanded source: a type read for one principal on one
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
	timer    *time.Timer
}

type visualDemand struct {
	c        *controller
	retry    time.Duration
	mu       sync.Mutex
	entries  map[demandKey]*demandEntry
	sessions map[*sourceSession]map[demandKey]bool
	retries  map[*sourceSession]*time.Timer
	dirty    []*sourceSession
	queued   map[*sourceSession]bool
	running  bool
	stopped  bool
}

func newVisualDemand(c *controller) *visualDemand {
	return &visualDemand{c: c, retry: visualDemandRetry, entries: map[demandKey]*demandEntry{}, sessions: map[*sourceSession]map[demandKey]bool{},
		retries: map[*sourceSession]*time.Timer{}, queued: map[*sourceSession]bool{}}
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
		if link.Relation != resourcev2.LinkRelationController || link.Target.Provider != s.target.Provider || link.Target.Type == s.target.Type {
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
	vd.enqueue(s)
}

// forget queues a session whose membership ended (session lock held).
func (vd *visualDemand) forget(s *sourceSession) {
	if vd == nil {
		return
	}
	clear(s.visualLinks)
	s.visualLinksChanged = false
	vd.enqueue(s)
}

func (vd *visualDemand) enqueue(s *sourceSession) {
	vd.mu.Lock()
	defer vd.mu.Unlock()
	if vd.stopped || vd.queued[s] {
		return
	}
	vd.queued[s] = true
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
		vd.enqueue(s)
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
		if entry.timer != nil {
			entry.timer.Stop()
		}
		if entry.interest != nil {
			held = append(held, entry.interest)
		}
		delete(vd.entries, key)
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
		delete(vd.queued, s)
		vd.mu.Unlock()
		vd.reconcile(s)
	}
}

// reconcile moves one session's demands to what it names now. When the route
// catalog cannot be read, the session keeps what it holds and is reconciled
// again later.
func (vd *visualDemand) reconcile(s *sourceSession) {
	s.mu.Lock()
	closed := s.closed
	owner, plugin, route, provider, own, scope := s.owner, s.pluginID, s.target.Route, s.target.Provider, s.target.Type, s.target.Scope
	linked := make([]string, 0, len(s.visualLinks))
	for typ := range s.visualLinks {
		linked = append(linked, typ)
	}
	var base context.Context
	release := false
	if !closed {
		base = context.WithoutCancel(s.ctx)
		binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
		release = slices.Contains(binding.Descriptor.Links, resourcev2.LinkRelationMember)
	}
	s.mu.Unlock()
	desired := map[demandKey]resourcev2.QueryScope{}
	if !closed {
		_, catalog, err := vd.c.routeCatalog(base, plugin, route)
		if err != nil {
			vd.retryLater(s)
			return
		}
		for i := range catalog.Types {
			descriptor := &catalog.Types[i]
			if catalog.Provider != provider || descriptor.Type == own ||
				(!slices.Contains(linked, descriptor.Type) && (release || !slices.Contains(descriptor.Links, resourcev2.LinkRelationMember))) {
				continue
			}
			demanded, err := demandScope(*descriptor, scope)
			if err != nil {
				continue
			}
			encoded, _ := json.Marshal(demanded) // strings and string slices only
			desired[demandKey{owner: owner, plugin: plugin, connection: route.Connection, typ: descriptor.Type, scope: string(encoded)}] = demanded
		}
	}
	vd.mu.Lock()
	if vd.stopped {
		vd.mu.Unlock()
		return
	}
	if closed {
		if timer := vd.retries[s]; timer != nil {
			timer.Stop()
			delete(vd.retries, s)
		}
	}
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
		if held[key] {
			continue
		}
		entry := vd.entries[key]
		if entry == nil {
			entry = &demandEntry{}
			vd.entries[key] = entry
		}
		// A demand whose source did not open is tried again when a session names it anew.
		if entry.refs++; entry.interest == nil && !entry.opening {
			entry.opening = true
			acquire = append(acquire, key)
		}
	}
	if len(keys) == 0 {
		delete(vd.sessions, s)
	} else {
		vd.sessions[s] = keys
	}
	vd.mu.Unlock()
	vd.c.sources.releaseInterests(released)
	for _, key := range acquire {
		vd.acquire(base, key, desired[key])
	}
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
	if entry.timer != nil {
		entry.timer.Stop()
	}
	return entry.interest
}

// acquire opens the demanded source for the key's principal, through the same
// boundary and acquisition a view uses.
func (vd *visualDemand) acquire(base context.Context, key demandKey, scope resourcev2.QueryScope) {
	interest, err := vd.open(base, key, scope)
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
		entry.timer = time.AfterFunc(visualDemandRefresh, func() { vd.refresh(key, interest) })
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
	admitted, err := vd.c.admit(base, demandOperation, readTarget(key.plugin, target))
	if err != nil {
		return nil, err
	}
	return vd.c.sources.acquire(admitted, key.plugin, target, "ifSupported")
}

// refresh re-reads a snapshot-only demanded source no view reads.
func (vd *visualDemand) refresh(key demandKey, interest *sourceInterest) {
	vd.mu.Lock()
	entry := vd.entries[key]
	if entry == nil || entry.interest != interest || vd.stopped {
		vd.mu.Unlock()
		return
	}
	entry.timer = time.AfterFunc(visualDemandRefresh, func() { vd.refresh(key, interest) })
	vd.mu.Unlock()
	s := interest.session
	s.mu.Lock()
	idle := len(s.views) == 0 && !s.closed
	s.mu.Unlock()
	if idle {
		s.refresh()
	}
}
