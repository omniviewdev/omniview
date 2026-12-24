package resource

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const observedWatchOperation = viewdata.OperationOpen

type observedSearchCatalog struct {
	revision string
	changes  uint64
}

type observedSearchGetCatalogKey struct{}

func (catalog observedSearchCatalog) matches(state catalogBindingState) bool {
	return catalog == state.stamp()
}

func (c *controller) observedSearchCatalogState(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute) observedSearchCatalog {
	var empty observedSearchCatalog
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow {
		return empty
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, pluginID, generation) != nil {
		return empty
	}
	return generation.catalogBindings[route.Connection].stamp()
}

// Capture the accepted catalog before provider IO. A revision can recur
// after another revision retired it, so the change count also fences it.
func (c *controller) observedSearchCatalogFor(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute) observedSearchCatalog {
	catalog := c.observedSearchCatalogState(ctx, pluginID, generation, route)
	revision, _ := resourcev2.CatalogRevisionFromContext(ctx)
	if catalog.revision != revision {
		var empty observedSearchCatalog
		return empty
	}
	return catalog
}

func (c *controller) currentGetGeneration(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute) error {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return err
	}
	if catalog, ok := ctx.Value(observedSearchGetCatalogKey{}).(observedSearchCatalog); ok && !catalog.matches(generation.catalogBindings[route.Connection]) {
		return resourcev2.NewError(scopeCodeResetRequired, "Observed resource catalog retired before Get.")
	}
	return nil
}

func (c *controller) searchActor(ctx context.Context) *observedSearchActor {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow {
		return nil
	}
	c.sources.mu.Lock()
	defer c.sources.mu.Unlock()
	if c.sources.delivery.Retired(request.Principal().Owner()) {
		return nil
	}
	return c.searchObservations.attach(request.Principal())
}

func (c *controller) beginObservedSearchRead(ctx context.Context, pluginID string, target resourcev2.ReadTarget) observedSearchRouteRead {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow {
		var empty observedSearchRouteRead
		return empty
	}
	scope := observedSearchScopeDigest(request.Principal().Owner(), target.Type, target.Authority, encodeInvocationQueryScope(target.Scope))
	return c.searchObservations.beginTrackedRouteRead(observedSearchRouteKey{pluginID, target.Route.Connection}, &scope)
}

func observedSearchKey(pluginID string, target resourcev2.ReadTarget, operation string, admission catalogAdmission, catalog observedSearchCatalog, kindName string) observedSearchScopeKey {
	queryScope := encodeInvocationQueryScope(target.Scope)
	if len(kindName) > maxObservedSearchNameBytes {
		kindName = ""
	}
	return observedSearchScopeKey{pluginID: pluginID, connectionID: target.Route.Connection, resourceKey: target.Type,
		authority: target.Authority, provider: target.Provider, operation: operation, queryScope: queryScope,
		generationID: admission.generation.generationID, catalog: catalog, kindName: kindName, epoch: admission.epoch.Epoch}
}

// Caller holds pluginsMu. Only local generations and authority are consulted.
func (c *controller) observedSearchScopeCurrentLocked(key observedSearchScopeKey) bool {
	generation := c.plugins[key.pluginID]
	if generation == nil || generation.provider == nil || generation.generationID != key.generationID || generation.ctx.Err() != nil ||
		generation.sourceTransitioning(key.connectionID) || generation.sourceEpoch[key.connectionID] != key.epoch {
		return false
	}
	if key.inventoryEpoch != 0 {
		epoch, started := generation.borrowableStarts[key.connectionID]
		if !started || epoch != key.epoch {
			return false
		}
	}
	if !key.catalog.matches(generation.catalogBindings[key.connectionID]) {
		return false
	}
	return c.authorityCurrentLocked(key.pluginID, resourcev2.AccessRoute{Connection: key.connectionID}, key.provider, key.resourceKey, key.authority)
}

func (c *controller) observeSearchPage(ctx context.Context, pluginID string, generation *pluginState, target resourcev2.ReadTarget, catalog observedSearchCatalog, read observedSearchRouteRead, kindName string, page *HostSourcePage) {
	if catalog.revision == "" {
		return
	}
	var actor *observedSearchActor
	if len(page.Records) != 0 {
		actor = c.searchActor(ctx)
	}
	request, _ := invocation.FromContext(ctx)
	admission := captureCatalogAdmission(ctx, generation)
	key := observedSearchKey(pluginID, target, request.Operation(), admission, catalog, kindName)
	if _, err := c.boundary.Admit(ctx, key.operation, key.target()); err != nil {
		return
	}
	st := &c.searchObservations
	probe := st.probeFiniteInventory(ctx, actor, read, page)
	if probe != nil {
		if _, err := c.boundary.Admit(ctx, key.operation, key.target()); err != nil {
			return
		}
	}
	if mutation := c.publishSearchPage(ctx, generation, key, read, actor, page, probe); mutation != nil {
		mutation.commit(st)
	}
}

