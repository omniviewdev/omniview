package resource

import (
	"context"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errCatalogRevisionChanged = resourcev2.NewError(scopeCodeResetRequired, "Catalog changed during authority resolution.")

// catalogAdmission retains the route epoch captured before acquisition. Looking
// up the current epoch after fetching a catalog would bless stale source data.
type catalogAdmission struct {
	generation *pluginState
	epoch      sourceEpochSnapshot
}

func captureCatalogAdmission(ctx context.Context, generation *pluginState) catalogAdmission {
	epoch, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot)
	if !ok {
		return catalogAdmission{}
	}
	return catalogAdmission{generation: generation, epoch: epoch}
}

func (c *controller) routeCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (catalogAdmission, resourcev2.Catalog, error) {
	return c.routeCatalogExpected(ctx, pluginID, route, nil)
}

func (c *controller) routeCatalogExpected(ctx context.Context, pluginID string, route resourcev2.AccessRoute, expected *catalogAdmission) (catalogAdmission, resourcev2.Catalog, error) {
	if route.Connection == "" {
		return catalogAdmission{}, resourcev2.Catalog{}, resourcev2.NewError("INVALID_REQUEST", "An explicit access route is required.")
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, expected)
	if err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	defer cleanup()
	catalog, err := provider.Catalog(ctx, resourcev2.CatalogRequest{Route: route})
	if err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	if err = checkObservedCatalog(ctx, pluginID, route, catalog); err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	if c.visuals != nil {
		c.visuals.ObserveCatalog(pluginID, route.Connection, catalog)
	}
	return captureCatalogAdmission(ctx, generation), catalog, nil
}

func (c *controller) resolveAuthority(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, resourceType string) (AuthorityResolution, error) {
	found := false
	for _, descriptor := range catalog.Types {
		if descriptor.Type == resourceType {
			found = true
			break
		}
	}
	if !found {
		return AuthorityResolution{}, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
	}
	resolutions, err := c.resolveCatalogAuthorities(ctx, pluginID, route, catalog, admission)
	if err != nil {
		return AuthorityResolution{}, err
	}
	resolution, ok := resolutions[resourceType]
	if !ok {
		return AuthorityResolution{}, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
	}
	return resolution, nil
}

type catalogAuthoritySet struct {
	byType      map[string]AuthorityResolution
	stamp       observedSearchCatalog
	publication *authorityPublication
}

func (c *controller) resolveCatalogAuthorities(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission) (map[string]AuthorityResolution, error) {
	set, err := c.resolveCatalogAuthoritySet(ctx, pluginID, route, catalog, admission, nil)
	return set.byType, err
}

func (c *controller) resolveCatalogAuthoritySet(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, expectedCatalog *observedSearchCatalog) (catalogAuthoritySet, error) {
	if err := ctx.Err(); err != nil {
		return catalogAuthoritySet{}, err
	}
	changed, err := c.observeCatalogBinding(ctx, pluginID, route, catalog, admission, expectedCatalog)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	resolutions, err := c.resolveObservedCatalogAuthorities(pluginID, route, catalog, admission)
	if err == nil && changed.revision != "" {
		c.sources.refreshSearchCatalog(pluginID, admission, catalog, changed, resolutions.byType)
	}
	return resolutions, err
}

