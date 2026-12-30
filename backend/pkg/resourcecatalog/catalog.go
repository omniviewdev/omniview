package resourcecatalog

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	schemaStateAbsent      = "absent"
	schemaStateAvailable   = "available"
	schemaStateUnavailable = "unavailable"
	ValidationFull         = "full"
	ValidationReduced      = "reduced"
	// Freshness is demand-time eligibility, never a background refresh schedule.
	Freshness = 30 * time.Second
)

// Catalog owns target observations and the sole bounded normalized document store.
// Its mutex is a leaf lock; provider calls never run under it.
type Catalog struct {
	mu          sync.Mutex
	store       *store
	connections map[connectionSlot]*Snapshot
	policy      Policy
	sequence    uint64
	resolved    Resolved
}

// Publication is one published resolution of the schema of a representation of a type: the catalog revision and
// authority it was made under, the type as the catalog describes it now, and what it found. A nil Result.Schema with no
// Err is a type that has no schema.
type Publication struct {
	Key            ConnectionKey
	Revision       string
	Provider       string
	Authority      string
	Descriptor     resourcev2.ResourceType
	Representation resourcev2.Representation
	// Sequence orders the publications of one catalog: a later one has a larger number.
	Sequence uint64
	Result   Resolution
	Err      error
}

// Resolved is told of each resolution of a representation's schema that is published, and of the same one again, with
// the same Sequence, each time it answers a later reader. It is called under no lock of the catalog, before any waiter
// of the resolution has its answer.
type Resolved func(Publication)

// reclaimStale releases the documents that entries hold, are no longer fresh and are not being read: nothing answers
// from them again without reading anew.
func (c *Catalog) reclaimStale() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.connections {
		for _, entries := range []iter.Seq[*Entry]{maps.Values(s.entries), maps.Values(s.aux)} {
			for e := range entries {
				if e.held != nil && e.flight == nil && time.Since(e.latestAt) >= Freshness {
					c.store.release(e.held)
					e.held, e.outcome = nil, nil
				}
			}
		}
	}
}

// OnResolved sets who is told. It is set before the catalog is used.
func (c *Catalog) OnResolved(resolved Resolved) { c.resolved = resolved }

type connectionSlot struct{ pluginID, connection string }

func NewCatalog(policy Policy) *Catalog {
	c := &Catalog{store: newStore(), connections: map[connectionSlot]*Snapshot{}, policy: policy} //nolint:exhaustruct // The rest is ready as its zero value.
	c.store.reclaim = c.reclaimStale
	return c
}

// ConnectionKey carries authenticated lifecycle identity, not support revisions.
type ConnectionKey struct {
	PluginID, Generation, Connection string
	Epoch                            uint64
}

type BindingSource func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error)
type DocumentSource func(context.Context, resourcev2.SchemaDocumentReference) (resourcev2.SchemaDocument, error)

// Snapshot reconciles selected targets across support-only catalog observations.
// All mutable fields are protected by catalog.mu.
type Snapshot struct {
	catalog            *Catalog
	key                ConnectionKey
	revision, provider string
	version            uint64 // counts revision transitions, even if a revision later returns
	descriptors        map[string]resourcev2.ResourceType
	entries            map[[2]string]*Entry
	aux                map[string]*Entry
	fetches            map[documentKey]*documentFetch
	documents          map[documentKey]documentAssociation
	retired            bool
}

type documentKey struct {
	reference resourcev2.SchemaDocumentReference
	dialect   string
	authority string
}

type documentAssociation struct {
	digest   [32]byte
	observed time.Time
}

type documentFetch struct {
	done     chan struct{}
	cancel   context.CancelFunc
	waiters  int
	document *Document // one temporary store reference, released by the last waiter
	err      error
}

// Entry is an immutable selected target contract with independently owned work.
// Descriptor and Target are read-only to callers.
type Entry struct {
	Type, Representation, RepresentationRevision string
	Descriptor                                   resourcev2.ResourceType
	Target                                       resourcev2.SchemaTarget
	snapshot                                     *Snapshot
	authority                                    string
	active                                       bool
	flight                                       *resolutionFlight
	outcome                                      *resolutionOutcome
	held                                         *Document
	latest                                       string
	latestAt                                     time.Time
}

type resolutionFlight struct {
	version uint64
	// revision is the catalog revision of version.
	revision string
	done     chan struct{}
	cancel   context.CancelFunc
	stopped  <-chan struct{}
	waiters  int
	result   Resolution
	err      error
}

