package resource

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Bounds of the calls of GraphHistoryService.
const (
	// graphHistoryReadTimeout is the deadline of a read, as the deadline of a related read is.
	graphHistoryReadTimeout = 5 * time.Second
	// graphHistoryStatementTimeout is the deadline of a statement, which may scan more than a read does.
	graphHistoryStatementTimeout = 10 * time.Second
	// graphHistoryCloseTimeout is how long shutdown waits for the history to write what it holds.
	graphHistoryCloseTimeout = 5 * time.Second
	// maxGraphHistoryCalls is the number of calls that run at once. A call over it is refused, so that a page that loops
	// cannot queue unbounded work behind the history's few readers.
	maxGraphHistoryCalls = 16
)

// graphHistoryReach is what a call may reach: the environment recorded for its connection, the populations it may
// read, and how to name a resource of the history in the caller's own terms.
type graphHistoryReach struct {
	// Environment is the environment recorded for the connection the call names. It is empty for a call that names none.
	Environment graphhistory.Environment
	// Allow is what the caller may read now. It is never empty: a caller that may read nothing has no reach.
	Allow []graphhistory.Population
	// Locate names a resource of the history as the caller's connections name it, with the current authority of
	// the connection, and reports false when the caller has no connection to its environment now.
	Locate func(graphhistory.Ref) (graphHistoryLocation, bool)
}

// graphHistoryLocation is a recorded resource named in the host's terms.
type graphHistoryLocation struct {
	PluginID  string
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// graphHistoryReachFunc computes the reach of a call.
//
// Computing it is the one part of a read that the ingest slice completes: it needs the map from the host's
// connections to the environments the ingest ensured, which does not exist before the ingest does. See
// noGraphHistoryReach.
type graphHistoryReachFunc func(context.Context, GraphHistoryTarget) (graphHistoryReach, error)

// noGraphHistoryReach is the reach until the ingest exists: no connection has an environment, so no population can be
// read and every read answers as it does for a connection that nothing was recorded for. The ingest slice replaces it
// with the allow list of the caller's current permissions over the environments of the connections it observes.
func noGraphHistoryReach(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
	return graphHistoryReach{Environment: "", Allow: nil, Locate: nil}, resourcev2.NewError("NOT_FOUND", "No history is recorded for this connection.")
}

// GraphHistoryService reads the history of the resources of the host's connections: the versions of one resource, the
// resources around it as of an instant, what changed in a window, and since when each population was observed. It is
// the only way a window reaches the history, and it records nothing: the ingest of the host does.
//
// Every call is admitted as a resource read is: the target is admitted by the host's boundary and checked against the
// route's current catalog, the history is asked for the populations the caller may read now, and every resource that
// comes back is admitted again before it is shown. A result says how far to trust it: the populations that were not
// observed, whether it reaches before the history starts, and which bound cut it.
type GraphHistoryService struct {
	realm             invocation.ContextScope
	boundary          *invocation.Boundary
	backend           graphhistory.Backend
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	reach             graphHistoryReachFunc
	log               logging.Logger
	readTimeout       time.Duration
	statementTimeout  time.Duration
	slots             chan struct{}
}

// NewGraphHistoryService returns the service over a backend. The validate function checks a reference against its
// route's current catalog and authority, as the graph service does.
func NewGraphHistoryService(
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error,
	realm invocation.ContextScope,
	boundary *invocation.Boundary,
	backend graphhistory.Backend,
	log logging.Logger,
) *GraphHistoryService {
	return &GraphHistoryService{
		realm: realm, boundary: boundary, backend: backend, validateReference: validateReference,
		reach: noGraphHistoryReach, log: log, readTimeout: graphHistoryReadTimeout, statementTimeout: graphHistoryStatementTimeout,
		slots: make(chan struct{}, maxGraphHistoryCalls),
	}
}

// ServiceShutdown closes the history: it writes what it holds, ends what it recorded and releases its files. The
// service is registered after the resource service, so it shuts down before the sources do.
func (s *GraphHistoryService) ServiceShutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), graphHistoryCloseTimeout)
	defer cancel()
	return s.backend.Close(ctx)
}

