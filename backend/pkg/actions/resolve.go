package actions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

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

func referenceTarget(pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) invocation.Target {
	// Retain declared dimension order until SDK validation rejects duplicates.
	encoded, _ := json.Marshal(reference.Address.Scope)
	return invocation.Target{
		Provider: pluginID, Connection: route.Connection, ResourceType: reference.Address.Type,
		Object: reference.Address.ID, Action: "", Scope: map[string]string{
			"resource-scope": string(encoded), invocationAuthority: reference.Address.Authority,
		},
	}
}

func actionTarget(pluginID string, request resourcev2.ActionRequest) invocation.Target {
	if target := request.TypeTarget; target != nil {
		encoded, _ := json.Marshal(target.Scope)
		return invocation.Target{
			Provider: pluginID, Connection: request.Route.Connection, ResourceType: target.Type,
			Object: "", Action: request.Action, Scope: map[string]string{
				"query-scope": string(encoded), invocationAuthority: target.Authority,
			},
		}
	}
	if request.Scope() == sdkaction.ScopeInstance {
		target := referenceTarget(pluginID, request.Route, request.Reference)
		target.Action = request.Action
		return target
	}
	return invocation.Target{
		Provider: pluginID, Connection: request.Route.Connection, Action: request.Action,
		ResourceType: "", Object: "", Scope: nil,
	}
}

func validateHostActionRequest(ctx context.Context, request resourcev2.ActionRequest) error {
	if request.OperationID != "" {
		return resourcev2.NewError("INVALID_REQUEST", "Action operation IDs are reserved for the host.")
	}
	if err := resourcev2.ValidateActionRequest(request); err != nil {
		return err
	}
	if scope := request.Scope(); scope == sdkaction.ScopeConnection || scope == sdkaction.ScopePlugin {
		return requireNativeActionScope(ctx)
	}
	return nil
}

func requireNativeActionScope(ctx context.Context) error {
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Scoped actions require a host-issued invocation.")
	}
	if !localKind(request.Principal().Kind()) {
		return resourcev2.NewError("UNSUPPORTED", "External actions require a resource instance or type target.")
	}
	return nil
}

func (h *Hub) GetActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	list, _, err := h.ObserveActions(ctx, pluginID, route, typ)
	return list, err
}

// ObserveActions retains exact descriptor continuity for a native discovery
// consumer. The token cannot authorize dispatch or cross the Wails surface.
func (h *Hub) ObserveActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, ActionObservation, error) {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), "resource.GetActions",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", route.Connection),
		attribute.String("resource_type", typ))
	var err error
	defer end(&err)
	target := invocation.Target{
		Provider: pluginID, Connection: route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	}
	if typ != "" {
		var reference resourcev2.ResourceReference
		reference.Address.Type = typ
		target = referenceTarget(pluginID, route, reference)
	}
	ctx, err = h.host.Admit(ctx, "resource.GetActions", target)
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
}

func (h *Hub) resolve(ctx context.Context, pluginID string, request resourcev2.ActionRequest, streaming *bool) (_ preparedAction, _ func(), retErr error) {
	resolveCtx, span := startActionStage(ctx, actionResolveSpan)
	defer func() { endActionStage(span, retErr) }()
	if err := validateHostActionRequest(resolveCtx, request); err != nil {
		return preparedAction{}, nil, err
	}
	source, cleanup, err := h.host.Acquire(resolveCtx, pluginID, request.Route)
	if err != nil {
		return preparedAction{}, nil, err
	}
	plan, err := h.registry.Resolve(source.Context, source, pluginID, request, streaming)
	if err == nil {
		err = validateRunOrigin(ctx, plan.Request.ExpectedDescriptor.Effect)
	}
	if err == nil {
		err = requireFiniteWrite(ctx, plan.Request.ExpectedDescriptor)
	}
	if err != nil {
		cleanup()
		return preparedAction{}, nil, err
	}
	plan.Context = restoreActionSpan(plan.Context, ctx, span)
	source.Context = restoreActionSpan(source.Context, ctx, span)
	return preparedAction{Plan: plan, source: source, consent: nil}, cleanup, nil
}

// Cache expiry is not a change in the approved evidence. Refresh only on the
// same acquired source and retain the exact descriptor pin.
func (h *Hub) refreshApprovedAction(ctx context.Context, pluginID string, action *preparedAction, stamp Stamp) (retErr error) {
	ctx, span := startActionStage(ctx, actionResolveSpan)
	defer func() { endActionStage(span, retErr) }()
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
	if !reflect.DeepEqual(plan.Type, action.Type) || plan.PreparedActions != action.PreparedActions ||
		plan.ActionCancellation != action.ActionCancellation || plan.ActionPreview != action.ActionPreview {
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

// revalidate admits ordinary providers against fresh native evidence. Their
// Action methods may ignore ExpectedDescriptor, unlike prepared transport.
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
