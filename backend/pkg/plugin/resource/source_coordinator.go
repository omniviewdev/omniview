package resource

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	defaultSourceMaxFrameBytes = resourcev2.MaxSourceFrameBytes
	// The SDK bounds a frame of several records by its bytes, not their count:
	// 256 KiB of the densest observed Pods use half of the 256 MiB transient
	// pool as changes, and less in a snapshot.
	defaultSourceMaxBatchItems = resourcev2.MaxSourceBatchItems
	maxSourceSessionMembers    = 65536
	defaultSourceStagingBytes  = 128 << 20
	maxSourceSessionBytes      = 256 << 20
	maxSourceViews             = 4096
	sourceViewQueueItems       = 256
	sourceViewQueueBytes       = 32 << 20
	sourceViewChunkRecords     = 256
	sourceReopenWindow         = 60 * time.Second
	sourceCloseJoinTimeout     = 5 * time.Second
	// sourceOpenOperation is what a session is admitted for under its own principal: the operation of opening the source, which every reader of it was admitted for.
	sourceOpenOperation = viewdata.OperationOpen
	// sourceRefreshAdmissions is how many times a refresh is admitted again, for the target the session reads by then, when the session is bound to another target while the
	// host answers.
	sourceRefreshAdmissions = 3
)

var sourceReopenBackoff = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second}

// errSourceViewRebound says that the session was bound to another target after the host admitted a refresh for the first.
var errSourceViewRebound = errors.New("source session bound to another target")

// HostSourceViewRequest is what the resources arm of the data plane asks the coordinator to open: a resolved target, and how it is read. It is not a wire type: the binding of a
// window is the request, and the arm resolves it (source_view_binding.go).
type HostSourceViewRequest struct {
	TargetID string                `json:"targetId"`
	Target   resourcev2.ReadTarget `json:"target"`
	Updates  string                `json:"updates"`
	// binding is the binding that the view reads, and projection is what its reader takes of each record. The arm sets them: a view that has a binding tells its reader the one state
	// of the binding (viewdata.DataState) with its status. A coordinator test that opens a view of a target alone sets neither.
	binding    viewdata.Binding
	projection viewdata.Projection
	// point says that the object binding is read as a point read: the arm resolved the scope of its one record (objectScope), and its reader is admitted for that record.
	point bool
	// loaded says that the first snapshot of the view was given to its window, or that the view closed before. openView sets it.
	loaded func()
	// member is set for the view of one connection of a list of several (union_view.go).
	member *unionMember
	// lent is set for a view that a plugin reads of another's connection (lent_view.go).
	lent *lentRead
}
type HostSourceStates struct {
	Route resourcev2.AccessRoute               `json:"route"`
	Types map[string]viewdata.HostSourceStatus `json:"types"`
}
type HostSourceStateEvent struct {
	PluginID string                    `json:"pluginID"`
	Route    resourcev2.AccessRoute    `json:"route"`
	Type     string                    `json:"type"`
	Status   viewdata.HostSourceStatus `json:"status"`
}
type sourceStateKey struct {
	pluginID string
	route    resourcev2.AccessRoute
	kind     string
}

type sourceAggregate struct {
	sessions map[*sourceSession]viewdata.HostSourceStatus
	selected *sourceSession
	status   viewdata.HostSourceStatus
}

func sourceStateRank(state string) int {
	switch state {
	case "following":
		return 6
	case "finished":
		return 5
	case "snapshotting":
		return 4
	case "opening":
		return 3
	case "resetRequired":
		return 2
	case "failed":
		return 1
	default:
		return 0
	}
}

type sourceCoordinator struct {
	ctrl                *controller
	mu                  sync.Mutex
	sessions            map[string]*sourceSession
	views               map[string]*sourceView
	interests           map[string]*sourceInterest
	viewInterests       map[string]*sourceInterest
	connectionInterests map[string]*sourceInterest
	// What the pages read and what is read in the background (the graph, the checks, plugins and agents) have an allowance each, so that neither can use up the other's.
	pageReads, backgroundReads sourceReads
	readRouteMu                sync.Mutex
	readRoutes                 map[catalogAdmission]*sourceReadRoute
	// delivery tells each window the events of its views (viewdata.Delivery).
	delivery *viewdata.Delivery
	now      func() time.Time
	// Completed runs share a bounded set of workers. mu guards the queue,
	// worker count and each session's pending refresh and timer.
	runQueue     []*sourceSession
	runWorkers   int
	runAfterFunc func(time.Duration, func()) func() bool
	// idleSeq numbers the sessions as each loses its last reader, so that the one that has been idle longest is told from the rest (source_idle.go). The coordinator's lock guards it.
	idleSeq uint64
	// retryTurns is when the next session of a connection, and of a plugin, may be opened again (retryTurn). The coordinator's lock guards it.
	retryTurns map[healthKey]time.Time
	// maxIdle is what the idle sessions hold together at most: maxIdleBytes. A test of what is not idle sets none.
	maxIdle        int
	after          func(time.Duration) <-chan time.Time
	stateMu        sync.Mutex
	states         map[sourceStateKey]*sourceAggregate
	policyFailures map[sourceStateKey]viewdata.HostSourceStatus
}

// sourceStatusOf is the status of a state and a mode, and nothing else.
func sourceStatusOf(state, mode string) viewdata.HostSourceStatus {
	return viewdata.HostSourceStatus{State: state, Mode: mode, Continuity: "", Coverage: nil, Count: resourcev2.Count{Kind: "", Value: nil}, Error: nil, Degraded: false, Unanswered: time.Time{}, HeldEnumeration: "", Answers: 0}
}

func newSourceCoordinator(c *controller) *sourceCoordinator {
	sc := new(sourceCoordinator)
	sc.ctrl, sc.now, sc.after, sc.maxIdle = c, time.Now, time.After, maxIdleBytes
	sc.delivery = viewdata.NewDelivery(sc.resyncOwner, sc.announceOwner)
	sc.runAfterFunc = viewdata.AfterFunc
	sc.sessions = make(map[string]*sourceSession)
	sc.views = make(map[string]*sourceView)
	sc.interests = make(map[string]*sourceInterest)
	sc.viewInterests = make(map[string]*sourceInterest)
	sc.connectionInterests = make(map[string]*sourceInterest)
	return sc
}
func (sc *sourceCoordinator) emitSourceState(s *sourceSession) {
	sc.ctrl.countViews.sourceChanged(s.pluginID, s.target.Route.Connection, s.target.Type)
	key := sourceStateKey{pluginID: s.pluginID, route: s.target.Route, kind: s.target.Type}
	sc.stateMu.Lock()
	defer sc.stateMu.Unlock()
	if sc.states == nil {
		sc.states = make(map[sourceStateKey]*sourceAggregate)
	}
	aggregate := sc.states[key]
	if aggregate == nil {
		aggregate = &sourceAggregate{sessions: make(map[*sourceSession]viewdata.HostSourceStatus), selected: nil, status: sourceStatusOf("", "")}
		sc.states[key] = aggregate
	}
	delete(sc.policyFailures, key)
	previous, hadPrevious := aggregate.status, aggregate.selected != nil
	if s.status.State == "closed" {
		delete(aggregate.sessions, s)
	} else {
		aggregate.sessions[s] = s.status
	}
	selected := aggregate.selected
	status, ok := aggregate.sessions[selected]
	if !ok {
		selected = nil
	}
	for candidate, candidateStatus := range aggregate.sessions {
		if selected == nil || sourceStateRank(candidateStatus.State) > sourceStateRank(status.State) {
			selected, status = candidate, candidateStatus
		}
	}
	aggregate.selected = selected
	if selected == nil {
		status = s.status
		delete(sc.states, key)
	}
	aggregate.status = status
	if hadPrevious && reflect.DeepEqual(previous, status) {
		return
	}
	if emitter := sc.ctrl.emitter; emitter != nil {
		event := HostSourceStateEvent{PluginID: key.pluginID, Route: key.route, Type: key.kind, Status: status.CopyCoverage()}
		emitter.Emit(key.pluginID+"/"+key.route.Connection+"/source/STATE", event)
		emitter.Emit(EventSourceState, event)
	}
}

