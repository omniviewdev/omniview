package resource

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const observedWatchOperation = "resource.OpenSourceView"

type observedSearchCatalog struct {
	revision string
	changes  uint64
}

type observedSearchGetCatalogKey struct{}

func (catalog observedSearchCatalog) matches(state catalogBindingState) bool {
	return catalog.revision == state.revision && catalog.changes == state.changes
}

func (c *controller) observedSearchCatalogState(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute) observedSearchCatalog {
	var empty observedSearchCatalog
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Origin() != invocation.TrustedUI {
		return empty
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, pluginID, generation) != nil {
		return empty
	}
	state := generation.catalogBindings[route.Connection]
	return observedSearchCatalog{revision: state.revision, changes: state.changes}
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
	if !ok || request.Principal().Origin() != invocation.TrustedUI {
		return nil
	}
	c.sources.mu.Lock()
	defer c.sources.mu.Unlock()
	if _, retired := c.sources.retiredOwners[request.Principal().Owner()]; retired {
		return nil
	}
	return c.searchObservations.attach(request.Principal())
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
		generation.sourceChanging[key.connectionID] || generation.sourceEpoch[key.connectionID] != key.epoch {
		return false
	}
	if !key.catalog.matches(generation.catalogBindings[key.connectionID]) {
		return false
	}
	return c.authorityCurrentLocked(key.pluginID, resourcev2.AccessRoute{Connection: key.connectionID}, key.provider, key.resourceKey, key.authority)
}

