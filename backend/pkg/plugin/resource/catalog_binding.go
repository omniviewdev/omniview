package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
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

// catalogAcquisition is the admission a catalog was read under, with the number the read took as it began. A catalog
// binds only if no read that began later has bound something else.
type catalogAcquisition struct {
	catalogAdmission

	read uint64
}

func captureCatalogAdmission(ctx context.Context, generation *pluginState) catalogAdmission {
	epoch, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot)
	if !ok {
		var empty catalogAdmission
		return empty
	}
	return catalogAdmission{generation: generation, epoch: epoch}
}

func (c *controller) routeCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (catalogAcquisition, resourcev2.Catalog, error) {
	return c.routeCatalogExpected(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false}, nil, nil)
}

// Only inventory plans with equivalent provider grants can share a catalog.
func (c *controller) routeCatalogExpected(ctx context.Context, pluginID string, request resourcev2.CatalogRequest, expected *catalogAdmission, share *estateInventoryShare) (catalogAcquisition, resourcev2.Catalog, error) {
	route := request.Route
	if route.Connection == "" {
		return catalogAcquisition{}, resourcev2.Catalog{}, resourcev2.NewError("INVALID_REQUEST", "An explicit access route is required.")
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, expected)
	if err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	defer cleanup()
	epoch, _ := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot)
	var key estateInventoryCatalogKey
	if share != nil {
		grant, ok := estateInventoryGrant(ctx, provider, route)
		if !ok {
			share = nil
		}
		key = estateInventoryCatalogKey{generation: generation.generationID, epoch: epoch.Epoch, grant: grant}
	}
	defer c.beginCatalogRead()()
	// An answer shared from another read keeps the number of that read.
	catalog, order, err := share.readCatalog(ctx, generation.ctx, key, request.Refresh, func(ctx context.Context) (resourcev2.Catalog, uint64, error) {
		return c.askCatalog(ctx, provider, request)
	})
	if err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	// The SDK holds the kinds a catalog adds to the name the catalog says for itself: the host holds them to the name it knows the plugin by.
	if err = graphextract.AdmitKeys(pluginID, catalog); err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	if err = checkObservedCatalog(ctx, pluginID, route, catalog); err != nil {
		return catalogAcquisition{}, resourcev2.Catalog{}, err
	}
	if c.visuals != nil {
		c.visuals.ObserveCatalog(pluginID, route.Connection, catalog)
	}
	admission := captureCatalogAdmission(ctx, generation)
	c.observeHintCatalog(ctx, pluginID, route, admission, catalog, order)
	return catalogAcquisition{catalogAdmission: admission, read: order}, catalog, nil
}

// validatedTypeCatalog narrows an already validated catalog for SDK checks
// that only consult a single descriptor but revalidate every supplied type.
// Keep all catalog-wide declarations. Authority and observation checks still
// use the original catalog.
func validatedTypeCatalog(catalog resourcev2.Catalog, typ string) resourcev2.Catalog {
	for i := range catalog.Types {
		if catalog.Types[i].Type == typ {
			catalog.Types = catalog.Types[i : i+1 : i+1]
			return catalog
		}
	}
	catalog.Types = nil
	return catalog
}

func (c *controller) resolveAuthority(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition, resourceType string) (AuthorityResolution, error) {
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
	byType           map[string]AuthorityResolution
	stamp            observedSearchCatalog
	binding          string
	authorityChanges uint64
	publication      *authorityPublication
	actionCurrent    bool
}

func (c *controller) resolveCatalogAuthorities(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition) (map[string]AuthorityResolution, error) {
	set, err := c.resolveCatalogAuthoritySet(ctx, pluginID, route, catalog, admission, nil)
	return set.byType, err
}

func (c *controller) resolveCatalogAuthoritySet(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition, expected *observedSearchCatalog) (catalogAuthoritySet, error) {
	return c.resolveCatalogAuthoritySetWithProof(ctx, pluginID, route, catalog, admission, catalogBindingExpectation{revision: expected, authorityChanges: nil, input: nil})
}