// sourceKey is what two interests must share to share a session: the plugin, the audience of the caller, the target and the mode. It holds no owner: every window of
// one audience reads the same session, and an interest of another audience never reads it.
func sourceKey(pluginID string, audience access.Audience, target resourcev2.ReadTarget, mode string) string {
	scope := append(resourcev2.QueryScope(nil), target.Scope...)
	for i := range scope {
		if scope[i].Values != nil {
			values := append([]string(nil), (*scope[i].Values)...)
			sort.Strings(values)
			scope[i].Values = &values
		}
	}
	sort.Slice(scope, func(i, j int) bool { return scope[i].Dimension < scope[j].Dimension })
	target.Scope = scope
	b, err := json.Marshal([]any{pluginID, audience.String(), target, mode, resourcev2.SourceAcquisitionEnumerate})
	if err != nil {
		logging.Default().Debugw(
			context.Background(),
			"source key encoding failed",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	}
	return string(b)
}

type sourceBindingKey struct{}

type sourceRecoveryFailureKey struct{}

type sourceRecoveryFailure struct {
	epoch   uint64
	message string
}

func sourceRecoveryError(ctx context.Context, epoch uint64) error {
	if failure, ok := ctx.Value(sourceRecoveryFailureKey{}).(sourceRecoveryFailure); ok && failure.epoch == epoch {
		return resourcev2.NewError("RESET_REQUIRED", failure.message)
	}
	return resourcev2.NewError("RESET_REQUIRED", "Source binding is being renewed.")
}

type sourceBinding struct {
	Representation  resourcev2.Representation
	Descriptor      resourcev2.ResourceType
	CatalogRevision string
	Epoch           sourceEpochSnapshot
	// ObjectReads is the counts of the commits that changed how a type reads (catalogBindingState.objectCounts), taken before an object session's catalog was read.
	ObjectReads objectCounts
}

func boundSourceKey(pluginID string, audience access.Audience, target resourcev2.ReadTarget, mode string, binding sourceBinding, selected viewdata.Key, object *sourceObject) string {
	// Native identity and the selected body format form a stable lookup key.
	// SDK comparison below admits the exact operation/scope contract; unrelated
	// capabilities, defaults, presentation and catalog revisions are not keys.
	parts := []any{sourceKey(pluginID, audience, target, mode), binding.Representation, binding.Epoch, selected.String()}
	if object != nil {
		// An object session is of the catalog it read (sourceBinding.ObjectReads): a reader that read a later one never joins it.
		parts = append(parts, binding.ObjectReads.changes)
		if object.guarded {
			parts = append(parts, binding.ObjectReads.losses)
		}
	}
	b, err := json.Marshal(parts)
	if err != nil {
		logging.Default().Debugw(
			context.Background(),
			"source binding key encoding failed",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	}
	return string(b)
}

// sessionSelection is what of the reader's binding the session it reads is of. A collection that follows its source is one session whoever reads it: what a reader asked for is
// its view's. One that is read once is the listing of the reader that asked for it, and an object session is of its object.
func sessionSelection(mode string, viewKey viewdata.Key, object *sourceObject) viewdata.Key {
	if object == nil && mode == resourcev2.SourceModeSnapshotAndUpdates {
		return viewdata.Key{}
	}
	return viewKey
}

// Recovery resolves provider, authority, and update mode again for the same route and type.
func recoveringSourceKey(pluginID string, audience access.Audience, target resourcev2.ReadTarget) string {
	target.Provider = ""
	target.Authority = ""
	return sourceKey(pluginID, audience, target, "")
}

// prepare admits a source under every check of the route's catalog, in the order those checks depend on. object is the object that the source reads, when it reads
// one: it is read as the catalog it has now says it is (sourceObject.readsAsCatalog), or not at all.
//
//nolint:funlen,gocognit // The checks of the route's catalog, in the order they depend on.
func (sc *sourceCoordinator) prepare(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string, object *sourceObject) (resourcev2.SourceStreamOpener, *pluginState, context.Context, context.CancelFunc, string, error) {
	c := sc.ctrl
	if updates != "none" && updates != "ifSupported" && updates != "required" {
		return nil, nil, nil, nil, "", resourcev2.NewError("INVALID_REQUEST", "Invalid updates mode.")
	}
	if err := resourcev2.ValidateEnumerateRequest(resourcev2.EnumerateRequest{Target: target}); err != nil {
		return nil, nil, nil, nil, "", err
	}
	provider, generation, opctx, cleanup, err := c.operationGeneration(context.WithoutCancel(ctx), pluginID, target.Route)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	fail := func(err error) (resourcev2.SourceStreamOpener, *pluginState, context.Context, context.CancelFunc, string, error) {
		cleanup()
		return nil, nil, nil, nil, "", err
	}
	// Taken before the catalog is read: a commit that changes how the object reads after this is seen by the session (objectReadFencedLocked).
	var objectReads objectCounts
	if object != nil {
		c.pluginsMu.RLock()
		objectReads = generation.catalogBindings[target.Route.Connection].objectCounts()
		c.pluginsMu.RUnlock()
	}
	features, err := c.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return fail(err)
	}
	opener, ok := provider.(resourcev2.SourceStreamOpener)
	nativeSource := features.Has(resourcev2.FeatureSourceSessions)
	if nativeSource && !ok {
		return fail(resourcev2.NewError("PROVIDER_ERROR", "Plugin advertised source sessions without a source transport."))
	}
	admission, catalog, err := c.routeCatalog(ctx, pluginID, target.Route)
	if err != nil {
		return fail(err)
	}
	if captured := captureCatalogAdmission(opctx, generation); captured != admission.catalogAdmission {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Source admission changed during catalog acquisition."))
	}
	authority, err := c.resolveAuthority(ctx, pluginID, target.Route, catalog, admission, target.Type)
	if err != nil {
		return fail(err)
	}
	if catalog.Provider != target.Provider {
		return fail(resourcev2.NewError("INVALID_REQUEST", "Target provider is not bound to this route."))
	}
	if authority.Authority != target.Authority {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Target authority is not current for this route."))
	}
	catalog = validatedTypeCatalog(catalog, target.Type)
	if !object.readsAsCatalog(catalog, target.Type) {
		return fail(errObjectReadChanged)
	}
	point := object.pointAddress()
	if point != nil && !ok {
		return fail(resourcev2.NewError("UNSUPPORTED", "The plugin has no source transport to read one record by its ID."))
	}
	if point == nil && !nativeSource {
		return fail(resourcev2.NewError("UNSUPPORTED", "The plugin cannot stream a list of "+target.Type+". Its resource provider must serve source sessions."))
	}
	descriptor, mode, err := admitSourceMode(catalog, target, updates, point)
	if err != nil {
		return fail(err)
	}
	var representation resourcev2.Representation
	for _, candidate := range descriptor.Representations {
		if candidate.ID == target.Representation {
			representation = candidate
			break
		}
	}
	if representation.ID == "" {
		return fail(resourcev2.NewError("RESET_REQUIRED", "Source representation is no longer available."))
	}
	binding := sourceBinding{Representation: representation, Descriptor: descriptor, CatalogRevision: catalog.Revision, Epoch: admission.epoch, ObjectReads: objectReads}
	if err = c.currentGeneration(opctx, pluginID, generation); err != nil {
		return fail(err)
	}
	opctx = context.WithValue(opctx, observationKey{}, nil)
	opctx = context.WithValue(opctx, sourceBindingKey{}, binding)
	return opener, generation, opctx, cleanup, mode, nil
}

// admitSourceMode admits the source of target in the catalog: with its updates when updates asks for them and the type has them, and as a snapshot otherwise.
// A point read (point, the one record that the open names) is admitted as the plugin serves it (resourcev2.AdmitPointRead): the type's read by ID, and its
// updates for a follow. It is never admitted, or read, as a list.
func admitSourceMode(catalog resourcev2.Catalog, target resourcev2.ReadTarget, updates string, point *resourcev2.ResourceAddress) (resourcev2.ResourceType, string, error) {
	admit := func(mode string) (resourcev2.ResourceType, error) {
		if point != nil {
			var request resourcev2.SourceOpenRequest
			request.Target, request.Mode, request.Point = target, mode, point
			return resourcev2.AdmitPointRead(catalog, request)
		}
		if mode == resourcev2.SourceModeSnapshotAndUpdates {
			return resourcev2.AdmitCatalogOperation(catalog, target)
		}
		return resourcev2.AdmitCatalogOperation(catalog, resourcev2.EnumerateRequest{Target: target, PageSize: 0, Cursor: nil})
	}
	if updates != "none" {
		if descriptor, err := admit(resourcev2.SourceModeSnapshotAndUpdates); err == nil {
			return descriptor, resourcev2.SourceModeSnapshotAndUpdates, nil
		}
	}
	if updates == "required" {
		return resourcev2.ResourceType{}, "", resourcev2.NewError("UNSUPPORTED", "Source updates are no longer supported for the selected scope.")
	}
	descriptor, err := admit(resourcev2.SourceModeSnapshot)
	return descriptor, resourcev2.SourceModeSnapshot, err
}

// sessionContext makes the context a new session runs under, from the context of the call that opens it: the principal of the session's own in place of the
// opener's, admitted for the operation of opening the source on what it reads (read, sourceAccess) as every reader is. The session ends with its last reader, and not with the window of the first: the
// calls of the session (its open, its refresh, its reopen after a backoff) carry no principal that a window's close ends. It makes the context under no lock.
//
// An agent's session is the one exception. The relay admits a call of an agent for the one operation and the one target that the call was bound to, and knows no other
// principal of the agent, so a principal made for the session would be refused: a session that an agent's call opens acts with the authority of that call, which the
// caller has just had admitted, as sessions did when each was the call's own, and never with one the relay did not admit.
func (sc *sourceCoordinator) sessionContext(opctx context.Context, opener invocation.Principal, audience access.Audience, read invocation.Target) (context.Context, invocation.Principal, error) {
	if audience.Class() == access.ClassAgent {
		return opctx, opener, nil
	}
	scope := sessionScope(opener, audience)
	ctx, err := sc.ctrl.admit(scope.Context(opctx), sourceOpenOperation, read)
	if err != nil {
		return nil, invocation.Principal{}, err
	}
	return ctx, scope.Principal(), nil
}

func (sc *sourceCoordinator) acquire(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string) (*sourceInterest, error) {
	return sc.acquireBinding(ctx, pluginID, target, updates, nil, false)
}

func sourceRequester(ctx context.Context) (invocation.Request, access.Audience, error) {
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		var empty access.Audience
		return request, empty, resourcev2.NewError("FORBIDDEN", "Source interests require an admitted original principal.")
	}
	audience, err := sessionAudience(request.Principal())
	return request, audience, err
}

