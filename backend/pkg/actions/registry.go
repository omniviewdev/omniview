package actions

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	registryCatalogLimit = 64
	registryTypeLimit    = 512
	registryLoadLimit    = 64
	registryFreshness    = 30 * time.Second
	registryLoadTimeout  = 15 * time.Second
)

var (
	errRegistryChanged = resourcev2.NewError(actionResetRequired, "Action catalog changed; acquire a fresh observation.")
	errRegistryExpired = resourcev2.NewError(actionResetRequired, "Action catalog observation expired.")
)

// Source is an acquired provider and its native admission fences. Callbacks use
// the supplied context, not Context's cancellation: a committed stream owns
// its context while retaining the original session and invocation values.
type Source struct {
	Context   context.Context
	Lifetime  context.Context
	Provider  any
	Stamp     func(context.Context) (Stamp, error)
	Load      func(context.Context, string) (Catalog, error)
	Verify    func(context.Context, Catalog) error
	Current   func(context.Context) error
	Discovery bool // Retained discovery may list, but never warms execution or resolves a run.
}

// Stamp identifies an observation, including revision and authority ABA within
// one generation and route epoch. Generation is the provider's lifetime context.
type Stamp struct {
	Generation       context.Context
	Epoch            uint64
	Changes          uint64
	AuthorityChanges uint64
	Revision         string
	Binding          string
}

// Catalog is the route metadata admitted by Source.Load. Source.Verify only
// receives its provider, revision, digest and stamp; it never borrows cached
// containers. The digest can also fence a caller's retained observation.
type Catalog struct {
	Resource    resourcev2.Catalog
	Authorities map[string]string
	Stamp       Stamp
	Digest      [32]byte
}

// Plan owns the request and type evidence of one admitted execution. Check is
// the pre-dispatch fence. Verify checks native currentness after dispatch;
// metadata aging must not hide an actual terminal result. Invalidate retires
// the matching route snapshot after the provider rejects its evidence.
type Plan struct {
	Context context.Context
	Request resourcev2.ActionRequest
	Type    resourcev2.ResourceType
	// sharedNames are the types of the route's catalog that are shown under the name of another, read once for the catalog and only when asked.
	sharedNames        func() map[string]bool
	PreparedActions    bool
	ActionCancellation bool
	ActionPreview      bool
	ActionAccess       bool
	Check              func(context.Context) error
	Verify             func(context.Context) error
	Invalidate         func()
	observation        ActionObservation
}

// TypeNameShared says that another type of the route's catalog is shown under the name of Type. Only a question about a type
// says its name, so only a type's action looks at the names of the others, and only when the question is made: a lookup does not.
func (p *Plan) TypeNameShared() bool {
	return p.Request.TypeTarget != nil && p.sharedNames != nil && p.sharedNames()[p.Type.Type]
}

func (p *Plan) requireObservation(approved ActionObservation) {
	check, admitted, id := p.Check, p.observation, p.Request.Action
	p.Check = func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			return err
		}
		return approved.checkAgainst(admitted, id)
	}
}

type registryRoute struct {
	plugin string
	route  resourcev2.AccessRoute
	owner  invocation.Principal
	// borrowed says the route is another plugin's connection that this plugin borrows (see delegation.go). No catalog of
	// this plugin holds it, so such a route has a plugin's catalog, as a plugin action has, and a cache of its own.
	borrowed bool
}

type registryType struct {
	registryRoute
	typ string
}

type registryCatalog struct {
	registryRoute
	stamp Stamp
}

type registryEntry struct {
	registryCatalog
	typ     string
	version uint64 // Zero for route catalog flights; nonzero for type observations.
}

type catalogSnapshot struct {
	value  Catalog
	byType map[string]int
	// sharedNames are [SharedTypeNames] of the value's types, which reads every name of the catalog.
	sharedNames func() map[string]bool
	version     uint64
	expires     time.Time
}

type actionFeatures struct {
	prepared     bool
	cancellation bool
	streaming    bool
	preview      bool
	access       bool
}

type descriptorSnapshot struct {
	list        []sdkaction.Descriptor
	byID        map[string]int
	expires     time.Time
	features    actionFeatures
	observation ActionObservation
}

type registryFlight struct {
	done  chan struct{}
	err   error // Published by closing done, never modified afterward.
	retry bool  // The leader's call ended or its own observation failed.
}

// CatalogCallerError marks a caller's pin or retained observation failure.
// It preserves the original error, but other callers must admit independently.
func CatalogCallerError(err error) error { return catalogCallerError{err} }

type catalogCallerError struct{ error }

func (err catalogCallerError) Unwrap() error { return err.error }

// Registry keeps bounded, immutable observations. The mutex protects cache
// membership and flight publication, never provider work or source callbacks.
type Registry struct {
	mu           sync.Mutex
	catalogs     map[registryCatalog]*catalogSnapshot
	descriptors  map[registryEntry]*descriptorSnapshot
	observations map[descriptorEvidenceKey]*descriptorEvidenceSlot
	flights      map[registryEntry]*registryFlight
	loading      int
	version      uint64
	now          func() time.Time
	previewKey   func() []byte
	// log is the host's, nil in a registry of its own.
	log hostLog
}