type resolutionOutcome struct {
	version  uint64
	result   Resolution
	err      error
	observed time.Time
	// publication is what was told of the answer when it was read; its Sequence is zero where nothing was.
	publication Publication
}

// Resolution is one coherent target observation. A nil Schema is known absence
// only when Binding.State is absent and the operation returned no error.
type Resolution struct {
	Binding     resourcev2.SchemaBinding
	Schema      *Schema
	Observation string
}

type Schema struct {
	Document       *Document
	Root           NodeID
	Dialect        string
	SchemaRevision string
	Validation     string
	Unvalidated    []Constraint
}

// Observe performs no I/O. Unrelated support changes preserve live target owners.
func (c *Catalog) Observe(key ConnectionKey, catalog resourcev2.Catalog) *Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	slot := connectionSlot{key.PluginID, key.Connection}
	s := c.connections[slot]
	if s == nil || s.key != key || s.provider != catalog.Provider {
		if s != nil {
			c.retireLocked(s)
		}
		s = &Snapshot{catalog: c, key: key, provider: catalog.Provider,
			entries: map[[2]string]*Entry{}, aux: map[string]*Entry{},
			fetches: map[documentKey]*documentFetch{}, documents: map[documentKey]documentAssociation{}}
		c.connections[slot] = s
	}
	// A plugin may describe a type otherwise and keep its revision: the targets follow what it says now.
	if s.revision == catalog.Revision && s.describesLocked(catalog.Types) {
		return s
	}
	descriptors := make(map[string]resourcev2.ResourceType, len(catalog.Types))
	next := make(map[[2]string]*Entry)
	for _, typ := range catalog.Types {
		descriptor := cloneResourceType(typ)
		descriptors[typ.Type] = descriptor
		for _, representation := range descriptor.Representations {
			id := [2]string{typ.Type, representation.ID}
			e := s.entries[id]
			if e == nil || !SameTargetContract(e.Descriptor, descriptor) || e.RepresentationRevision != representation.Revision {
				if e != nil {
					c.retireEntryLocked(e)
				}
				e = s.newEntry(descriptor, resourcev2.SchemaTarget{Representation: new(representation), Auxiliary: nil}, "")
			}
			next[id] = e
		}
	}
	for id, e := range s.entries {
		if next[id] != e {
			c.retireEntryLocked(e)
		}
	}
	for id, e := range s.aux {
		descriptor, ok := descriptors[e.Type]
		if !ok || !SameTargetContract(e.Descriptor, descriptor) {
			c.retireEntryLocked(e)
			delete(s.aux, id)
		}
	}
	if s.revision != catalog.Revision {
		s.version++
	}
	s.entries, s.descriptors, s.revision = next, descriptors, catalog.Revision
	return s
}

func (s *Snapshot) describesLocked(types []resourcev2.ResourceType) bool {
	if len(types) != len(s.descriptors) {
		return false
	}
	for _, typ := range types {
		if described, ok := s.descriptors[typ.Type]; !ok || !reflect.DeepEqual(described, typ) {
			return false
		}
	}
	return true
}

// Schema access has no native operation capability. Identity dimensions and the
// exact selected format remain part of admission; presentation does not. A
// declared environment that stops being continuous (resourcev2.EnvironmentContinuous)
// is another backing target, as a changed hint is. A history declaration
// (ResourceType.History, FactField.Track) says how a type is recorded, not what
// backs it, so changing one keeps the target.
func SameTargetContract(a, b resourcev2.ResourceType) bool {
	return a.Type == b.Type && sameDimensions(a.IdentityDimensions, b.IdentityDimensions) &&
		sameDimensions(a.QueryDimensions, b.QueryDimensions) &&
		reflect.DeepEqual(a.NativeAuthorityHint, b.NativeAuthorityHint) &&
		resourcev2.EnvironmentContinuous(a.Environment, b.Environment)
}

func sameDimensions(a, b []resourcev2.Dimension) bool {
	if len(a) != len(b) {
		return false
	}
	for _, dimension := range a {
		if !slices.Contains(b, dimension) {
			return false
		}
	}
	return true
}

func (c *Catalog) DropConnection(pluginID, connection string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	slot := connectionSlot{pluginID, connection}
	if s := c.connections[slot]; s != nil {
		c.retireLocked(s)
		delete(c.connections, slot)
	}
}