func sourceInterestTarget(target resourcev2.ReadTarget) resourcev2.ReadTarget {
	target.Scope = append(resourcev2.QueryScope(nil), target.Scope...)
	for i := range target.Scope {
		if values := target.Scope[i].Values; values != nil {
			copy := append([]string(nil), (*values)...)
			target.Scope[i].Values = &copy
		}
	}
	return target
}

type sourceJoinPolicy uint8

const (
	joinSameKey sourceJoinPolicy = iota
	// joinWiderList is for a view, which tells its reader only what it asked for: it reads a wider list that the host holds, and a session of its own key otherwise.
	joinWiderList
	joinExactCover
	joinNoSession
)

// acquireBinding acquires the session of a binding. point says that an object binding is read as a point read (see sourceObject).
func (sc *sourceCoordinator) acquireBinding(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string, viewBinding viewdata.Binding, point bool) (*sourceInterest, error) {
	return sc.acquireInterestFor(ctx, pluginID, target, updates, viewBinding, point, joinSameKey)
}

// A fresh query must start its own enumeration, not even join another
// snapshot of the same key that might have begun before the caller's action.
func (sc *sourceCoordinator) acquireCovering(ctx context.Context, pluginID string, target resourcev2.ReadTarget, fresh bool) (*sourceInterest, error) {
	policy := joinExactCover
	if fresh {
		policy = joinNoSession
	}
	return sc.acquireInterestFor(ctx, pluginID, target, "none", nil, false, policy)
}

func (sc *sourceCoordinator) acquireInterestFor(ctx context.Context, pluginID string, target resourcev2.ReadTarget, updates string, viewBinding viewdata.Binding, point bool, policy sourceJoinPolicy) (*sourceInterest, error) {
	request, audience, err := sourceRequester(ctx)
	if err != nil {
		return nil, err
	}
	viewKey, object, err := sourceSelection(audience, viewBinding, point)
	if err != nil {
		return nil, err
	}
	target = sourceInterestTarget(target)
	//nolint:exhaustruct // An interest starts with no session, open, with no admission and no read: the zero value of each.
	interest := &sourceInterest{id: uuid.NewString(), viewKey: viewKey, owner: request.Principal().Owner(), window: request.Principal().Kind() == invocation.KindWindow, background: request.Principal().Kind() != invocation.KindWindow || ctx.Value(backgroundInterestKey{}) != nil, ctx: ctx, operation: request.Operation(), target: target, demand: ctx.Value(demandInterestKey{}) != nil, unconditional: sc.ctrl.boundary.Unconditional(ctx)}
	interest.joinPolicy = policy
	if err = sc.registerInterest(interest); err != nil {
		return nil, err
	}
	if err = sc.acquireInterest(interest, pluginID, updates, request.Principal(), audience, object); err != nil {
		sc.releaseInterest(interest)
		return nil, err
	}
	return interest, nil
}