func NewRegistry() *Registry {
	return &Registry{
		mu:           sync.Mutex{},
		catalogs:     make(map[registryCatalog]*catalogSnapshot),
		descriptors:  make(map[registryEntry]*descriptorSnapshot),
		observations: make(map[descriptorEvidenceKey]*descriptorEvidenceSlot),
		flights:      make(map[registryEntry]*registryFlight),
		loading:      0,
		version:      0,
		now:          time.Now,
		previewKey:   sync.OnceValue(newPreviewKey),
		log:          nil,
	}
}

// Invalidate retires cached and loading observations for a route, or for all
// routes of a plugin when connection is empty.
func (r *Registry) Invalidate(plugin, connection string) {
	r.invalidate(plugin, connection, false)
}

func (r *Registry) Clear() {
	r.invalidate("", "", true)
}

func (r *Registry) invalidate(plugin, connection string, all bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.invalidateLocked(func(key registryRoute) bool {
		return all || key.plugin == plugin && (connection == "" || key.route.Connection == connection)
	})
}

func (r *Registry) retireCatalogLocked(key registryCatalog, catalog *catalogSnapshot) {
	if r.catalogs[key] != catalog {
		return
	}
	delete(r.catalogs, key)
	for entry := range r.descriptors {
		if entry.registryCatalog == key {
			delete(r.descriptors, entry)
		}
	}
	for entry, flight := range r.flights {
		// Also fence a predecessor catalog acquisition that could have
		// observed the rejected stamp itself, but never cancel newer work.
		if entry.registryCatalog == key || entry.version == 0 && entry.registryRoute == key.registryRoute &&
			catalogTransition(entry.stamp, key.stamp) {
			r.retireFlightLocked(entry, flight)
		}
	}
}

func (r *Registry) invalidateLocked(matches func(registryRoute) bool) {
	for key := range r.catalogs {
		if matches(key.registryRoute) {
			delete(r.catalogs, key)
		}
	}
	for key := range r.descriptors {
		if matches(key.registryRoute) {
			delete(r.descriptors, key)
		}
	}
	for key := range r.observations {
		var route registryRoute
		route.plugin, route.route = key.plugin, key.route
		if matches(route) {
			delete(r.observations, key)
		}
	}
	for key, flight := range r.flights {
		if matches(key.registryRoute) {
			r.retireFlightLocked(key, flight)
		}
	}
}

func (r *Registry) retireFlightLocked(key registryEntry, flight *registryFlight) {
	delete(r.flights, key)
	flight.err = errRegistryChanged
	close(flight.done)
}

func descriptorKey(key registryType, catalog *catalogSnapshot) registryEntry {
	return registryEntry{registryCatalog: registryCatalog{registryRoute: key.registryRoute, stamp: catalog.value.Stamp}, typ: key.typ, version: catalog.version}
}

// Declared is an action of a type of a plugin's connection in the newest list that is held of it, however long ago. listed
// says that there is such a list: the descriptor is zero where that list lacks the action. It asks no plugin.
func (r *Registry) Declared(plugin string, route resourcev2.AccessRoute, typ, id string) (sdkaction.Descriptor, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found sdkaction.Descriptor
	var newest *descriptorSnapshot
	var version uint64
	for key, snapshot := range r.descriptors {
		if key.plugin == plugin && key.route == route && key.typ == typ && key.version >= version {
			newest, version = snapshot, key.version
		}
	}
	if newest == nil {
		return found, false
	}
	if i, ok := newest.byID[id]; ok {
		found = newest.list[i].Clone()
	}
	return found, true
}

func (r *Registry) List(ctx context.Context, source Source, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	list, _, err := r.list(ctx, source, plugin, route, typ)
	return list, err
}

func (r *Registry) list(ctx context.Context, source Source, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, ActionObservation, error) {
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	if !advertised {
		return nil, ActionObservation{}, actionRegistryUnsupported()
	}
	if err := resourcev2.ValidateActionCatalogResponse(route, typ, nil); err != nil {
		return nil, ActionObservation{}, err
	}
	key := actionRegistryKey(ctx, plugin, route, typ)
	if source.Discovery {
		return r.listRetainedActions(ctx, source, provider, key)
	}
	entry, _, err := r.listEntry(ctx, source, provider, key, nil)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	return runnable(cloneDescriptors(entry.list), source.Provider, entry.features), entry.observation, nil
}

