// Package connshare brokers invocation-scoped access to another plugin's resources.
package connshare

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
)

// Resources is the host resource boundary, not the owner's native client.
type Resources interface {
	ObserveCatalog(context.Context, string, v2.AccessRoute) (v2.Catalog, resource.Observation, error)
	Catalog(context.Context, string, v2.CatalogRequest) (v2.Catalog, error)
	ResolveTarget(context.Context, string, resource.ResolveTargetRequest) (resource.ResolvedTarget, error)
	ResolveSchema(context.Context, string, v2.SchemaRequest) (v2.SchemaBinding, error)
	GetSchemaDocument(context.Context, string, v2.SchemaDocumentRequest) (v2.SchemaDocument, error)
	Get(context.Context, string, resource.HostGetRequest) (viewdata.HostRecord, error)
	Enumerate(context.Context, string, resource.HostEnumerateRequest) (resource.HostSourcePage, error)
	Mutate(context.Context, string, v2.MutationRequest) (v2.Record, error)
	// Withheld is records of a type of owner's connection as they may be lent: with every value that the type's schema
	// says can only be written taken out. It reports whether the schema marks any such place, and fails where that
	// cannot be told yet.
	Withheld(ctx context.Context, owner string, route v2.AccessRoute, typ, representation string, records []v2.Record) ([]v2.Record, bool, error)
}

type call struct {
	ctx         context.Context
	cancel      context.CancelFunc
	owner       string
	route       v2.AccessRoute
	grant       config.ConnectionGrant
	readonly    bool
	catalog     v2.Catalog
	observation resource.Observation
	validate    func() error
	unregister  func()
	targets     map[string]v2.ReadTarget
	// listed holds the types of the owner's catalog, and never those of them that are never lent.
	listed, never map[string]bool
}

// routeWatch is a watcher of one owner route: its cancel runs when the route retires.
type routeWatch struct {
	owner, connection string
	cancel            context.CancelFunc
}

// Service is bound to exactly one consumer process. Close retires all its calls.
type Service struct {
	mu        sync.Mutex
	consumer  string
	resources Resources
	boundary  *invocation.Boundary
	closed    bool
	calls     map[string]*call
	watches   map[*routeWatch]struct{}
}

func New(consumer string, resources Resources, boundary *invocation.Boundary) *Service {
	return &Service{
		mu: sync.Mutex{}, consumer: consumer, resources: resources, boundary: boundary, closed: false,
		calls: make(map[string]*call), watches: make(map[*routeWatch]struct{}),
	}
}

type ownerPinKey struct{}

// WithOwnerPin carries into a call the observation of the owner's connection that the person approved the call on. A grant that
// [Service.Begin] is asked for with this pin is made on that instance of the connection or not at all.
func WithOwnerPin(ctx context.Context, observation resource.Observation) context.Context {
	return context.WithValue(ctx, ownerPinKey{}, observation)
}

// OwnerPin answers the observation that [WithOwnerPin] carried.
func OwnerPin(ctx context.Context) (resource.Observation, bool) {
	observation, ok := ctx.Value(ownerPinKey{}).(resource.Observation)
	return observation, ok
}

func ownerChanged() error {
	return v2.NewError("RESET_REQUIRED", "The owner connection changed.")
}

// WatchRoute answers a context that ends with ctx, or when the owner's route retires for this consumer: the connection changes or
// stops, the owner stops, or this service closes. It is how a call that waits for the person's answer ends with what it was about.
func (s *Service) WatchRoute(ctx context.Context, owner string, route v2.AccessRoute) context.Context {
	watched, cancel := context.WithCancel(ctx)
	watch := &routeWatch{owner: owner, connection: route.Connection, cancel: cancel}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		return watched
	}
	s.watches[watch] = struct{}{}
	s.mu.Unlock()
	context.AfterFunc(watched, func() {
		s.mu.Lock()
		delete(s.watches, watch)
		s.mu.Unlock()
	})
	return watched
}

func inactive() error {
	return v2.NewError("DELEGATION_NOT_ACTIVE", "The delegated tool call is not active.")
}
func denied() error {
	return v2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
}

