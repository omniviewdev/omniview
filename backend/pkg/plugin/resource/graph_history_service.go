package resource

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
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
	// maxGraphHistoryCalls is the number of calls that run at once. A call over it waits for a slot for at most
	// graphHistorySlotWait and is then refused, so that a page that loops cannot queue unbounded work behind the history's few
	// readers.
	maxGraphHistoryCalls = 16
	// graphHistorySlotWait is how long a call over the limit waits for a slot before it is refused. Windows that read together
	// (the signal of a change reaches every open graph at once) hold the slots for the length of a read, which is a few tens of
	// milliseconds, so a wait of a quarter of a second lets the reads of one burst follow each other and is short enough that a
	// loop that never lets a slot go is still refused. A call waits no longer than its own deadline.
	graphHistorySlotWait = 250 * time.Millisecond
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

// graphHistoryReachFunc computes the reach of a call: the ingest's, which knows the environments of the connections it
// records. A test replaces it.
type graphHistoryReachFunc func(context.Context, GraphHistoryTarget) (graphHistoryReach, error)

// GraphHistorySettings is what the host reads of the graph history settings. The host's settings provider holds them;
// a test answers from memory.
type GraphHistorySettings interface {
	// Active says whether the history is on as a whole: the person's first switch. Off, nothing is recorded, nothing is read and the
	// history files are left alone, whatever else is set.
	Active() bool
	// Enabled says whether recording is on for a connection of a plugin.
	Enabled(pluginID, connection string) bool
	// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with.
	NeighbourhoodDepth() int
	// RetentionDays is how many days of history are kept.
	RetentionDays() int
	// MaxSizeBytes is the most the history may use, in bytes.
	MaxSizeBytes() int64
	// Promptness is how soon the history commits what the host reports: the person's choice between a history that follows its
	// resources as they change and a smaller one.
	Promptness() graphhistory.Promptness
}

// GraphHistoryService reads the history of the resources of the host's connections: the versions of one resource, the
// resources around it as of an instant, the resources of a type whose names begin with a prefix, what changed in a window,
// and since when each population was observed. It is the only way a window reaches the history, and it records nothing:
// the ingest of the host does.
//
// A connection reads from the history only what that connection is itself observing now. A population, a type and a scope, is
// in the reach of a call only while one of the connection's own sources holds a listing of exactly that population that the
// history took, that was whole when it was taken and has stayed whole, and follows it: not starting, not interrupted, not stopped,
// not refused by the plugin, not listed in part, not waiting for the history to be listed again, and planned from the catalog as
// it is. The history is shared by every connection to the same environment, and sharing changes nothing for what a connection
// does not observe: a connection whose credential cannot read a type or a scope reads nothing of it. Inside the populations it
// observes it reads everything the history holds, whichever connection recorded it and however long ago: reach is by population,
// not by time. The reach is computed for every call from what the sources observe at that moment and is cached nowhere. A call
// about a kind of the connection's plan that it does not observe now is answered UNAVAILABLE, which a page may ask again; any
// other call that reaches nothing is answered as a call about a type that was never recorded.
//
// Every call is admitted as a resource read is: the target is admitted by the host's boundary and checked against the route's
// current catalog, the history is asked for the populations the caller may read now, and the resource a call is about is refused
// before the history is asked when it lies outside them. Every resource that comes back is admitted again before it is shown, and
// refused when it lies outside those populations. A result says how far to trust it: the populations that were not observed,
// whether it reaches before the history starts, and which bound cut it.
type GraphHistoryService struct {
	realm             invocation.ContextScope
	actionWindows     invocation.AuthenticatedWindows
	boundary          *invocation.Boundary
	backend           graphhistory.Backend
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	settings          GraphHistorySettings
	ingest            *GraphIngest
	activity          GraphHistoryActivity
	clock             graphHistoryClock
	maintenance       graphHistoryMaintenance
	reach             graphHistoryReachFunc
	log               logging.Logger
	readTimeout       time.Duration
	statementTimeout  time.Duration
	redactTimeout     time.Duration
	slots             chan struct{}
	diskFree          func() (uint64, error)
}