func (c *Catalog) DropPlugin(pluginID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for slot, s := range c.connections {
		if slot.pluginID == pluginID {
			c.retireLocked(s)
			delete(c.connections, slot)
		}
	}
}

func (c *Catalog) retireEntryLocked(e *Entry) {
	e.active = false
	e.outcome = nil
	if e.flight != nil {
		e.flight.cancel()
		e.flight = nil
	}
	if e.held != nil {
		c.store.release(e.held)
		e.held = nil
	}
}

func (c *Catalog) retireLocked(s *Snapshot) {
	s.retired = true
	for _, e := range s.entries {
		c.retireEntryLocked(e)
	}
	for _, e := range s.aux {
		c.retireEntryLocked(e)
	}
	for _, flight := range s.fetches {
		flight.cancel()
	}
	clear(s.fetches)
	clear(s.documents)
}

func cloneResourceType(t resourcev2.ResourceType) resourcev2.ResourceType {
	out := t
	out.IdentityDimensions = slices.Clone(t.IdentityDimensions)
	out.QueryDimensions = slices.Clone(t.QueryDimensions)
	out.NativeQueries = slices.Clone(t.NativeQueries)
	for i := range out.NativeQueries {
		out.NativeQueries[i].InputSchema = t.NativeQueries[i].InputSchema.Clone()
	}
	out.Representations = slices.Clone(t.Representations)
	out.Capabilities = make([]resourcev2.Capability, len(t.Capabilities))
	for i, capability := range t.Capabilities {
		scope := make(resourcev2.QueryScope, len(capability.Scope))
		for j, constraint := range capability.Scope {
			if constraint.Values != nil {
				values := slices.Clone(*constraint.Values)
				constraint.Values = &values
			}
			scope[j] = constraint
		}
		capability.Scope = scope
		out.Capabilities[i] = capability
	}
	if t.NativeAuthorityHint != nil {
		out.NativeAuthorityHint = new(*t.NativeAuthorityHint)
	}
	out.Environment = slices.Clone(t.Environment)
	if t.History != nil {
		history := *t.History
		history.WithholdLabelValues = slices.Clone(t.History.WithholdLabelValues)
		out.History = &history
	}
	out.ShortNames = slices.Clone(t.ShortNames)
	out.Categories = slices.Clone(t.Categories)
	out.Keywords = slices.Clone(t.Keywords)
	out.Presentation = t.Presentation.Clone()
	return out
}

func cloneBinding(b resourcev2.SchemaBinding) resourcev2.SchemaBinding {
	out := b
	if b.Revision != nil {
		out.Revision = new(*b.Revision)
	}
	if b.DocumentRef != nil {
		out.DocumentRef = new(*b.DocumentRef)
	}
	if b.UnavailableReason != nil {
		out.UnavailableReason = new(*b.UnavailableReason)
	}
	out.Document = nil // available inline bytes live once in the normalized store
	return out
}

func (s *Snapshot) Revision() string {
	s.catalog.mu.Lock()
	defer s.catalog.mu.Unlock()
	return s.revision
}
func (s *Snapshot) Provider() string { return s.provider }

func (s *Snapshot) Entry(resourceType, representation string) (*Entry, error) {
	s.catalog.mu.Lock()
	defer s.catalog.mu.Unlock()
	if s.retired {
		return nil, resetRequired()
	}
	e := s.entries[[2]string{resourceType, representation}]
	if e == nil {
		return nil, resourcev2.NewError(codeNotFound, "Resource type or representation is not in the route catalog.")
	}
	return e, nil
}

func (s *Snapshot) Descriptor(resourceType string) (resourcev2.ResourceType, error) {
	s.catalog.mu.Lock()
	defer s.catalog.mu.Unlock()
	if s.retired {
		return resourcev2.ResourceType{}, resetRequired()
	}
	typ, ok := s.descriptors[resourceType]
	if !ok {
		return resourcev2.ResourceType{}, resourcev2.NewError(codeNotFound, "Resource type is not in the route catalog.")
	}
	return cloneResourceType(typ), nil
}

func (s *Snapshot) Entries() []*Entry {
	s.catalog.mu.Lock()
	defer s.catalog.mu.Unlock()
	out := make([]*Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Representation < out[j].Representation
	})
	return out
}