// Begin pins one owner catalog and installs its authority on the admitted call.
// validate must check current manifests, owner process, connection state and grants.
// A non-nil pinned is the instance of the owner's connection that the call was approved on: the catalog that Begin pins must be that
// instance, so a connection replaced under the same id since then is refused, and nothing of the approval passes to it.
// asked are the type patterns of the consumer's requirement: of what the owner could not read, the consumer is told what
// they reach.
func (s *Service) Begin(ctx context.Context, owner string, route v2.AccessRoute, grant config.ConnectionGrant, readonly bool, pinned *resource.Observation, validate func() error, asked ...string) ([]byte, func(), error) {
	if ctx == nil || owner == "" || route.Connection == "" || validate == nil || s.resources == nil {
		return nil, nil, inactive()
	}
	if err := validate(); err != nil {
		return nil, nil, err
	}
	unregister, err := s.boundary.RegisterDelegation(ctx, invocation.Delegation{Consumer: s.consumer, Owner: owner, Connection: route.Connection, ReadOnly: readonly, Grant: grant})
	if err != nil {
		return nil, nil, err
	}
	callCtx, cancel := context.WithCancel(ctx)
	catalog, observation, err := s.resources.ObserveCatalog(callCtx, owner, route)
	if err == nil && pinned != nil && !observation.Same(*pinned) {
		err = ownerChanged()
	}
	if err != nil {
		cancel()
		unregister()
		return nil, nil, err
	}
	filtered := catalog
	filtered.Types = make([]v2.ResourceType, 0, len(catalog.Types))
	listed, never := make(map[string]bool, len(catalog.Types)), map[string]bool{}
	for _, typ := range catalog.Types {
		listed[typ.Type] = true
		if resource.NeverLent(typ) {
			never[typ.Type] = true
		}
		terms := access.Terms{
			Running: true, Asked: grant.Allows("catalog", typ.Type), Exported: grant.Allows("catalog", typ.Type),
			Listed: true, NeverLent: never[typ.Type],
		}
		if access.Judge(s.consumer, access.Key{Plugin: owner, Connection: route.Connection}, terms).State == access.Lent {
			filtered.Types = append(filtered.Types, typ)
		}
	}
	filtered.Unread = nil
	for _, selector := range catalog.Unread {
		if slices.ContainsFunc(asked, func(pattern string) bool { return typeselect.Overlaps(pattern, selector) }) {
			filtered.Unread = append(filtered.Unread, selector)
		}
	}
	var token [32]byte
	if _, err = rand.Read(token[:]); err != nil {
		cancel()
		unregister()
		return nil, nil, err
	}
	key := hex.EncodeToString(token[:])
	entry := &call{ctx: callCtx, cancel: cancel, owner: owner, route: route, grant: grant, readonly: readonly, catalog: filtered, observation: observation, validate: validate, unregister: unregister, targets: make(map[string]v2.ReadTarget), listed: listed, never: never}
	s.mu.Lock()
	if s.closed || s.calls[key] != nil {
		s.mu.Unlock()
		cancel()
		unregister()
		return nil, nil, inactive()
	}
	s.calls[key] = entry
	s.mu.Unlock()
	stop := func() { s.retire(key, entry) }
	context.AfterFunc(callCtx, stop)
	return token[:], stop, nil
}

func (s *Service) retire(key string, entry *call) {
	s.mu.Lock()
	if s.calls[key] != entry {
		s.mu.Unlock()
		return
	}
	delete(s.calls, key)
	s.mu.Unlock()
	entry.cancel()
	entry.unregister()
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	entries := s.calls
	s.calls = make(map[string]*call)
	watches := s.watches
	s.watches = make(map[*routeWatch]struct{})
	s.mu.Unlock()
	for _, entry := range entries {
		entry.cancel()
		entry.unregister()
	}
	for watch := range watches {
		watch.cancel()
	}
}

// RetireOwner cancels calls that borrowed a retired owner process.
func (s *Service) RetireOwner(owner string) {
	s.retireRoute(owner, "")
}

// RetireConnection cancels every capability for a changing owner route.
func (s *Service) RetireConnection(owner, connection string) {
	s.retireRoute(owner, connection)
}

