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
	return resolutions[resourceType], nil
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
	if route.Connection == "" || route.Connection != admission.epoch.Connection {
		return catalogAuthoritySet{}, resourcev2.NewError(scopeCodeResetRequired, "Catalog admission did not match the connection.")
	}
	binding, err := resourcev2.CatalogBindingEpoch(catalog.Revision)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	resolver, needsRestartProof, err := c.catalogResolverFor(ctx, pluginID, admission, expectedCatalog)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	authority, err := resolver.route(ctx, authorityConnection{pluginID, route.Connection})
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	defer resolver.releaseRoute(authority)

	background := expectedCatalog != nil
	var retireRestart bool
	if needsRestartProof {
		retireRestart, err = catalogRestartNeedsRetirement(ctx, resolver, authority, background)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
	}
	state, err := c.observeCatalogBinding(ctx, authority, catalog.Revision, binding, admission, expectedCatalog, retireRestart)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	stamp := state.stamp()
	resolutions, err := c.commitCatalogAuthorities(ctx, resolver, authority, catalog, admission, stamp, background)
	if err == nil && state.refreshPending {
		c.queueCatalogSearchRefresh(pluginID, admission, catalog, stamp, resolutions.byType)
	}
	return resolutions, err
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
	active         string
	retired        map[string]struct{}
	revision       string
	changes        uint64
	refreshPending bool
	refreshRunning bool
	refreshQueued  *catalogSearchRefresh
}

func (state catalogBindingState) stamp() observedSearchCatalog {
	return observedSearchCatalog{revision: state.revision, changes: state.changes}
}

func (c *controller) observeCatalogBinding(ctx context.Context, route *authorityRoute, revision, binding string, admission catalogAdmission, expectedCatalog *observedSearchCatalog, retireRestart bool) (catalogBindingState, error) {
	if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, expectedCatalog != nil); err != nil {
		return catalogBindingState{}, err
	}
	pluginID, connection := route.key.plugin, route.key.connection
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogStateLocked(ctx, pluginID, admission, expectedCatalog)
	if err != nil {
		route.catalogCommitMu.Unlock()
		return catalogBindingState{}, err
	}
	generation := admission.generation
	if state.active != binding {
		// Native retirement advances the route epoch before releasing
		// pluginsMu, then waits for the writer without the catalog fence.
		route.catalogCommitMu.Unlock()
		retireCtx := ctx
		if expectedCatalog != nil {
			// Retirement cancels its own inventory batch.
			retireCtx = context.WithoutCancel(ctx)
		}
		if err = c.observeNativeCatalogBindingLocked(retireCtx, pluginID, connection, revision, binding, generation, state, retireRestart && state.active == ""); err != nil {
			return catalogBindingState{}, err
		}
		return generation.catalogBindings[connection], nil
	}
	defer route.catalogCommitMu.Unlock()
	if state.revision != revision {
		// The change count ends bindings even if an earlier revision returns.
		c.searchObservations.dropRoute(pluginID, connection)
		state.revision, state.changes = revision, state.changes+1
		state.refreshPending = true
		state.refreshQueued = nil
		generation.catalogBindings[connection] = state
		delete(generation.routeBindings, connection)
		c.estateInventory.Load().catalogObserved(pluginID, admission, state.stamp())
	}
	return state, nil
}

// Caller holds pluginsMu. The captured epoch is not inferred from the catalog.
func (c *controller) catalogStateLocked(ctx context.Context, pluginID string, admission catalogAdmission, expected *observedSearchCatalog) (catalogBindingState, error) {
	generation, connection := admission.generation, admission.epoch.Connection
	epoch, err := c.currentSourceEpochLocked(ctx, pluginID, generation, connection)
	if err != nil {
		return catalogBindingState{}, err
	}
	if epoch != admission.epoch.Epoch {
		return catalogBindingState{}, resourcev2.NewError(scopeCodeResetRequired, "Connection configuration changed during catalog acquisition.")
	}
	state := generation.catalogBindings[connection]
	if expected != nil && !expected.matches(state) {
		return catalogBindingState{}, errCatalogRevisionChanged
	}
	return state, nil
}

// Caller holds pluginsMu.
func (c *controller) currentSourceEpochLocked(ctx context.Context, pluginID string, generation *pluginState, connection string) (uint64, error) {
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return 0, err
	}
	if generation.ctx.Err() != nil {
		return 0, resourcev2.NewError(scopeCodeResetRequired, "Provider generation retired.")
	}
	if generation.sourceTransitioning(connection) {
		return 0, resourcev2.NewError("UNAVAILABLE", "Connection configuration is changing.")
	}
	return generation.sourceEpoch[connection], nil
}

// Only a durable commit can queue a refresh. Keep one worker and the newest
// committed refresh per route so a slow stream close cannot stack up work.
func (c *controller) queueCatalogSearchRefresh(pluginID string, admission catalogAdmission, catalog resourcev2.Catalog, stamp observedSearchCatalog, resolutions map[string]AuthorityResolution) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	generation := admission.generation
	state, err := c.catalogStateLocked(generation.ctx, pluginID, admission, &stamp)
	if err != nil || !state.refreshPending {
		return
	}
	start := !state.refreshRunning
	state.refreshPending = false
	state.refreshRunning = true
	state.refreshQueued = &catalogSearchRefresh{admission: admission, catalog: catalog, stamp: stamp, resolutions: resolutions}
	connection := admission.epoch.Connection
	generation.catalogBindings[connection] = state
	if start {
		go c.runCatalogSearchRefresh(pluginID, generation, connection)
	}
}

func (c *controller) runCatalogSearchRefresh(pluginID string, generation *pluginState, connection string) {
	for {
		c.pluginsMu.Lock()
		state := generation.catalogBindings[connection]
		refresh := state.refreshQueued
		if refresh != nil {
			if _, err := c.catalogStateLocked(generation.ctx, pluginID, refresh.admission, &refresh.stamp); err != nil {
				refresh = nil
			}
		}
		state.refreshQueued = nil
		state.refreshRunning = refresh != nil
		generation.catalogBindings[connection] = state
		c.pluginsMu.Unlock()
		if refresh == nil {
			return
		}
		c.sources.refreshSearchCatalog(pluginID, refresh)
	}
}

// Caller holds pluginsMu.
func (c *controller) observeNativeCatalogBindingLocked(ctx context.Context, pluginID, connection, revision, binding string, generation *pluginState, state catalogBindingState, retireRestart bool) error {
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
		if err := c.invalidateSourceRoutesWithRecoveryLocked(ctx, pluginID, []string{connection}, false, true); err != nil {
			return err
		}
		// The refresh worker can drain its queue while pluginsMu is released.
		state = generation.catalogBindings[connection]
	}
	previous := state.active
	if previous != "" {
		if state.retired == nil {
			state.retired = make(map[string]struct{})
		}
		state.retired[previous] = struct{}{}
	}
	state.active, state.revision, state.changes = binding, revision, state.changes+1
	state.refreshPending = false
	state.refreshQueued = nil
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