func (c *controller) resolveCatalogAuthoritySetWithProof(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition, expected catalogBindingExpectation) (catalogAuthoritySet, error) {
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
	resolver, needsRestartProof, hasActions, err := c.catalogResolverFor(ctx, pluginID, admission.catalogAdmission, expected.revision)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	authority, err := resolver.route(ctx, authorityConnection{pluginID, route.Connection})
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	defer resolver.releaseRoute(authority)

	background := expected.background()
	var retireRestart bool
	if needsRestartProof {
		retireRestart, err = catalogRestartNeedsRetirement(ctx, resolver, authority, background)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
	}
	state, err := c.observeCatalogBinding(ctx, authority, catalog.Revision, binding, admission, expected, retireRestart, objectReadTypes(catalog))
	// The commit fenced every object session it changed (objectReadCurrentLocked); retire them now, whatever the search refresh does later.
	c.sources.retireStaleObjectReads(pluginID, route.Connection)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	var input catalogActionInput
	if hasActions {
		if expected.input == nil {
			input = fingerprintActionCatalog(catalog)
		} else {
			input = *expected.input
		}
	}
	commit := catalogAuthorityCommit{
		admission: admission.catalogAdmission, stamp: state.stamp(), authorityChanges: expected.authorityChanges, background: background, input: input,
	}
	resolutions, err := c.commitCatalogAuthorities(ctx, resolver, authority, catalog, commit)
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	if state.refreshPending {
		c.queueCatalogSearchRefresh(pluginID, admission.catalogAdmission, catalog, commit.stamp, resolutions.byType)
	}
	if expected.revision == nil && resolutions.actionCurrent {
		c.warmActionCatalog(ctx, pluginID, route, catalog, admission.catalogAdmission, resolutions, state.refreshPending)
	}
	return resolutions, nil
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
	read           uint64 // the latest-begun read that bound
	changes        uint64
	refreshPending bool
	refreshRunning bool
	refreshQueued  *catalogSearchRefresh

	// Action proof also retires on an authority write (even a failed one)
	// or a changed public observation. None of these can issue authority.
	authorityChanges uint64
	authorityWriting bool
	actionInput      catalogActionInput
	publicInput      catalogActionInput // Latest public observation when different from actionInput.

	// How the objects of each type read, as the committed catalogs say: objectTypes holds every type of the committed catalog with whether it declares the dimension
	// that selects its id (its objects are point reads) and whether its history is sensitive, and is nil until a catalog is committed. objectChanges counts the commits that changed how any type reads,
	// and objectChangedAt holds, for a type of the committed catalog that such a commit changed (or added), the count that commit took. Both maps hold the
	// committed catalog's types and no other. An object session takes objectChanges before it reads its catalog (sourceBinding.ObjectReads): it is fenced when its
	// type has changed since (objectChangedAt) or has left the catalog, even when a later commit changes the type back (objectReadCurrent).
	objectTypes     map[string]objectRead
	objectChanges   uint64
	objectChangedAt map[string]uint64
	// What only a guarded session (viewdata.RequirePointNotSensitive) is also fenced by. guardedLosses counts the commits that took from such sessions a type
	// they could read, and guardedLostAt holds, for a type of the committed catalog, the count of the last commit that took it. A guarded session takes
	// guardedLosses with objectChanges: it is fenced for good once its type was lost since, even when a later commit allows the type again.
	guardedLosses uint64
	guardedLostAt map[string]uint64
}

// objectCounts is what an object session takes of its catalogBindingState before it reads its catalog.
type objectCounts struct{ changes, losses uint64 }

func (state catalogBindingState) objectCounts() objectCounts {
	return objectCounts{changes: state.objectChanges, losses: state.guardedLosses}
}

// objectRead is how the objects of one type read.
type objectRead struct{ selectsID, sensitive bool }

func objectReadOf(descriptor resourcev2.ResourceType) objectRead {
	return objectRead{selectsID: selectsID(descriptor), sensitive: SensitiveType(&descriptor)}
}

// plainPoint says that an object of the type is read by a point read, of values that are not sensitive (viewdata.RequirePointNotSensitive).
func (r objectRead) plainPoint() bool { return r.selectsID && !r.sensitive }

// objectReadTypes is how every type of the catalog reads.
func objectReadTypes(catalog resourcev2.Catalog) map[string]objectRead {
	types := make(map[string]objectRead, len(catalog.Types))
	for i := range catalog.Types {
		types[catalog.Types[i].Type] = objectReadOf(catalog.Types[i])
	}
	return types
}