func (s *Service) retireRoute(owner, connection string) {
	s.mu.Lock()
	var retired []*call
	for key, entry := range s.calls {
		if entry.owner == owner && (connection == "" || entry.route.Connection == connection) {
			delete(s.calls, key)
			retired = append(retired, entry)
		}
	}
	var watches []*routeWatch
	for watch := range s.watches {
		if watch.owner == owner && (connection == "" || watch.connection == connection) {
			delete(s.watches, watch)
			watches = append(watches, watch)
		}
	}
	s.mu.Unlock()
	for _, watch := range watches {
		watch.cancel()
	}
	for _, entry := range retired {
		entry.cancel()
		entry.unregister()
	}
}

func (s *Service) acquire(ctx context.Context, token []byte, owner string, route v2.AccessRoute) (*call, context.Context, func(), error) {
	if len(token) != 32 || ctx == nil {
		return nil, nil, nil, inactive()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	entry := s.calls[hex.EncodeToString(token)]
	s.mu.Unlock()
	if entry == nil || entry.owner != owner || entry.route != route || entry.ctx.Err() != nil {
		return nil, nil, nil, inactive()
	}
	if err := entry.validate(); err != nil {
		return nil, nil, nil, err
	}
	joined, cancel := context.WithCancel(entry.ctx)
	stop := context.AfterFunc(ctx, cancel)
	return entry, resource.WithObservation(joined, entry.observation), func() { stop(); cancel() }, nil
}

func (s *Service) finish(entry *call, ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := entry.validate(); err != nil {
		return err
	}
	if _, err := s.resources.Catalog(ctx, entry.owner, v2.CatalogRequest{Route: entry.route}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return entry.validate()
}

func (s *Service) Catalog(ctx context.Context, token []byte, owner string, req v2.CatalogRequest) (v2.Catalog, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, req.Route)
	if err != nil {
		return v2.Catalog{}, err
	}
	defer done()
	if req.Refresh {
		if _, err := s.resources.Catalog(callCtx, owner, req); err != nil {
			return v2.Catalog{}, err
		}
	}
	if err = s.finish(entry, callCtx); err != nil {
		return v2.Catalog{}, err
	}
	return entry.catalog, nil
}
func (s *Service) ResolveTarget(ctx context.Context, token []byte, owner string, req hostconnections.ResolveTargetRequest) (hostconnections.ResolvedTarget, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, req.Route)
	if err != nil {
		return hostconnections.ResolvedTarget{}, err
	}
	defer done()
	if !entry.grant.Allows("catalog", req.Type) || entry.never[req.Type] {
		return hostconnections.ResolvedTarget{}, denied()
	}
	if !entry.listed[req.Type] {
		return hostconnections.ResolvedTarget{}, v2.NewError("UNAVAILABLE", "The owner has not listed this type, so what it holds is not known.")
	}
	out, err := s.resources.ResolveTarget(callCtx, owner, resource.ResolveTargetRequest{Route: req.Route, Type: req.Type, Scope: req.Scope, Representation: req.Representation})
	if err != nil {
		return hostconnections.ResolvedTarget{}, err
	}
	if err = s.finish(entry, callCtx); err != nil {
		return hostconnections.ResolvedTarget{}, err
	}
	target, _, err := v2.CanonicalReadTarget(out.Target)
	if err != nil {
		return hostconnections.ResolvedTarget{}, err
	}
	s.mu.Lock()
	if s.calls[hex.EncodeToString(token)] != entry {
		s.mu.Unlock()
		return hostconnections.ResolvedTarget{}, inactive()
	}
	entry.targets[out.TargetID] = target
	s.mu.Unlock()
	return hostconnections.ResolvedTarget{TargetID: out.TargetID, Target: target}, nil
}