// listEntry reads the cached descriptor snapshot of one route and type for a source that is
// not a retained discovery. The snapshot is shared: read it, never change it. With admit set, the exact target of that
// request is first admitted against the route's own catalog, as a run of it is (provider, authority, type and scope), and
// anything wrong with it is refused with one fixed sentence.
//
// It also returns the check that the snapshot is still the registry's current one for the source: the catalog's stamp still holds
// and the descriptors, which every window of the plugin shares, were not replaced or retired by anyone. A caller that asked a
// provider under the snapshot makes it before it takes the answer.
func (r *Registry) listEntry(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key registryType, admit *resourcev2.ActionRequest) (*descriptorSnapshot, func(context.Context) error, error) {
	catalog, err := r.catalog(ctx, source, key)
	if err != nil {
		return nil, nil, err
	}
	if key.typ != "" {
		if _, ok := catalog.byType[key.typ]; !ok || catalog.value.Authorities[key.typ] == "" {
			return nil, nil, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
		}
		if admit != nil {
			typ, authority := registryTypeIdentity(*admit)
			if _, admitErr := catalog.admit(*admit, typ, authority); admitErr != nil {
				return nil, nil, resourcev2.NewError("INVALID_REQUEST", accessTargetRefused)
			}
		}
	}
	actionKey := descriptorKey(key, catalog)
	entry, err := r.actions(ctx, source, provider, actionKey, catalog, "")
	if err != nil {
		return nil, nil, err
	}
	if err = r.check(ctx, source, actionKey, catalog, entry, true); err != nil {
		return nil, nil, err
	}
	return entry, func(ctx context.Context) error { return r.check(ctx, source, actionKey, catalog, entry, true) }, nil
}

func (r *Registry) Resolve(ctx context.Context, source Source, plugin string, input resourcev2.ActionRequest, streaming *bool) (Plan, error) {
	// An id of the retired prefix is not refused here: no catalog holds it, so it answers as an id that never existed.
	if inHostNamespace(input.Action) {
		return Plan{}, resourcev2.NewError("INVALID_REQUEST", "This action ID is reserved for the host.")
	}
	if source.Discovery {
		return Plan{}, errRegistryChanged
	}
	if err := resourcev2.ValidateActionRequest(input); err != nil {
		return Plan{}, err
	}
	var stream bool
	if streaming != nil {
		stream = *streaming
		if !supportsActionLane(source.Provider, stream) {
			return Plan{}, ErrCannotRunActions
		}
	}
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	if !advertised {
		if input.ExpectedDescriptor != nil {
			return Plan{}, errRegistryChanged
		}
		return Plan{}, actionRegistryUnsupported()
	}
	return r.resolve(ctx, source, provider, plugin, ownActionRequest(input), stream, streaming == nil)
}