// graphHistoryCall is the state of one call.
type graphHistoryCall struct {
	operation string
	target    GraphHistoryTarget
	reach     graphHistoryReach
	located   map[graphhistory.Ref]GraphHistoryResource
}

// serve runs one call: it takes a slot, admits the target and runs the call under a deadline. A call that reads checks
// first that the history can serve the connection it names. Whatever serve returns is in the host's words.
func (s *GraphHistoryService) serve(ctx context.Context, operation string, target GraphHistoryTarget, timeout time.Duration, reads bool, run func(context.Context, *graphHistoryCall) error) error {
	ctx, end := h3StartOperation(ctx, operation,
		attribute.String("plugin_id", target.PluginID),
		attribute.String("connection_id", target.Route.Connection),
	)
	err := s.serveAdmitted(ctx, operation, target, timeout, reads, run)
	end(&err)
	return err
}

func (s *GraphHistoryService) serveAdmitted(ctx context.Context, operation string, target GraphHistoryTarget, timeout time.Duration, reads bool, run func(context.Context, *graphHistoryCall) error) error {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many graph history requests are running."), "")
	}
	ctx, err := s.admitTarget(ctx, operation, target)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err = s.runCall(runCtx, operation, target, reads, run)
	finishResource(ctx, &err)
	return err
}

func (s *GraphHistoryService) runCall(ctx context.Context, operation string, target GraphHistoryTarget, reads bool, run func(context.Context, *graphHistoryCall) error) error {
	if reads {
		if err := s.available(ctx); err != nil {
			return s.backendError(ctx, operation, err)
		}
	}
	return run(ctx, &graphHistoryCall{
		operation: operation, target: target, located: make(map[graphhistory.Ref]GraphHistoryResource),
		reach: graphHistoryReach{Environment: "", Allow: nil, Locate: nil},
	})
}

// available says whether the history can serve a read: it must be open. Info says the same, so a window that asked
// first is never refused.
func (s *GraphHistoryService) available(ctx context.Context) error {
	info, err := s.backend.Info(ctx)
	if err != nil {
		return err
	}
	if !info.Available {
		return graphhistory.Unavailable(info.Reason)
	}
	return nil
}