// schemaAllowed checks the granted type and exact selected target before any
// resolver/document call. Shared document identity never widens this admission.
func schemaAllowed(entry *call, request v2.SchemaRequest) bool {
	if v2.ValidateSchemaRequest(request) != nil || request.Route != entry.route || !entry.grant.Allows("catalog", request.Type) {
		return false
	}
	for _, typ := range entry.catalog.Types {
		if typ.Type != request.Type {
			continue
		}
		if representation := request.Target.Representation; representation != nil {
			for _, declared := range typ.Representations {
				if declared == *representation {
					return true
				}
			}
			return false
		}
		return v2.ValidateAddress(request.Target.Auxiliary.Reference.Address, typ.IdentityDimensions) == nil &&
			request.Target.Auxiliary.Reference.Address.Provider == entry.catalog.Provider
	}
	return false
}

func (s *Service) finishSchema(entry *call, ctx context.Context, token []byte, request v2.SchemaRequest) error {
	if err := s.finish(entry, ctx); err != nil {
		return err
	}
	s.mu.Lock()
	active := s.calls[hex.EncodeToString(token)] == entry
	allowed := active && schemaAllowed(entry, request)
	s.mu.Unlock()
	if !active {
		return inactive()
	}
	if !allowed {
		return denied()
	}
	return nil
}

func (s *Service) ResolveSchema(ctx context.Context, token []byte, owner string, request v2.SchemaRequest) (v2.SchemaBinding, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, request.Route)
	if err != nil {
		return v2.SchemaBinding{}, err
	}
	defer done()
	if !schemaAllowed(entry, request) {
		return v2.SchemaBinding{}, denied()
	}
	out, err := s.resources.ResolveSchema(callCtx, owner, request)
	if err != nil {
		return v2.SchemaBinding{}, err
	}
	if err := s.finishSchema(entry, callCtx, token, request); err != nil {
		return v2.SchemaBinding{}, err
	}
	return out, nil
}