func (s *Snapshot) newEntry(descriptor resourcev2.ResourceType, target resourcev2.SchemaTarget, authority string) *Entry {
	e := new(Entry)
	e.Type, e.Descriptor, e.Target = descriptor.Type, descriptor, target
	if representation := target.Representation; representation != nil {
		e.Representation, e.RepresentationRevision = representation.ID, representation.Revision
	}
	e.snapshot, e.authority, e.active = s, authority, true
	return e
}

// Target selects exactly one representation or auxiliary resource for the
// host-admitted authority. Changing authority retires the previous target owner.
func (s *Snapshot) Target(request resourcev2.SchemaRequest, authority string) (*Entry, error) {
	if err := resourcev2.ValidateSchemaRequest(request); err != nil {
		return nil, err
	}
	c := s.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.retired || request.Route.Connection != s.key.Connection {
		return nil, resetRequired()
	}
	if representation := request.Target.Representation; representation != nil {
		return s.representationTargetLocked(request.Type, *representation, authority)
	}
	return s.auxiliaryTargetLocked(request, authority)
}

func (s *Snapshot) representationTargetLocked(resourceType string, representation resourcev2.Representation, authority string) (*Entry, error) {
	id := [2]string{resourceType, representation.ID}
	e := s.entries[id]
	if e == nil {
		return nil, resourcev2.NewError(codeNotFound, "Resource type or representation is not in the route catalog.")
	}
	if e.RepresentationRevision != representation.Revision {
		return nil, resetRequired()
	}
	if e.authority == authority {
		return e, nil
	}
	c := s.catalog
	c.retireEntryLocked(e)
	for key, auxiliary := range s.aux {
		if auxiliary.Type == resourceType && auxiliary.authority != authority {
			c.retireEntryLocked(auxiliary)
			delete(s.aux, key)
		}
	}
	e = s.newEntry(e.Descriptor, e.Target, authority)
	s.entries[id] = e
	return e, nil
}

func (s *Snapshot) auxiliaryTargetLocked(request resourcev2.SchemaRequest, authority string) (*Entry, error) {
	descriptor, ok := s.descriptors[request.Type]
	if !ok {
		return nil, resourcev2.NewError(codeNotFound, "Resource type is not in the route catalog.")
	}
	if err := resourcev2.ValidateAddress(request.Target.Auxiliary.Reference.Address, descriptor.IdentityDimensions); err != nil {
		return nil, err
	}
	auxiliary := *request.Target.Auxiliary
	if auxiliary.Reference.Address.Authority != authority {
		return nil, resetRequired()
	}
	auxiliary.Reference.Address.Scope = slices.Clone(auxiliary.Reference.Address.Scope)
	slices.SortFunc(auxiliary.Reference.Address.Scope, func(a, b resourcev2.ScopeEntry) int {
		if a.Dimension < b.Dimension {
			return -1
		}
		if a.Dimension > b.Dimension {
			return 1
		}
		return 0
	})
	encoded, _ := json.Marshal(auxiliary)
	id := string(encoded)
	if e := s.aux[id]; e != nil {
		return e, nil
	}
	// Retire auxiliary owners from the previous authority and superseded revisions
	// of this exact resource/key.
	for key, e := range s.aux {
		a := e.Target.Auxiliary
		if e.Type == request.Type && (e.authority != authority || (a.Key == auxiliary.Key && reflect.DeepEqual(a.Reference, auxiliary.Reference))) {
			s.catalog.retireEntryLocked(e)
			delete(s.aux, key)
		}
	}
	if len(s.aux) >= s.catalog.policy.MaxRetainedDocuments {
		return nil, pressure("schema target capacity is exhausted")
	}
	if auxiliary.SourceRevision != nil {
		auxiliary.SourceRevision = new(*auxiliary.SourceRevision)
	}
	if auxiliary.Reference.Incarnation != nil {
		auxiliary.Reference.Incarnation = new(*auxiliary.Reference.Incarnation)
	}
	e := s.newEntry(descriptor, resourcev2.SchemaTarget{Representation: nil, Auxiliary: &auxiliary}, authority)
	s.aux[id] = e
	return e, nil
}

func resetRequired() error {
	return resourcev2.NewError(codeResetRequired, "Schema target changed during resolution.")
}

