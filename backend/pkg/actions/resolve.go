package actions

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	invocationAuthority = "authority"
	actionResetRequired = "RESET_REQUIRED"
)

// checkHostActionRequest holds a request to what the host lets a caller send: the host sets the operation ID, the host
// alone mints the delegation token of an action that borrows a connection, after the question for that call, and the host
// alone sets the revision a fix is held to, from the dry run that it shows. No caller can bring any of them.
func checkHostActionRequest(request resourcev2.ActionRequest) error {
	if request.OperationID != "" {
		return resourcev2.NewError("INVALID_REQUEST", "Action operation IDs are reserved for the host.")
	}
	if request.DelegationToken != nil {
		return resourcev2.NewError("INVALID_REQUEST", "Action delegation is reserved for the host.")
	}
	if err := refuseCallerRevision(&request); err != nil {
		return err
	}
	return resourcev2.ValidateActionRequest(request)
}

// refuseCallerRevision refuses a request that brings a revision. Every entry that takes a caller's request passes it before the request
// is routed or a plugin is asked: an entry that rebuilds the request would otherwise drop the member and run unheld.
func refuseCallerRevision(request *resourcev2.ActionRequest) error {
	if request.ExpectedRevision != nil {
		return resourcev2.NewError("INVALID_REQUEST", "Action revisions are reserved for the host.")
	}
	return nil
}

// handedRequest is a request as a provider is handed it, with its own copy of the revision: what a provider does to it changes nothing
// that the host holds or sends again.
func handedRequest(request resourcev2.ActionRequest) resourcev2.ActionRequest {
	if request.ExpectedRevision != nil {
		request.ExpectedRevision = new(*request.ExpectedRevision)
	}
	return request
}

func validateHostActionRequest(ctx context.Context, request resourcev2.ActionRequest) error {
	if err := checkHostActionRequest(request); err != nil {
		return err
	}
	if scope := request.Scope(); scope == sdkaction.ScopeConnection || scope == sdkaction.ScopePlugin {
		return requireNativeActionScope(ctx)
	}
	return nil
}

func requireHostIssued(ctx context.Context) error {
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Scoped actions require a host-issued invocation.")
	}
	return nil
}

func requireNativeActionScope(ctx context.Context) error {
	if err := requireHostIssued(ctx); err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	if !localKind(request.Principal().Kind()) {
		return resourcev2.NewError("UNSUPPORTED", "External actions require a resource instance or type target.")
	}
	return nil
}

// admitScopedKind decides, from the descriptor the registry resolved and never from the request, who may run an action. A
// connection or plugin action runs for the host and a window. An agent runs one only when its plugin opted in to agents
// with an explicit true (MCPConnectionActionEligible); every other kind is refused as it always was. An action that
// borrows a connection runs for an agent's call and for a window's, and only on a borrowed route: the route and the descriptor
// must agree in both directions, so that the mark of WithBorrowedRoute neither hides a catalog nor lends a connection.
func admitScopedKind(ctx context.Context, request resourcev2.ActionRequest) error {
	descriptor := request.ExpectedDescriptor
	if borrows(descriptor) != borrowedRoute(ctx) {
		return errBorrowedCaller
	}
	// What accepts chosen objects is planned and never run, and nothing else is run by a plan.
	if (descriptor != nil && descriptor.Accepts != nil) != planned(ctx) {
		return errPlannedLane
	}
	if scope := request.Scope(); scope != sdkaction.ScopeConnection && scope != sdkaction.ScopePlugin {
		return nil
	}
	if admitted, ok := invocation.FromContext(ctx); ok && admitted.OwnedBy(ctx) && admitted.Principal().Kind() == invocation.KindAgent {
		if MCPConnectionActionEligible(descriptor) {
			return nil
		}
		return requireNativeActionScope(ctx)
	}
	if err := requireNativeActionScope(ctx); err != nil {
		return err
	}
	// The host's own call is never asked a question, so it borrows nothing.
	if request, _ := invocation.FromContext(ctx); borrows(descriptor) && request.Principal().Kind() != invocation.KindWindow {
		return errBorrowedCaller
	}
	return nil
}

var errPlannedLane = resourcev2.NewError("UNSUPPORTED", "This action runs on chosen objects, and only on them.")

var errBorrowedCaller = resourcev2.NewError("UNSUPPORTED", "An action on another plugin's connection runs from a window or as an AI tool's call.")

func (h *Hub) GetActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	list, _, err := h.ObserveActions(ctx, pluginID, route, typ)
	return list, err
}