func (r *Registry) resolve(ctx context.Context, source Source, provider resourcev2.ActionCatalog, plugin string, input resourcev2.ActionRequest, stream, auto bool) (Plan, error) {
	typ, authority := registryTypeIdentity(input)
	key := actionRegistryKey(ctx, plugin, input.Route, typ)
	approved, err := r.requiredObservation(ctx, key, &input)
	if err != nil {
		return Plan{}, err
	}
	catalog, err := r.catalog(ctx, source, key)
	if err != nil {
		return Plan{}, err
	}
	if approved.registry != nil && (approved.key.stamp != catalog.value.Stamp || input.ExpectedDescriptor == nil) {
		return Plan{}, errRegistryChanged
	}
	descriptor, err := catalog.admit(input, typ, authority)
	if err != nil {
		return Plan{}, err
	}
	actionKey := descriptorKey(key, catalog)
	entry, err := r.actions(ctx, source, provider, actionKey, catalog, input.Action)
	if err != nil {
		if input.ExpectedDescriptor != nil && resourcev2.ErrorCode(err) == "UNSUPPORTED" {
			return Plan{}, resourcev2.NewError(actionResetRequired, "Expected action descriptor is unavailable.")
		}
		return Plan{}, err
	}
	input.ExpectedDescriptor, err = entry.resolve(ctx, source.Provider, input, stream, auto)
	if err != nil {
		return Plan{}, err
	}
	id := input.Action
	plan := Plan{
		Context:            catalogContext(ctx, input.Route, catalog.value.Resource.Revision),
		Request:            input,
		Type:               ownResourceType(descriptor),
		sharedNames:        catalog.sharedNames,
		PreparedActions:    entry.features.prepared,
		ActionCancellation: entry.features.cancellation,
		ActionPreview:      entry.features.preview,
		ActionAccess:       entry.features.access,
		Check: func(ctx context.Context) error {
			return r.check(ctx, source, actionKey, catalog, entry, false)
		},
		Verify: func(ctx context.Context) error {
			if key.borrowed || key.route.Connection == "" {
				return verifyPluginGeneration(ctx, source)
			}
			return verifyCurrentSource(ctx, source, catalog.value.Stamp)
		},
		Invalidate: func() {
			r.mu.Lock()
			current := entry.observation.currentLocked(id)
			// A rejected plan is a reset (rule 5 at publishDescriptorReadLocked).
			r.retireEvidenceLocked(entry.observation.key)
			// Legacy revalidation can publish newer descriptor evidence before
			// rejecting the plan. Retire the route behind the rejected cache
			// entry, but never a replacement already admitted into that cache.
			if current || r.descriptors[actionKey] == entry {
				r.retireCatalogLocked(actionKey.registryCatalog, catalog)
			}
			r.mu.Unlock()
		},
		observation: entry.observation,
	}
	if approved.registry != nil {
		plan.requireObservation(approved)
	}
	if err = plan.Check(ctx); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func registryTypeIdentity(input resourcev2.ActionRequest) (string, string) {
	var typ, authority string
	switch input.Scope() {
	case sdkaction.ScopeInstance:
		typ, authority = input.Reference.Address.Type, input.Reference.Address.Authority
	case sdkaction.ScopeType:
		typ, authority = input.TypeTarget.Type, input.TypeTarget.Authority
	case sdkaction.ScopeConnection, sdkaction.ScopePlugin:
		// These scopes do not name a type or its host authority.
	}
	return typ, authority
}

func (c *catalogSnapshot) admit(input resourcev2.ActionRequest, typ, authority string) (resourcev2.ResourceType, error) {
	var none resourcev2.ResourceType
	if typ == "" {
		return none, nil
	}
	local := c.value.Resource
	if index, found := c.byType[typ]; found {
		local.Types = local.Types[index : index+1 : index+1]
	} else {
		local.Types = nil
	}
	descriptor, err := resourcev2.AdmitCatalogOperation(local, input)
	if err != nil {
		return none, err
	}
	if c.value.Authorities[typ] != authority {
		return none, resourcev2.NewError(actionResetRequired, "Request authority is not current for this route.")
	}
	return descriptor, nil
}

func (e *descriptorSnapshot) resolve(ctx context.Context, provider any, input resourcev2.ActionRequest, stream, auto bool) (*sdkaction.Descriptor, error) {
	descriptors := e.list[:0:0]
	if index, found := e.byID[input.Action]; found {
		descriptors = e.list[index : index+1 : index+1]
		if auto {
			stream = descriptors[0].Streaming
		}
	}
	descriptor, err := resourcev2.ResolveActionDescriptor(ctx, localActionCatalog(descriptors), input, stream)
	if err != nil {
		return nil, err
	}
	if descriptor != nil && !canRun(provider, e.features, stream) {
		return nil, ErrCannotRunActions
	}
	if descriptor == nil || stream && !e.features.streaming {
		return nil, actionRegistryUnsupported()
	}
	return descriptor, nil
}

func actionRegistryKey(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) registryType {
	request, _ := invocation.FromContext(ctx)
	return registryType{registryRoute: registryRoute{plugin: plugin, route: route, owner: request.Principal(), borrowed: borrowedRoute(ctx)}, typ: typ}
}

func actionRegistryUnsupported() error {
	return resourcev2.NewError("UNSUPPORTED", "The provider does not advertise this action execution lane.")
}

func supportsActionLane(provider any, streaming bool) bool {
	if streaming {
		_, ok := provider.(preparedStreamingActioner)
		return ok
	}
	_, ok := provider.(preparedActioner)
	return ok
}

type localActionCatalog []sdkaction.Descriptor

func (c localActionCatalog) GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	return c, nil
}

