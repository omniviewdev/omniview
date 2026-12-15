package resource

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const invocationAuthority = "authority"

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
	return invocation.Target{Provider: pluginID, Connection: target.Route.Connection,
		ResourceType: target.Type, Scope: map[string]string{"query-scope": encodeInvocationQueryScope(target.Scope), invocationAuthority: target.Authority}}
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
	session := sdkresource.Session{Connection: nil, PluginConfig: nil, RequestID: request.ID(), RequesterID: string(request.Principal().Kind()), PluginID: target.Provider, Values: nil}
	if target.Connection != "" {
		session.Connection = &sdktypes.Connection{ID: target.Connection}
	}
	return sdkresource.WithSession(ctx, session), nil
}

type actionHost struct{ ctrl *controller }

func (h actionHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	return h.ctrl.admit(ctx, operation, target)
}

func (actionHost) Finish(ctx context.Context, err *error) { finishResource(ctx, err) }

// ConsentConnectionName reads only the host's list. A person's name for a
// connection belongs on the question, never in the provider session.
func (h actionHost) ConsentConnectionName(pluginID, connectionID string) string {
	return h.ctrl.connectionNameOf(pluginID, connectionID)
}

func (h actionHost) Acquire(ctx context.Context, plugin string, route sdkresource.AccessRoute) (actions.Source, func(), error) {
	provider, generation, sessionCtx, cleanup, err := h.ctrl.operationGeneration(ctx, plugin, route)
	if err != nil {
		return actions.Source{}, nil, err
	}
	source := actionCatalogSource{
		ctrl: h.ctrl, plugin: plugin, route: route, provider: provider,
		admission: captureCatalogAdmission(sessionCtx, generation),
	}
	discovery, _ := sessionCtx.Value(discoveryKey{}).(bool)
	acquired := actions.Source{
		Context: sessionCtx, Lifetime: generation.ctx, Provider: provider, Current: source.current,
		Stamp: nil, Load: nil, Verify: nil, Discovery: discovery,
	}
	if route.Connection == "" {
		// A plugin action owns the plugin generation, not a connection catalog.
		acquired.Stamp = func(ctx context.Context) (actions.Stamp, error) {
			if currentErr := source.current(ctx); currentErr != nil {
				return actions.Stamp{}, currentErr
			}
			return actions.Stamp{Generation: generation.ctx, Epoch: 0, Changes: 0, AuthorityChanges: 0, Revision: "", Binding: ""}, nil
		}
	} else {
		acquired.Stamp, acquired.Load, acquired.Verify = source.stamp, source.load, source.verify
	}
	return acquired, cleanup, nil
}

func (h actionHost) Log(ctx context.Context, level logging.Level, message string, fields ...logging.Field) {
	if h.ctrl.logger != nil {
		h.ctrl.logger.Log(ctx, level, message, fields...)
	}
}