// WithAuthenticatedActionHistory requires transport-authenticated windows for action history.
// Without this option ActionRuns is unavailable, and the other history calls retain their own realm.
func WithAuthenticatedActionHistory(windows invocation.AuthenticatedWindows) GraphHistoryOption {
	return func(s *GraphHistoryService) {
		s.actionWindows = windows
	}
}

// NewGraphHistoryService returns the service over a backend. The validate function checks a reference against the catalog
// and the authority of its route, and is called for every resource a read returns, so it must not ask the plugin each time:
// the host passes [GraphIngest.ValidateReference], which checks it against the binding of the route. The settings say whether
// recording is on for a connection, the ingest, which may be nil, says what is recorded of it, and the activity, which may be
// nil, shows the long work of the history in the host's activity list.
func NewGraphHistoryService(
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error,
	realm invocation.ContextScope,
	boundary *invocation.Boundary,
	backend graphhistory.Backend,
	settings GraphHistorySettings,
	ingest *GraphIngest,
	activity GraphHistoryActivity,
	log logging.Logger,
	options ...GraphHistoryOption,
) *GraphHistoryService {
	service := &GraphHistoryService{
		realm: realm, actionWindows: invocation.AuthenticatedWindows{WindowRealm: nil}, boundary: boundary, backend: backend,
		validateReference: validateReference, settings: settings, ingest: ingest,
		activity: activity, clock: graphHistorySystemClock{}, maintenance: graphHistoryMaintenance{mu: sync.Mutex{}, cancel: nil, done: nil, wake: make(chan struct{}, 1)},
		reach: func(ctx context.Context, target GraphHistoryTarget) (graphHistoryReach, error) {
			return ingest.reach(ctx, boundary, target)
		},
		log: log, readTimeout: graphHistoryReadTimeout, statementTimeout: graphHistoryStatementTimeout, redactTimeout: graphHistoryRedactTimeout,
		slots: make(chan struct{}, maxGraphHistoryCalls), diskFree: nil,
	}
	for _, option := range options {
		option(service)
	}
	if ingest != nil {
		wake := service.wakeMaintenance
		ingest.settingsChanged.Store(&wake)
	}
	return service
}

// ServiceShutdown stops maintenance and drains ingest before flushing and closing the backend.
// The relay and resource controller shut down first to publish terminal action observations.
func (s *GraphHistoryService) ServiceShutdown() error {
	s.stopMaintenance()
	ctx, cancel := context.WithTimeout(context.Background(), graphHistoryCloseTimeout)
	defer cancel()
	ingestErr := s.ingest.Shutdown(ctx)
	if err := s.backend.Flush(ctx); err != nil && !errors.Is(err, graphhistory.ErrUnavailable) && !errors.Is(err, graphhistory.ErrClosed) {
		s.log.Warnw(ctx, "graph history could not write what it held", "errorClass", telemetryutil.ErrorClass(err))
	}
	return errors.Join(ingestErr, s.backend.Close(ctx))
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
	return s.serveWith(ctx, s.realm, operation, target, timeout, reads, true, run)
}

// serveFree runs a call that answers from what the host holds in memory and waits for no plugin and no backend: it is admitted as every call is
// and runs under the read deadline, but takes no slot. The slots bound the work that reads the history, and a call that only takes or lets go of
// an interest must not queue behind a read that is slow: a window that cannot ask to be told, or cannot let go of what it asked, has no other
// way to learn that the history changed, and a refusal for want of a slot says nothing of the history.
func (s *GraphHistoryService) serveFree(ctx context.Context, operation string, target GraphHistoryTarget, run func(context.Context, *graphHistoryCall) error) error {
	return s.serveWith(ctx, s.realm, operation, target, s.readTimeout, false, false, run)
}

func (s *GraphHistoryService) serveWith(ctx context.Context, realm invocation.ContextScope, operation string, target GraphHistoryTarget, timeout time.Duration, reads, slotted bool, run func(context.Context, *graphHistoryCall) error) error {
	ctx, end := h3StartOperation(ctx, operation,
		attribute.String("plugin_id", target.PluginID),
		attribute.String("connection_id", target.Route.Connection),
	)
	err := s.serveAdmitted(ctx, realm, operation, target, timeout, reads, slotted, run)
	end(&err)
	return err
}