func (r *Registry) catalog(ctx context.Context, source Source, key registryType) (*catalogSnapshot, error) {
	for {
		stamp, err := actionCatalogStamp(ctx, source, key.route)
		if err != nil {
			return nil, err
		}
		observed := registryCatalog{registryRoute: key.registryRoute, stamp: stamp}
		load := registryEntry{registryCatalog: observed, typ: "", version: 0}
		now := r.now()
		r.mu.Lock()
		if candidate := r.catalogs[observed]; candidate != nil && now.Before(candidate.expires) {
			r.mu.Unlock()
			return candidate, nil
		}
		if key.borrowed || key.route.Connection == "" {
			entry := ownCatalog(pluginCatalog(stamp), now.Add(registryFreshness))
			r.keepCatalogLocked(observed, entry)
			r.mu.Unlock()
			return entry, nil
		}
		if flight := r.flights[load]; flight != nil {
			r.mu.Unlock()
			if waitErr := waitRegistryFlight(ctx, flight); waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		flight, err := r.beginLoadLocked(load)
		r.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return r.fetchCatalog(ctx, source, load, key.typ, flight, now.Add(registryFreshness))
	}
}

func (r *Registry) fetchCatalog(ctx context.Context, source Source, load registryEntry, typ string, flight *registryFlight, expires time.Time) (*catalogSnapshot, error) {
	loadCtx, cancel := context.WithTimeout(ctx, registryLoadTimeout)
	value, err := loadActionCatalog(loadCtx, source, load.route, typ, load.stamp)
	retry, err := registryLoadOutcome(ctx, loadCtx, err)
	cancel()

	observed := load.registryCatalog
	var entry *catalogSnapshot
	if err == nil {
		entry = ownCatalog(value, expires)
		observed.stamp = value.Stamp
	}
	now := r.now()
	r.mu.Lock()
	if err == nil && r.flights[load] == flight {
		// A flight can establish a stamp that another caller has already
		// observed. Keep its fresh snapshot instead of retiring its plans.
		if current := r.catalogs[observed]; current != nil && now.Before(current.expires) {
			entry = current
		} else {
			r.keepCatalogLocked(observed, entry)
		}
	}
	err = r.finishLoadLocked(load, flight, err, retry)
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return entry, nil
}

func (r *Registry) keepCatalogLocked(key registryCatalog, entry *catalogSnapshot) {
	r.version++
	entry.version = r.version
	keepRegistryEntry(r.catalogs, key, entry, registryCatalogLimit, func(e *catalogSnapshot) time.Time { return e.expires })
}

func (r *Registry) actions(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key registryEntry, catalog *catalogSnapshot, id string) (*descriptorSnapshot, error) {
	for {
		now := r.now()
		r.mu.Lock()
		if r.catalogs[key.registryCatalog] != catalog || !now.Before(catalog.expires) {
			r.mu.Unlock()
			return nil, errRegistryChanged
		}
		if entry := r.descriptors[key]; entry != nil && now.Before(entry.expires) && entry.observation.currentLocked(id) {
			r.mu.Unlock()
			return entry, nil
		}
		if flight := r.flights[key]; flight != nil {
			r.mu.Unlock()
			if err := waitRegistryFlight(ctx, flight); err != nil {
				return nil, err
			}
			continue
		}
		flight, err := r.beginLoadLocked(key)
		r.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return r.fetchActions(ctx, source, provider, key, catalog, flight, now.Add(registryFreshness))
	}
}

func (r *Registry) fetchActions(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key registryEntry, catalog *catalogSnapshot, flight *registryFlight, expires time.Time) (*descriptorSnapshot, error) {
	loadCtx, cancel := context.WithTimeout(ctx, registryLoadTimeout)
	proofKey := descriptorEvidenceKey{plugin: key.plugin, route: key.route, typ: key.typ, stamp: key.stamp}
	read, err := r.readDescriptorEvidence(loadCtx, source, provider, proofKey, catalog.value)
	var observation ActionObservation
	if err == nil {
		observation, err = r.publishFlightObservation(key, catalog, flight, read)
	}
	var features actionFeatures
	if err == nil && len(read.list) != 0 {
		features, err = negotiateActionFeatures(loadCtx, source, key.route, catalog.value)
	}
	retry, err := registryLoadOutcome(ctx, loadCtx, err)
	cancel()

	var entry *descriptorSnapshot
	if err == nil {
		entry = ownDescriptors(read.list, features, expires, observation)
	}
	r.mu.Lock()
	currentFlight := r.flights[key] == flight
	if err == nil && currentFlight {
		if r.catalogs[key.registryCatalog] == catalog {
			keepRegistryEntry(r.descriptors, key, entry, registryTypeLimit, func(e *descriptorSnapshot) time.Time { return e.expires })
		} else {
			err = errRegistryChanged
		}
	}
	err = r.finishLoadLocked(key, flight, err, retry)
	if read.reset {
		// The reset is the route's, whatever became of this flight.
		r.retireEvidenceLocked(proofKey)
	}
	if read.reset && currentFlight {
		// Another owner may already have retired the shared descriptor
		// evidence. This provider reset still rejects our route catalog.
		r.retireCatalogLocked(key.registryCatalog, catalog)
	}
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return entry, nil
}

func (r *Registry) publishFlightObservation(key registryEntry, catalog *catalogSnapshot, flight *registryFlight, read descriptorReadResult) (ActionObservation, error) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.flights[key] != flight || r.catalogs[key.registryCatalog] != catalog {
		// Nothing of this read is recorded, and what it contradicts ends all the same.
		r.removeContradictedLocked(read.version.key, read.fingerprints)
		return ActionObservation{}, errRegistryChanged
	}
	return r.publishDescriptorReadLocked(read.version, read.fingerprints, now)
}

func (r *Registry) beginLoadLocked(key registryEntry) (*registryFlight, error) {
	if r.loading >= registryLoadLimit {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Too many action catalog acquisitions are in progress.")
	}
	flight := &registryFlight{done: make(chan struct{}), err: nil, retry: false}
	r.flights[key] = flight
	r.loading++
	return flight, nil
}

func (r *Registry) finishLoadLocked(key registryEntry, flight *registryFlight, err error, retry bool) error {
	r.loading--
	if r.flights[key] != flight {
		return errRegistryChanged
	}
	delete(r.flights, key)
	flight.err, flight.retry = err, retry
	close(flight.done)
	return err
}