// Current is the final target-observation fence. Content identity is not access.
func (e *Entry) Current(observation string) error {
	c := e.snapshot.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if !e.active || e.snapshot.retired || observation == "" || e.latest != observation || e.flight != nil || time.Since(e.latestAt) >= Freshness {
		return resetRequired()
	}
	return nil
}

// Resolve coalesces complete target resolution, including provider binding lookup.
// Each caller owns a waiter; the last waiter or target retirement cancels work.
func (e *Entry) Resolve(ctx context.Context, resolve BindingSource, fetch DocumentSource) (Resolution, error) {
	return e.resolveObservation(ctx, resolve, fetch, false)
}

// ResolveForView is Resolve for a view: a failed read is retried on the next reader event. Both answer only of the
// catalog revision the target has when they are called, which may mark more than an earlier one did.
func (e *Entry) ResolveForView(ctx context.Context, resolve BindingSource, fetch DocumentSource) (Resolution, error) {
	return e.resolveObservation(ctx, resolve, fetch, true)
}

func (e *Entry) resolveObservation(ctx context.Context, resolve BindingSource, fetch DocumentSource, view bool) (Resolution, error) {
retry:
	if ctx.Err() != nil {
		return Resolution{}, contextError(ctx)
	}
	c := e.snapshot.catalog
	c.mu.Lock()
	if !e.active || e.snapshot.retired {
		c.mu.Unlock()
		return Resolution{}, resetRequired()
	}
	version := e.snapshot.version
	if cached := e.outcome; cached != nil && cached.version == version && (!view || cached.err == nil) && time.Since(cached.observed) < Freshness {
		result, err, publication := cached.result, cached.err, cached.publication
		if publication.Sequence != 0 {
			publication.Descriptor = e.snapshot.descriptors[e.Type]
		}
		c.mu.Unlock()
		// Whoever dropped what it made of this answer makes it again.
		if publication.Sequence != 0 {
			c.resolved(publication)
		}
		return result, err
	}
	flight := e.flight
	if flight == nil {
		workCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		flight = new(resolutionFlight)
		flight.version, flight.done, flight.cancel, flight.stopped = version, make(chan struct{}), cancel, workCtx.Done()
		flight.revision = e.snapshot.revision
		e.flight, e.outcome = flight, nil
		go e.runResolution(workCtx, flight, resolve, fetch)
	}
	flight.waiters++
	c.mu.Unlock()
	select {
	case <-flight.done:
	case <-ctx.Done():
	case <-flight.stopped:
	}
	c.mu.Lock()
	flight.waiters--
	if flight.waiters == 0 && e.flight == flight {
		e.flight = nil
		flight.cancel()
	}
	result, err := flight.result, flight.err
	active := e.active && !e.snapshot.retired
	c.mu.Unlock()
	if ctx.Err() != nil {
		return Resolution{}, contextError(ctx)
	}
	if !active {
		return Resolution{}, resetRequired()
	}
	if flight.version != version {
		// Wait behind the preceding revision, then join or start exactly one new flight. Never label its result with a later revision.
		goto retry
	}
	return result, err
}

func (e *Entry) runResolution(ctx context.Context, flight *resolutionFlight, resolve BindingSource, fetch DocumentSource) {
	result, err := e.resolve(ctx, resolve, fetch)
	c := e.snapshot.catalog
	c.mu.Lock()
	published := false
	if !e.active || e.snapshot.retired || e.flight != flight || flight.waiters == 0 || ctx.Err() != nil {
		if result.Schema != nil {
			c.store.release(result.Schema.Document)
		}
		result, err = Resolution{}, resetRequired()
	} else {
		published = true
		c.sequence++
		result.Observation = strconv.FormatUint(c.sequence, 10)
		e.latest = result.Observation
		e.latestAt = time.Now()
		if e.held != nil {
			c.store.release(e.held)
			e.held = nil
		}
		if result.Schema != nil {
			e.held = result.Schema.Document
		}
		// Binding states are observations; transient provider/capacity errors are not.
		if err == nil || result.Binding.State == schemaStateUnavailable || isDeterministic(err) {
			e.outcome = &resolutionOutcome{version: flight.version, result: result, err: err, observed: time.Now()}
		}
	}
	flight.result, flight.err = result, err
	if e.flight == flight {
		e.flight = nil
	}
	var publication Publication
	if published && c.resolved != nil && e.Target.Representation != nil {
		publication = Publication{Key: e.snapshot.key, Revision: flight.revision, Provider: e.snapshot.provider, Authority: e.authority, Descriptor: e.snapshot.descriptors[e.Type],
			Representation: *e.Target.Representation, Sequence: c.sequence, Result: result, Err: err}
		if e.outcome != nil {
			e.outcome.publication = publication
		}
	}
	c.mu.Unlock()
	if publication.Sequence != 0 {
		c.resolved(publication)
	}
	close(flight.done)
	flight.cancel()
}