// acquireInterest joins a compatible session or starts one on behalf of the
// registered interest. Only a new session keeps the prepared context.
//
//nolint:funlen,gocognit // The checks of an open, in the order they depend on, made again after each step that lets the lock go.
func (sc *sourceCoordinator) acquireInterest(interest *sourceInterest, pluginID, updates string, principal invocation.Principal, audience access.Audience, object *sourceObject) error {
	target := interest.target
	opener, generation, opctx, cancel, mode, err := sc.prepare(interest.ctx, pluginID, target, updates, object)
	if err != nil {
		return err
	}
	binding, _ := opctx.Value(sourceBindingKey{}).(sourceBinding)
	if interest.joinPolicy == joinExactCover && sc.attachCover(opctx, interest, sourceCover{pluginID: pluginID, window: interest.owner, audience: audience, generation: generation, binding: binding, target: target, exact: true, names: false}) {
		cancel()
		return nil
	}
	selection := sessionSelection(mode, interest.viewKey, object)
	key := interest.id
	if interest.joinPolicy != joinNoSession {
		key = boundSourceKey(pluginID, audience, target, mode, binding, selection, object)
	}
	// The readers of a list are admitted for the list. An object is read from it only for a reader that no policy can refuse the object, and only where its binding leaves it to the host
	// how the type is read: what else such a binding requires is checked at every frame of a session of its own (objectReadFencedLocked).
	if interest.joinPolicy == joinWiderList && mode == resourcev2.SourceModeSnapshotAndUpdates && (object == nil || interest.unconditional && !object.guarded) {
		want := sourceCover{pluginID: pluginID, window: "", audience: audience, generation: generation, binding: binding, target: target, exact: false, names: false}
		var named map[string]struct{}
		if object == nil {
			named = namedRowKeys(target, &binding.Descriptor)
		}
		if object != nil || named != nil {
			want.target.Scope = withoutID(target.Scope, binding.Descriptor)
		}
		if joined, joinErr := sc.joinWider(opctx, interest, want, object, named); joined || joinErr != nil {
			cancel()
			return joinErr
		}
	}
	links := sc.ctrl.linkAuthoritiesFor(pluginID, target.Route.Connection)
	// The context and the principal of a session this call opens, when there is none to join.
	var (
		sessionCtx       context.Context
		sessionPrincipal invocation.Principal
		recovered        bool
	)
retry:
	sc.mu.Lock()
	if err = sc.checkOpeningLocked(opctx, interest, pluginID, generation); err != nil {
		sc.mu.Unlock()
		cancel()
		return err
	}
	// An object read prepared before a catalog that changed how its type reads registers nothing: neither a session of its own nor a join.
	if object != nil && !sc.ctrl.objectReadCurrent(generation, target, binding.ObjectReads, object.guarded) {
		sc.mu.Unlock()
		cancel()
		return errObjectReadChanged
	}
	if existing := sc.sessions[key]; existing != nil {
		// A snapshot-only list may have the same native key. Do not
		// rejoin another window's list or one awaiting an action refresh.
		if interest.joinPolicy == joinExactCover && !existing.canCoverWindowLocked(interest.owner) {
			key = interest.id
			sc.mu.Unlock()
			goto retry
		}
		sc.mu.Unlock()
		joined, joinErr := sc.joinSession(opctx, existing, key, interest, binding)
		if !joined && joinErr == nil {
			goto retry
		}
		cancel()
		if joinErr == nil {
			joinErr = existing.restartFailed(interest.ctx)
		}
		return joinErr
	}
	logicalKey := recoveringSourceKey(pluginID, audience, target)
	if old := sc.unrecoveredLocked(logicalKey, mode, selection, generation, binding.Epoch.Epoch); old != nil {
		err = sourceRecoveryError(old.ctx, binding.Epoch.Epoch)
		sc.mu.Unlock()
		if !recovered {
			// The session of this collection is still of the binding before this one. This reader needs it bound again now, and may be the first to ask since a recovery failed.
			recovered = true
			done := make(chan struct{})
			go func() {
				defer close(done)
				sc.recoverBindingSession(old, generation, binding.Epoch.Epoch)
			}()
			select {
			case <-done:
				goto retry
			case <-interest.ctx.Done():
				// The recovery is the session's, and goes on for its readers.
				err = interest.ctx.Err()
			}
		}
		cancel()
		return err
	}
	if sessionCtx == nil {
		// There is no session to join, so this call opens one, under a principal of its own. The principal is admitted under no lock, and every check above is made again.
		sc.mu.Unlock()
		if sessionCtx, sessionPrincipal, err = sc.sessionContext(opctx, principal, audience, sourceAccess(pluginID, target, object)); err != nil {
			cancel()
			return err
		}
		goto retry
	}
	//nolint:exhaustruct // A session starts with the zero value of everything it has not read, held or opened yet.
	s := &sourceSession{coordinator: sc, key: key, pluginID: pluginID, audience: audience, principal: sessionPrincipal, target: target, mode: mode, pluginGeneration: generation, ctx: sessionCtx, cancel: cancel, members: make(map[string]sourceMember), views: make(map[string]*sourceView)}
	s.selection, s.object = selection, object
	s.opener = opener
	s.visuals, s.links = sc.ctrl.newVisualHolder(pluginID, target.Route.Connection), links
	sc.attachInterestLocked(interest, s)
	interest.readAdmission = captureCatalogAdmission(opctx, generation)
	s.status = sourceStatusOf("opening", mode)
	s.updateCount()
	sc.sessions[key] = s
	sc.mu.Unlock()
	go s.run()
	return nil
}

func (sc *sourceCoordinator) registerInterest(interest *sourceInterest) error {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.delivery.Retired(interest.owner) {
		return sourceAdmissionError{sourceAdmissionRetired, resourcev2.NewError("NOT_FOUND", "Source owner retired.")}
	}
	held := 0
	for _, other := range sc.interests {
		if other.background == interest.background {
			held++
		}
	}
	if held >= maxSourceViews {
		return sourceAdmissionError{"global_interests", apperror.Busy(resourcev2.NewError(scopeCodeResourceLimit, "Source interest limit reached."))}
	}
	if sc.interests == nil {
		sc.interests = make(map[string]*sourceInterest)
	}
	sc.interests[interest.id] = interest
	return nil
}

func (sc *sourceCoordinator) checkOpeningLocked(opctx context.Context, interest *sourceInterest, pluginID string, generation *pluginState) error {
	if err := interest.ctx.Err(); err != nil {
		return err
	}
	if sc.delivery.Retired(interest.owner) || interest.closed {
		return sourceAdmissionError{sourceAdmissionRetired, resourcev2.NewError("NOT_FOUND", "Source owner retired.")}
	}
	return sc.ctrl.currentGeneration(opctx, pluginID, generation)
}

// joinSession takes the locks in session order and rechecks the lookup. False
// without an error means the caller must look up the binding again.
func (sc *sourceCoordinator) joinSession(opctx context.Context, s *sourceSession, key string, interest *sourceInterest, binding sourceBinding) (bool, error) {
	s.mu.Lock()
	sc.mu.Lock()
	// A view may have closed or an action completed after the lookup.
	if sc.sessions[key] != s || interest.joinPolicy == joinExactCover && !s.canCoverWindowLocked(interest.owner) {
		sc.mu.Unlock()
		s.mu.Unlock()
		return false, nil
	}
	previous, ok := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	changed := !ok || !resourcev2.SourceOperationalContractEqual(previous.Descriptor, binding.Descriptor, s.sourceOpenRequest(binding, "", ""))
	if s.idle.Load() != 0 && (s.closed || s.status.State == sourceStateFailed || changed) {
		// A session that failed while it was idle, or reads the type as it was, has nothing a reader can use.
		sc.removeSessionLocked(s)
		sc.mu.Unlock()
		s.mu.Unlock()
		s.closeWithoutJoin()
		return false, nil
	}
	retell := false
	defer func() {
		// Registered before the unlocks, so it runs after them.
		if retell {
			s.tellAgain()
		}
	}()
	defer s.mu.Unlock()
	defer sc.mu.Unlock()
	if sc.ctrl.currentGeneration(s.ctx, s.pluginID, s.pluginGeneration) != nil {
		return false, sourceRecoveryError(s.ctx, binding.Epoch.Epoch)
	}
	if changed {
		// The type is read in another way now. The session stays with the readers it has, and leaves its key to the one that this reader opens.
		delete(sc.sessions, key)
		s.key = key + "#" + uuid.NewString()
		s.superseded = true
		sc.sessions[s.key] = s
		return false, nil
	}
	if interest.closed || interest.ctx.Err() != nil {
		return false, resourcev2.NewError("CANCELLED", "Source interest cancelled.")
	}
	sc.attachInterestLocked(interest, s)
	interest.readAdmission = captureCatalogAdmission(opctx, s.pluginGeneration)
	retell = s.adoptSearchCatalogLocked(binding)
	return true, nil
}

// unrecoveredLocked is the session that still owns the logical binding, which recovery has not rekeyed to the epoch yet.
// Its provider and authority can change during that recovery.
func (sc *sourceCoordinator) unrecoveredLocked(logicalKey, mode string, selection viewdata.Key, generation *pluginState, epoch uint64) *sourceSession {
	for _, existing := range sc.sessions {
		if existing.objectRetired {
			// A retired object session is never bound again, so a new binding does not wait for it (retireObjectReadLocked).
			continue
		}
		oldBinding, ok := existing.ctx.Value(sourceBindingKey{}).(sourceBinding)
		if ok && existing.mode == mode && existing.selection == selection && existing.pluginGeneration == generation && oldBinding.Epoch.Epoch < epoch &&
			recoveringSourceKey(existing.pluginID, existing.audience, existing.target) == logicalKey {
			return existing
		}
	}
	return nil
}

type sourceInterest struct {
	id, owner, operation string
	// window says that the owner of the interest is a window.
	window bool
	// background says that no page waits for the interest: it is not a window's, or it is the graph's own for the windows that follow it (graphWatchTicks).
	background bool
	// holdsView says that the interest holds a view of its owner (set where the view is published, under the coordinator's lock).
	holdsView bool
	// demand says that the interest keeps open a source that the rows of a session link to (visualDemand).
	demand bool
	// unconditional says that the host admits the interest's principal whatever it asks (invocation.Boundary.Unconditional).
	unconditional bool
	joinPolicy    sourceJoinPolicy
	// part is what the reader asked for of a session that reads more, and nil when the session reads just that. The view of the interest takes it.
	part *sourcePart
	// viewKey is the key of the binding the interest reads, which its view tells its state for: none for an interest that reads a target alone.
	viewKey viewdata.Key
	// retired says that the owner's principal was refused and the interest ended for it (retireReadersLocked).
	retired atomic.Bool
	// refused says that the host refused the interest's principal: whatever reads it is told the host's refusal. It is set under the session's and the
	// coordinator's locks.
	refused       bool
	ctx           context.Context
	target        resourcev2.ReadTarget
	session       *sourceSession
	closed        bool
	readAdmission catalogAdmission // Fixed at acquisition.
	read          *sourceInterestRead
}

