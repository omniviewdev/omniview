package actions

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// catalogReader is the provider's own catalog read, which an index read repeats to hold its answer to one catalog.
type catalogReader interface {
	Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
}

// IndexActions lists the actions of one resource type of a connection for the host's index, under a catalog that the caller
// already read with the Catalog read the windows use. It writes nothing: the registry keeps no catalog, descriptor,
// evidence or flight of it, so no number of these reads evicts or retires what another caller holds, and its answer
// carries no observation, so it can admit no run. The Catalog read it depends on is not as quiet: for a connection with no
// binding yet, that read retires the registry's entries of the route (Registry.Invalidate). The host alone may make it.
//
// The answer is of the caller's catalog or there is none: a catalog that changed by the time the actions are listed
// answers RESET_REQUIRED, and the caller reads the catalog again.
func (h *Hub) IndexActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog) ([]sdkaction.Descriptor, error) {
	// The type is not on the span: nothing has admitted its text.
	ctx, end, err := h.admitListing(ctx, pluginID, route, typ)
	defer end(&err)
	if err != nil {
		return nil, err
	}
	var list []sdkaction.Descriptor
	func() {
		defer h.host.Finish(ctx, &err)
		list, err = h.readIndex(ctx, pluginID, route, typ, catalog)
	}()
	return list, err
}

func (h *Hub) readIndex(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog) ([]sdkaction.Descriptor, error) {
	// The principal of this call decides, whatever the policy admits.
	if request, ok := invocation.FromContext(ctx); !ok || !request.OwnedBy(ctx) || request.Principal().Kind() != invocation.KindHost {
		return nil, resourcev2.NewError(actionForbiddenCode, "An index read is reserved for the host.")
	}
	// A type belongs to the catalog of a connection of the plugin: a borrowed route has none.
	if route.Connection == "" || typ == "" || borrowedRoute(ctx) {
		return nil, resourcev2.NewError("INVALID_REQUEST", "An index read names one resource type of a connection.")
	}
	if err := resourcev2.ValidateActionCatalogResponse(route, typ, nil); err != nil {
		return nil, err
	}
	if err := resourcev2.ValidateCatalogRevision(catalog.Revision); err != nil {
		return nil, err
	}
	if !declaresType(catalog, typ) {
		return nil, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	reader, reads := source.Provider.(catalogReader)
	if !advertised || !reads {
		return nil, actionRegistryUnsupported()
	}
	stamp, err := actionCatalogStamp(source.Context, source, route)
	if err != nil {
		return nil, err
	}
	// The provider is asked under the revision the caller read, and its answer is refused when the route moved meanwhile.
	var header resourcev2.Catalog
	header.Provider, header.Revision = catalog.Provider, catalog.Revision
	listed := Catalog{Resource: header, Authorities: nil, Stamp: stamp, Digest: [32]byte{}}
	list, _, err := fetchActionDescriptors(source.Context, source, provider, route, typ, listed)
	if err != nil {
		return nil, err
	}
	// The stamp does not move when the catalog of a connection with no binding changes, and a provider need not hold a
	// listing to the revision it was asked under. So the catalog is read once more, after the listing.
	current, err := reader.Catalog(source.Context, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, err
	}
	if current.Revision != catalog.Revision {
		return nil, errRegistryChanged
	}
	// That read takes its time too: the stamp the listing began under must still hold when the list is answered.
	if err = verifyActionCatalog(source.Context, source, route, listed); err != nil {
		return nil, err
	}
	// As a retained discovery: nothing here proves that an action that borrows a connection could run.
	return withoutBorrowing(cloneDescriptors(list)), nil
}

func declaresType(catalog resourcev2.Catalog, typ string) bool {
	for i := range catalog.Types {
		if catalog.Types[i].Type == typ {
			return true
		}
	}
	return false
}
