package resource

import (
	"context"

	"github.com/omniviewdev/omniview/internal/appstate"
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
		var empty catalogAdmission
		return empty
	}
	return catalogAdmission{generation: generation, epoch: epoch}
}

func (c *controller) routeCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (catalogAdmission, resourcev2.Catalog, error) {
	return c.routeCatalogExpected(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false}, nil)
}

func (c *controller) routeCatalogExpected(ctx context.Context, pluginID string, request resourcev2.CatalogRequest, expected *catalogAdmission) (catalogAdmission, resourcev2.Catalog, error) {
	route := request.Route
	if route.Connection == "" {
		return catalogAdmission{}, resourcev2.Catalog{}, resourcev2.NewError("INVALID_REQUEST", "An explicit access route is required.")
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, expected)
	if err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	defer cleanup()
	catalog, err := provider.Catalog(ctx, request)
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
	observation, err := c.observeCatalogBinding(ctx, pluginID, route, catalog, admission, expectedCatalog)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	resolutions, err := c.resolveObservedCatalogAuthorities(ctx, pluginID, route, catalog, admission, observation.stamp, expectedCatalog != nil)
	if err == nil && observation.revisionChanged {
		c.sources.refreshSearchCatalog(pluginID, admission, catalog, observation.stamp, resolutions.byType)
	}
	return resolutions, err
}

func (c *controller) resolveObservedCatalogAuthorities(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, stamp observedSearchCatalog, background bool) (catalogAuthoritySet, error) {
	if admission.epoch.Connection != route.Connection {
		return catalogAuthoritySet{}, resourcev2.NewError(scopeCodeResetRequired, "Catalog admission did not match the connection.")
	}
	resolver, err := c.catalogResolverFor(ctx, pluginID, admission, stamp)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	return c.commitCatalogAuthorities(ctx, resolver, pluginID, catalog, admission, stamp, background)
}

// Caller holds finite.mu.
func (c *controller) catalogAuthorityResolverLocked(pluginID string) *AuthorityResolver {
	if c.finite.authorities == nil {
		c.finite.authorities = make(map[string]*AuthorityResolver)
	}
	resolver := c.finite.authorities[pluginID]
	if resolver == nil {
		resolver = newAuthorityResolver(func() (*appstate.ScopedRoot, error) { return c.pluginStoreFn(pluginID) }, &c.finite.mu)
		c.finite.authorities[pluginID] = resolver
	}
	return resolver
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

type catalogObservation struct {
	stamp           observedSearchCatalog
	revisionChanged bool
}

func (c *controller) observeCatalogBinding(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, expectedCatalog *observedSearchCatalog) (catalogObservation, error) {
	var observation catalogObservation
	binding, err := resourcev2.CatalogBindingEpoch(catalog.Revision)
	if err != nil {
		return observation, err
	}
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	var checkedRestart, retireRestart bool
	for {
		state, stateErr := c.catalogStateForObservationLocked(ctx, pluginID, route, admission, expectedCatalog)
		if stateErr != nil {
			return observation, stateErr
		}
		if state.active != "" || checkedRestart {
			return c.applyCatalogObservationLocked(pluginID, route, catalog, admission, state, binding, retireRestart && state.active == "")
		}
		// Load any previous source generation's assignments before binding
		// the route, but do not hold a host lock during the store read.
		c.finite.mu.Lock()
		resolver := c.catalogAuthorityResolverLocked(pluginID)
		c.finite.mu.Unlock()
		c.pluginsMu.Unlock()
		retireRestart, err = resolver.hasUnprovenRestartBindings(pluginID, route.Connection)
		c.pluginsMu.Lock()
		if err != nil {
			return observation, err
		}
		checkedRestart = true
	}
}

func (c *controller) catalogStateForObservationLocked(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, expectedCatalog *observedSearchCatalog) (catalogBindingState, error) {
	var empty catalogBindingState
	generation := admission.generation
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return empty, err
	}
	if generation.ctx.Err() != nil {
		return empty, resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	if route.Connection == "" || admission.epoch.Connection != route.Connection || generation.sourceEpoch[route.Connection] != admission.epoch.Epoch {
		return empty, resourcev2.NewError("RESET_REQUIRED", "Connection configuration changed during catalog acquisition.")
	}
	if generation.sourceTransitioning(route.Connection) {
		return empty, resourcev2.NewError("UNAVAILABLE", "Connection configuration is changing.")
	}
	state := generation.catalogBindings[route.Connection]
	// A plan or page may observe a new revision only while the expected
	// catalog is still current, including whether it went away.
	if expectedCatalog != nil && !expectedCatalog.matches(state) {
		return empty, errCatalogRevisionChanged
	}
	return state, nil
}

func (c *controller) applyCatalogObservationLocked(pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, state catalogBindingState, binding string, retireRestart bool) (catalogObservation, error) {
	var observation catalogObservation
	generation := admission.generation
	if state.active != binding {
		if err := c.observeNativeCatalogBindingLocked(pluginID, route.Connection, catalog.Revision, binding, generation, state, retireRestart); err != nil {
			return observation, err
		}
		state = generation.catalogBindings[route.Connection]
	} else if state.revision != catalog.Revision {
		// For unfenced callers the last observation wins. The change
		// count ends bindings even if an earlier revision returns.
		c.searchObservations.dropRoute(pluginID, route.Connection)
		state.revision, state.changes = catalog.Revision, state.changes+1
		generation.catalogBindings[route.Connection] = state
		delete(generation.routeBindings, route.Connection)
		observation.revisionChanged = true
	}
	observation.stamp = observedSearchCatalog{revision: state.revision, changes: state.changes}
	if observation.revisionChanged {
		c.estateInventory.Load().catalogObserved(pluginID, admission, observation.stamp)
	}
	return observation, nil
}

// Caller holds pluginsMu.
func (c *controller) observeNativeCatalogBindingLocked(pluginID, connection, revision, binding string, generation *pluginState, state catalogBindingState, retireRestart bool) error {
	if _, retired := state.retired[binding]; retired {
		return resourcev2.NewError(scopeCodeResetRequired, "Native source binding has retired.")
	}
	// Bound all retained epochs per plugin. Never evict retirement proof.
	retained := generation.catalogEpochReservations
	for _, existing := range generation.catalogBindings {
		if existing.active != "" {
			retained++
		}
		retained += len(existing.retired)
	}
	if retained >= maxAuthorityBindings {
		return resourcev2.NewError("RESOURCE_LIMIT", "Native source binding generation limit reached.")
	}
	if state.active != "" || retireRestart {
		// Durable retirement releases pluginsMu. Reserve this epoch so
		// two independent native rebinds cannot claim the last slot.
		generation.catalogEpochReservations++
		defer func() { generation.catalogEpochReservations-- }()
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