func (s *Service) GetSchemaDocument(ctx context.Context, token []byte, owner string, request v2.SchemaDocumentRequest) (v2.SchemaDocument, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, request.Request.Route)
	if err != nil {
		return v2.SchemaDocument{}, err
	}
	defer done()
	if v2.ValidateSchemaDocumentRequest(request) != nil || !schemaAllowed(entry, request.Request) {
		return v2.SchemaDocument{}, denied()
	}
	// The host owns the live target/reference association and independently
	// revalidates its original generation and principal before returning bytes.
	out, err := s.resources.GetSchemaDocument(callCtx, owner, request)
	if err != nil {
		return v2.SchemaDocument{}, err
	}
	if out.Reference != request.Reference {
		return v2.SchemaDocument{}, v2.NewError("RESET_REQUIRED", "Schema document association changed.")
	}
	if err := s.finishSchema(entry, callCtx, token, request.Request); err != nil {
		return v2.SchemaDocument{}, err
	}
	return out, nil
}
func (s *Service) target(token []byte, entry *call, id string) (v2.ReadTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls[hex.EncodeToString(token)] != entry {
		return v2.ReadTarget{}, false
	}
	t, ok := entry.targets[id]
	return t, ok
}
func targetMatchesReference(target v2.ReadTarget, route v2.AccessRoute, reference v2.ResourceReference) bool {
	a := reference.Address
	if target.Route != route || target.Provider != a.Provider || target.Authority != a.Authority || target.Type != a.Type {
		return false
	}
	for _, constraint := range target.Scope {
		if constraint.Match == v2.ScopeAny {
			continue
		}
		found := false
		for _, entry := range a.Scope {
			if entry.Dimension == constraint.Dimension && constraint.Values != nil && slices.Contains(*constraint.Values, entry.Value) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func (s *Service) Get(ctx context.Context, token []byte, owner, id string, req v2.GetRequest) (v2.Record, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, req.Route)
	if err != nil {
		return v2.Record{}, err
	}
	defer done()
	target, ok := s.target(token, entry, id)
	if !ok {
		return v2.Record{}, inactive()
	}
	if !targetMatchesReference(target, req.Route, req.Reference) || target.Representation != req.Representation || !entry.grant.Allows("get", target.Type) || entry.never[target.Type] {
		return v2.Record{}, denied()
	}
	out, err := s.resources.Get(callCtx, owner, resource.HostGetRequest{TargetID: id, Request: req})
	if err != nil {
		return v2.Record{}, err
	}
	lent, _, err := s.resources.Withheld(callCtx, owner, req.Route, target.Type, target.Representation, []v2.Record{out.Record})
	if err != nil {
		return v2.Record{}, err
	}
	if err = s.finish(entry, callCtx); err != nil {
		return v2.Record{}, err
	}
	return lent[0], nil
}
func (s *Service) Enumerate(ctx context.Context, token []byte, owner, id string, req v2.EnumerateRequest) (v2.SourcePage, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, req.Target.Route)
	if err != nil {
		return v2.SourcePage{}, err
	}
	defer done()
	target, ok := s.target(token, entry, id)
	if !ok {
		return v2.SourcePage{}, inactive()
	}
	_, wanted, err := v2.CanonicalReadTarget(req.Target)
	if err != nil {
		return v2.SourcePage{}, err
	}
	_, actual, err := v2.CanonicalReadTarget(target)
	if err != nil || actual != wanted || !entry.grant.Allows("enumerate", target.Type) || entry.never[target.Type] {
		return v2.SourcePage{}, denied()
	}
	out, err := s.resources.Enumerate(callCtx, owner, resource.HostEnumerateRequest{TargetID: id, Request: req})
	if err != nil {
		return v2.SourcePage{}, err
	}
	page := v2.SourcePage{Records: make([]v2.Record, 0, len(out.Records)), NextCursor: out.SourcePage.NextCursor, Count: out.SourcePage.Count, Coverage: out.SourcePage.Coverage, Consistency: out.SourcePage.Consistency, SourceRevision: out.SourcePage.SourceRevision}
	for _, row := range out.Records {
		page.Records = append(page.Records, row.Record)
	}
	if page.Records, _, err = s.resources.Withheld(callCtx, owner, req.Target.Route, target.Type, target.Representation, page.Records); err != nil {
		return v2.SourcePage{}, err
	}
	if err = s.finish(entry, callCtx); err != nil {
		return v2.SourcePage{}, err
	}
	return page, nil
}

// unknownWrite is what a borrower is told of a write that was sent and whose result cannot be given.
func unknownWrite() error {
	return actions.MarkOutcomeUnknown(v2.NewError("INTERNAL",
		"The change was sent, and the connection it went through ended before its result could be given. Read the object before writing it again."))
}

func (s *Service) Update(ctx context.Context, token []byte, owner, id string, req v2.MutationRequest) (v2.Record, error) {
	entry, callCtx, done, err := s.acquire(ctx, token, owner, req.Route)
	if err != nil {
		return v2.Record{}, err
	}
	defer done()
	target, ok := s.target(token, entry, id)
	if !ok {
		return v2.Record{}, inactive()
	}
	if entry.readonly || req.Operation != "update" || req.ExpectedRevision == nil || *req.ExpectedRevision == "" || !targetMatchesReference(target, req.Route, req.Reference) || !entry.grant.Allows("update", target.Type) || entry.never[target.Type] {
		return v2.Record{}, denied()
	}
	// A borrower was given the object without its write-only values: writing it back whole would erase them.
	if _, marked, markedErr := s.resources.Withheld(callCtx, owner, req.Route, target.Type, target.Representation, nil); markedErr != nil {
		return v2.Record{}, markedErr
	} else if marked {
		return v2.Record{}, v2.NewError("GRANT_DENIED", actions.ApplyWriteOnlyRefusal)
	}
	out, err := s.resources.Mutate(callCtx, owner, req)
	if err != nil {
		// A write that was sent, and for which the owner's plugin gave no reason of its own, was cut: it may have been made.
		var reason *v2.ResourceOperationError
		if actions.OutcomeUnknown(err) && (!errors.As(err, &reason) || reason.Code == "CANCELLED") {
			return v2.Record{}, unknownWrite()
		}
		return v2.Record{}, err
	}
	if err = s.finish(entry, callCtx); err != nil {
		// The write was made: a grant that ended or an owner that restarted during it must not read as a write that failed.
		return v2.Record{}, unknownWrite()
	}
	// The type marks nothing, or the write was refused above: what was written is answered as it is.
	return out, nil
}

var _ hostconnections.Service = (*Service)(nil)