func registryLoadOutcome(parent, load context.Context, err error) (bool, error) {
	if contextErr := load.Err(); contextErr != nil {
		if err == nil {
			err = contextErr
		}
		// An internal acquisition deadline belongs to the shared fetch.
		// Only expiration of the lead caller allows a waiter to lead again.
		return parent.Err() != nil, err
	}
	var caller catalogCallerError
	return parent.Err() != nil || errors.As(err, &caller), err
}

func waitRegistryFlight(ctx context.Context, flight *registryFlight) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-flight.done:
		if err := ctx.Err(); err != nil {
			return err
		}
		if flight.retry {
			return nil
		}
		return flight.err
	}
}

func keepRegistryEntry[K comparable, V any](entries map[K]V, key K, value V, limit int, expiry func(V) time.Time) {
	if _, exists := entries[key]; !exists && len(entries) >= limit {
		var victim K
		var oldest time.Time
		for k, entry := range entries {
			if expires := expiry(entry); oldest.IsZero() || expires.Before(oldest) {
				victim, oldest = k, expires
			}
		}
		delete(entries, victim)
	}
	entries[key] = value
}

func (r *Registry) check(ctx context.Context, source Source, key registryEntry, catalog *catalogSnapshot, entry *descriptorSnapshot, listing bool) error {
	if key.borrowed {
		ctx = WithBorrowedRoute(ctx)
	}
	if err := verifyActionCatalog(ctx, source, key.route, catalog.value); err != nil {
		return err
	}
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.catalogs[key.registryCatalog] != catalog || r.descriptors[key] != entry || !now.Before(catalog.expires) || !now.Before(entry.expires) {
		return errRegistryExpired
	}
	// Source verification may have raced with a newer descriptor observation.
	if listing && !entry.observation.currentLocked("") {
		return errRegistryChanged
	}
	return nil
}

func (r *Registry) listRetainedActions(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key registryType) ([]sdkaction.Descriptor, ActionObservation, error) {
	catalog, err := retainedCatalog(ctx, source, key)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	list, observed, err := r.observeDescriptors(ctx, source, provider, evidenceKey(key, catalog.Stamp), catalog)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	listed, err := runnableListing(ctx, source, key.route, catalog, list)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	// Nothing here proves that the grant of an action that borrows a connection could be made.
	return withoutBorrowing(listed), observed, nil
}

// runnableListing is an owned copy of a retained listing without the actions that the plugin cannot run, so that nobody,
// an agent included, is asked about one. Nothing of what the plugin negotiates here is kept for a run.
func runnableListing(ctx context.Context, source Source, route resourcev2.AccessRoute, catalog Catalog, list []sdkaction.Descriptor) ([]sdkaction.Descriptor, error) {
	if len(list) == 0 {
		return cloneDescriptors(list), nil
	}
	features, err := negotiateActionFeatures(ctx, source, route, catalog)
	if err != nil {
		return nil, err
	}
	return runnable(cloneDescriptors(list), source.Provider, features), nil
}

// retainedCatalog loads the catalog a retained discovery lists under: its stamp is the one the load began at.
func retainedCatalog(ctx context.Context, source Source, key registryType) (Catalog, error) {
	stamp, err := actionCatalogStamp(ctx, source, key.route)
	if err != nil {
		return Catalog{}, err
	}
	catalog, err := loadActionCatalog(ctx, source, key.route, key.typ, stamp)
	if err != nil {
		return Catalog{}, err
	}
	if catalog.Stamp != stamp {
		return Catalog{}, errRegistryChanged
	}
	return catalog, nil
}

func actionCatalogStamp(ctx context.Context, source Source, route resourcev2.AccessRoute) (Stamp, error) {
	if catalogless(ctx, route) {
		stamp := Stamp{Generation: source.Lifetime, Epoch: 0, Changes: 0, AuthorityChanges: 0, Revision: "", Binding: ""}
		return stamp, verifyPluginGeneration(ctx, source)
	}
	return sourceStamp(ctx, source)
}

func verifyPluginGeneration(ctx context.Context, source Source) error {
	if err := sourceLifetime(ctx, source); err != nil {
		return err
	}
	if source.Current != nil {
		return source.Current(ctx)
	}
	return nil
}

func sourceStamp(ctx context.Context, source Source) (Stamp, error) {
	if err := sourceLifetime(ctx, source); err != nil {
		return Stamp{}, err
	}
	return source.Stamp(ctx)
}

func sourceLifetime(ctx context.Context, source Source) error {
	if source.Lifetime.Err() != nil {
		return errRegistryChanged
	}
	return ctx.Err()
}

func verifyCurrentSource(ctx context.Context, source Source, expected Stamp) error {
	if err := sourceLifetime(ctx, source); err != nil {
		return err
	}
	if source.Current != nil {
		return source.Current(ctx)
	}
	stamp, err := source.Stamp(ctx)
	if err != nil {
		return err
	}
	if stamp.Generation != expected.Generation || stamp.Epoch != expected.Epoch {
		return errRegistryChanged
	}
	return nil
}