func (c *controller) resolveObservedCatalogAuthorities(pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission) (catalogAuthoritySet, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := admission.generation
	if generation == nil || c.plugins[pluginID] != generation || generation.provider == nil || generation.ctx.Err() != nil {
		return catalogAuthoritySet{}, resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	// Keep this check and ObserveCatalog under the same pluginsMu read fence
	// used by invalidateProfileRoutes' write-locked epoch/authority reset.
	if admission.epoch.Connection != route.Connection || generation.sourceEpoch[route.Connection] != admission.epoch.Epoch || generation.sourceChanging[route.Connection] {
		return catalogAuthoritySet{}, resourcev2.NewError("RESET_REQUIRED", "Connection configuration changed during catalog acquisition.")
	}
	// A later observation can take the write fence before this call takes
	// the read fence. Only the current catalog may update route authority.
	state := generation.catalogBindings[route.Connection]
	if state.revision != catalog.Revision {
		return catalogAuthoritySet{}, errCatalogRevisionChanged
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	resolver, err := c.catalogAuthorityResolverLocked(pluginID)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	resolutions, err := resolver.ObserveCatalog(pluginID, route.Connection, catalog)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	return catalogAuthoritySet{
		byType:      resolutions,
		stamp:       observedSearchCatalog{revision: state.revision, changes: state.changes},
		publication: resolver.published.Load().publication,
	}, nil
}

// Caller holds finite.mu.
func (c *controller) catalogAuthorityResolverLocked(pluginID string) (*AuthorityResolver, error) {
	if c.finite.authorities == nil {
		c.finite.authorities = make(map[string]*AuthorityResolver)
	}
	resolver := c.finite.authorities[pluginID]
	if resolver == nil {
		root, err := c.pluginStoreFn(pluginID)
		if err != nil {
			return nil, err
		}
		resolver, err = NewAuthorityResolver(root)
		if err != nil {
			return nil, err
		}
		c.finite.authorities[pluginID] = resolver
	}
	return resolver, nil
}

// catalogBindingState tracks native source generations, not resource identity.
// Retired epochs remain proof against delayed observations for this generation.
// revision is the catalog revision of the last catalog observed for the connection, and changes counts the times it changed: a
// revision is a hash of the catalog's content, so a catalog can come back to an earlier revision, and only a count tells that it
// went away. A route binding (route_binding.go) is current only while the count is the one it was verified at.
// All access is protected by pluginsMu.
type catalogBindingState struct {
	active   string
	retired  map[string]struct{}
	revision string
	changes  uint64
}

func (c *controller) observeCatalogBinding(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, expectedCatalog *observedSearchCatalog) (observedSearchCatalog, error) {
	var unchanged observedSearchCatalog
	binding, err := resourcev2.CatalogBindingEpoch(catalog.Revision)
	if err != nil {
		return unchanged, err
	}
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	generation := admission.generation
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return unchanged, err
	}
	if generation.ctx.Err() != nil {
		return unchanged, resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	if route.Connection == "" || admission.epoch.Connection != route.Connection || generation.sourceEpoch[route.Connection] != admission.epoch.Epoch {
		return unchanged, resourcev2.NewError("RESET_REQUIRED", "Connection configuration changed during catalog acquisition.")
	}
	if generation.sourceChanging[route.Connection] {
		return unchanged, resourcev2.NewError("UNAVAILABLE", "Connection configuration is changing.")
	}
	state := generation.catalogBindings[route.Connection]
	// An inventory page may observe a new revision only while its plan
	// still matches the route, including whether its revision went away.
	if expectedCatalog != nil && !expectedCatalog.matches(state) {
		return unchanged, errCatalogRevisionChanged
	}
	if state.active == binding {
		if state.revision != catalog.Revision {
			// For unfenced callers the last observation wins. The change
			// count ends bindings even if an earlier revision returns.
			c.searchObservations.dropRoute(pluginID, route.Connection)
			state.revision, state.changes = catalog.Revision, state.changes+1
			generation.catalogBindings[route.Connection] = state
			delete(generation.routeBindings, route.Connection)
			return observedSearchCatalog{revision: state.revision, changes: state.changes}, nil
		}
		return unchanged, nil
	}
	return unchanged, c.observeNativeCatalogBindingLocked(pluginID, route.Connection, catalog.Revision, binding, generation, state)
}

// Caller holds pluginsMu.
func (c *controller) observeNativeCatalogBindingLocked(pluginID, connection, revision, binding string, generation *pluginState, state catalogBindingState) error {
	if _, retired := state.retired[binding]; retired {
		return resourcev2.NewError(scopeCodeResetRequired, "Native source binding has retired.")
	}
	// Bound all retained epochs per plugin. Never evict retirement proof.
	retained := 0
	for _, existing := range generation.catalogBindings {
		if existing.active != "" {
			retained++
		}
		retained += len(existing.retired)
	}
	if retained >= maxAuthorityBindings {
		return resourcev2.NewError("RESOURCE_LIMIT", "Native source binding generation limit reached.")
	}
	retireRestart := false
	if state.active == "" {
		// Load persisted assignments before admitting the first observation.
		// No stored hint currently proves native continuity across restart.
		c.finite.mu.Lock()
		resolver, err := c.catalogAuthorityResolverLocked(pluginID)
		if err == nil {
			retireRestart = resolver.hasUnprovenRestartBindings(pluginID, connection)
		}
		c.finite.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if state.active != "" || retireRestart {
		if err := c.invalidateSourceRoutesLocked(pluginID, []string{connection}, false); err != nil {
			return err
		}
	}
	previous := state.active
	if previous != "" {
		if state.retired == nil {
			state.retired = make(map[string]struct{})
		}
		state.retired[previous] = struct{}{}
	}
	state.active, state.revision, state.changes = binding, revision, state.changes+1
	if generation.catalogBindings == nil {
		generation.catalogBindings = make(map[string]catalogBindingState)
	}
	generation.catalogBindings[connection] = state
	delete(generation.routeBindings, connection)
	if previous != "" || retireRestart {
		return resourcev2.NewError(scopeCodeResetRequired, "Native source binding changed; acquire a fresh catalog.")
	}
	return nil
}