// admitTarget admits what a call names, as the graph service admits the root of a read: a resource is admitted and
// checked against its route's catalog and authority, and a connection, or nothing at all, is admitted as a target
// without an object. Only a window of the host may ask.
func (s *GraphHistoryService) admitTarget(ctx context.Context, operation string, target GraphHistoryTarget) (context.Context, error) {
	if s.realm != nil {
		ctx = s.realm.Context(ctx)
	}
	if target.Reference != nil {
		return s.admitReference(ctx, operation, target.PluginID, target.Route, *target.Reference)
	}
	admitted, err := s.boundary.Admit(ctx, operation, invocation.Target{
		Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return admitted, err
	}
	err = requireTrustedUI(admitted)
	finishResource(admitted, &err)
	return admitted, err
}

// admitReference admits one resource for an operation: the boundary admits the target, the address must be valid, a
// connection is required and the route's catalog and authority must be current. What the boundary refuses it says in
// its own words, and what fails after it is classed with the request's ID.
func (s *GraphHistoryService) admitReference(ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (context.Context, error) {
	admitted, err := s.boundary.Admit(ctx, operation, referenceTarget(pluginID, route, reference))
	if err != nil {
		return admitted, err
	}
	err = s.checkReference(admitted, pluginID, route, reference)
	finishResource(admitted, &err)
	return admitted, err
}

func (s *GraphHistoryService) checkReference(admitted context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
	if err := requireTrustedUI(admitted); err != nil {
		return err
	}
	if err := resourcev2.ValidateAddress(reference.Address); err != nil {
		return err
	}
	if route.Connection == "" {
		return resourcev2.NewError("INVALID_REQUEST", "connection route is required")
	}
	return s.validateReference(admitted, pluginID, route, reference)
}

// requireTrustedUI refuses a caller that is not a window of the host that owns the call.
func requireTrustedUI(ctx context.Context) error {
	request, admitted := invocation.FromContext(ctx)
	if !admitted || request.Principal().Origin() != invocation.TrustedUI || !request.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Graph history is read by the host's windows only.")
	}
	return nil
}

// reachOf computes the reach of a call, and checks the allow list it returns.
func (s *GraphHistoryService) reachOf(ctx context.Context, call *graphHistoryCall) error {
	reach, err := s.reach(ctx, call.target)
	if err != nil {
		return err
	}
	if len(reach.Allow) > graphhistory.MaxAllow {
		return resourcev2.NewError("RESOURCE_LIMIT", "The caller can reach more populations than one read covers.")
	}
	if err = graphhistory.ValidateAllow(reach.Allow); err != nil {
		return s.backendError(ctx, call.operation, err)
	}
	call.reach = reach
	return nil
}

// subject names the resource a call is about in the history's terms: the environment of the connection, the type, the
// scope key and the ID of the address. The authority and the provider belong to the connection, not to the resource,
// and the history never sees them.
func subject(reach graphHistoryReach, reference resourcev2.ResourceReference) graphhistory.Ref {
	return graphhistory.Ref{
		Environment: reach.Environment,
		Type:        reference.Address.Type,
		Scope:       graphhistory.ScopeKey(scopeEntries(reference.Address.Scope)),
		Name:        reference.Address.ID,
	}
}

func scopeEntries(scope []resourcev2.ScopeEntry) []graphhistory.ScopeEntry {
	entries := make([]graphhistory.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return entries
}

// resourceOf names a resource the history returned in the caller's terms, and admits it again, once for a call. The
// history was asked for what the caller may read, and it is not trusted to have kept to it: a resource that cannot be
// named for the caller, or that the boundary refuses, fails the whole call and is never shown.
func (s *GraphHistoryService) resourceOf(ctx context.Context, call *graphHistoryCall, ref graphhistory.Ref) (GraphHistoryResource, error) {
	if known, ok := call.located[ref]; ok {
		return known, nil
	}
	var location graphHistoryLocation
	located := false
	if call.reach.Locate != nil {
		location, located = call.reach.Locate(ref)
	}
	if !located {
		return GraphHistoryResource{}, resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
	}
	if _, err := s.admitReference(ctx, call.operation, location.PluginID, location.Route, location.Reference); err != nil {
		return GraphHistoryResource{}, err
	}
	resource := GraphHistoryResource(location)
	call.located[ref] = resource
	return resource, nil
}

// backendError turns what the history or the reach computation returned into the host's words. Only the error classes
// of the seam are told apart, and none of the text of an error reaches a window: a file error names a path.
func (s *GraphHistoryService) backendError(ctx context.Context, operation string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		return resourcev2.NewError("UNAVAILABLE", "Graph history is not available.")
	case errors.Is(err, graphhistory.ErrInvalid):
		return resourcev2.NewError("INVALID_REQUEST", "The graph history request is not valid.")
	case errors.Is(err, graphhistory.ErrNotFound):
		return resourcev2.NewError("NOT_FOUND", "No history was found for this request.")
	case errors.Is(err, graphhistory.ErrLimit):
		return resourcev2.NewError("RESOURCE_LIMIT", "The graph history request is over a limit.")
	}
	s.log.Warnw(ctx, "graph history failed", "operation", operation, "errorClass", telemetryutil.ErrorClass(err))
	return resourcev2.NewError("INTERNAL", "Graph history could not complete the request.")
}
