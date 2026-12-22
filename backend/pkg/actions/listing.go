package actions

import (
	"context"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ListTypeActions lists the actions of one resource type of a connection for a caller that will run nothing of the answer,
// such as a catalog that an agent reads. It admits the caller as ObserveActions does, for the same operation and target,
// and answers what ObserveActions answers a retained discovery, but no observation: the answer can admit no run. It writes
// no evidence, so no number of listings evicts what a pending run was observed with, and it moves none. Evidence that
// disagrees with what it saw is removed (see Registry.listDescriptors).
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

// listUnrecorded is what listRetainedActions lists, for a caller that takes no observation of it.
func (r *Registry) listUnrecorded(ctx context.Context, source Source, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	if !advertised {
		return nil, actionRegistryUnsupported()
	}
	if err := resourcev2.ValidateActionCatalogResponse(route, typ, nil); err != nil {
		return nil, err
	}
	key := actionRegistryKey(ctx, plugin, route, typ)
	catalog, err := retainedCatalog(ctx, source, key)
	if err != nil {
		return nil, err
	}
	// The source loads its whole catalog, so the type is held to it here, as listEntry holds it. A retained discovery
	// carries no authorities: its load has held the type to them.
	if !declaresType(catalog.Resource, typ) || catalog.Authorities != nil && catalog.Authorities[typ] == "" {
		return nil, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
	}
	list, err := r.listDescriptors(ctx, source, provider, evidenceKey(key, catalog.Stamp), catalog)
	if err != nil {
		return nil, err
	}
	// Nothing here borrows: the SDK refuses an owner on the actions of a type.
	return cloneDescriptors(list), nil
}

// descriptorListing is a listing whose provider read is in flight. The registry's mutex guards retired.
type descriptorListing struct {
	key descriptorEvidenceKey
	// retired says that the evidence of the key's route was retired since the listing began.
	retired bool
}

// listDescriptors reads the descriptors of key and records none: a listing never writes evidence. When it ends it compares
// what it saw with the entry that is there then, whoever made it and whenever, and can only remove it:
//
//	the entry when the listing ends     it saw a list                     it met a provider reset
//	none                                nothing                           the route's evidence is retired
//	of the same descriptors             nothing, its revision included    removed, and the route's retired
//	of any other descriptors            removed                           removed, and the route's retired
//	with no answer yet (first read      removed                           removed, and the route's retired
//	  under way)
//
// Removed, every approval that rests on the entry fails closed, a read under way that holds it is refused, and a reset
// that such a read or plan meets still retires the route. Nothing says which of two answers is the newer, and one action
// that differs takes the whole entry: an approval of an action that did not change ends too.
//
// A listing that meets a reset after the route was retired under it (by another reset, an invalidated plan or the
// registry) is of what is gone: it removes its own entry and retires nothing that was observed since.
func (r *Registry) listDescriptors(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key descriptorEvidenceKey, catalog Catalog) ([]sdkaction.Descriptor, error) {
	if err := verifyActionCatalog(ctx, source, key.route, catalog); err != nil {
		return nil, err
	}
	listing := r.beginListing(key)
	defer r.endListing(listing)
	list, reset, err := fetchActionDescriptors(ctx, source, provider, key.route, key.typ, catalog)
	var fingerprints map[string]actionEvidence
	if err == nil {
		fingerprints, err = fingerprintDescriptors(list)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if reset {
		r.contradictLocked(key)
		if !listing.retired {
			r.retireEvidenceLocked(key)
		}
	}
	if err != nil {
		return nil, err
	}
	if slot := r.observations[key]; slot != nil && !sameDescriptorEvidence(slot.revision, fingerprints) {
		r.contradictLocked(key)
	}
	return list, nil
}

func (r *Registry) beginListing(key descriptorEvidenceKey) *descriptorListing {
	listing := &descriptorListing{key: key, retired: false}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listings[listing] = struct{}{}
	return listing
}

func (r *Registry) endListing(listing *descriptorListing) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.listings, listing)
}