// A load can publish one revision and one authority change, but no ABA.
func catalogTransition(before, after Stamp) bool {
	return after.Generation == before.Generation && after.Epoch == before.Epoch &&
		after.Changes >= before.Changes && after.Changes-before.Changes <= 1 &&
		after.AuthorityChanges >= before.AuthorityChanges && after.AuthorityChanges-before.AuthorityChanges <= 1 &&
		(after.Changes != before.Changes || after.Revision == before.Revision && after.Binding == before.Binding)
}

func pluginCatalog(stamp Stamp) Catalog {
	var resource resourcev2.Catalog
	return Catalog{Resource: resource, Authorities: nil, Stamp: stamp, Digest: [32]byte{}}
}

func loadActionCatalog(ctx context.Context, source Source, route resourcev2.AccessRoute, typ string, before Stamp) (Catalog, error) {
	if catalogless(ctx, route) {
		return pluginCatalog(before), verifyPluginGeneration(ctx, source)
	}
	value, err := source.Load(ctx, typ)
	if err != nil {
		return Catalog{}, err
	}
	if !catalogTransition(before, value.Stamp) || value.Resource.Revision != value.Stamp.Revision {
		return Catalog{}, errRegistryChanged
	}
	if err = resourcev2.ValidateCatalogRevision(value.Stamp.Revision); err != nil {
		return Catalog{}, err
	}
	if err = verifyActionCatalog(ctx, source, route, value); err != nil {
		return Catalog{}, err
	}
	return value, nil
}

func verifyActionCatalog(ctx context.Context, source Source, route resourcev2.AccessRoute, value Catalog) error {
	if catalogless(ctx, route) {
		return verifyPluginGeneration(ctx, source)
	}
	if err := sourceLifetime(ctx, source); err != nil {
		return err
	}
	var coverage resourcev2.Coverage
	header := resourcev2.Catalog{Provider: value.Resource.Provider, Types: nil, Revision: value.Resource.Revision, Coverage: coverage}
	if _, present := resourcev2.CatalogRevisionForRouteFromContext(ctx, header.Provider, route); present {
		if err := resourcev2.CheckCatalogRevisionForRoute(ctx, header, route); err != nil {
			return CatalogCallerError(err)
		}
	}
	return source.Verify(ctx, Catalog{Resource: header, Authorities: nil, Stamp: value.Stamp, Digest: value.Digest})
}

// askActionDescriptors asks the provider and holds its answer to what an advertisement may be. It says whether the
// provider answered with a reset. Only that retires cached evidence: a caller with a conflicting retained observation or
// catalog pin must not evict another caller's catalog.
func askActionDescriptors(ctx context.Context, provider resourcev2.ActionCatalog, route resourcev2.AccessRoute, typ string, catalog Catalog, log hostLog) ([]sdkaction.Descriptor, bool, error) {
	ctx = catalogContext(ctx, route, catalog.Resource.Revision)
	list, err := provider.GetActions(ctx, route, typ)
	if err != nil {
		return nil, resourcev2.ErrorCode(err) == actionResetRequired, err
	}
	if err = resourcev2.ValidateActionCatalogResponse(route, typ, list); err != nil {
		return nil, false, err
	}
	for i := range list {
		if reservedActionID(list[i].ID) {
			return nil, false, resourcev2.NewError("PROVIDER_ERROR", "A provider advertised an action ID reserved for the host.")
		}
		if err = admitBorrowingDescriptor(&list[i]); err != nil {
			return nil, false, err
		}
	}
	return withoutBadQuestions(ctx, list, typ, catalog.Resource.Provider, log), false, nil
}

func negotiateActionFeatures(ctx context.Context, source Source, route resourcev2.AccessRoute, catalog Catalog) (actionFeatures, error) {
	negotiator, negotiates := source.Provider.(resourcev2.FeatureNegotiator)
	_, cancels := source.Provider.(resourcev2.ActionCanceller)
	_, prepares := source.Provider.(preparedActioner)
	_, preparesStream := source.Provider.(preparedStreamingActioner)
	_, previews := source.Provider.(preparedActionPreviewer)
	_, accesses := source.Provider.(resourcev2.ActionAccessor)
	if !negotiates || !cancels && !prepares && !preparesStream && !previews && !accesses {
		return actionFeatures{prepared: false, cancellation: false, streaming: false, preview: false, access: false}, nil
	}
	features, err := negotiator.Features(ctx)
	if err != nil {
		return actionFeatures{}, err
	}
	if err = resourcev2.ValidateFeatures(features); err != nil {
		return actionFeatures{}, err
	}
	if err = verifyActionCatalog(ctx, source, route, catalog); err != nil {
		return actionFeatures{}, err
	}
	return actionFeatures{
		prepared:     features.Has(resourcev2.FeaturePreparedActions),
		cancellation: cancels && features.Has(resourcev2.FeatureActionCancellation),
		streaming:    preparesStream && features.Has(resourcev2.FeatureStreamingActions),
		preview:      previews && features.Has(resourcev2.FeatureActionPreview),
		access:       accesses && features.Has(resourcev2.FeatureActionAccess),
	}, nil
}

