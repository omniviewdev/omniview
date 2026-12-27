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
	return invocation.ResourceTarget(pluginID, route.Connection, reference.Address)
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
	failure := apperror.ForResource(*err, request.ID())
	*err = failure
	if request.Principal().Kind() == invocation.KindWindow && ctx.Err() == nil && passes(failure) {
		if c, ok := ctx.Value(admittedByKey{}).(*controller); ok {
			session, _ := sdkresource.SessionFromContext(ctx)
			if session.Connection != nil {
				c.healthShown(session.PluginID, session.Connection.ID)
				if failure.Class == apperror.ClassOffline { // a person got no answer: the check does not wait for its turn
					c.healthSuspect(session.PluginID, session.Connection.ID)
				}
			}
		}
	}
}

// admittedByKey is the controller that admitted a call, which its end is told to.
type admittedByKey struct{}

// passes says that the failure of a call can end with an outage of its connection.
func passes(failure *apperror.AppError) bool {
	switch failure.Class {
	case apperror.ClassOffline, apperror.ClassInternal, apperror.ClassRetrying:
		return true
	case apperror.ClassDenied:
		return failure.Code == unauthorizedCode
	case apperror.ClassBusy, apperror.ClassInvalid:
	}
	return false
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
	return context.WithValue(sdkresource.WithSession(ctx, session), admittedByKey{}, c), nil
}

type actionHost struct{ ctrl *controller }

func (h actionHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	// While its server does not answer, what a caller holds of a resource is what was last read of it: nothing is done to it. What only reads goes on, and so does what is asked of the connection itself.
	switch operation {
	case "resource.Action", "resource.StreamAction", "resource.Mutate":
		if target.Object != "" && h.ctrl.unanswered(target.Provider, target.Connection) {
			return ctx, apperror.ForResource(sdkresource.NewError(sourceReadUnavailableCode, "The source is unavailable, so nothing was done."), "")
		}
	}
	return h.ctrl.admit(ctx, operation, target)
}

func (actionHost) Finish(ctx context.Context, err *error) { finishResource(ctx, err) }

// ConsentConnectionName reads only the host's list. A person's name for a
// connection belongs on the question, never in the provider session.
func (h actionHost) ConsentConnectionName(pluginID, connectionID string) string {
	return h.ctrl.connectionNameOf(pluginID, connectionID)
}

// ConsentConnectionLabel is what a question calls a connection, and whether its id must stand beside that.
func (h actionHost) ConsentConnectionLabel(pluginID, connectionID string) (string, bool) {
	return actions.ConnectionLabel(connectionID, h.ctrl.connectionNamesOf(pluginID))
}

// ConnectionMoved refuses a connection that points at another system than a person last had it connected to.
func (h actionHost) ConnectionMoved(pluginID, connectionID string) error {
	if connectionID != "" && h.ctrl.targetMoved(pluginID, connectionID) {
		return connectionMoved()
	}
	return nil
}

func (h actionHost) Acquire(ctx context.Context, plugin string, route sdkresource.AccessRoute) (actions.Source, func(), error) {
	// Its plugin would say only that the connection is not started.
	if err := h.ConnectionMoved(plugin, route.Connection); err != nil {
		return actions.Source{}, nil, err
	}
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