// GetBorrowedActions lists, for a window, the actions of pluginID that run on route, a connection of owner, as far as a grant
// allows them now. Where it allows none the plugin is not asked, and so is not told of the connection.
func (h *Hub) GetBorrowedActions(ctx context.Context, pluginID, owner string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, error) {
	may := func(effect sdkaction.Effect) bool {
		var asked sdkaction.Descriptor
		asked.ConnectionOwner, asked.Effect = owner, effect
		return h.mayBorrow(pluginID, asked) == nil
	}
	if route.Connection == "" || !may(sdkaction.EffectRead) {
		return []sdkaction.Descriptor{}, nil
	}
	list, _, err := h.listBorrowing(ctx, pluginID, route)
	return slices.DeleteFunc(list, func(d sdkaction.Descriptor) bool {
		return d.ConnectionOwner != owner || d.Effect != sdkaction.EffectRead && !may(d.Effect)
	}), err
}

// listBorrowing reads the connection and plugin actions of a plugin for the lane that delegates, the actions that borrow a
// connection included, which ObserveActions leaves out of every other list. The route is any connection that the plugin may
// borrow or hold; the registry reads the descriptors with no catalog of the plugin, so it is not asked of it.
func (h *Hub) listBorrowing(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, ActionObservation, error) {
	return h.ObserveActions(WithBorrowedRoute(ctx), pluginID, route, "")
}

// ObserveActions retains exact descriptor continuity for a native discovery
// consumer. The token cannot authorize dispatch or cross the Wails surface.
func (h *Hub) ObserveActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, ActionObservation, error) {
	ctx, end, err := h.admitListing(ctx, pluginID, route, typ, attribute.String("resource_type", typ))
	defer end(&err)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	var list []sdkaction.Descriptor
	var observation ActionObservation
	func() {
		defer h.host.Finish(ctx, &err)
		list, observation, err = h.discoverActions(ctx, pluginID, route, typ)
	}()
	return list, observation, err
}

// admitListing opens the span of an action listing and admits its caller for the listing's target. The caller ends the span
// with the listing's error, the refusal included. The span carries the plugin and the connection, and what typed adds: a
// type is a plugin's or a cluster's text that nothing has admitted yet, so only the caller knows whether it may be recorded.
func (h *Hub) admitListing(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, typed ...attribute.KeyValue) (context.Context, func(*error), error) {
	ctx, end := telemetryutil.StartOp(ctx, h.tracer, "resource.GetActions",
		append([]attribute.KeyValue{attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(route.Connection)}, typed...)...)
	// A listing names the connection, and the type when it is for one: the reference
	// holds that type alone.
	listing := Target{PluginID: pluginID, Subject: routeSubject(route), TypeTarget: nil}
	if typ != "" {
		var reference resourcev2.ResourceReference
		reference.Address.Type = typ
		listing.Reference = &reference
	}
	ctx, err := h.host.Admit(ctx, "resource.GetActions", listing.Invocation(""))
	return ctx, end, err
}