func (s *GraphHistoryService) serveAdmitted(ctx context.Context, realm invocation.ContextScope, operation string, target GraphHistoryTarget, timeout time.Duration, reads, slotted bool, run func(context.Context, *graphHistoryCall) error) error {
	if slotted {
		release, err := s.takeSlot(ctx, timeout)
		if err != nil {
			return err
		}
		defer release()
	}
	if realm != nil {
		ctx = realm.Context(ctx)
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

// takeSlot takes one of the slots of the calls that run at once, and answers what gives it back. A call over the limit waits for a
// slot for at most graphHistorySlotWait, never past the deadline it is to run under, and ends with its own context; it is refused
// when no slot was let go in that time.
func (s *GraphHistoryService) takeSlot(ctx context.Context, timeout time.Duration) (func(), error) {
	release := func() { <-s.slots }
	select {
	case s.slots <- struct{}{}:
		return release, nil
	default:
	}
	select {
	case s.slots <- struct{}{}:
		return release, nil
	case <-s.clock.After(min(graphHistorySlotWait, timeout)):
		return nil, apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many graph history requests are running."), "")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *GraphHistoryService) runCall(ctx context.Context, operation string, target GraphHistoryTarget, reads bool, run func(context.Context, *graphHistoryCall) error) error {
	if reads {
		if err := s.available(ctx, target); err != nil {
			return s.backendError(ctx, operation, err)
		}
	}
	return run(ctx, &graphHistoryCall{
		operation: operation, target: target, located: make(map[graphhistory.Ref]GraphHistoryResource),
		reach: graphHistoryReach{Environment: "", Allow: nil, Locate: nil},
	})
}

// available says whether the history can serve the connection of a call: the history must be on, it must be open, and recording must be on
// for a connection the call names. Info says the same, so a window that asked first is never refused. A history that is off is not asked
// anything, so that its files are left alone.
func (s *GraphHistoryService) available(ctx context.Context, target GraphHistoryTarget) error {
	if !s.settings.Active() {
		return graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	info, err := s.backend.Info(ctx)
	if err != nil {
		return err
	}
	if !info.Available {
		return graphhistory.Unavailable(info.Reason)
	}
	if target.Route.Connection != "" && !s.settings.Enabled(target.PluginID, target.Route.Connection) {
		return graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	return nil
}

// admitTarget admits what a call names, as the graph service admits the root of a read: a resource is admitted and
// checked against its route's catalog and authority, and a connection, or nothing at all, is admitted as a target
// without an object. Only a window of the host may ask.
func (s *GraphHistoryService) admitTarget(ctx context.Context, operation string, target GraphHistoryTarget) (context.Context, error) {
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

// reachOf computes the reach of a call, and checks the allow list it returns. A call about a resource is about one the caller may
// read: a resource of a type or a scope outside the list is answered as one that was never recorded, before the history is asked
// anything, so that what the history says of the neighbours or the versions of a resource it was not allowed to read is never
// passed on.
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
	if reference := call.target.Reference; reference != nil && !graphHistoryAllowed(reach.Allow, subject(reach, *reference)) {
		return s.backendError(ctx, call.operation, graphhistory.ErrNotFound)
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
// named for the caller, or that the boundary refuses, fails the whole call and is never shown. The key of its address
// is the host's own, the one a live record of the resource carries.
func (s *GraphHistoryService) resourceOf(ctx context.Context, call *graphHistoryCall, ref graphhistory.Ref) (GraphHistoryResource, error) {
	if !graphHistoryAllowed(call.reach.Allow, ref) {
		return GraphHistoryResource{}, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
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
	addressKey, err := registry.CanonicalAddressKey(location.Reference.Address)
	if err != nil {
		return GraphHistoryResource{}, err
	}
	resource := GraphHistoryResource{PluginID: location.PluginID, Route: location.Route, Reference: location.Reference, AddressKey: addressKey}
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
