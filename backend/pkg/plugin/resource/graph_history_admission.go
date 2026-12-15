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

// Bounds of the calls of the services of the graph history.
const (
	// graphHistoryReadTimeout is the deadline of a read, as the deadline of a related read is.
	graphHistoryReadTimeout = 5 * time.Second
	// graphHistoryStatementTimeout is the deadline of a statement, which may scan more than a read does.
	graphHistoryStatementTimeout = 10 * time.Second
	// maxGraphHistoryCalls is the number of calls that run at once. A call over it waits for a slot for at most
	// graphHistorySlotWait and is then refused, so that a page that loops cannot queue unbounded work behind the
	// history's few readers.
	maxGraphHistoryCalls = 16
	// graphHistorySlotWait is how long a call over the limit waits for a slot before it is refused. Windows that read
	// together (the signal of a change reaches every open graph at once) hold the slots for the length of a read, which
	// is a few tens of milliseconds, so a wait of a quarter of a second lets the reads of one burst follow each other
	// and is short enough that a loop that never lets a slot go is still refused. A call waits no longer than its own
	// deadline.
	graphHistorySlotWait = 250 * time.Millisecond
)

// GraphHistoryAdmission is what the services of the graph history stand on, and share: how a call is admitted, the one
// pool of slots that bounds the calls that run at once, the deadlines of a read and of a statement, whether the history
// can serve the connection a call names, and what a window is told when it cannot. The service that reads the history
// ([GraphHistoryService]) and the service that a person maintains it with ([GraphHistoryAdminService]) are built over
// one, so a window that asks both draws on the same slots. It is not a Wails service: nothing a window can call is
// on it.
type GraphHistoryAdmission struct {
	realm             invocation.ContextScope
	boundary          *invocation.Boundary
	backend           graphhistory.Backend
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	settings          GraphHistorySettings
	ingest            *GraphIngest
	clock             graphHistoryClock
	log               logging.Logger
	readTimeout       time.Duration
	statementTimeout  time.Duration
	slots             chan struct{}
}

// NewGraphHistoryAdmission returns what the services of the graph history stand on, over a backend. The validate
// function checks a reference against the catalog and the authority of its route, and is called for every resource a
// read returns, so it must not ask the plugin each time: the host passes [GraphIngest.ValidateReference], which checks
// it against the binding of the route. The settings say whether recording is on for a connection, and the ingest, which
// may be nil, says what is recorded of it.
func NewGraphHistoryAdmission(
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error,
	realm invocation.ContextScope,
	boundary *invocation.Boundary,
	backend graphhistory.Backend,
	settings GraphHistorySettings,
	ingest *GraphIngest,
	log logging.Logger,
) *GraphHistoryAdmission {
	return &GraphHistoryAdmission{
		realm: realm, boundary: boundary, backend: backend, validateReference: validateReference,
		settings: settings, ingest: ingest, clock: graphHistorySystemClock{}, log: log,
		readTimeout: graphHistoryReadTimeout, statementTimeout: graphHistoryStatementTimeout,
		slots: make(chan struct{}, maxGraphHistoryCalls),
	}
}

// graphHistoryCall is the state of one call.
type graphHistoryCall struct {
	operation string
	target    GraphHistoryTarget
	reach     graphHistoryReach
	located   map[graphhistory.Ref]GraphHistoryResource
}

// details is the host's record of how it recorded the details of each type, of what a person decided about older ones,
// and of the clearings of histories. It is nil for a service that keeps none.
func (s *GraphHistoryAdmission) details() *GraphHistoryDetailsRecord {
	if s.ingest == nil {
		return nil
	}
	return s.ingest.details
}

// serve runs one call: it takes a slot, admits the target and runs the call under a deadline. A call that reads checks
// first that the history can serve the connection it names. Whatever serve returns is in the host's words.
func (s *GraphHistoryAdmission) serve(
	ctx context.Context, operation string, target GraphHistoryTarget, timeout time.Duration, reads bool,
	run func(context.Context, *graphHistoryCall) error,
) error {
	return s.serveWith(ctx, s.realm, operation, target, timeout, reads, true, run)
}

