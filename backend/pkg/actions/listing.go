package actions

import (
	"context"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ListTypeActions lists the actions of one resource type of a connection for a caller that will run nothing of the answer,
// such as a catalog that an agent reads. It admits the caller as ObserveActions does, for the same operation and target,
// and answers what ObserveActions answers a retained discovery, but no observation: the answer can admit no run. It records
// no evidence, so no number of listings evicts what a pending run was observed with. Evidence that is already held of the
// type is still held to the answer: a plugin that changed or reset its advertisement retires it, as an observing read does.
func (h *Hub) ListTypeActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	// The type is not on the span: nothing has admitted its text.
	ctx, end, err := h.admitListing(ctx, pluginID, route, typ)
	defer end(&err)
	if err != nil {
		return nil, err
	}
	var list []sdkaction.Descriptor
	func() {
		defer h.host.Finish(ctx, &err)
		list, err = h.listTypeActions(ctx, pluginID, route, typ)
	}()
	return list, err
}

func (h *Hub) listTypeActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	// A type belongs to the catalog of a connection of the plugin: a borrowed route has none.
	if route.Connection == "" || typ == "" || borrowedRoute(ctx) {
		return nil, resourcev2.NewError("INVALID_REQUEST", "A listing of type actions names one resource type of a connection.")
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return h.registry.listUnrecorded(source.Context, source, pluginID, route, typ)
}