// observeObjectReads records how the committed catalog's types read (objectReadTypes). A commit that adds a type or changes whether one selects its id takes the
// next objectChanges for it; a type that left the catalog is forgotten, and its sessions are fenced by its absence. The first catalog committed changes nothing.
func (state *catalogBindingState) observeObjectReads(types map[string]objectRead) {
	previous := state.objectTypes
	state.objectTypes = types
	if previous == nil {
		return
	}
	state.observeGuardedLosses(previous, types)
	var changed []string
	for typ, selects := range types {
		if was, known := previous[typ]; !known || was.selectsID != selects.selectsID {
			changed = append(changed, typ)
		}
	}
	left := false
	for typ := range previous {
		if _, kept := types[typ]; !kept {
			left = true
			break
		}
	}
	if len(changed) == 0 && !left {
		return
	}
	at := make(map[string]uint64, len(state.objectChangedAt)+len(changed))
	for typ, count := range state.objectChangedAt {
		if _, kept := types[typ]; kept {
			at[typ] = count
		}
	}
	if len(changed) != 0 {
		state.objectChanges++
		for _, typ := range changed {
			at[typ] = state.objectChanges
		}
	}
	state.objectChangedAt = at
}

// observeGuardedLosses records the types that a guarded session could read before this commit and cannot now. A type that left the catalog is forgotten: its
// sessions are fenced by its absence, and by its return (objectChangedAt). Copies of the state share the map, so it is replaced and never changed.
func (state *catalogBindingState) observeGuardedLosses(previous, types map[string]objectRead) {
	var lost []string
	for typ, read := range types {
		if previous[typ].plainPoint() && !read.plainPoint() {
			lost = append(lost, typ)
		}
	}
	forgotten := false
	for typ := range state.guardedLostAt {
		if _, kept := types[typ]; !kept {
			forgotten = true
			break
		}
	}
	if len(lost) == 0 && !forgotten {
		return
	}
	at := make(map[string]uint64, len(state.guardedLostAt)+len(lost))
	for typ, count := range state.guardedLostAt {
		if _, kept := types[typ]; kept {
			at[typ] = count
		}
	}
	if len(lost) != 0 {
		state.guardedLosses++
		for _, typ := range lost {
			at[typ] = state.guardedLosses
		}
	}
	state.guardedLostAt = at
}

// objectReadCurrent says that an object session of the type that took taken (objectCounts) before it read its catalog still reads as the committed catalog says:
// no commit since changed the type, and the type is still in the catalog. A guarded session is current only while the committed catalog allows it and no commit
// since took the type from it. Before any catalog is committed nothing has changed.
func (state catalogBindingState) objectReadCurrent(typ string, taken objectCounts, guarded bool) bool {
	if state.objectTypes == nil {
		return true
	}
	read, present := state.objectTypes[typ]
	if !present || guarded && (!read.plainPoint() || state.guardedLostAt[typ] > taken.losses) {
		return false
	}
	return state.objectChangedAt[typ] <= taken.changes
}

func (state catalogBindingState) stamp() observedSearchCatalog {
	return observedSearchCatalog{revision: state.revision, changes: state.changes}
}

var errCatalogAuthorityChanged = resourcev2.NewError(scopeCodeResetRequired, "Catalog authority changed during admission.")

type catalogBindingExpectation struct {
	revision         *observedSearchCatalog
	authorityChanges *uint64
	input            *catalogActionInput // Optional fingerprint already computed from this exact catalog.
}

func (e catalogBindingExpectation) background() bool {
	// The inventory-specific try-lock must not apply to a foreground action
	// just because that action also fences the observation it began under.
	return e.revision != nil && e.authorityChanges == nil
}

func (state catalogBindingState) checkActionAuthority(expected *uint64, ownWrite bool) error {
	if expected != nil && (state.authorityChanges != *expected || (state.authorityWriting && !ownWrite)) {
		return errCatalogAuthorityChanged
	}
	return nil
}

// Match the validated typed input, not just the revision the provider assigned
// it. In particular the proof includes membership and native authority hints.
type catalogActionInput struct {
	revision      string
	digest        [sha256.Size]byte
	fingerprinted bool
}

func fingerprintActionCatalog(catalog resourcev2.Catalog) catalogActionInput {
	digest, ok := inventoryCatalogFingerprint(catalog)
	return catalogActionInput{revision: catalog.Revision, digest: digest, fingerprinted: ok}
}

func (state catalogBindingState) actionInputCurrent(input catalogActionInput) bool {
	return input.revision != "" && !state.authorityWriting &&
		state.actionInput == input && state.publicInput.revision == ""
}

func (state *catalogBindingState) admitActionInput(input catalogActionInput) {
	var empty catalogActionInput
	state.actionInput = input
	state.publicInput = empty
}

func (c *controller) supportsActionCatalog(generation *pluginState) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	_, ok := generation.provider.(resourcev2.ActionCatalog)
	return ok
}

