package resource

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Bounds of the calls of the services of the graph history.
const (
	// graphHistoryReadTimeout is the deadline of a read.
	graphHistoryReadTimeout = 5 * time.Second
	// graphHistoryStatementTimeout is the deadline of a statement, which may scan more than a read does.
	graphHistoryStatementTimeout = 10 * time.Second
	// graphHistorySlotWait is how long a call over the limit waits for a slot before it is refused. Windows that read
	// together (the signal of a change reaches every open graph at once) hold the slots for the length of a read, which
	// is a few tens of milliseconds, so a wait of a quarter of a second lets the reads of one burst follow each other
	// and is short enough that a loop that never lets a slot go is still refused. A call waits no longer than its own
	// deadline.
	graphHistorySlotWait = 250 * time.Millisecond
)

// GraphHistoryAdmission is what the services of the graph history stand on, and share: how a call is admitted, the one
// pool of slots that bounds the calls that run at once, and the deadlines of a read and of a statement. The service that
// reads the graph ([GraphQueryService]) and the service that a person maintains the history with
// ([GraphHistoryAdminService]) are built over one, so a window that asks both draws on the same slots. It is not a Wails
// service: nothing a window can call is on it.
type GraphHistoryAdmission struct {
	realm             invocation.ContextScope
	boundary          *invocation.Boundary
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	settings          GraphHistorySettings
	ingest            *GraphIngest
	clock             graphHistoryClock
	log               logging.Logger
	readTimeout       time.Duration
	statementTimeout  time.Duration
	// slots is the pool of the calls that run at once, whoever makes them: [access.CallPool] of them. A call over it waits
	// for a slot for at most graphHistorySlotWait and is then refused, so that a page that loops cannot queue unbounded work
	// behind the history's few readers. One principal runs no more than its kind may of them ([access.CallLimit]), and the
	// principals that are not the person's own run no more than [access.GuestPool] of them together, so that neither one caller
	// that loops, nor many pages of a browser that each loop, hold the pool: the person's own windows always have the other half.
	slots chan struct{}
	calls *access.Calls
}

// NewGraphHistoryAdmission returns what the services of the graph history stand on. The validate function checks a
// reference against the catalog and the authority of its route, and is called for every resource a read returns, so it
// must not ask the plugin each time: the host passes [GraphIngest.ValidateReference], which checks it against the binding
// of the route. The settings say whether recording is on for a connection, and the ingest, which may be nil, says what is
// recorded of it.
func NewGraphHistoryAdmission(
	validateReference func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error,
	realm invocation.ContextScope,
	boundary *invocation.Boundary,
	settings GraphHistorySettings,
	ingest *GraphIngest,
	log logging.Logger,
) *GraphHistoryAdmission {
	return &GraphHistoryAdmission{
		realm: realm, boundary: boundary, validateReference: validateReference,
		settings: settings, ingest: ingest, clock: graphHistorySystemClock{}, log: log,
		readTimeout: graphHistoryReadTimeout, statementTimeout: graphHistoryStatementTimeout,
		slots: make(chan struct{}, access.CallPool), calls: access.NewCalls(hostWindowsOf(realm)),
	}
}

// hostWindowsOf is what the realm says of the windows the host created itself, and nil for a realm that cannot say it: no window it admits is then the person's own.
func hostWindowsOf(realm invocation.ContextScope) invocation.HostWindows {
	windows, _ := realm.(invocation.HostWindows)
	return windows
}