func (e *Entry) resolve(ctx context.Context, resolve BindingSource, fetch DocumentSource) (Resolution, error) {
	if ctx.Err() != nil {
		return Resolution{}, contextError(ctx)
	}
	if resolve == nil {
		return Resolution{}, resourcev2.NewError(codeUnsupported, "The provider does not support schema resolution.")
	}
	binding, err := resolve(ctx, resourcev2.SchemaRequest{Route: resourcev2.AccessRoute{Connection: e.snapshot.key.Connection}, Type: e.Type, Target: e.Target})
	if err != nil {
		return Resolution{}, err
	}
	if ctx.Err() != nil {
		return Resolution{}, contextError(ctx)
	}
	result := Resolution{Binding: cloneBinding(binding)}
	if err := resourcev2.ValidateSchemaBinding(binding); err != nil {
		if resourcev2.ErrorCode(err) == codeResourceLimit {
			err = &documentLimitError{err}
		}
		return result, err
	}
	switch binding.State {
	case schemaStateAbsent:
		return result, nil
	case schemaStateUnavailable:
		return result, unavailableBinding(binding)
	case schemaStateAvailable:
		result.Schema, err = e.acquireBinding(ctx, binding, fetch)
		if result.Schema != nil && len(binding.Document) > 0 {
			result.Binding.Document = result.Schema.Document.RawJSON()
		}
		return result, err
	default:
		return result, invalidf("unknown schema binding state")
	}
}

// Capacity failures are retryable pressure, unlike document-specific limits.
type capacityError struct{ error }

func pressure(message string) error {
	return &capacityError{resourcev2.NewError(codeResourceLimit, message)}
}
func (e *capacityError) Unwrap() error { return e.error }

type bindingUnavailableError struct{ error }

func (e *bindingUnavailableError) Unwrap() error { return e.error }

type documentLimitError struct{ error }

func (e *documentLimitError) Unwrap() error { return e.error }

// descriptor returns an immutable current support observation without changing
// the target owner when unrelated capabilities or presentation change.
func (e *Entry) descriptor() resourcev2.ResourceType {
	c := e.snapshot.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.snapshot.descriptors[e.Type]
}

// Permanent says resolving a schema of the same revision again would fail the same way: what was refused is the binding
// or its document. Anything else, room that the catalogue or a plugin lacks at the moment among it, can be asked again.
func Permanent(err error) bool { return err != nil && isDeterministic(err) }

func isDeterministic(err error) bool {
	var capacity *capacityError
	if errors.As(err, &capacity) {
		return false
	}
	var documentLimit *documentLimitError
	return err == nil || errors.As(err, &documentLimit) || resourcev2.ErrorCode(err) == codeInvalidRequest || resourcev2.ErrorCode(err) == codeUnsupported
}

func unavailableBinding(b resourcev2.SchemaBinding) error {
	code := codeUnavailable
	if b.UnavailableReason != nil && *b.UnavailableReason != "" {
		code = *b.UnavailableReason
	}
	return &bindingUnavailableError{resourcev2.NewError(code, "Schema is unavailable for this target.")}
}

func (e *Entry) acquireBinding(ctx context.Context, b resourcev2.SchemaBinding, fetch DocumentSource) (*Schema, error) {
	if ctx.Err() != nil {
		return nil, contextError(ctx)
	}
	rules, err := dialectRulesFor(b.Dialect)
	if err != nil {
		return nil, err
	}
	s := e.snapshot
	var d *Document
	if len(b.Document) > 0 {
		d, err = s.catalog.store.acquire(b.Dialect, b.Document, s.catalog.policy)
	} else if b.DocumentRef == nil {
		return nil, invalidf("available schema binding has no document")
	} else if fetch == nil {
		return nil, resourcev2.NewError(codeUnsupported, "provider does not serve schema documents")
	} else {
		d, err = s.fetchDocument(ctx, documentKey{reference: *b.DocumentRef, dialect: b.Dialect, authority: e.authority}, fetch)
	}
	if err != nil {
		return nil, err
	}
	root, ok := resolveRoot(d, rules, b.Root)
	if !ok {
		s.catalog.store.release(d)
		return nil, invalidf("schema root does not resolve")
	}
	revision := ""
	if b.Revision != nil {
		revision = *b.Revision
	}
	unvalidated := d.reachableUnvalidated(root)
	validation := ValidationFull
	if len(unvalidated) > 0 {
		validation = ValidationReduced
	}
	return &Schema{Document: d, Root: root, Dialect: b.Dialect, SchemaRevision: revision, Validation: validation, Unvalidated: unvalidated}, nil
}

