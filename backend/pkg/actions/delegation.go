package actions

import (
	"context"
	"slices"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A connection action whose descriptor names a ConnectionOwner runs on a connection that the plugin borrows from the owner.
// The host plans such an action with no token, as the SDK allows, and mints the grant for one call only after the question
// that its caller was asked for that exact call. The plugin's handler never holds the token: the SDK binds it to the call
// and clears it first. The hub runs the action for an agent's call and for no other caller (see admitScopedKind).
//
// The token is a bearer credential. The messages that carry it are protobuf messages, and Go's protobuf prints every byte
// of them (it ignores debug_redact): never format, log, trace or wrap one of the request messages in an error. The host
// holds the token only in resourcev2.DelegationToken, which prints a fixed text.

// Delegator mints the grant that lets consumer run descriptor on connection, a connection of descriptor.ConnectionOwner. It
// answers an opaque token and the function that retires it. The hub calls the function when the call ends, on success, on
// error and on cancellation. An error is the delegator's own words and is returned as it is.
type Delegator func(ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string) (token []byte, release func(), err error)

// SetDelegator installs the delegator during native composition, before the hub serves a request.
func (h *Hub) SetDelegator(delegator Delegator) { h.delegator = delegator }

type borrowedRouteKey struct{}

// WithBorrowedRoute marks a context for a call whose route is a connection of another plugin, which the plugin borrows. No
// catalog of the plugin holds that connection, so the registry reads the plugin's actions without one, as it does for a
// plugin action. Only an action whose descriptor names a ConnectionOwner runs under the mark, and only that action runs
// without it: the hub refuses the other pairing, so the mark widens nothing.
func WithBorrowedRoute(ctx context.Context) context.Context {
	return context.WithValue(ctx, borrowedRouteKey{}, true)
}

func borrowedRoute(ctx context.Context) bool {
	marked, _ := ctx.Value(borrowedRouteKey{}).(bool)
	return marked
}

// catalogless says that the route has no catalog of the plugin to read: no connection (a plugin action) or a borrowed one.
func catalogless(ctx context.Context, route resourcev2.AccessRoute) bool {
	return route.Connection == "" || borrowedRoute(ctx)
}

// ObserveAgentActions lists the connection actions of a route, or the plugin actions when the route names no connection, that
// their plugin opted in to agents. This is the whole of what the MCP relay offers of these two scopes, and it is read by the
// host's own call: what an agent may then run is the relay's decision and the hub's (admitScopedKind). The actions that borrow
// a connection are listed here and in no other list.
func (h *Hub) ObserveAgentActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, ActionObservation, error) {
	list, observation, err := h.listBorrowing(ctx, pluginID, route)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	eligible := list[:0:0]
	for i := range list {
		if MCPConnectionActionEligible(&list[i]) {
			eligible = append(eligible, list[i])
		}
	}
	return eligible, observation, nil
}

type delegationFenceKey struct{}

// WithDelegationFence sets a check that the hub runs at the last moment before it mints the grant of a borrowed connection, and
// again fences nothing after: the relay uses it to refuse a call whose owner connection was replaced, under the same ids, between
// the question and the dispatch. An error ends the call with no grant.
func WithDelegationFence(ctx context.Context, fence func(context.Context) error) context.Context {
	return context.WithValue(ctx, delegationFenceKey{}, fence)
}

// borrows says that the descriptor names another plugin's connection.
func borrows(d *sdkaction.Descriptor) bool { return d != nil && d.ConnectionOwner != "" }

// admitBorrowingDescriptor holds the declaration of an action that borrows a connection to what the host runs. The SDK
// already refuses an owner outside the connection scope and an owner with a stream or a preview. The provider arm asks for
// the person's own credential with no delegation, so it cannot stand beside an owner.
func admitBorrowingDescriptor(d *sdkaction.Descriptor) error {
	if borrows(d) && d.Availability != nil && d.Availability.Provider != nil {
		return resourcev2.NewError("INVALID_REQUEST", "A provider advertised an action that borrows another plugin's connection and asks the provider for access.")
	}
	return nil
}

// withoutBorrowing drops the actions that borrow a connection. Only the lane that delegates lists them: a window, the host
// and an automation do not run them, so what they are shown is what they can run.
func withoutBorrowing(list []sdkaction.Descriptor) []sdkaction.Descriptor {
	if !slices.ContainsFunc(list, func(d sdkaction.Descriptor) bool { return borrows(&d) }) {
		return list
	}
	kept := make([]sdkaction.Descriptor, 0, len(list))
	for i := range list {
		if !borrows(&list[i]) {
			kept = append(kept, list[i])
		}
	}
	return kept
}

// callDelegated is the whole life of a grant. It runs after the person's question for this call was answered and the call was
// committed, mints the grant immediately before the plugin is called, and retires it as the plugin's call returns, panic included:
// it is never held through the validation of the reply, the registry's verification of the source or the terminal record.
// The call ends with the hub (ShutdownActions), and no grant is minted once the hub has begun to shut down. It answers whether the
// plugin was called.
func (h *Hub) callDelegated(ctx context.Context, plugin string, a preparedAction, prepared preparedActioner, onDispatch func()) (resourcev2.Value, bool, error) {
	descriptor := a.Request.ExpectedDescriptor
	if h.delegator == nil {
		return resourcev2.Value{}, false, resourcev2.DelegationNotActive()
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Registered before the check, so that a shutdown after it still ends the call, and one before it is seen by it.
	defer context.AfterFunc(h.consentLifetime, cancel)()
	if err := h.consentLifetime.Err(); err != nil {
		return resourcev2.Value{}, false, unavailableAction()
	}
	if fence, _ := ctx.Value(delegationFenceKey{}).(func(context.Context) error); fence != nil {
		if err := fence(callCtx); err != nil {
			return resourcev2.Value{}, false, err
		}
	}
	token, release, err := h.delegator(callCtx, plugin, *descriptor, a.Request.Route.Connection)
	if err != nil {
		return resourcev2.Value{}, false, err
	}
	defer release()
	defer clear(token)
	if err = callCtx.Err(); err != nil {
		return resourcev2.Value{}, false, err
	}
	a.Request.DelegationToken = token
	onDispatch()
	value, err := a.callUnary(callCtx, prepared, true)
	a.Request.DelegationToken = nil
	return value, true, err
}