func catalogContext(ctx context.Context, route resourcev2.AccessRoute, revision string) context.Context {
	if catalogless(ctx, route) {
		return ctx
	}
	return resourcev2.WithCatalogRevision(ctx, revision)
}

func ownCatalog(value Catalog, expires time.Time) *catalogSnapshot {
	value.Resource.Types = slices.Clone(value.Resource.Types)
	var byType map[string]int
	if len(value.Resource.Types) != 0 {
		byType = make(map[string]int, len(value.Resource.Types))
		for i, typ := range value.Resource.Types {
			value.Resource.Types[i] = ownResourceType(typ)
			byType[typ.Type] = i
		}
	}
	value.Resource.Coverage.Paths = slices.Clone(value.Resource.Coverage.Paths)
	value.Authorities = maps.Clone(value.Authorities)
	types := value.Resource.Types
	sharedNames := sync.OnceValue(func() map[string]bool { return SharedTypeNames(types) })
	return &catalogSnapshot{value: value, byType: byType, sharedNames: sharedNames, version: 0, expires: expires}
}

func ownDescriptors(descriptors []sdkaction.Descriptor, features actionFeatures, expires time.Time, observation ActionObservation) *descriptorSnapshot {
	list := cloneDescriptors(descriptors)
	var byID map[string]int
	if len(list) != 0 {
		byID = make(map[string]int, len(list))
		for i := range list {
			byID[list[i].ID] = i
		}
	}
	return &descriptorSnapshot{list: list, byID: byID, expires: expires, features: features, observation: observation}
}

func cloneDescriptors(list []sdkaction.Descriptor) []sdkaction.Descriptor {
	out := slices.Clone(list)
	for i := range out {
		out[i] = out[i].Clone()
	}
	return out
}

func ownResourceType(typ resourcev2.ResourceType) resourcev2.ResourceType {
	typ.IdentityDimensions = slices.Clone(typ.IdentityDimensions)
	typ.QueryDimensions = slices.Clone(typ.QueryDimensions)
	typ.Representations = slices.Clone(typ.Representations)
	typ.NativeQueries = slices.Clone(typ.NativeQueries)
	for i := range typ.NativeQueries {
		typ.NativeQueries[i].InputSchema = typ.NativeQueries[i].InputSchema.Clone()
	}
	typ.Capabilities = slices.Clone(typ.Capabilities)
	for i := range typ.Capabilities {
		typ.Capabilities[i].Scope = ownScope(typ.Capabilities[i].Scope)
	}
	if typ.NativeAuthorityHint != nil {
		typ.NativeAuthorityHint = new(*typ.NativeAuthorityHint)
	}
	typ.Facts = slices.Clone(typ.Facts)
	typ.Links = slices.Clone(typ.Links)
	typ.Environment = slices.Clone(typ.Environment)
	if typ.History != nil {
		history := *typ.History
		history.WithholdLabelValues = slices.Clone(history.WithholdLabelValues)
		typ.History = &history
	}
	typ.ShortNames = slices.Clone(typ.ShortNames)
	typ.Categories = slices.Clone(typ.Categories)
	typ.Keywords = slices.Clone(typ.Keywords)
	typ.Presentation = typ.Presentation.Clone()
	return typ
}

func ownScope(scope resourcev2.QueryScope) resourcev2.QueryScope {
	scope = slices.Clone(scope)
	for i := range scope {
		if scope[i].Values != nil {
			scope[i].Values = new(slices.Clone(*scope[i].Values))
		}
	}
	return scope
}

func ownActionRequest(input resourcev2.ActionRequest) resourcev2.ActionRequest {
	input.Reference.Address.Scope = slices.Clone(input.Reference.Address.Scope)
	if input.Reference.Incarnation != nil {
		input.Reference.Incarnation = new(*input.Reference.Incarnation)
	}
	if input.TypeTarget != nil {
		target := *input.TypeTarget
		target.Scope = ownScope(target.Scope)
		input.TypeTarget = &target
	}
	if input.ExpectedDescriptor != nil {
		input.ExpectedDescriptor = new(input.ExpectedDescriptor.Clone())
	}
	input.Input = ownActionValue(input.Input)
	input.Chosen = slices.Clone(input.Chosen)
	return input
}

func ownActionValue(value resourcev2.Value) resourcev2.Value {
	if value.List != nil {
		list := make([]resourcev2.Value, len(value.List))
		for i, item := range value.List {
			list[i] = ownActionValue(item)
		}
		value.List = list
	}
	if value.Map != nil {
		entries := make(map[string]resourcev2.Value, len(value.Map))
		for key, item := range value.Map {
			entries[key] = ownActionValue(item)
		}
		value.Map = entries
	}
	return value
}