func (c *controller) observeSearchPage(ctx context.Context, pluginID string, generation *pluginState, target resourcev2.ReadTarget, catalog observedSearchCatalog, kindName string, page *HostSourcePage) {
	if catalog.revision == "" || len(page.Records) == 0 {
		return
	}
	actor := c.searchActor(ctx)
	if actor == nil {
		return
	}
	request, _ := invocation.FromContext(ctx)
	admission := captureCatalogAdmission(ctx, generation)
	key := observedSearchKey(pluginID, target, request.Operation(), admission, catalog, kindName)
	if _, err := c.boundary.Admit(ctx, key.operation, key.target()); err != nil {
		return
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, key.pluginID, generation) != nil || !c.observedSearchScopeCurrentLocked(key) {
		return
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	now, current := st.beginBatchLocked(actor)
	if !current {
		return
	}
	scope := actor.batchScopeLocked(now, key)
	if scope == nil {
		return
	}
	for i := range page.Records {
		row := &page.Records[i]
		ref := row.Record.Reference
		proof := observedSearchEvidence{scope: scope, name: ref.Address.ID, representation: row.Record.Representation.ID, source: ""}
		st.upsertLocked(actor, proof, now, false, row.AddressKey, ref)
	}
}

func (c *controller) observeSearchPageFailure(ctx context.Context, pluginID string, generation *pluginState, target resourcev2.ReadTarget, catalog observedSearchCatalog, err error) {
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
		c.searchObservations.dropRoute(pluginID, target.Route.Connection)
	} else {
		c.searchObservations.denyQuery(request.Principal().Owner(), readTarget(pluginID, target), catalog)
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

// Recheck the host's window policy before taking a source or publication lock.
// This does not call the plugin, open a view, or change delivery to the view.
func (c *controller) allowSearchWatch(ctx context.Context, pluginID string, target resourcev2.ReadTarget) bool {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Origin() != invocation.TrustedUI {
		return false
	}
	_, err := c.boundary.Admit(ctx, observedWatchOperation, readTarget(pluginID, target))
	return err == nil
}

// Source helpers run under the session and provider generation fences. They
// consume only committed identity/display headers, never a member body.
func (s *sourceSession) observeSearchSnapshotLocked(frame sourceFrameContext) {
	if frame.descriptor == nil {
		return
	}
	s.searchSensitive = frame.descriptor.History != nil && frame.descriptor.History.Sensitive
	s.searchKindName = frame.descriptor.DisplayName
	s.publishSearchSnapshotLocked(frame.ctx, frame.searchAllowed)
}

// Caller holds the session and provider generation locks.
func (s *sourceSession) searchPublicationKey(ctx context.Context) (observedSearchScopeKey, bool) {
	c := s.coordinator.ctrl
	if s.searchOwner == nil || s.searchCatalog.revision == "" || c.currentGenerationLocked(ctx, s.pluginID, s.pluginGeneration) != nil {
		var empty observedSearchScopeKey
		return empty, false
	}
	key := observedSearchKey(s.pluginID, s.target, observedWatchOperation, captureCatalogAdmission(s.ctx, s.pluginGeneration), s.searchCatalog, s.searchKindName)
	return key, c.observedSearchScopeCurrentLocked(key)
}

func (s *sourceSession) publishSearchSnapshotLocked(ctx context.Context, allowed bool) {
	key, ok := s.searchPublicationKey(ctx)
	if !ok {
		return
	}
	st := &s.coordinator.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if !allowed {
		st.dropScopeLocked(s.searchOwner, s.searchOwner.scopes[key])
		return
	}
	if len(s.members) == 0 {
		return
	}
	now, current := st.beginBatchLocked(s.searchOwner)
	if !current {
		return
	}
	scope := s.searchOwner.batchScopeLocked(now, key)
	if scope == nil {
		return
	}
	for _, member := range s.members {
		s.observeSearchMemberLocked(st, scope, now, member.header)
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
	key, ok := s.searchPublicationKey(frame.ctx)
	if !ok {
		return
	}
	st := &s.coordinator.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if !frame.searchAllowed {
		st.dropScopeLocked(s.searchOwner, s.searchOwner.scopes[key])
		return
	}
	if len(upserts)+len(removes) == 0 {
		return
	}
	now, current := st.beginBatchLocked(s.searchOwner)
	if !current {
		return
	}
	// A removal does not need space for a new scope. Apply every admitted
	// removal at an address unless the final change left an upsert there.
	for _, remove := range removes {
		if touched[remove.addressKey] == nil {
			st.removeObservedMemberLocked(s.searchOwner, key, s.generation, remove)
		}
	}
	if len(upserts) == 0 {
		return
	}
	scope := s.searchOwner.batchScopeLocked(now, key)
	if scope == nil {
		return
	}
	for _, member := range upserts {
		s.observeSearchMemberLocked(st, scope, now, member.header)
	}
}

func (st *observedSearchStore) removeObservedMemberLocked(actor *observedSearchActor, key observedSearchScopeKey, source string, remove observedSearchRemoval) {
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

func (s *sourceSession) observeSearchMemberLocked(st *observedSearchStore, scope *observedSearchScope, now time.Time, h *sourceMemberHeader) {
	proof := observedSearchEvidence{
		scope: scope, name: observedSearchName(h.reference, h.displayName, s.searchSensitive), representation: h.representation.ID, source: s.generation,
	}
	st.upsertLocked(s.searchOwner, proof, now, s.mode == resourcev2.SourceModeSnapshotAndUpdates, h.key, h.reference)
}

func (s *sourceSession) closeSearchSourceLocked() {
	if s.searchOwner != nil {
		s.coordinator.ctrl.searchObservations.releaseWatch(s.searchOwner, s.generation, true)
		s.searchOwner = nil
	}
}

func (s *sourceSession) dropSearchSourceLocked() {
	if s.searchOwner != nil {
		s.coordinator.ctrl.searchObservations.releaseWatch(s.searchOwner, s.generation, false)
	}
}

func (s *sourceSession) denySearchSourceLocked() {
	if s.searchOwner != nil && s.searchCatalog.revision != "" {
		s.coordinator.ctrl.searchObservations.denyQuery(s.owner, readTarget(s.pluginID, s.target), s.searchCatalog)
	}
}