func (h *Hub) discoverActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, ActionObservation, error) {
	if typ == "" {
		if err := requireNativeActionScope(ctx); err != nil {
			return nil, ActionObservation{}, err
		}
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	defer cleanup()
	list, observation, err := h.registry.list(source.Context, source, pluginID, route, typ)
	if !borrowedRoute(ctx) {
		list = withoutBorrowing(list)
	}
	if err != nil || typ != "" {
		return list, observation, err
	}
	// Policy may change during discovery, and the source may retire while
	// reauthorization runs. Fence the observation after the policy check.
	if err = invocation.Recheck(source.Context); err != nil {
		return nil, ActionObservation{}, err
	}
	stamp, err := actionCatalogStamp(source.Context, source, route)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	if stamp != observation.key.stamp || !observation.listCurrent() {
		return nil, ActionObservation{}, errRegistryChanged
	}
	return list, observation, nil
}

type preparedAction struct {
	Plan
	source  Source
	consent *pendingConsent
	// warnings are what the last dry run said, as the plugin said them: all of them, which the shown list may not hold.
	warnings []string
	// shortened says that the last dry run's list left changes out for its size.
	shortened bool
	// admitted, where set, is told the record of a stream once its run is admitted.
	admitted func(Recording)
}

func (h *Hub) resolve(ctx context.Context, pluginID string, request resourcev2.ActionRequest, streaming *bool) (_ preparedAction, _ func(), retErr error) {
	resolveCtx, span := startActionStage(ctx, actionResolveSpan)
	defer func() { endActionStage(span, retErr) }()
	if err := checkHostActionRequest(request); err != nil {
		return preparedAction{}, nil, err
	}
	if scope := request.Scope(); scope == sdkaction.ScopeConnection || scope == sdkaction.ScopePlugin {
		// An agent may run one that opted in. What it pins is not the authority (admitScopedKind reads the registry's own descriptor),
		// but an agent that pins no opted-in descriptor is refused here, as it always was, before any plugin is asked.
		if err := requireHostIssued(resolveCtx); err != nil {
			return preparedAction{}, nil, err
		}
		if admitted, _ := invocation.FromContext(resolveCtx); admitted.Principal().Kind() != invocation.KindAgent || !MCPConnectionActionEligible(request.ExpectedDescriptor) {
			if err := requireNativeActionScope(resolveCtx); err != nil {
				return preparedAction{}, nil, err
			}
		}
	}
	source, cleanup, err := h.host.Acquire(resolveCtx, pluginID, request.Route)
	if err != nil {
		return preparedAction{}, nil, err
	}
	// Resolve asks the plugin for its actions on the route, which tells it the connection's id: a plugin that no grant lets
	// borrow is not told. The descriptor here is the caller's; the loan below is taken for the registry's own.
	if pinned := request.ExpectedDescriptor; borrows(pinned) && borrowedRoute(ctx) && !agentCall(ctx) {
		if err = h.mayBorrow(pluginID, *pinned); err != nil {
			cleanup()
			return preparedAction{}, nil, err
		}
	}
	plan, err := h.registry.Resolve(source.Context, source, pluginID, request, streaming)
	if err == nil {
		err = validateRunOrigin(ctx, &plan.Request)
	}
	if err == nil {
		err = admitScopedKind(ctx, plan.Request)
	}
	if err == nil {
		err = requireFiniteWrite(ctx, plan.Request.ExpectedDescriptor)
	}
	if err == nil {
		err = requirePageLane(ctx, plan.Request.ExpectedDescriptor)
	}
	if err == nil && borrows(plan.Request.ExpectedDescriptor) && !agentCall(ctx) {
		plan.Context, err = h.borrow(plan.Context, pluginID, *plan.Request.ExpectedDescriptor, plan.Request.Route.Connection)
	}
	if err != nil {
		cleanup()
		return preparedAction{}, nil, err
	}
	plan.Context = restoreActionSpan(plan.Context, ctx, span)
	source.Context = restoreActionSpan(source.Context, ctx, span)
	return preparedAction{Plan: plan, source: source, consent: nil, warnings: nil, admitted: nil}, cleanup, nil
}

// Cache expiry is not a change in the approved evidence. Refresh only on the
// same acquired source and retain the exact descriptor pin.
func (h *Hub) refreshApprovedAction(ctx context.Context, pluginID string, action *preparedAction, stamp Stamp) (retErr error) {
	ctx, span := startActionStage(ctx, actionResolveSpan)
	defer func() { endActionStage(span, retErr) }()
	if now, err := sourceStamp(ctx, action.source); err != nil {
		return err
	} else if now != stamp && sameSource(stamp, now, &action.Request) && humanInvocation(ctx) && originOf(ctx) == nil {
		return h.resolveAgain(ctx, pluginID, action)
	}
	approved := action.observation
	if err := approved.checkAgainst(approved, action.Request.Action); err != nil {
		return err
	}
	if err := checkApprovalStamp(ctx, action.source, stamp); err != nil {
		return err
	}
	if err := h.checkStart(ctx, pluginID, *action); !errors.Is(err, errRegistryExpired) {
		if err == nil {
			action.requireObservation(approved)
		}
		return err
	}
	streaming := action.Request.ExpectedDescriptor.Streaming
	plan, err := h.registry.Resolve(WithActionObservation(ctx, approved), action.source, pluginID, action.Request, &streaming)
	if err != nil {
		return err
	}
	if !samePlan(plan, action.Plan) {
		return errRegistryChanged
	}
	if err = checkApprovalStamp(ctx, action.source, stamp); err != nil {
		return err
	}
	// Refresh replaces the registry view, not the preview's request fence.
	plan.observation.requestHash = approved.requestHash
	action.Plan = plan
	return h.checkStart(ctx, pluginID, *action)
}

// samePlan says that two plans run one action, declared alike on a type declared alike.
func samePlan(a, b Plan) bool {
	return reflect.DeepEqual(a.Type, b.Type) && a.PreparedActions == b.PreparedActions && a.ActionCancellation == b.ActionCancellation &&
		a.ActionPreview == b.ActionPreview && a.ActionAccess == b.ActionAccess
}

// unpinnedContext ends with the call, and observes what the call was admitted under before a catalog was read for it.
type unpinnedContext struct {
	context.Context

	values context.Context
}

func (c unpinnedContext) Value(key any) any { return c.values.Value(key) }

// resolveAgain has the action go on as the catalog of now offers it, where that moved after the question. The registry holds the descriptor to the one
// that the request expects.
func (h *Hub) resolveAgain(ctx context.Context, pluginID string, action *preparedAction) error {
	streaming := action.Request.ExpectedDescriptor.Streaming
	plan, err := h.registry.Resolve(unpinnedContext{Context: ctx, values: action.source.Context}, action.source, pluginID, action.Request, &streaming)
	if err != nil {
		return err
	}
	if !samePlan(plan, action.Plan) || !sameSource(action.observation.key.stamp, plan.observation.key.stamp, &action.Request) {
		return errRegistryChanged
	}
	plan.observation.requestHash = action.observation.requestHash
	action.Plan = plan
	return h.checkStart(action.Context, pluginID, *action)
}

// toSendAgain is the action as the catalog of now offers it, for a write that the plugin proved it did not make for its catalog had moved. A person's own
// goes out once more so, and no other's: false leaves the refusal as it is.
func (h *Hub) toSendAgain(ctx context.Context, pluginID string, action preparedAction, refused error) (preparedAction, bool) {
	if !RefusedForCatalog(refused) || !action.writes() || borrows(action.Request.ExpectedDescriptor) || !humanInvocation(ctx) || originOf(ctx) != nil {
		return action, false
	}
	named, asked := action.observation.key.stamp.Revision, action.Context
	action.Invalidate()
	// What the batch was prepared with has just gone with the catalog. The declaration itself is still compared.
	action.source.Context = context.WithValue(action.source.Context, actionObservationContextKey{}, nil)
	err := LookUntilStill(ctx, func() (bool, error) {
		lookErr := h.resolveAgain(ctx, pluginID, &action)
		return resourcev2.ErrorCode(lookErr) == actionResetRequired, lookErr
	})
	// The look can wait: a stop, which reaches the context of the batch first, or a window that closed meanwhile sends nothing more.
	if err != nil || action.observation.key.stamp.Revision == named || asked.Err() != nil || recheckActionPolicy(ctx) != nil {
		return action, false
	}
	return action, true
}

func checkApprovalStamp(ctx context.Context, source Source, expected Stamp) error {
	stamp, err := sourceStamp(ctx, source)
	if err != nil {
		return err
	}
	if stamp != expected {
		return errRegistryChanged
	}
	return nil
}

// revalidate admits the action against fresh native evidence.
func (a preparedAction) revalidate(ctx context.Context) (retErr error) {
	ctx, span := startActionStage(ctx, actionResolveSpan)
	defer func() { endActionStage(span, retErr) }()
	if err := a.Check(ctx); err != nil {
		return err
	}
	defer func() {
		if resourcev2.ErrorCode(retErr) == actionResetRequired {
			a.Invalidate()
		}
	}()
	route := a.Request.Route
	typ, authority := registryTypeIdentity(a.Request)
	before, err := actionCatalogStamp(ctx, a.source, route)
	if err != nil {
		return err
	}
	catalog, err := loadActionCatalog(ctx, a.source, route, typ, before)
	if err != nil {
		return err
	}
	if typ != "" {
		fresh, admitErr := resourcev2.AdmitCatalogOperation(catalog.Resource, a.Request)
		if admitErr != nil || !reflect.DeepEqual(fresh, a.Type) || catalog.Authorities[typ] != authority {
			return errRegistryChanged
		}
	}
	provider, ok := a.source.Provider.(resourcev2.ActionCatalog)
	if !ok {
		return actionRegistryUnsupported()
	}
	key := a.observation.key
	key.stamp = catalog.Stamp
	list, _, err := a.observation.registry.observeDescriptors(ctx, a.source, provider, key, catalog)
	if err != nil {
		return err
	}
	match := list[:0:0]
	for i := range list {
		if list[i].ID == a.Request.Action {
			match = list[i : i+1 : i+1]
			break
		}
	}
	_, err = resourcev2.ResolveActionDescriptor(ctx, localActionCatalog(match), a.Request, a.Request.ExpectedDescriptor.Streaming)
	return err
}