func (c *controller) publishSearchPage(ctx context.Context, generation *pluginState, key observedSearchScopeKey, read observedSearchRouteRead, actor *observedSearchActor, page *HostSourcePage, probe *inventoryFiniteProbe) *inventoryMutationBatch {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, key.pluginID, generation) != nil || !c.observedSearchScopeCurrentLocked(key) {
		return nil
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if read.retiredLocked() {
		return nil
	}
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal().Owner()
	if read.scope != nil {
		st.noteSearchSuccessLocked(key, owner)
	}
	if actor == nil {
		return nil
	}
	now, current := st.beginBatchLocked(actor)
	if !current {
		return nil
	}
	scope := actor.batchScopeLocked(now, key)
	// Missing ordering evidence is a coverage limit, never permission to
	// publish a page that may have crossed retirement.
	if read.scope == nil || read.clock.floor > read.removal {
		if scope != nil {
			scope.limitedUntil = now.Add(observedSearchTTL)
		}
		return nil
	}
	if len(page.Records) != 0 {
		st.noteInventoryMutationLocked(owner, key.routeKey(), key.resourceKey)
	}
	disk := st.inventoryChangesLocked(actor, key.routeKey())
	for i := range page.Records {
		row := &page.Records[i]
		ref := row.Record.Reference
		if read.removedLocked(owner, row.AddressKey, ref.Incarnation, 0) || disk.finiteConflictLocked(read, probe, i, row.AddressKey, ref.Incarnation) {
			continue
		}
		disk.replaceFiniteLocked(row.AddressKey, ref.Incarnation)
		if scope != nil {
			proof := observedSearchEvidence{scope: scope, name: ref.Address.ID, representation: row.Record.Representation.ID, source: ""}
			st.upsertLocked(actor, proof, now, false, row.AddressKey, ref)
		}
	}
	return disk.stageLocked()
}

func (c *controller) observeSearchPageFailure(ctx context.Context, pluginID string, generation *pluginState, target resourcev2.ReadTarget, catalog observedSearchCatalog, read observedSearchRouteRead, err error) {
	if catalog.revision == "" {
		return
	}
	stopped := resourcev2.ErrorCode(err) == scopeCodeConnectionNotStarted
	if _, denied := sourceFailureClass(err); !stopped && !denied {
		return
	}
	request, _ := invocation.FromContext(ctx)
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, pluginID, generation) != nil || !catalog.matches(generation.catalogBindings[target.Route.Connection]) {
		return
	}
	if stopped {
		c.searchObservations.dropRouteIfUnchanged(read)
	} else {
		c.searchObservations.denyQuery(request.Principal().Owner(), readTarget(pluginID, target), catalog, &read)
	}
}

func (st *observedSearchStore) beginBatchLocked(actor *observedSearchActor) (time.Time, bool) {
	now := time.Now()
	st.pruneLocked(now)
	return now, st.actors[actor.principal.Owner()] == actor
}

func (a *observedSearchActor) batchScopeLocked(now time.Time, key observedSearchScopeKey) *observedSearchScope {
	var scope *observedSearchScope
	if len(key.queryScope) <= maxObservedSearchKeyBytes {
		scope = a.scopeLocked(now, key)
	}
	if scope == nil {
		a.omittedUntil = now.Add(observedSearchTTL)
	}
	return scope
}

// Recheck the host's window policy for what the source reads (sourceAccess) before taking a source or publication lock.
// This does not call the plugin, open a view, or change delivery to the view.
func (c *controller) allowSearchWatch(ctx context.Context, read invocation.Target) bool {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow {
		return false
	}
	_, err := c.boundary.Admit(ctx, observedWatchOperation, read)
	return err == nil
}

// Source helpers run under the session and provider generation fences. They
// consume only committed identity/display headers, never a member body.
func (s *sourceSession) observeSearchSnapshotLocked(frame sourceFrameContext) {
	if frame.descriptor == nil {
		return
	}
	s.describeStreamLocked(*frame.descriptor)
	s.publishSearchSnapshotLocked(frame.ctx, frame.search, true, nil)
}