// graphHistoryBusy is what a call is refused with when it finds no place of its principal and no slot of the pool in the time it may wait.
func graphHistoryBusy() error {
	return apperror.ForResource(apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Too many graph history requests are running.")), "")
}

// graphHistoryWait is the one wait of a call for a place and a slot together: the timer is started when the call first has to wait, and the same time is all it has
// for both.
type graphHistoryWait struct {
	clock graphHistoryClock
	delay time.Duration
	timer <-chan time.Time
}

func (w *graphHistoryWait) expired() <-chan time.Time {
	if w.timer == nil {
		w.timer = w.clock.After(w.delay)
	}
	return w.timer
}

// graphHistoryCall is the state of one call that a person's choice about the history makes.
type graphHistoryCall struct {
	operation string
	target    graphquery.Target
}

// details is the host's record of how it recorded the details of each type, of what a person decided about older ones,
// and of the clearings of histories. It is nil for a service that keeps none.
func (s *GraphHistoryAdmission) details() *GraphHistoryDetailsRecord {
	if s.ingest == nil {
		return nil
	}
	return s.ingest.details
}

// callerRule refuses a caller that a service does not serve, after the boundary admitted the call and before anything else is done for it: before a place or a slot is taken,
// and before the host or the history is asked anything. The re-admission of a resource of an answer passes none: the call it is of was admitted with its rule.
type callerRule func(ctx context.Context) error

// serve runs one call that reads the graph: it admits the target, refuses a caller that is not a window of the host, takes a place of the principal the admission made of its
// caller and a slot, and runs the call under a deadline. Until the permissions of the graph are decided only a window reads it, whatever the reach says of the other kinds of
// caller: what is refused here takes no place and no slot, and is not computed a reach. Whatever serve returns is in the host's words.
func (s *GraphHistoryAdmission) serve(
	ctx context.Context, operation string, target graphquery.Target, ends []graphquery.Target, timeout time.Duration,
	run func(context.Context, *graphHistoryCall) error,
) error {
	return s.serveWith(ctx, s.realm, operation, target, ends, timeout, true, requireWindow, run)
}

// serveFree runs a call that answers from what the host holds in memory and waits for no plugin and no backend: it is
// admitted as every call is and runs under the read deadline, but takes no slot. The slots bound the work that reads
// the history, and a call that only takes or lets go of an interest must not queue behind a read that is slow: a
// window that cannot ask to be told, or cannot let go of what it asked, has no other way to learn that the history
// changed, and a refusal for want of a slot says nothing of the history. An interest is no read, so no reach says who may take one:
// only a window of the host does.
func (s *GraphHistoryAdmission) serveFree(
	ctx context.Context, operation string, target graphquery.Target, run func(context.Context, *graphHistoryCall) error,
) error {
	return s.serveWith(ctx, s.realm, operation, target, nil, s.readTimeout, false, requireWindow, run)
}

// graphReadKey carries a view's short binding digest, never a route, a window or a resource name.
type graphReadKey struct{}

const (
	graphTimeoutCode    = "TIMEOUT"
	graphConnectionCode = "CONNECTION_ERROR"
)

func graphReadFailure(err error) (string, graphquery.ReadReason) {
	code := graphErrorCode(err)
	reason := graphquery.ReadReasonOf(err)
	switch {
	case apperror.IsBusy(err):
		reason = graphquery.ReadBusy
	case code == graphTimeoutCode && reason == "":
		reason = graphquery.ReadTimeout
	case code == scopeCodeConnectionNotStarted:
		reason = graphquery.ReadNotConnected
	}
	return code, reason
}

func (s *GraphHistoryAdmission) reportGraphRead(ctx context.Context, operation string, started time.Time, err error) {
	code, reason := graphReadFailure(err)
	if reason == graphquery.ReadOutsideGraph {
		return
	}
	switch code {
	case graphTimeoutCode, sourceReadUnavailableCode, graphConnectionCode, scopeCodeConnectionNotStarted,
		"CERTIFICATE_ERROR", graphLimitCode, graphInternalCode, scopeCodeResetRequired, scopeCodeUnsupported:
	default:
		// Cancellation, denial and absence are not graph availability failures.
		return
	}
	stage, _ := reason.Details()
	if stage == "" {
		stage, reason = "query", graphquery.ReadReason(code)
	}
	key, _ := ctx.Value(graphReadKey{}).(string)
	s.log.Warnw(ctx, "graph read failed", "operation", operation, "stage", stage, "reason", string(reason),
		"code", code, "durationMs", time.Since(started).Milliseconds(), "readKey", key)
}

// serveWith is serve with its two choices made by its caller: whether the call takes a slot, and which callers the service serves.
func (s *GraphHistoryAdmission) serveWith(
	ctx context.Context, realm invocation.ContextScope, operation string, target graphquery.Target, ends []graphquery.Target,
	timeout time.Duration, slotted bool, caller callerRule, run func(context.Context, *graphHistoryCall) error,
) error {
	ctx, end := h3StartOperation(ctx, operation,
		attribute.String("plugin_id", target.PluginID),
		telemetryutil.ConnectionID(target.Route.Connection),
	)
	started := time.Now()
	err := s.serveAdmitted(ctx, realm, operation, target, ends, timeout, slotted, caller, run)
	// Plugin reads already have an admission slot and a rate-limited audit.
	if err != nil && slotted && operation == graphquery.OperationNeighbourhood {
		s.reportGraphRead(ctx, operation, started, err)
	}
	end(&err)
	return err
}

func (s *GraphHistoryAdmission) serveAdmitted(
	ctx context.Context, realm invocation.ContextScope, operation string, target graphquery.Target, ends []graphquery.Target,
	timeout time.Duration, slotted bool, caller callerRule, run func(context.Context, *graphHistoryCall) error,
) error {
	if realm != nil {
		ctx = realm.Context(ctx)
	}
	ctx, err := s.admitTarget(ctx, operation, target, caller)
	if err != nil {
		return err
	}
	// Each further end (the second resource of a path, every root of a linked read) has its own boundary, audit target and current authority, even when it names the same connection.
	for i := range ends {
		if _, err = s.admitTarget(ctx, operation, ends[i], caller); err != nil {
			var refusal *apperror.AppError
			if operation == graphquery.OperationLinked && errors.As(err, &refusal) && (refusal.Code == forbiddenCode || refusal.Code == "NOT_FOUND") {
				// Mark only the service's private slice. Never retry a denied target with a normalized address.
				ends[i].Reference = nil
				continue
			}
			return err
		}
	}
	// The slot is taken for a call that was admitted, so that a target that is refused takes none, and for the principal the admission made of the caller.
	if slotted {
		release, slotErr := s.takeSlot(ctx, principalOf(ctx), timeout)
		if slotErr != nil {
			finishResource(ctx, &slotErr)
			return slotErr
		}
		defer release()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err = run(runCtx, &graphHistoryCall{operation: operation, target: target})
	finishResource(ctx, &err)
	return err
}

// GraphReadPool runs the reads of the graph that no service of the history makes, as the tools of an agent do, in the pool that the services share: it takes the place of the principal of
// the call and a slot of the pool, waits for them as the call of a service does and is refused when it finds none, and runs under the deadline of a read. What an agent reads then holds no more
// of the host than the read of a window does, and the agents' reads together hold the guests' half of the pool. It admits nothing: the caller has admitted what it reads, and the reach of the call
// is what it was. It lets go of what the hub holds for an owner that ended ([GraphReadPool.Retire]). It is a type of its own because the services embed the admission, and every exported method the
// admission had would be one a window could call.
type GraphReadPool struct {
	admission *GraphHistoryAdmission
}

// NewGraphReadPool returns the pool of the reads that no service makes, over the admission the services share.
func NewGraphReadPool(admission *GraphHistoryAdmission) *GraphReadPool {
	return &GraphReadPool{admission: admission}
}

// Retire lets go of every watch that the hub holds for an owner whose scope ended, and keeps the owner from taking another: the holder of an agent's calls is its session. The registry of the hub
// hears of the end of a session through the access policy as well; this is the host's own word for it, which a call of the session that is still running cannot outrun.
func (p *GraphReadPool) Retire(owner string) { p.admission.ingest.retireWatches(owner) }

// Run runs one read in the pool, under the deadline of a read.
func (p *GraphReadPool) Run(ctx context.Context, run func(context.Context) error) error {
	release, err := p.admission.takeSlot(ctx, principalOf(ctx), p.admission.readTimeout)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, p.admission.readTimeout)
	defer cancel()
	return run(ctx)
}

// takeSlot takes a place of the principal, which holds it to the calls its kind may run at once, and one of the slots of the calls that run at once, and answers what
// gives both back. A full agent session is refused immediately. Other callers and calls waiting for
// shared capacity have at most graphHistorySlotWait for the place and slot together, never past their deadline.
func (s *GraphHistoryAdmission) takeSlot(ctx context.Context, principal invocation.Principal, timeout time.Duration) (func(), error) {
	wait := &graphHistoryWait{clock: s.clock, delay: min(graphHistorySlotWait, timeout), timer: nil}
	place, err := s.calls.TakeRead(ctx, principal, wait.expired)
	if errors.Is(err, access.ErrBusy) {
		return nil, graphHistoryBusy()
	}
	if err != nil {
		return nil, err
	}
	release := func() {
		<-s.slots
		place()
	}
	select {
	case s.slots <- struct{}{}:
		return release, nil
	default:
	}
	select {
	case s.slots <- struct{}{}:
		return release, nil
	case <-wait.expired():
		place()
		return nil, graphHistoryBusy()
	case <-ctx.Done():
		place()
		return nil, ctx.Err()
	}
}

// admitTarget admits what a call names, as the graph service admits the root of a read: a resource is admitted and
// checked against its route's catalog and authority, and a connection, or nothing at all, is admitted as a target
// without an object. The caller rule of the service refuses a caller it does not serve.
func (s *GraphHistoryAdmission) admitTarget(
	ctx context.Context, operation string, target graphquery.Target, caller callerRule,
) (context.Context, error) {
	if target.Reference != nil {
		return s.admitReference(ctx, operation, target.PluginID, target.Route, *target.Reference, caller)
	}
	admitted, err := s.boundary.Admit(ctx, operation, invocation.Target{
		Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return admitted, err
	}
	if caller != nil {
		err = caller(admitted)
	}
	finishResource(admitted, &err)
	return admitted, err
}

// admitReference admits one resource for an operation: the boundary admits the target, the caller rule refuses a caller the service does not serve, the address must be
// valid, a connection is required and the route's catalog and authority must be current. What the boundary refuses it says in its own words, and what fails after it is
// classed with the request's ID.
func (s *GraphHistoryAdmission) admitReference(
	ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, caller callerRule,
) (context.Context, error) {
	admitted, err := s.boundary.Admit(ctx, operation, referenceTarget(pluginID, route, reference))
	if err != nil {
		return admitted, err
	}
	err = s.checkReference(admitted, pluginID, route, reference, caller)
	finishResource(admitted, &err)
	return admitted, err
}

func (s *GraphHistoryAdmission) checkReference(
	admitted context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, caller callerRule,
) error {
	if caller != nil {
		if err := caller(admitted); err != nil {
			return err
		}
	}
	if err := resourcev2.ValidateAddress(reference.Address); err != nil {
		return err
	}
	if route.Connection == "" {
		return resourcev2.NewError("INVALID_REQUEST", "connection route is required")
	}
	if pluginID == access.HostPlugin {
		return validateHostReference(route, reference)
	}
	return graphquery.ReadCatalog.Wrap(s.validateReference(admitted, pluginID, route, reference))
}

// validateHostReference checks a reference to what the host records of itself: the host's own address, under the host's own route. It asks no plugin and no catalog: no
// plugin serves it, and what a caller may read of it is the reach's to say, which only the host and a window pass.
func validateHostReference(route resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
	address := reference.Address
	if route.Connection != access.HostConnection || address.Provider != access.HostPlugin || address.Authority != access.HostAuthority ||
		!strings.HasPrefix(address.Type, hostgraph.Prefix) {
		return resourcev2.NewError("INVALID_REQUEST", "The reference is not one of what the host records of itself.")
	}
	return nil
}

// The ingest binds observed populations to the current catalog and authority. Only the invocation
// policy can say whether it also narrows those populations by object.
func (s *GraphHistoryAdmission) wholePopulation(ctx context.Context, operation string, location access.Location) bool {
	return s.boundary.CoversGraphPopulation(ctx, operation, referenceTarget(location.PluginID, location.Route, location.Reference))
}

// admitLocation is what the hub asks to admit a resource of an answer again: the same admission a resource of a call gets, for the kind of caller the hub was asked for.
// The call the resource is of was admitted with its caller rule already, so this passes none: the boundary admits the resource, and the reach decided what the caller may read.
func (s *GraphHistoryAdmission) admitLocation(ctx context.Context, operation string, location access.Location) error {
	_, err := s.admitReference(ctx, operation, location.PluginID, location.Route, location.Reference, nil)
	return err
}

// requireWindow refuses a caller that is not a window of the host that owns the call. The service that reads the graph passes it as its caller rule, and so does the one that a
// person maintains the history with, through [requireHostWindow]: only a window of the host reads what the history holds or chooses what it keeps.
func requireWindow(ctx context.Context) error {
	request, admitted := invocation.FromContext(ctx)
	if !admitted || request.Principal().Kind() != invocation.KindWindow || !request.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Graph history is read by the host's windows only.")
	}
	return nil
}

// requireHost is the caller rule for maintaining history and starting fresh plugin listings.
func (s *GraphHistoryAdmission) requireHost(ctx context.Context) error {
	return requireHostWindow(ctx, s.realm)
}

// requireHostWindow refuses a caller that is not a window the host created itself: the person's own, never a page of a browser or a session of the audit gateway.
// Only the realm that saw the host create the window can say it is one ([invocation.WindowRealm.HostWindow]), and it says it of the principals it issued: the call
// is asked of the realm the service stands on, so that a realm made elsewhere cannot give a window that the service takes for the host's, and a service that stands on
// no realm that can say it takes none.
func requireHostWindow(ctx context.Context, realm invocation.ContextScope) error {
	if err := requireWindow(ctx); err != nil {
		return err
	}
	if windows := hostWindowsOf(realm); windows == nil || !windows.HostWindow(principalOf(ctx)) {
		return resourcev2.NewError("FORBIDDEN", "The history is kept by the host's own windows only.")
	}
	return nil
}

// principalOf names the caller of an admitted call. The context of a call that no request admitted has none, which is the zero principal: it is the principal of the
// host's own loops, which ask the hub only about the history as a whole and so name no connection to reach.
func principalOf(ctx context.Context) invocation.Principal {
	request, _ := invocation.FromContext(ctx)
	return request.Principal()
}
