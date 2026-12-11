package resource

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	invocationAuthority = "authority"
	representationScope = "representation"
)

// Admission retains the declared sequence until domain validation rejects
// duplicate dimensions. Invocation targets are route inputs, never grants.
func referenceTarget(pluginID string, route sdkresource.AccessRoute, reference sdkresource.ResourceReference) invocation.Target {
	// Address scope contains only strings, so JSON encoding cannot fail.
	encoded, _ := json.Marshal(reference.Address.Scope)
	return invocation.Target{Provider: pluginID, Connection: route.Connection,
		ResourceType: reference.Address.Type, Object: reference.Address.ID,
		Scope: map[string]string{"resource-scope": string(encoded), invocationAuthority: reference.Address.Authority}}
}

func referenceQueryTarget(pluginID string, target sdkresource.ReadTarget, reference sdkresource.ResourceReference) invocation.Target {
	out := referenceTarget(pluginID, target.Route, reference)
	out.Scope["query-scope"] = encodeInvocationQueryScope(target.Scope)
	return out
}

func readTarget(pluginID string, target sdkresource.ReadTarget) invocation.Target {
	var grant invocation.Target
	grant.Provider, grant.Connection, grant.ResourceType = pluginID, target.Route.Connection, target.Type
	grant.Scope = map[string]string{"query-scope": encodeInvocationQueryScope(target.Scope), invocationAuthority: target.Authority}
	return withRepresentation(grant, target.Representation)
}

func withRepresentation(grant invocation.Target, representation string) invocation.Target {
	if representation != "" {
		grant.Scope[representationScope] = representation
	}
	return grant
}

func encodeInvocationQueryScope(scope sdkresource.QueryScope) string {
	// Query scope contains only strings and string slices, so encoding cannot fail.
	encoded, _ := json.Marshal(scope)
	return string(encoded)
}

func finishResource(ctx context.Context, err *error) {
	if *err == nil {
		*err = ctx.Err()
	}
	if *err == nil {
		return
	}
	request, _ := invocation.FromContext(ctx)
	*err = apperror.ForResource(*err, request.ID())
}

func (c *controller) admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	ctx, err := c.boundary.Admit(ctx, operation, target)
	if err != nil {
		return ctx, err
	}
	request, _ := invocation.FromContext(ctx)
	session := sdkresource.Session{RequestID: request.ID(), RequesterID: string(request.Principal().Origin()), PluginID: target.Provider}
	if target.Connection != "" {
		session.Connection = &sdktypes.Connection{ID: target.Connection}
	}
	return sdkresource.WithSession(ctx, session), nil
}