// serveFree runs a call that answers from what the host holds in memory and waits for no plugin and no backend: it is
// admitted as every call is and runs under the read deadline, but takes no slot. The slots bound the work that reads
// the history, and a call that only takes or lets go of an interest must not queue behind a read that is slow: a
// window that cannot ask to be told, or cannot let go of what it asked, has no other way to learn that the history
// changed, and a refusal for want of a slot says nothing of the history.
func (s *GraphHistoryAdmission) serveFree(
	ctx context.Context, operation string, target GraphHistoryTarget, run func(context.Context, *graphHistoryCall) error,
) error {
	return s.serveWith(ctx, s.realm, operation, target, s.readTimeout, false, false, run)
}

func (s *GraphHistoryAdmission) serveWith(
	ctx context.Context, realm invocation.ContextScope, operation string, target GraphHistoryTarget,
	timeout time.Duration, reads, slotted bool, run func(context.Context, *graphHistoryCall) error,
) error {
	ctx, end := h3StartOperation(ctx, operation,
		attribute.String("plugin_id", target.PluginID),
		attribute.String("connection_id", target.Route.Connection),
	)
	err := s.serveAdmitted(ctx, realm, operation, target, timeout, reads, slotted, run)
	end(&err)
	return err
}

func (s *GraphHistoryAdmission) serveAdmitted(
	ctx context.Context, realm invocation.ContextScope, operation string, target GraphHistoryTarget,
	timeout time.Duration, reads, slotted bool, run func(context.Context, *graphHistoryCall) error,
) error {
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

// takeSlot takes one of the slots of the calls that run at once, and answers what gives it back. A call over the limit
// waits for a slot for at most graphHistorySlotWait, never past the deadline it is to run under, and ends with its own
// context; it is refused when no slot was let go in that time.
func (s *GraphHistoryAdmission) takeSlot(ctx context.Context, timeout time.Duration) (func(), error) {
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
		return nil, apperror.ForResource(
			resourcev2.NewError("RESOURCE_LIMIT", "Too many graph history requests are running."), "")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *GraphHistoryAdmission) runCall(
	ctx context.Context, operation string, target GraphHistoryTarget, reads bool,
	run func(context.Context, *graphHistoryCall) error,
) error {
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

// available says whether the history can serve the connection of a call: the history must be on, it must be open, and
// recording must be on for a connection the call names. Info says the same, so a window that asked first is never
// refused. A history that is off is not asked anything, so that its files are left alone.
func (s *GraphHistoryAdmission) available(ctx context.Context, target GraphHistoryTarget) error {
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
func (s *GraphHistoryAdmission) admitTarget(
	ctx context.Context, operation string, target GraphHistoryTarget,
) (context.Context, error) {
	if target.Reference != nil {
		return s.admitReference(ctx, operation, target.PluginID, target.Route, *target.Reference)
	}
	admitted, err := s.boundary.Admit(ctx, operation, invocation.Target{
		Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return admitted, err
	}
	err = requireWindow(admitted)
	finishResource(admitted, &err)
	return admitted, err
}

// admitReference admits one resource for an operation: the boundary admits the target, the address must be valid, a
// connection is required and the route's catalog and authority must be current. What the boundary refuses it says in
// its own words, and what fails after it is classed with the request's ID.
func (s *GraphHistoryAdmission) admitReference(
	ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) (context.Context, error) {
	admitted, err := s.boundary.Admit(ctx, operation, referenceTarget(pluginID, route, reference))
	if err != nil {
		return admitted, err
	}
	err = s.checkReference(admitted, pluginID, route, reference)
	finishResource(admitted, &err)
	return admitted, err
}

func (s *GraphHistoryAdmission) checkReference(
	admitted context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) error {
	if err := requireWindow(admitted); err != nil {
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

// requireWindow refuses a caller that is not a window of the host that owns the call.
func requireWindow(ctx context.Context) error {
	request, admitted := invocation.FromContext(ctx)
	if !admitted || request.Principal().Kind() != invocation.KindWindow || !request.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Graph history is read by the host's windows only.")
	}
	return nil
}

// backendError turns what the history or the reach computation returned into the host's words. Only the error classes
// of the seam are told apart, and none of the text of an error reaches a window: a file error names a path.
func (s *GraphHistoryAdmission) backendError(ctx context.Context, operation string, err error) error {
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
