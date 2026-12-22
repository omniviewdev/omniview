package actions

import (
	"context"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ListTypeActions lists the actions of one resource type of a connection for a caller that will run nothing of the answer,
// such as a catalog that an agent reads. It admits the caller as ObserveActions does, for the same operation and target,
// and answers what ObserveActions answers a retained discovery, but no observation: the answer can admit no run. It makes
// no entry of evidence, so no number of listings evicts what a pending run was observed with. Evidence of the type that
// exists when the listing ends is still held to what it saw (see Registry.listDescriptors).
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
	// retired says that the evidence of the key's route was retired since the listing began: it is of what is gone.
	retired bool
}

// listDescriptors reads the descriptors of key and records none. A listing makes no entry of evidence, and what it does to
// the evidence there is depends on how it ends and on what happened to its key while it was in flight:
//
//	while the listing was in flight   it ends with a list                        it ends with a provider reset
//	observe: a read recorded an       compared with the entry: an action that    the route's evidence is retired,
//	  answer for the key              it contradicts ends its approvals          that entry with it
//	reset: another read met a         stale: dropped, RESET_REQUIRED             stale: retires nothing
//	  reset and retired the route
//	retire: a plan was invalidated    stale: dropped, RESET_REQUIRED             stale: retires nothing
//	  and retired the route
//	invalidate: the registry          stale: dropped, RESET_REQUIRED             stale: retires nothing
//	  dropped the connection
//
// The observe row holds whoever made the entry, and whether it was there when the listing began or was made while it was in
// flight: nothing says which of the two answers is the newer, so a difference ends the approval.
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
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		if reset && !listing.retired {
			r.retireEvidenceLocked(key)
		}
		return nil, err
	}
	if listing.retired {
		return nil, errRegistryChanged
	}
	if slot := r.observations[key]; slot != nil {
		if _, err = r.publishDescriptorReadLocked(descriptorRead{key: key, slot: slot, revision: slot.revision}, fingerprints, now); err != nil {
			return nil, err
		}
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