// Caller holds sc.mu. A pending open is an interest before provider I/O: it is not among the owners of a session until it reads one.
func (sc *sourceCoordinator) hasInterestsLocked(s *sourceSession) bool {
	return len(s.ownerSet()) != 0
}

func (sc *sourceCoordinator) releaseInterest(interest *sourceInterest) {
	if interest == nil {
		return
	}
	sc.releaseInterests([]*sourceInterest{interest})
}

func (sc *sourceCoordinator) releaseInterests(interests []*sourceInterest) {
	if len(interests) == 0 {
		return
	}
	sc.closeSessions(sc.detachInterests(interests))
}

// Detach the last owner and its lookup entry under one coordinator fence.
// Teardown never keeps a failed, unowned session available to an explicit open.
// A session that another owner still reads stays: an owner leaves the set of owners, and the session closes only with the last.
func (sc *sourceCoordinator) detachInterests(interests []*sourceInterest) []*sourceSession {
	if len(interests) == 0 {
		return nil
	}
	sc.mu.Lock()
	candidates := make(map[*sourceSession]struct{}, len(interests))
	var closedReads []*sourceInterest
	for _, interest := range interests {
		if interest == nil || interest.closed {
			continue
		}
		sc.closeInterestLocked(interest)
		if s := interest.session; s != nil {
			candidates[s] = struct{}{}
			closedReads = append(closedReads, interest)
		}
	}
	for key, interest := range sc.connectionInterests {
		if interest.closed {
			delete(sc.connectionInterests, key)
		}
	}
	for s := range candidates {
		if sc.hasInterestsLocked(s) {
			delete(candidates, s)
		}
	}
	// A session that follows its source stays, with no reader, while the host has the memory for it. One that does not closes with its last reader.
	var closing []*sourceSession
	for s := range candidates {
		if sc.sessions[s.key] == s && !sc.keepIdleLocked(s) {
			sc.removeSessionLocked(s)
			closing = append(closing, s)
		}
	}
	closing = append(closing, sc.trimIdleLocked()...)
	sc.mu.Unlock()
	for _, interest := range closedReads {
		s := interest.session
		s.mu.Lock()
		s.endReadInterestLocked(interest, errSourceReadClosed)
		s.mu.Unlock()
	}
	return closing
}

