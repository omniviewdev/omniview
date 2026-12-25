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
// The provider is asked under the revision of the caller's catalog, and the route must not have moved meanwhile. It need
// not hold a listing to that revision, and the catalog of a connection with no binding can change with no move of the
// route: a list is of the caller's catalog only once [Hub.ConfirmIndex] says so, which one call does for many lists.
func (h *Hub) IndexActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog) ([]sdkaction.Descriptor, Stamp, error) {
	// The type is not on the span: nothing has admitted its text.
	ctx, end, err := h.admitListing(ctx, pluginID, route, typ)
	defer end(&err)
	var under Stamp
	if err != nil {
		return nil, under, err
	}
	var list []sdkaction.Descriptor
	func() {
		defer h.host.Finish(ctx, &err)
		list, under, err = h.readIndex(ctx, pluginID, route, typ, catalog)
	}()
	return list, under, err
}

func (h *Hub) readIndex(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog) ([]sdkaction.Descriptor, Stamp, error) {
	var under Stamp
	if err := ownIndexRead(ctx, route); err != nil {
		return nil, under, err
	}
	if typ == "" {
		return nil, under, resourcev2.NewError("INVALID_REQUEST", "An index read names one resource type of a connection.")
	}
	if err := resourcev2.ValidateActionCatalogResponse(route, typ, nil); err != nil {
		return nil, under, err
	}
	if err := resourcev2.ValidateCatalogRevision(catalog.Revision); err != nil {
		return nil, under, err
	}
	if !declaresType(catalog, typ) {
		return nil, under, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return nil, under, err
	}
	defer cleanup()
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	if !advertised {
		return nil, under, actionRegistryUnsupported()
	}
	stamp, err := actionCatalogStamp(source.Context, source, route)
	if err != nil {
		return nil, under, err
	}
	// The provider is asked under the revision the caller read, and its answer is refused when the route moved meanwhile.
	var header resourcev2.Catalog
	header.Provider, header.Revision = catalog.Provider, catalog.Revision
	listed := Catalog{Resource: header, Authorities: nil, Stamp: stamp, Digest: [32]byte{}}
	list, _, err := askActionDescriptors(source.Context, provider, route, typ, listed, h.host.Log)
	if err != nil {
		return nil, under, err
	}
	// The stamp the listing began under must still hold when the list is answered.
	if err = verifyActionCatalog(source.Context, source, route, listed); err != nil {
		return nil, under, err
	}
	// As a retained discovery: nothing here proves that an action that borrows a connection could run.
	return withoutBorrowing(cloneDescriptors(list)), stamp, nil
}

// ConfirmIndex reads the catalog of a connection once and says whether the lists IndexActions answered under catalog and
// listed, since the caller read catalog, are of it: RESET_REQUIRED when the revision differs, or when the route is no longer
// where it was at listed, the stamp that the listing answered.
// Like the listing it writes nothing, and the host alone may make it.
func (h *Hub) ConfirmIndex(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, listed Stamp) error {
	ctx, end, err := h.admitListing(ctx, pluginID, route, "")
	defer end(&err)
	if err != nil {
		return err
	}
	func() {
		defer h.host.Finish(ctx, &err)
		err = h.confirmIndex(ctx, pluginID, route, catalog, listed)
	}()
	return err
}

func (h *Hub) confirmIndex(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, listed Stamp,
) error {
	if err := ownIndexRead(ctx, route); err != nil {
		return err
	}
	if err := resourcev2.ValidateCatalogRevision(catalog.Revision); err != nil {
		return err
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, route)
	if err != nil {
		return err
	}
	defer cleanup()
	reader, reads := source.Provider.(catalogReader)
	if !reads {
		return actionRegistryUnsupported()
	}
	// The route must be where it was when the lists were read: a catalog that came back to the same revision says nothing of
	// lists read while it was elsewhere.
	var header resourcev2.Catalog
	header.Provider, header.Revision = catalog.Provider, catalog.Revision
	under := Catalog{Resource: header, Authorities: nil, Stamp: listed, Digest: [32]byte{}}
	if err = verifyActionCatalog(source.Context, source, route, under); err != nil {
		return err
	}
	current, err := reader.Catalog(source.Context, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return err
	}
	if current.Revision != catalog.Revision {
		return errRegistryChanged
	}
	// The read takes its time: the route must not have moved under it either.
	return verifyActionCatalog(source.Context, source, route, under)
}

// ownIndexRead refuses every caller of an index read but the host's own, and every route that is not a connection's.
func ownIndexRead(ctx context.Context, route resourcev2.AccessRoute) error {
	// The principal of this call decides, whatever the policy admits.
	if request, ok := invocation.FromContext(ctx); !ok || !request.OwnedBy(ctx) || request.Principal().Kind() != invocation.KindHost {
		return resourcev2.NewError(actionForbiddenCode, "An index read is reserved for the host.")
	}
	// A type belongs to the catalog of a connection of the plugin: a borrowed route has none.
	if route.Connection == "" || borrowedRoute(ctx) {
		return resourcev2.NewError("INVALID_REQUEST", "An index read names one resource type of a connection.")
	}
	return nil
}

func declaresType(catalog resourcev2.Catalog, typ string) bool {
	for i := range catalog.Types {
		if catalog.Types[i].Type == typ {
			return true
		}
	}
	return false
}