// describeSearchLocked takes what the search stores are told of the type from its descriptor.
func (s *sourceSession) describeSearchLocked(descriptor resourcev2.ResourceType) {
	s.searchNamed = !SensitiveType(&descriptor)
	s.searchKindName = descriptor.DisplayName
}

// describeStreamLocked takes the descriptor that the stream was opened under, unless a newer catalog has described the session since.
func (s *sourceSession) describeStreamLocked(descriptor resourcev2.ResourceType) {
	if !s.catalogDescribed {
		s.describeSearchLocked(descriptor)
	}
}

// Caller holds the session and provider generation locks.
func (s *sourceSession) searchScopeKey(ctx context.Context) (observedSearchScopeKey, bool) {
	c := s.coordinator.ctrl
	if s.searchCatalog.revision == "" || c.currentGenerationLocked(ctx, s.pluginID, s.pluginGeneration) != nil {
		var empty observedSearchScopeKey
		return empty, false
	}
	key := observedSearchKey(s.pluginID, s.target, observedWatchOperation, captureCatalogAdmission(s.ctx, s.pluginGeneration), s.searchCatalog, s.searchKindName)
	return key, c.observedSearchScopeCurrentLocked(key)
}

// publishSearchSnapshotLocked publishes the members of the session to the search store of every window that reads it and that the host admits (allowed names the owners
// it admits), or to the one store that only names: the store of a window that has just joined the session, which the others already hold the members in. The store of
// a window that is not admitted is not fed, and drops what it holds of the session.
func (s *sourceSession) publishSearchSnapshotLocked(ctx context.Context, allowed readerSet, committed bool, only *observedSearchActor) {
	key, ok := s.searchScopeKey(ctx)
	if !ok {
		return
	}
	st := &s.coordinator.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	// Replaying a cached snapshot for a newly attached view is not new IO.
	if committed {
		for owner, held := range s.ownerSet() {
			if !held.window || !allowed.has(owner) {
				continue
			}
			st.noteSearchSuccessLocked(key, owner)
			st.noteInventoryMutationLocked(owner, key.routeKey(), key.resourceKey)
			changes := st.inventoryChangesLocked(st.actors[owner], key.routeKey())
			if changes.store != nil {
				for _, member := range s.members {
					h := member.header
					changes.replace(h.key, h.reference.Incarnation)
				}
				changes.enqueueLocked()
			}
		}
	}
	for owner, actor := range s.searchActors {
		if only == nil || actor == only {
			s.publishSearchActorLocked(st, key, actor, allowed.has(owner))
		}
	}
}

// publishSearchActorLocked publishes the members of the session to the search store of one window.
func (s *sourceSession) publishSearchActorLocked(st *observedSearchStore, key observedSearchScopeKey, actor *observedSearchActor, allowed bool) {
	if !allowed {
		st.dropScopeLocked(actor, actor.scopes[key])
		return
	}
	st.clearSourceOmissionsLocked(actor.scopes[key], s.generation)
	if len(s.members) == 0 {
		return
	}
	now, current := st.beginBatchLocked(actor)
	if !current {
		return
	}
	scope := actor.batchWatchScopeLocked(now, key, s.mode == resourcev2.SourceModeSnapshotAndUpdates)
	if scope == nil {
		return
	}
	for _, member := range s.members {
		s.observeSearchMemberLocked(st, actor, scope, now, member.header)
	}
}

type observedSearchRemoval struct {
	addressKey  string
	incarnation *string
}

func (s *sourceSession) observeSearchChangesLocked(frame sourceFrameContext, upserts []sourceMember, touched map[string]*sourceMember, removes []observedSearchRemoval) {
	if frame.descriptor == nil {
		return
	}
	key, ok := s.searchScopeKey(frame.ctx)
	if !ok {
		return
	}
	st := &s.coordinator.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	for owner, actor := range s.searchActors {
		if !frame.searches(owner) {
			st.dropScopeLocked(actor, actor.scopes[key])
		}
	}
	for owner, held := range s.ownerSet() {
		if held.window && frame.searches(owner) {
			s.observeSearchOwnerChangesLocked(st, key, owner, upserts, touched, removes)
		}
	}
}