// A catalog read can retire action evidence, but cannot issue authority or
// replace the native source binding. Those changes require full admission.
func (c *controller) observePublicCatalog(ctx context.Context, plugin string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAcquisition) error {
	generation := admission.generation
	hasActions := c.supportsActionCatalog(generation)
	var input catalogActionInput
	if hasActions {
		input = fingerprintActionCatalog(catalog)
	}

	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogStateLocked(ctx, plugin, admission.catalogAdmission, nil)
	if err != nil || !hasActions || admission.read < state.read && state.revision != catalog.Revision {
		return err
	}
	if state.active == "" {
		// No map entry is needed for a presentation-only lookup. An
		// acquisition already in flight must not publish across it.
		c.Registry().Invalidate(plugin, route.Connection)
		return nil
	}
	prior := state.publicInput
	if prior.revision == "" {
		prior = state.actionInput
	}
	// An over-budget input can't prove equality. Retire rather than quietly
	// accepting a revision the provider may have reused for different input.
	if input.fingerprinted && prior == input {
		return nil
	}
	if input.fingerprinted && input == state.actionInput {
		var empty catalogActionInput
		state.publicInput = empty
	} else {
		state.publicInput = input
	}
	state.authorityChanges++
	generation.catalogBindings[route.Connection] = state
	return nil
}

func (c *controller) observeCatalogBinding(ctx context.Context, route *authorityRoute, revision, binding string, admission catalogAcquisition, expected catalogBindingExpectation, retireRestart bool, objectTypes map[string]objectRead) (catalogBindingState, error) {
	background := expected.background()
	if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, background); err != nil {
		return catalogBindingState{}, err
	}
	pluginID, connection := route.key.plugin, route.key.connection
	// Read before the commit, which may retire the route and with it who holds its catalog.
	windows := c.catalogWindows(schemaRoute{pluginID: pluginID, connection: connection})
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogStateLocked(ctx, pluginID, admission.catalogAdmission, expected.revision)
	previous := state.revision
	// A first binding replaces nothing that a window holds.
	told := func() {
		if previous == revision {
			return
		}
		// What is held of a type is what the binding says of the catalog, also at its first.
		c.heldChanged()
		c.presentationMu.Lock()
		c.tellAwaitedLocked(pluginID, connection, revision)
		c.presentationMu.Unlock()
		if previous != "" && c.toldRevision(schemaRoute{pluginID: pluginID, connection: connection}, revision) {
			emitRevision(windows, CatalogRevisionChange{PluginID: pluginID, ConnectionID: connection, Revision: revision})
		}
	}
	if err == nil {
		err = state.checkActionAuthority(expected.authorityChanges, false)
	}
	// A read that answered late binds nothing over what a later one found. The same binding again changes nothing.
	if err == nil && admission.read < state.read && (state.active != binding || state.revision != revision) {
		err = errCatalogSuperseded
	}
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
		if background {
			// Retirement cancels its own inventory batch.
			retireCtx = context.WithoutCancel(ctx)
		}
		err = c.observeNativeCatalogBindingLocked(retireCtx, pluginID, connection, revision, binding, generation, state, retireRestart && state.active == "")
		// The binding committed this revision, even when it asks for a fresh catalog: record how its objects read in the same critical section.
		if committed, ok := generation.catalogBindings[connection]; ok && committed.active == binding && committed.revision == revision {
			committed.observeObjectReads(objectTypes)
			committed.read = max(committed.read, admission.read)
			generation.catalogBindings[connection] = committed
			told()
		}
		if err != nil {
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
		delete(generation.routeBindings, connection)
		c.estateInventory.Load().catalogObserved(pluginID, admission.catalogAdmission, state.stamp())
		c.schemaViews.catalogObserved(pluginID, connection, true)
		c.countViews.catalogObserved(pluginID, connection, true)
		c.checkHost.Load().catalogObserved(pluginID, connection, revision)
		c.withdrawPresentations(pluginID, connection)
	}
	state.observeObjectReads(objectTypes)
	state.read = max(state.read, admission.read)
	generation.catalogBindings[connection] = state
	told()
	return state, nil
}

