package resource

import (
	"context"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type sourceSearchRefreshKey struct{}

type sourceSearchRefresh struct {
	catalog    observedSearchCatalog
	descriptor resourcev2.ResourceType
}

// A revision change ends search evidence even when it does not end source
// continuity. Only existing live watches may take a replacement snapshot.
func (sc *sourceCoordinator) refreshSearchCatalog(pluginID string, admission catalogAdmission, catalog resourcev2.Catalog, stamp observedSearchCatalog, resolutions map[string]AuthorityResolution) {
	sc.mu.Lock()
	var sessions []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == admission.epoch.Connection {
			sessions = append(sessions, s)
		}
	}
	sc.mu.Unlock()
	for _, s := range sessions {
		s.refreshSearchCatalog(admission, catalog, stamp, resolutions)
	}
}

func (s *sourceSession) refreshSearchCatalog(admission catalogAdmission, catalog resourcev2.Catalog, stamp observedSearchCatalog, resolutions map[string]AuthorityResolution) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.isolated.Load() || s.searchOwner == nil || s.readBindingRetired ||
		s.searchCatalog == stamp || captureCatalogAdmission(s.ctx, s.pluginGeneration) != admission {
		return
	}
	if s.target.Provider != catalog.Provider || s.target.Authority != resolutions[s.target.Type].Authority {
		// Same native connection does not imply the old type authority survived.
		return
	}
	for _, descriptor := range catalog.Types {
		if descriptor.Type != s.target.Type {
			continue
		}
		if s.coordinator.ctrl.observedSearchCatalogState(s.ctx, s.pluginID, s.pluginGeneration, s.target.Route) != stamp {
			return
		}
		if !addressSidecarRepresentation(descriptor, s.target.Representation) {
			s.stopAddressPublicationLocked()
			return
		}
		if s.mode != resourcev2.SourceModeSnapshotAndUpdates ||
			!s.searchResnapshot && s.status.State != sourceStateFollowing && s.status.State != sourceStateSnapshotting && s.status.State != sourceStateOpening {
			return
		}
		binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
		if resourcev2.SourceOperationalContractEqual(binding.Descriptor, descriptor, s.sourceOpenRequest(binding, "", "")) {
			s.refreshLocked(&sourceSearchRefresh{catalog: stamp, descriptor: descriptor})
		}
		return
	}
}

func (s *sourceSession) sourceStreamCatalog(ctx context.Context, request resourcev2.SourceOpenRequest, generation *pluginState, binding sourceBinding) (context.Context, resourcev2.ResourceType, observedSearchCatalog, error) {
	c := s.coordinator.ctrl
	var stamp observedSearchCatalog
	if !s.isolated.Load() {
		stamp = c.observedSearchCatalogState(ctx, s.pluginID, generation, request.Target.Route)
	}
	if refresh, ok := ctx.Value(sourceSearchRefreshKey{}).(*sourceSearchRefresh); ok {
		if stamp != refresh.catalog {
			return ctx, resourcev2.ResourceType{}, stamp, errCatalogRevisionChanged
		}
		if !c.allowSearchWatch(ctx, s.pluginID, request.Target) {
			return ctx, resourcev2.ResourceType{}, stamp, resourcev2.NewError(errorCodeForbidden, "Source watch is no longer admitted.")
		}
		if c.observedSearchCatalogState(ctx, s.pluginID, generation, request.Target.Route) != stamp {
			return ctx, resourcev2.ResourceType{}, stamp, errCatalogRevisionChanged
		}
		// This revision was already resolved and checked against this exact
		// source. Only a new native snapshot may publish evidence under it.
		return resourcev2.WithCatalogRevision(ctx, stamp.revision), refresh.descriptor, stamp, nil
	}
	catalog, descriptor, err := s.sourceCatalog(ctx, request, binding)
	if err != nil {
		// A denial before the snapshot is bound to the attempted observation.
		return ctx, resourcev2.ResourceType{}, stamp, err
	}
	ctx = resourcev2.WithCatalogRevision(ctx, catalog.Revision)
	if s.isolated.Load() {
		var empty observedSearchCatalog
		return ctx, descriptor, empty, nil
	}
	return ctx, descriptor, c.observedSearchCatalogFor(ctx, s.pluginID, generation, request.Target, descriptor), nil
}
