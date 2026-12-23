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

type catalogSearchRefresh struct {
	admission   catalogAdmission
	catalog     resourcev2.Catalog
	stamp       observedSearchCatalog
	resolutions map[string]AuthorityResolution
}

// A revision change ends search evidence even when it does not end source
// continuity. Only existing live watches may take a replacement snapshot.
func (sc *sourceCoordinator) refreshSearchCatalog(pluginID string, refresh *catalogSearchRefresh) {
	sc.mu.Lock()
	var sessions []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == refresh.admission.epoch.Connection {
			sessions = append(sessions, s)
		}
	}
	sc.mu.Unlock()
	for _, s := range sessions {
		if sc.ctrl.guardCatalogAuthority(refresh.admission.generation.ctx, pluginID, refresh.admission, refresh.stamp) != nil {
			return
		}
		s.refreshSearchCatalog(refresh)
	}
}

// adoptSearchCatalogLocked takes the catalog that a reader joins the session under as the one its rows are evidence of, when no window's search has read them yet: refreshSearchCatalog
// passed the session by. The reader's binding is of the same contract. The session's and the coordinator's locks are held.
func (s *sourceSession) adoptSearchCatalogLocked(binding sourceBinding) {
	if len(s.searchActors) != 0 || s.searchCatalog.revision == "" || s.status.State == sourceStateOpening {
		return
	}
	stamp := s.coordinator.ctrl.observedSearchCatalogState(s.ctx, s.pluginID, s.pluginGeneration, s.target.Route)
	if stamp.revision == binding.CatalogRevision {
		s.searchCatalog = stamp
		s.describeSearchLocked(binding.Descriptor)
	}
}

func (s *sourceSession) refreshSearchCatalog(refresh *catalogSearchRefresh) {
	// The refresh sends the snapshot the session holds again, to the owners that the host admits.
	if !s.lockAdmitted(true, true) {
		return
	}
	defer s.unlockAdmitted()
	if s.closed || len(s.searchActors) == 0 || s.mode != resourcev2.SourceModeSnapshotAndUpdates || s.readBindingRetired ||
		s.searchCatalog == refresh.stamp || captureCatalogAdmission(s.ctx, s.pluginGeneration) != refresh.admission {
		return
	}
	if !s.searchResnapshot && s.status.State != sourceStateFollowing && s.status.State != sourceStateSnapshotting && s.status.State != sourceStateOpening {
		return
	}
	if s.target.Provider != refresh.catalog.Provider || s.target.Authority != refresh.resolutions[s.target.Type].Authority {
		// Same native connection does not imply the old type authority survived.
		return
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	request := s.sourceOpenRequest(binding, "", "")
	for _, descriptor := range refresh.catalog.Types {
		if descriptor.Type != s.target.Type {
			continue
		}
		if resourcev2.SourceOperationalContractEqual(binding.Descriptor, descriptor, request) &&
			s.coordinator.ctrl.observedSearchCatalogState(s.ctx, s.pluginID, s.pluginGeneration, s.target.Route) == refresh.stamp {
			if s.recordedLocked() {
				// The stream goes on under the same contract, so the members it holds are evidence under this catalog too.
				s.searchCatalog = refresh.stamp
				named := s.searchNamed
				s.describeSearchLocked(descriptor)
				if named != s.searchNamed {
					// The views hold rows as they were told before: they are told all of them again.
					for _, v := range s.views {
						v.resetLocked("sourceReset", "Source refreshed.")
					}
					s.deliverSnapshotLocked("")
				}
				s.coordinator.ctrl.pluginsMu.RLock()
				s.publishSearchSnapshotLocked(s.ctx, s.ticket.search, false, nil)
				s.coordinator.ctrl.pluginsMu.RUnlock()
				return
			}
			// The rows that are held are told again before the new stream opens: by the new descriptor, not the old one.
			s.describeSearchLocked(descriptor)
			if err := s.refreshLocked(s.ctx, &sourceSearchRefresh{catalog: refresh.stamp, descriptor: descriptor}); err != nil {
				// The old attempt is gone. Publish that loss without making the
				// watch ineligible for a later, compatible catalog.
				s.searchResnapshot = true
				s.statusLocked(sourceStateFailed, err)
			}
		}
		return
	}
}

func (s *sourceSession) sourceStreamCatalog(ctx context.Context, request resourcev2.SourceOpenRequest, generation *pluginState, binding sourceBinding) (context.Context, resourcev2.ResourceType, observedSearchCatalog, error) {
	c := s.coordinator.ctrl
	stamp := c.observedSearchCatalogState(ctx, s.pluginID, generation, request.Target.Route)
	if refresh, ok := ctx.Value(sourceSearchRefreshKey{}).(*sourceSearchRefresh); ok {
		if stamp != refresh.catalog {
			return ctx, resourcev2.ResourceType{}, stamp, errCatalogRevisionChanged
		}
		if !c.allowSearchWatch(ctx, sourceAccess(s.pluginID, request.Target, s.object)) {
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
	return ctx, descriptor, c.observedSearchCatalogFor(ctx, s.pluginID, generation, request.Target.Route), nil
}