func resolveRoot(d *Document, rules dialectRules, root string) (NodeID, bool) {
	pointer := ""
	if root != "" {
		var ok bool
		pointer, ok = fragmentPointer(root)
		if !ok {
			return 0, false
		}
	}
	if rules.openAPI && pointer == "" {
		return 0, false
	}
	return d.Lookup(pointer)
}

// fetchDocument coalesces exact references only within the admitted authority.
// The store shares immutable content, not observations or provider work.
func (s *Snapshot) fetchDocument(ctx context.Context, key documentKey, fetch DocumentSource) (*Document, error) {
	if ctx.Err() != nil {
		return nil, contextError(ctx)
	}
	c := s.catalog
	c.mu.Lock()
	if s.retired {
		c.mu.Unlock()
		return nil, resetRequired()
	}
	if association, ok := s.documents[key]; ok && time.Since(association.observed) < Freshness {
		if document := c.store.retain(association.digest); document != nil {
			c.mu.Unlock()
			return document, nil
		}
		delete(s.documents, key)
	}
	flight := s.fetches[key]
	if flight == nil {
		workCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		flight = &documentFetch{done: make(chan struct{}), cancel: cancel}
		s.fetches[key] = flight
		go s.runDocumentFetch(workCtx, key, flight, fetch)
	}
	flight.waiters++
	c.mu.Unlock()
	select {
	case <-flight.done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	var document *Document
	if ctx.Err() == nil && flight.document != nil {
		document = c.store.retain(flight.document.Digest)
	}
	err := flight.err
	flight.waiters--
	if flight.waiters == 0 {
		if s.fetches[key] == flight {
			delete(s.fetches, key)
		}
		flight.cancel()
		if flight.document != nil {
			c.store.release(flight.document)
			flight.document = nil
		}
	}
	c.mu.Unlock()
	if ctx.Err() != nil {
		return nil, contextError(ctx)
	}
	return document, err
}

func (s *Snapshot) runDocumentFetch(ctx context.Context, key documentKey, flight *documentFetch, fetch DocumentSource) {
	defer flight.cancel()
	document, err := s.acquireDocument(ctx, key, fetch)
	c := s.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.retired || s.fetches[key] != flight || flight.waiters == 0 || ctx.Err() != nil {
		if document != nil {
			c.store.release(document)
		}
		document, err = nil, resetRequired()
	} else if err == nil {
		s.rememberDocumentLocked(key, document.Digest)
	}
	flight.document, flight.err = document, err
	close(flight.done)
}

func (s *Snapshot) acquireDocument(ctx context.Context, key documentKey, fetch DocumentSource) (*Document, error) {
	if ctx.Err() != nil {
		return nil, contextError(ctx)
	}
	raw, err := fetch(ctx, key.reference)
	if err != nil {
		return nil, err
	}
	if raw.Reference != key.reference {
		return nil, invalidf("schema document reference does not match binding")
	}
	if raw.Dialect != key.dialect {
		return nil, invalidf("schema document dialect does not match binding")
	}
	if ctx.Err() != nil {
		return nil, contextError(ctx)
	}
	return s.catalog.store.acquire(key.dialect, raw.Document, s.catalog.policy)
}

func (s *Snapshot) rememberDocumentLocked(key documentKey, digest [32]byte) {
	if len(s.documents) >= s.catalog.policy.MaxRetainedDocuments {
		var oldest documentKey
		var observed time.Time
		for k, association := range s.documents {
			if observed.IsZero() || association.observed.Before(observed) {
				oldest, observed = k, association.observed
			}
		}
		delete(s.documents, oldest)
	}
	s.documents[key] = documentAssociation{digest: digest, observed: time.Now()}
}
