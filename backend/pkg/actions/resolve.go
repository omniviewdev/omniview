package actions

import (
	"context"
	"encoding/json"
	"reflect"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
	target := referenceTarget(pluginID, request.Route, request.Reference)
	target.Action = request.Action
	return target
}

func validateHostActionRequest(request resourcev2.ActionRequest) error {
	if request.OperationID != "" {
		return resourcev2.NewError("INVALID_REQUEST", "Action operation IDs are reserved for the host.")
	}
	if err := resourcev2.ValidateActionRequest(request); err != nil {
		return err
	}
	if scope := request.Scope(); scope != sdkaction.ScopeInstance && scope != sdkaction.ScopeType {
		return resourcev2.NewError("UNSUPPORTED", "This operation requires an instance or type action.")
	}
	return nil
}

func (h *Hub) GetActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	ctx, end := startOperation(ctx, "resource.GetActions",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", route.Connection),
		attribute.String("resource_type", typ),
	)
	var err error
	defer end(&err)
	var reference resourcev2.ResourceReference
	reference.Address.Type = typ
	target := referenceTarget(pluginID, route, reference)
	ctx, err = h.host.Admit(ctx, "resource.GetActions", target)
	if err != nil {
		return nil, err
	}
	var list []sdkaction.Descriptor
	func() {
		defer h.host.Finish(ctx, &err)
		list, err = h.discoverActions(ctx, pluginID, route, typ)
	}()
	return list, err
}

func (h *Hub) discoverActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	if typ == "" {
		return nil, resourcev2.NewError("UNSUPPORTED", "This operation requires a resource type.")
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return h.registry.List(source.Context, source, pluginID, route, typ)
}

type preparedAction struct {
	Plan
	source Source
}

func (h *Hub) resolve(ctx context.Context, pluginID string, request resourcev2.ActionRequest, streaming *bool) (preparedAction, func(), error) {
	if err := validateHostActionRequest(request); err != nil {
		return preparedAction{}, nil, err
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, request.Route)
	if err != nil {
		return preparedAction{}, nil, err
	}
	plan, err := h.registry.Resolve(source.Context, source, pluginID, request, streaming)
	if err != nil {
		cleanup()
		return preparedAction{}, nil, err
	}
	return preparedAction{Plan: plan, source: source}, cleanup, nil
}

// revalidate admits ordinary providers against fresh native evidence. Their
// Action methods may ignore ExpectedDescriptor, unlike prepared transport.
func (a preparedAction) revalidate(ctx context.Context) (retErr error) {
	if err := a.Check(ctx); err != nil {
		return err
	}
	defer func() {
		if resourcev2.ErrorCode(retErr) == actionResetRequired {
			a.Invalidate()
		}
	}()
	route, typ := a.Request.Route, a.Type.Type
	before, err := sourceStamp(ctx, a.source)
	if err != nil {
		return err
	}
	catalog, err := loadActionCatalog(ctx, a.source, route, typ, before)
	if err != nil {
		return err
	}
	fresh, err := resourcev2.AdmitCatalogOperation(catalog.Resource, a.Request)
	if err != nil || !reflect.DeepEqual(fresh, a.Type) {
		return errRegistryChanged
	}
	authority := a.Request.Reference.Address.Authority
	if target := a.Request.TypeTarget; target != nil {
		authority = target.Authority
	}
	if catalog.Authorities[typ] != authority {
		return errRegistryChanged
	}
	provider, ok := a.source.Provider.(resourcev2.ActionCatalog)
	if !ok {
		return actionRegistryUnsupported()
	}
	list, _, err := loadActionDescriptors(ctx, a.source, provider, route, typ, catalog)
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