func (sc *sourceCoordinator) closeConnectionInterests(pluginID, connectionID string) {
	sc.mu.Lock()
	var closing []*sourceInterest
	for key, interest := range sc.connectionInterests {
		if s := interest.session; s != nil && s.pluginID == pluginID && s.target.Route.Connection == connectionID {
			delete(sc.connectionInterests, key)
			closing = append(closing, interest)
		}
	}
	sc.mu.Unlock()
	sc.releaseInterests(closing)
	// What the connection's readers read it through is gone: a session that is kept for them is closed too.
	sc.closeIdle(pluginID, connectionID)
}
func (sc *sourceCoordinator) invalidate(pluginID, connectionID string) {
	sc.closeIdle(pluginID, connectionID)
	sc.mu.Lock()
	var candidates []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) {
			candidates = append(candidates, s)
		}
	}
	sc.mu.Unlock()
	var closing []*sourceSession
	for _, s := range candidates {
		s.mu.Lock()
		sc.mu.Lock()
		sc.ctrl.pluginsMu.RLock()
		readErr := sc.ctrl.sourceReadRetirementLocked(pluginID, captureCatalogAdmission(s.ctx, s.pluginGeneration))
		sc.ctrl.pluginsMu.RUnlock()
		if sc.sessions[s.key] == s && s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) && readErr != nil {
			s.retireMembersLocked()
			s.discardStagingLocked()
			s.endReadEpochLocked(readErr)
			sc.removeSessionLocked(s)
			for _, interest := range sc.interests {
				if interest.session == s && interest.read == nil {
					sc.closeInterestLocked(interest)
				}
			}
			for key, interest := range sc.connectionInterests {
				if interest.session == s {
					delete(sc.connectionInterests, key)
				}
			}
			for _, v := range s.views {
				sc.detachViewLocked(v)
			}
			closing = append(closing, s)
		}
		sc.mu.Unlock()
		s.mu.Unlock()
	}
	sc.closeSessions(closing)
}
func (sc *sourceCoordinator) closeSessions(sessions []*sourceSession) {
	if len(sessions) == 0 {
		return
	}
	stopWaiting := make(chan struct{})
	defer close(stopWaiting)
	var wg sync.WaitGroup
	wg.Add(len(sessions))
	for _, s := range sessions {
		go func() {
			defer wg.Done()
			if done := s.closeWithoutJoin(); done != nil {
				select {
				case <-done:
				case <-stopWaiting:
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-sc.after(sourceCloseJoinTimeout):
	}
}

// detachViewLocked fences queued rows at the point the view leaves the coordinator.
// Closing the worker can wait for other locks; delivery must not wait for that close.
func (sc *sourceCoordinator) detachViewLocked(v *sourceView) {
	v.detached.Store(true)
	if sc.views[v.id] == v {
		sc.delivery.ReleaseView(v.owner)
		delete(sc.views, v.id)
	}
	delete(sc.viewInterests, v.id)
}

func (sc *sourceCoordinator) release(s *sourceSession, v *sourceView) {
	sc.releaseInterest(sc.unlinkView(s, v, true))
}

// unlinkView takes a view out of the coordinator and out of its session, closes it (unsubscribe says that its reader wants nothing more of it), and returns the interest that held it, which the caller releases. The owner of
// the view reads the session on through its other interests, and the owners that read the session through other views are not touched: the session keeps what it
// keeps for the owner's search only while the owner has a view.
func (sc *sourceCoordinator) unlinkView(s *sourceSession, v *sourceView, unsubscribe bool) *sourceInterest {
	s.mu.Lock()
	sc.mu.Lock()
	interest := sc.viewInterests[v.id]
	sc.detachViewLocked(v)
	delete(s.views, v.id)
	s.visualViewsLocked()
	sc.mu.Unlock()
	if !s.hasListOfLocked(v.owner) {
		s.closeSearchSourceLocked(v.owner)
	}
	s.mu.Unlock()
	v.stop(unsubscribe)
	return interest
}

// retireReadersLocked ends the interests of readers that their own principals refuse, and the views they hold, as one step: when it returns no view of a retired
// interest is left in the session or the coordinator, and none can be published afterwards, because an interest that is closed publishes no view (openView
// asks under the same two locks). The others keep reading: a reader that lost its access leaves a session that other owners of the audience read on, and a session
// closes only with its last owner (the caller sees to that, with hasInterestsLocked). It returns the views it took out, which the caller closes once it holds no lock.
// The caller holds the session's lock and the coordinator's, in that order, and the interests are the session's.
func (sc *sourceCoordinator) retireReadersLocked(s *sourceSession, interests []*sourceInterest) []*sourceView {
	var views []*sourceView
	owners := make([]string, 0, len(interests))
	for _, interest := range interests {
		if interest.closed {
			continue
		}
		interest.retired.Store(true)
		for id, v := range s.views {
			if sc.viewInterests[id] == interest {
				v.leaveLocked()
				sc.detachViewLocked(v)
				delete(s.views, id)
				views = append(views, v)
			}
		}
		end := errSourceReadClosed
		if interest.refused {
			end = errSourceReadDenied
		}
		s.endReadInterestLocked(interest, end)
		sc.closeInterestLocked(interest)
		owners = append(owners, interest.owner)
	}
	for key, interest := range sc.connectionInterests {
		if interest.closed {
			delete(sc.connectionInterests, key)
		}
	}
	s.visualViewsLocked()
	for _, owner := range owners {
		if !s.hasListOfLocked(owner) {
			s.closeSearchSourceLocked(owner)
		}
	}
	sc.ctrl.visualDemand.retired(interests)
	return views
}

// closeViews closes views that were taken out of a session that others may read on, as retireReadersLocked takes them. The caller holds no lock: the close of a view
// waits for the lock of the view, and nothing that the others wait for is held meanwhile.
func closeViews(views []*sourceView) {
	for _, v := range views {
		v.close()
	}
}

// RetireSourceOwner is native-only. The caller supplies the host-issued window
// owner, never a browser-provided view or owner identifier. The window's scope
// value watches (scope_values_watch.go) end with its sources.
func (c *controller) RetireSourceOwner(owner string) {
	if owner == "" {
		return
	}
	sc := c.sources
	// Fence publication before sweeping either arm, even if admission is still in progress.
	sc.delivery.Retire(owner)
	c.releaseCatalogs(owner)
	c.releaseShown(owner, nil)
	sc.mu.Lock()
	c.searchObservations.dropActor(owner)
	// The owner leaves every session it read. A session that other owners read on stays open for them; one that no owner reads is closed.
	left := make(map[*sourceSession][]*sourceInterest)
	for _, interest := range sc.interests {
		if interest.owner == owner {
			sc.closeInterestLocked(interest)
			if interest.session != nil {
				left[interest.session] = append(left[interest.session], interest)
			}
		}
	}
	for key, interest := range sc.connectionInterests {
		if interest.owner == owner {
			delete(sc.connectionInterests, key)
		}
	}
	for _, v := range sc.views {
		if v.owner == owner {
			sc.detachViewLocked(v)
		}
	}
	var closing []*sourceSession
	staying := make(map[*sourceSession][]*sourceInterest)
	for s, interests := range left {
		switch {
		case sc.sessions[s.key] != s:
		case sc.hasInterestsLocked(s) || sc.keepIdleLocked(s):
			// The session stays for the owners that read it, or idle if it has none.
			staying[s] = interests
		default:
			sc.removeSessionLocked(s)
			closing = append(closing, s)
		}
	}
	closing = append(closing, sc.trimIdleLocked()...)
	sc.mu.Unlock()
	// What a session that stays keeps for the owner goes with the owner: the reads it held, its views, its search actor and its route in the derived store.
	for s, interests := range staying {
		s.mu.Lock()
		for _, interest := range interests {
			s.endReadInterestLocked(interest, errSourceReadClosed)
		}
		views := s.forgetOwnerLocked(owner)
		s.mu.Unlock()
		closeViews(views)
	}
	c.estateInventory.Load().retireOwner(owner)
	c.scopeWatches.retireOwner(owner)
	c.schemaArm.RetireOwner(owner)
	c.graphIngest.Load().retireWatches(owner)
	c.viewOwners.retire(owner)
	// Never acquire a session lock or join a stream while holding sc.mu.
	sc.closeSessions(closing)
}

// EndSourcePage ends every view and every watch of scope values that the page of a window held, when that page is over and the window stays: nothing would release them before the window closes, and a window holds
// only so many. It notes what is there and takes it out of the books, and returns: the next page waits for it. What a close may wait for, as a plugin that does not end its read, is waited for afterwards, for all of
// them together, and touches only what was noted. Each view ends as with the page's own close, so a source stays idle for a while for the next page. The owner stays: its next page opens its own. What a window holds
// once, whatever its pages do, is left alone (its search, its inventory, the catalogs it read), for the next page may have taken it up already.
func (c *controller) EndSourcePage(owner string) {
	if owner == "" {
		return
	}
	sc := c.sources
	var views []*sourceView
	var interests []*sourceInterest
	sc.mu.Lock()
	for _, v := range sc.views {
		if v.owner == owner {
			views = append(views, v)
			interests = append(interests, sc.viewInterests[v.id])
			sc.detachViewLocked(v)
		}
	}
	sc.mu.Unlock()
	closes := append(c.schemaArm.ViewsOf(owner), c.viewOwners.viewsOf(owner)...)
	c.releaseShown(owner, nil)
	c.scopeWatches.closeOwner(owner)
	for _, end := range closes {
		go end()
	}
	go func() {
		for _, v := range views {
			sc.unlinkView(v.session, v, true)
		}
		sc.releaseInterests(interests)
	}()
}

// openView opens one view of a resolved target for the caller of ctx: the host admits the caller for the target, the caller joins the session of its audience that reads the target
// (or opens it), and the view is the caller's own, and no other window's. A view joins a session only when the session's key and the audience of the caller match, and only if the
// host admits the caller for the session as it is when the view is published (lockAdmitted).
func (c *controller) openView(ctx context.Context, pluginID string, request HostSourceViewRequest) (viewdata.Opened, error) {
	ctx, span := tracer.Start(ctx, telemetrykeys.SpanViewdataOpen)
	var err error
	defer func() { endSourceOpen(span, err) }()
	caller := ctx
	object, isObject := request.binding.(viewdata.ObjectBinding)
	switch {
	case isObject && request.point:
		// A point read reads the one record, and its reader is admitted for that record alone.
		ctx, err = c.admit(ctx, viewdata.OperationOpen, referenceTarget(pluginID, request.Target.Route, *object.Subject.Reference))
	case isObject:
		if ctx, err = c.admit(ctx, viewdata.OperationOpen, readTarget(pluginID, request.Target)); err == nil {
			_, err = c.boundary.Admit(ctx, viewdata.OperationOpen, referenceTarget(pluginID, request.Target.Route, *object.Subject.Reference))
		}
	default:
		ctx, err = c.admit(ctx, viewdata.OperationOpen, readTarget(pluginID, request.Target))
	}
	if err != nil {
		return viewdata.Opened{}, err
	}
	request.loaded = c.pageLoading(ctx, pluginID, request.Target.Route.Connection)
	var opened viewdata.Opened
	opened, err = c.openAdmitted(ctx, pluginID, request)
	if err != nil {
		request.loaded()
		// Keep the original gate for the span, not the wire conversion.
		wireErr := err
		finishResource(ctx, &wireErr)
		return viewdata.Opened{}, wireErr
	}
	opened, err = c.sources.finishOpen(ctx, opened)
	if err == nil && !isObject {
		// Beside the list, never before it: the columns a schema allows are no reason to hold a row.
		c.readHintSchema(caller, pluginID, request.Target.Route, request.Target.Type)
	}
	return opened, err
}

// Cancellation after publication turns success into an error. The caller
// never receives the handle, so it cannot release the view itself.
func (sc *sourceCoordinator) finishOpen(ctx context.Context, opened viewdata.Opened) (viewdata.Opened, error) {
	var err error
	finishResource(ctx, &err)
	if err == nil {
		return opened, nil
	}
	sc.mu.Lock()
	v := sc.views[opened.ViewID]
	sc.mu.Unlock()
	if v != nil {
		sc.hiddenView(v)
	}
	return viewdata.Opened{}, err
}

// openAdmitted is openView for a caller that the host has admitted for the target: the span of the operation and the end of the admission are openView's.
func (c *controller) openAdmitted(ctx context.Context, pluginID string, request HostSourceViewRequest) (viewdata.Opened, error) {
	if request.Updates != "none" && request.Updates != "ifSupported" {
		return viewdata.Opened{}, resourcev2.NewError("INVALID_REQUEST", "Invalid updates mode.")
	}
	if err := validateTargetLabel(request.TargetID); err != nil {
		return viewdata.Opened{}, err
	}
	policy := joinSameKey
	if request.binding != nil {
		policy = joinWiderList
	}
	interest, err := c.sources.acquireInterestFor(ctx, pluginID, request.Target, request.Updates, request.binding, request.point, policy)
	if err != nil {
		return viewdata.Opened{}, err
	}
	s, owner := interest.session, interest.owner
	sc := c.sources
	// A window that joins a session another reads is fed the rows it holds only if the host admits the window for the session as it is when the view is published: the
	// answer that the lock is taken with is for the session at that moment, and is asked again if the session moved while the host answered.
	ticket, ok := s.lockReaderTicket(true, true, readerSelection{recipient: "", pending: interest})
	if !ok {
		sc.releaseInterest(interest)
		return viewdata.Opened{}, sourceAdmissionError{sourceAdmissionRetired, resourcev2.NewError("NOT_FOUND", "Source retired.")}
	}
	if !ticket.admits(owner) {
		s.mu.Unlock()
		sc.releaseInterest(interest)
		return viewdata.Opened{}, resourcev2.NewError("FORBIDDEN", "Source access was refused.")
	}
	if s.target.Provider != request.Target.Provider || s.target.Authority != request.Target.Authority {
		s.mu.Unlock()
		sc.releaseInterest(interest)
		return viewdata.Opened{}, resourcev2.NewError("RESET_REQUIRED", "Source binding changed while opening the view.")
	}
	s.ticket = ticket
	// The page of one object does not make the rows of a list that its window may never open searchable there, and neither does what a contributor reads.
	searchAllowed := ticket.search.has(owner) && (interest.part == nil || interest.part.object == nil) && request.lent == nil
	sc.mu.Lock()
	err = sc.takeViewLocked(ctx, interest)
	if err == nil && request.lent != nil && sc.lentFullLocked(owner, request.lent.contributor.Plugin()) {
		sc.delivery.ReleaseView(owner)
		err = errLentLimit
	}
	if err != nil {
		sc.mu.Unlock()
		s.unlockAdmitted()
		sc.releaseInterest(interest)
		return viewdata.Opened{}, err
	}
	v, opened := sc.publishViewLocked(interest, request)
	// Each window that reads the session keeps a search store of its own: a window that joins a session another reads is given the rows the session holds.
	attached := sc.attachSearchActorLocked(ctx, s, owner, searchAllowed)
	sc.mu.Unlock()
	if attached != nil && s.hasSnapshot && (s.status.State == sourceStateFollowing || s.status.State == sourceStateFinished) {
		c.pluginsMu.RLock()
		s.publishSearchSnapshotLocked(s.ctx, readerSet{owner: {}}, false, attached)
		c.pluginsMu.RUnlock()
	}
	follows := s.mode == resourcev2.SourceModeSnapshotAndUpdates
	s.unlockAdmitted()
	go v.emitLoop()
	if interest.window && follows {
		c.healthRead(pluginID, request.Target.Route.Connection)
	}
	return opened, nil
}

func (sc *sourceCoordinator) takeViewLocked(ctx context.Context, interest *sourceInterest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if interest.closed || interest.session.closed {
		return sourceAdmissionError{sourceAdmissionRetired, resourcev2.NewError(scopeCodeResetRequired, "Source retired while the view was opened.")}
	}
	if len(sc.views) >= maxSourceViews {
		return sourceAdmissionError{"global_views", apperror.Busy(resourcev2.NewError(scopeCodeResourceLimit, "Source view limit reached."))}
	}
	if err := sc.delivery.TakeView(interest.owner); err != nil {
		reason := "window_views"
		if resourcev2.ErrorCode(err) == errorCodeNotFound {
			reason = sourceAdmissionRetired
		}
		return sourceAdmissionError{reason, err}
	}
	return nil
}

// publishViewLocked makes a view of the interest the live view of its window on the session. It returns the view, and what the window is told when the view is opened: the id of the view,
// the mode of the session as it is at that moment, and the cursor that the pulls of the view begin at. The coordinator's lock is held.
func (sc *sourceCoordinator) publishViewLocked(interest *sourceInterest, request HostSourceViewRequest) (*sourceView, viewdata.Opened) {
	s := interest.session
	id := uuid.NewString()
	v := newSourceView(s, id, interest.owner, request.TargetID)
	v.viewKey = interest.viewKey
	v.awaitListener = request.binding != nil
	v.projection, v.fields = request.projection, sourceFields(request.projection)
	v.loaded = request.loaded
	v.part, v.member = interest.part, request.member
	if v.lent = request.lent; v.lent != nil {
		v.lent.view = v
	}
	cursor := rand.Text()
	v.cursors.Current = cursor
	sc.views[id] = v
	if v.lent != nil {
		// A catalog that came between the view's first read of the schema and here found no view to tell (`recheckLent`).
		v.lent.moved.Add(1)
	}
	if sc.viewInterests == nil {
		sc.viewInterests = make(map[string]*sourceInterest)
	}
	sc.viewInterests[id] = interest
	mode := s.mode
	s.views[id] = v
	s.addViewLocked(interest)
	s.visualViewsLocked()
	return v, viewdata.Opened{ViewID: id, Mode: mode, PullCursor: cursor, Target: request.Target, TargetID: request.TargetID}
}

// Native interests read the target alone. Two view bindings can resolve to
// the same target without naming the same data (notably two object ids).
// point marks an object binding that is read as a point read.
func sourceSelection(audience access.Audience, binding viewdata.Binding, point bool) (viewdata.Key, *sourceObject, error) {
	if binding == nil {
		return viewdata.Key{}, nil, nil
	}
	key, err := viewdata.KeyOf(audience, binding, graphquery.DetailTrimmed)
	object, ok := binding.(viewdata.ObjectBinding)
	if err != nil || !ok {
		return key, nil, err
	}
	ref := object.Subject.Reference
	address, err := sourceReferenceKey(*ref)
	if err != nil {
		return viewdata.Key{}, nil, err
	}
	return key, &sourceObject{
		point: point, guarded: object.Require == viewdata.RequirePointNotSensitive, key: address, grant: referenceTarget(object.Plugin, object.Subject.Route, *ref),
		reference: copySourceReference(*ref), replacement: nil, phase: viewdata.PhaseLoading,
	}, nil
}

// attachSearchActorLocked gives the owner a search store of its own on the session, when the host allows it and it has none: each window that reads a session keeps one. It returns the
// store it attached, and nil when it attached none. The coordinator's lock is held.
func (sc *sourceCoordinator) attachSearchActorLocked(ctx context.Context, s *sourceSession, owner string, allowed bool) *observedSearchActor {
	if !allowed || s.searchActors[owner] != nil {
		return nil
	}
	principal, _ := invocation.FromContext(ctx)
	attached := sc.ctrl.searchObservations.attach(principal.Principal())
	if attached == nil {
		return nil
	}
	if s.searchActors == nil {
		s.searchActors = make(map[string]*observedSearchActor)
	}
	s.searchActors[owner] = attached
	return attached
}

func (c *controller) sourceView(ctx context.Context, pluginID, id, operation string) (*sourceView, error) {
	v, _, err := c.admitSourceView(ctx, pluginID, id, operation)
	return v, err
}

// admitSourceView finds the view of the caller and admits the operation on the target the session reads, which it also returns: what the caller admitted is that
// target, and a session can be bound to another before the caller acts (see refreshViewFor).
func (c *controller) admitSourceView(ctx context.Context, pluginID, id, operation string) (*sourceView, resourcev2.ReadTarget, error) {
	var none resourcev2.ReadTarget
	c.sources.mu.Lock()
	v, interest := c.sources.views[id], c.sources.viewInterests[id]
	c.sources.mu.Unlock()
	if v == nil || v.session.pluginID != pluginID || interest == nil {
		return nil, none, nil
	}
	// Check the principal that opened this view before asking about its target.
	// A foreign id must reveal no more than an absent id, even to a denied caller.
	opener, ok := invocation.FromContext(interest.ctx)
	if !ok || !opener.OwnedBy(ctx) {
		return nil, none, nil
	}
	v.session.mu.Lock()
	target, failed := v.session.target, v.session.status.State == sourceStateFailed
	v.session.mu.Unlock()
	_, err := c.admit(ctx, operation, sourceAccess(pluginID, target, v.session.object))
	if v.part != nil && (failed || err != nil) {
		// The part that the reader asked for may still be read: it is told that the view is gone, and opens its binding again (leaveLocked).
		c.sources.hiddenView(v)
		return nil, none, nil //nolint:nilerr // the refusal is of the whole, which the reader did not ask for
	}
	if err != nil {
		return nil, none, err
	}
	return v, target, nil
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) syncView(ctx context.Context, pluginID, id string) (retErr error) {
	ctx, span := tracer.Start(ctx, telemetrykeys.SpanViewdataSync)
	var failure string
	defer func() { endSourceCall(span, retErr, failure) }()
	v, err := c.sourceView(ctx, pluginID, id, viewdata.OperationSync)
	if err != nil {
		return err
	}
	if v == nil {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	// The reader may sync a view that it may no longer open: the session asks the host about the reader for the rows it holds, as it does for every frame, and retires the
	// reader if the host refuses.
	s := v.session
	if !s.lockAdmitted(true, false) {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	defer s.unlockAdmitted()
	if s.views[v.id] != v {
		// The reader left while the host answered, or was retired: its view is no longer the session's.
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	v.mu.Lock()
	v.syncParent = trace.SpanContextFromContext(ctx)
	v.mu.Unlock()
	v.awaitListener = false
	v.syncLocked("resync")
	// Sync may successfully queue a failed snapshot. Report that status
	// without changing the RPC result or retrying the read.
	if s.status.State == sourceStateFailed && s.status.Error != nil {
		failure = s.status.Error.Code
	}
	return ctx.Err()
}

// refreshView reads the session of a view again whenever its reader asks.
func (c *controller) refreshView(ctx context.Context, pluginID, id string) error {
	_, err := c.refreshViewFor(ctx, pluginID, id, false)
	return err
}

// refreshViewFor is refreshView for a reader that may be served by a read other readers share: when shared, a read of the session that began within the last
// sourceRunRefreshInterval, and has not failed, serves the reader (the service's Refresh asks it so). It answers the mark that the verdict of the read carries (HostSourceStatus.Answers).
//
//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) refreshViewFor(ctx context.Context, pluginID, id string, shared bool) (mark uint64, retErr error) {
	ctx, span := tracer.Start(ctx, telemetrykeys.SpanViewdataRefresh)
	defer func() { endSourceCall(span, retErr, "") }()
	for range sourceRefreshAdmissions {
		v, target, err := c.admitSourceView(ctx, pluginID, id, viewdata.OperationRefresh)
		if err != nil {
			return 0, err
		}
		if v == nil {
			return 0, resourcev2.NewError("NOT_FOUND", "Source view not found.")
		}
		var settled bool
		if shared {
			if settled, err = v.session.askForReader(ctx, v); err != nil {
				return 0, err
			}
		}
		if settled {
			mark, err = v.session.answeredViewFor(v)
			settled = v.session.failed.Load()
		} else {
			mark, err = v.session.refreshViewFor(ctx, v, target, shared)
		}
		if !errors.Is(err, errSourceViewRebound) {
			// The service's Refresh is a person's: what the connection refused is asked again, after the page's own read.
			// One that was refused itself just now is not asked again at once.
			if shared && !settled {
				c.askRefused(pluginID, target.Route.Connection, true)
			}
			return mark, err
		}
	}
	return 0, resourcev2.NewError("RESET_REQUIRED", "Source binding changed during the refresh.")
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) closeView(ctx context.Context, pluginID, id string) (retErr error) {
	ctx, end := h3StartOperation(ctx, viewdata.OperationClose, attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	v, err := c.sourceView(ctx, pluginID, id, viewdata.OperationClose)
	if err != nil {
		return err
	}
	if v != nil {
		c.sources.release(v.session, v)
	}
	return nil
}

// visibleView tells the host that the panel of a view of the caller is shown or hidden. A panel that is hidden starts the hidden pause (viewdata.HiddenPause), and a panel that is shown
// again ends it. When the pause ends with the panel still hidden the host closes the view as the reader's own close does (hiddenView): a reader that nobody looks at is told nothing more, holds
// nothing, and gives back its place in the window. The session stays for the readers it has left, or idle for the one that returns. A reader that is shown again after that asks for a view
// again: the view that it held is not found.
func (c *controller) visibleView(ctx context.Context, pluginID, id string, visible bool) error {
	ctx, end := h3StartOperation(ctx, viewdata.OperationVisible, attribute.String("plugin_id", pluginID))
	v, err := c.sourceView(ctx, pluginID, id, viewdata.OperationVisible)
	switch {
	case err != nil:
	case v == nil:
		err = resourcev2.NewError("NOT_FOUND", "Source view not found.")
	case visible:
		if !v.hidden.Show() {
			// The pause ended first: the view is being closed, and the reader asks for another.
			err = resourcev2.NewError("NOT_FOUND", "Source view not found.")
		}
	default:
		v.hidden.Hide(c.sources.runAfterFunc, func() { c.sources.hiddenView(v) })
	}
	end(&err)
	return err
}

// hiddenView closes the view of a panel that stayed hidden for the hidden pause. It is the close that the reader asks for, with no reader to ask: the view leaves its session and its
// window, once, whatever else closed it meanwhile (a view that is gone is no view to close), and the session stays idle or closes with its last reader as it does for any. A panel that is hidden
// is told nothing, so the close is not told either: the reader finds that its view is gone when it is shown again and asks for it (visibleView).
func (sc *sourceCoordinator) hiddenView(v *sourceView) {
	v.mu.Lock()
	v.quiet = true
	v.mu.Unlock()
	sc.release(v.session, v)
}
func (c *controller) GetSourceStates(
	ctx context.Context,
	pluginID string,
	route resourcev2.AccessRoute,
) (_ HostSourceStates, retErr error) { //nolint:nonamedreturns // Deferred span completion observes the returned error.
	ctx, end := h3StartOperation(
		ctx,
		"resource.GetSourceStates",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(route.Connection),
	)
	defer end(&retErr)
	out := HostSourceStates{Route: route, Types: map[string]viewdata.HostSourceStatus{}}
	ctx, err := c.admit(ctx, "resource.GetSourceStates", invocation.Target{Provider: pluginID, Connection: route.Connection})
	if err != nil {
		return out, err
	}
	// State events use the same ordering when selecting a session per type.
	preferred := make(map[string]*sourceSession)
	c.sources.stateMu.Lock()
	for key, status := range c.sources.policyFailures {
		if key.pluginID == pluginID && key.route == route {
			out.Types[key.kind] = status
		}
	}
	for key, aggregate := range c.sources.states {
		if key.pluginID == pluginID && key.route == route {
			preferred[key.kind] = aggregate.selected
		}
	}
	c.sources.stateMu.Unlock()
	c.sources.mu.Lock()
	var sessions []*sourceSession
	for _, s := range c.sources.sessions {
		if s.pluginID == pluginID && s.target.Route == route {
			sessions = append(sessions, s)
		}
	}
	c.sources.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		status := s.status
		resourceType := s.target.Type
		if old, ok := out.Types[resourceType]; !ok || sourceStateRank(status.State) > sourceStateRank(old.State) || (sourceStateRank(status.State) == sourceStateRank(old.State) && preferred[resourceType] == s) {
			out.Types[resourceType] = status.CopyCoverage()
		}
		s.mu.Unlock()
	}
	return out, ctx.Err()
}
func (c *controller) RetryConnectionSources(
	ctx context.Context,
	pluginID string,
	route resourcev2.AccessRoute,
) (retErr error) { //nolint:nonamedreturns // Deferred span completion observes the returned error.
	ctx, end := h3StartOperation(
		ctx,
		"resource.RetryConnectionSources",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(route.Connection),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.RetryConnectionSources", invocation.Target{Provider: pluginID, Connection: route.Connection})
	if err != nil {
		return err
	}
	c.sources.mu.Lock()
	var sessions []*sourceSession
	for _, s := range c.sources.sessions {
		if s.pluginID == pluginID && s.target.Route == route {
			sessions = append(sessions, s)
		}
	}
	c.sources.mu.Unlock()
	var firstErr error
	for _, s := range sessions {
		if refreshErr := s.refresh(ctx); refreshErr != nil && firstErr == nil {
			firstErr = refreshErr
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}