// observeSearchOwnerChangesLocked applies the changes of a frame to what search keeps for one window that reads the session: the order evidence of its reads and the
// store of its own, if it has one.
func (s *sourceSession) observeSearchOwnerChangesLocked(st *observedSearchStore, key observedSearchScopeKey, owner string, upserts []sourceMember, touched map[string]*sourceMember, removes []observedSearchRemoval) {
	actor := st.actors[owner]
	st.noteSearchSuccessLocked(key, owner)
	if len(upserts)+len(removes) != 0 {
		st.noteInventoryMutationLocked(owner, key.routeKey(), key.resourceKey)
	}
	canObserve := actor != nil && actor == s.searchActors[owner] && len(upserts) != 0
	changes := st.inventoryChangesLocked(actor, key.routeKey())
	for _, remove := range removes {
		// A deletion also fences older pages when this frame replaces it.
		st.recordRemovalLocked(key.routeKey(), owner, remove)
		changes.remove(remove)
		if actor != nil && (!canObserve || touched[remove.addressKey] == nil) {
			st.removeObservedMemberLocked(actor, key, s.generation, remove)
		}
	}
	for _, member := range upserts {
		h := member.header
		changes.replace(h.key, h.reference.Incarnation)
	}
	changes.enqueueLocked()
	if !canObserve {
		return
	}
	now := time.Now()
	st.pruneLocked(now)
	scope := actor.batchWatchScopeLocked(now, key, s.mode == resourcev2.SourceModeSnapshotAndUpdates)
	if scope == nil || scope.omissionOnly {
		st.removeUnpublishedReplacementsLocked(actor, key, s.generation, touched, removes)
	}
	if scope == nil {
		return
	}
	for _, member := range upserts {
		s.observeSearchMemberLocked(st, actor, scope, now, member.header)
	}
}

// If this view cannot index a replacement, still apply its explicit deletion.
func (st *observedSearchStore) removeUnpublishedReplacementsLocked(actor *observedSearchActor, key observedSearchScopeKey, source string, touched map[string]*sourceMember, removes []observedSearchRemoval) {
	for _, remove := range removes {
		if touched[remove.addressKey] != nil {
			st.removeObservedMemberLocked(actor, key, source, remove)
		}
	}
}

func (st *observedSearchStore) removeObservedMemberLocked(actor *observedSearchActor, key observedSearchScopeKey, source string, remove observedSearchRemoval) {
	st.accountLiveMemberLocked(actor.scopes[key], source, remove.addressKey, remove.incarnation)
	address := observedSearchAddress{pluginID: key.pluginID, connectionID: key.connectionID, addressKey: remove.addressKey}
	old := actor.byAddress[address]
	if old == nil || remove.incarnation != nil && old.reference.Incarnation != nil && !sameIncarnation(old.reference.Incarnation, remove.incarnation) {
		return
	}
	if old.isLive() {
		st.releaseWatchLocked(old, source, time.Time{})
	} else {
		st.removeLocked(old)
	}
}

func (s *sourceSession) observeSearchMemberLocked(st *observedSearchStore, actor *observedSearchActor, scope *observedSearchScope, now time.Time, h *sourceMemberHeader) {
	proof := observedSearchEvidence{
		scope: scope, name: observedSearchName(h.reference, h.displayName, s.searchNamed), representation: h.representation.ID, source: s.generation,
	}
	st.upsertLocked(actor, proof, now, s.mode == resourcev2.SourceModeSnapshotAndUpdates, h.key, h.reference)
}

// closeSearchSourceLocked lets go of what the search store of one owner holds of the session, keeping its names for their time to live.
func (s *sourceSession) closeSearchSourceLocked(owner string) {
	if actor := s.searchActors[owner]; actor != nil {
		s.coordinator.ctrl.searchObservations.releaseWatch(actor, s.generation, true)
		delete(s.searchActors, owner)
	}
}

// dropSearchSourceLocked lets go of what the search stores of every owner hold of the source of this attempt, keeping nothing.
func (s *sourceSession) dropSearchSourceLocked() {
	for _, actor := range s.searchActors {
		s.coordinator.ctrl.searchObservations.releaseWatch(actor, s.generation, false)
	}
}

func (s *sourceSession) denySearchSourceLocked() {
	if s.searchCatalog.revision == "" {
		return
	}
	c := s.coordinator.ctrl
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if key, ok := s.searchScopeKey(s.ctx); ok {
		for owner, held := range s.ownerSet() {
			if held.window {
				c.searchObservations.denyQuery(owner, key.target(), key.catalog, nil)
			}
		}
	}
}