// Caller holds pluginsMu. The captured epoch is not inferred from the catalog.
func (g *generations) catalogStateLocked(ctx context.Context, pluginID string, admission catalogAdmission, expected *observedSearchCatalog) (catalogBindingState, error) {
	generation, connection := admission.generation, admission.epoch.Connection
	epoch, err := g.currentSourceEpochLocked(ctx, pluginID, generation, connection)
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
func (g *generations) currentSourceEpochLocked(ctx context.Context, pluginID string, generation *pluginState, connection string) (uint64, error) {
	if err := g.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return 0, err
	}
	if generation.ctx.Err() != nil {
		return 0, resourcev2.NewError(scopeCodeResetRequired, "Provider generation retired.")
	}
	if generation.sourceTransitioning(connection) {
		return 0, errRouteChanging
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
	var empty catalogActionInput
	state.actionInput, state.publicInput = empty, empty
	if generation.catalogBindings == nil {
		generation.catalogBindings = make(map[string]catalogBindingState)
	}
	generation.catalogBindings[connection] = state
	delete(generation.routeBindings, connection)
	if previous != "" || retireRestart {
		c.schemaViews.catalogObserved(pluginID, connection, true)
		c.countViews.catalogObserved(pluginID, connection, true)
		c.checkHost.Load().catalogObserved(pluginID, connection, revision)
		c.withdrawPresentations(pluginID, connection)
		return resourcev2.NewError(scopeCodeResetRequired, "Native source binding changed; acquire a fresh catalog.")
	}
	return nil
}

type actionCatalogSource struct {
	ctrl      *controller
	plugin    string
	route     resourcev2.AccessRoute
	provider  ResourceProvider
	admission catalogAdmission
}

// The path of every write on this route, as a create gets it (createPath).

func (s actionCatalogSource) admitWrite(ctx context.Context, request any, stamp *actions.Stamp) (context.Context, resourcev2.ResourceType, error) {
	return s.ctrl.admitMutation(ctx, s, request, stamp)
}

func (s actionCatalogSource) writeOfferedAgain(ctx context.Context, asked actions.Stamp, digest string, request any) (offered, error) {
	return s.ctrl.offeredAgain(ctx, s, asked, digest, request)
}

func (s actionCatalogSource) writeFence(ctx context.Context, stamp actions.Stamp) error {
	return s.ctrl.finalMutationFence(ctx, s, stamp)
}

func (s actionCatalogSource) mutate(ctx context.Context, pass writegate.Pass, mutator resourcev2.Mutator, request resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (resourcev2.Record, error) {
	return s.ctrl.dispatchMutation(ctx, pass, s, mutator, request, descriptor)
}

func (s actionCatalogSource) writeModes(ctx context.Context, stamp actions.Stamp, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest) (applyWriteModes, error) {
	return s.ctrl.applyModesOf(ctx, s, stamp, descriptor, request)
}

func (s actionCatalogSource) current(ctx context.Context) error {
	s.ctrl.pluginsMu.RLock()
	defer s.ctrl.pluginsMu.RUnlock()
	// A transferred run still owns the epoch it acquired, not the current
	// profile or the values supplied in the context used to check it.
	_, err := s.ctrl.catalogStateLocked(ctx, s.plugin, s.admission, nil)
	return err
}

func (s actionCatalogSource) stamp(ctx context.Context) (actions.Stamp, error) {
	s.ctrl.pluginsMu.RLock()
	defer s.ctrl.pluginsMu.RUnlock()
	state, err := s.ctrl.catalogStateLocked(ctx, s.plugin, s.admission, nil)
	if err != nil {
		return actions.Stamp{}, err
	}
	if state.authorityWriting {
		return actions.Stamp{}, errCatalogAuthorityChanged
	}
	if o, ok := ctx.Value(observationKey{}).(Observation); ok {
		if o.plugin != s.plugin || o.route != s.route || o.admission != s.admission ||
			(o.discovery != nil && (o.discovery.controller != s.ctrl || !o.discovery.stamp.matches(state) ||
				o.discovery.authorityChanges != state.authorityChanges)) {
			return actions.Stamp{}, actions.CatalogCallerError(errAdvertisedCatalogChanged)
		}
	}
	stamp := s.admission.actionStamp(state.stamp(), state.active, state.authorityChanges)
	if seed, principal := actionWarmupFromContext(ctx); seed != nil {
		if seed.plugin != s.plugin || seed.route != s.route || seed.principal != principal || seed.catalog.Stamp != stamp {
			return actions.Stamp{}, actions.CatalogCallerError(errCatalogRevisionChanged)
		}
	}
	return stamp, nil
}

// sameCatalog says that the route still has the catalog of the stamp. Unlike [actionCatalogSource.checkStamp] it says
// nothing of the authorities, which the host may be saving.
func (s actionCatalogSource) sameCatalog(ctx context.Context, expected actions.Stamp) error {
	s.ctrl.pluginsMu.RLock()
	defer s.ctrl.pluginsMu.RUnlock()
	state, err := s.ctrl.catalogStateLocked(ctx, s.plugin, s.admission, nil)
	if err != nil {
		return err
	}
	if now := state.stamp(); now.revision != expected.Revision || now.changes != expected.Changes {
		return errCatalogRevisionChanged
	}
	return nil
}

func (s actionCatalogSource) load(ctx context.Context, typ string) (actions.Catalog, error) {
	before, err := s.stamp(ctx)
	if err != nil {
		return actions.Catalog{}, err
	}
	if o, reused := retainedDiscovery(ctx); reused {
		if typ != "" {
			if _, exists := o.discovery.authorities[typ]; !exists {
				return actions.Catalog{}, resourcev2.NewError("NOT_FOUND", "Resource type is not in the observed catalog.")
			}
		}
		return actions.Catalog{Resource: o.discovery.catalog, Authorities: nil, Stamp: before, Digest: o.digest}, nil
	}
	if seed, _ := actionWarmupFromContext(ctx); seed != nil {
		return seed.catalog, nil
	}
	defer s.ctrl.beginCatalogRead()()
	catalog, read, err := s.ctrl.askCatalog(ctx, s.provider, resourcev2.CatalogRequest{Route: s.route, Refresh: false})
	if err != nil {
		return actions.Catalog{}, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return actions.Catalog{}, err
	}
	s.ctrl.observeReadCatalog(ctx, s.plugin, s.route, s.admission, catalog, read)
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return actions.Catalog{}, err
	}
	digest := sha256.Sum256(encoded)
	if err = s.checkObservation(ctx, catalog, digest); err != nil {
		return actions.Catalog{}, err
	}
	expected := catalogBindingExpectation{
		revision:         &observedSearchCatalog{revision: before.Revision, changes: before.Changes},
		authorityChanges: &before.AuthorityChanges,
		input:            nil,
	}
	set, err := s.ctrl.resolveCatalogAuthoritySetWithProof(ctx, s.plugin, s.route, catalog, catalogAcquisition{catalogAdmission: s.admission, read: read}, expected)
	if err != nil {
		return actions.Catalog{}, err
	}
	if !set.actionCurrent {
		return actions.Catalog{}, errCatalogAuthorityChanged
	}
	if err = s.checkStamp(ctx, s.admission.actionStamp(set.stamp, set.binding, set.authorityChanges)); err != nil {
		return actions.Catalog{}, err
	}
	return s.admission.actionCatalog(catalog, set, digest), nil
}

func (s actionCatalogSource) verify(ctx context.Context, catalog actions.Catalog) error {
	if err := s.checkObservation(ctx, catalog.Resource, catalog.Digest); err != nil {
		return err
	}
	return s.checkStamp(ctx, catalog.Stamp)
}

func (s actionCatalogSource) checkStamp(ctx context.Context, expected actions.Stamp) error {
	stamp, err := s.stamp(ctx)
	if err != nil {
		return err
	}
	if stamp != expected {
		return errCatalogRevisionChanged
	}
	return nil
}

func (s actionCatalogSource) checkObservation(ctx context.Context, catalog resourcev2.Catalog, digest [32]byte) error {
	if err := checkCatalogContextRevision(ctx, s.route, catalog); err != nil {
		return actions.CatalogCallerError(err)
	}
	if o, ok := ctx.Value(observationKey{}).(Observation); ok && o.digest != digest {
		return actions.CatalogCallerError(errAdvertisedCatalogChanged)
	}
	return nil
}

func (admission catalogAdmission) actionStamp(stamp observedSearchCatalog, binding string, authorityChanges uint64) actions.Stamp {
	return actions.Stamp{
		Generation: admission.generation.ctx, Epoch: admission.epoch.Epoch,
		Changes: stamp.changes, Revision: stamp.revision, Binding: binding, AuthorityChanges: authorityChanges,
	}
}

func (admission catalogAdmission) actionCatalog(catalog resourcev2.Catalog, set catalogAuthoritySet, digest [32]byte) actions.Catalog {
	authorities := make(map[string]string, len(set.byType))
	for typ, authority := range set.byType {
		authorities[typ] = authority.Authority
	}
	return actions.Catalog{
		Resource: catalog, Authorities: authorities, Digest: digest,
		Stamp: admission.actionStamp(set.stamp, set.binding, set.authorityChanges),
	}
}
