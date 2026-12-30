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
		s.describeFromCatalog(refresh)
		s.refreshSearchCatalog(refresh)
	}
}

// adoptSearchCatalogLocked takes the catalog that a reader joins the session under as the one its rows are evidence of, when no window's search has read them yet: refreshSearchCatalog
// passed the session by. The reader's binding is of the same contract. The session's and the coordinator's locks are held. It reports whether the views are to be told their
// rows again, once no lock is held (tellAgain).
func (s *sourceSession) adoptSearchCatalogLocked(binding sourceBinding) bool {
	if len(s.searchActors) != 0 || s.searchCatalog.revision == "" || s.status.State == sourceStateOpening {
		return false
	}
	stamp := s.coordinator.ctrl.observedSearchCatalogState(s.ctx, s.pluginID, s.pluginGeneration, s.target.Route)
	if stamp.revision == binding.CatalogRevision {
		s.searchCatalog = stamp
		return s.describeCatalogLocked(binding.Descriptor)
	}
	return false
}

// describeFromCatalog takes what may be named from a new catalog, for every session of its type: whether a search reads it, its source only lists or its contract changed.
func (s *sourceSession) describeFromCatalog(refresh *catalogSearchRefresh) {
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if s.closed || s.pluginGeneration != refresh.admission.generation || !s.ofCatalogTypeLocked(refresh) {
		return
	}
	for _, descriptor := range refresh.catalog.Types {
		if descriptor.Type == s.target.Type {
			if s.describeCatalogLocked(descriptor) {
				s.tellAgainLocked()
			}
			return
		}
	}
}

// ofCatalogTypeLocked says that the catalog's type is the one the session reads. The same native connection does not imply that the old type authority survived.
func (s *sourceSession) ofCatalogTypeLocked(refresh *catalogSearchRefresh) bool {
	return s.target.Provider == refresh.catalog.Provider && s.target.Authority == refresh.resolutions[s.target.Type].Authority
}

// describeCatalogLocked describes the session by a catalog that is newer than the one its stream was opened under: what the stream says of the type is not taken over it.
// It reports whether the views hold rows that were told otherwise than they may be now.
func (s *sourceSession) describeCatalogLocked(descriptor resourcev2.ResourceType) bool {
	named := s.searchNamed
	s.catalogDescribed = true
	s.describeSearchLocked(descriptor)
	if named == s.searchNamed {
		return false
	}
	// What the derived store was given of the members is given again, by the names they may now be told by.
	s.visualRenameLocked()
	return named || s.hasSnapshot
}

// tellAgainLocked tells the views all the rows of the session again. The caller holds the lock with the host's answers (lockAdmitted).
func (s *sourceSession) tellAgainLocked() {
	for _, v := range s.views {
		v.resetLocked("sourceReset", "Source refreshed.")
	}
	s.deliverSnapshotLocked("")
}

// tellAgain is tellAgainLocked for a caller that holds no lock.
func (s *sourceSession) tellAgain() {
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !s.closed {
		s.tellAgainLocked()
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
	if !s.ofCatalogTypeLocked(refresh) {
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
				s.coordinator.ctrl.pluginsMu.RLock()
				s.publishSearchSnapshotLocked(s.ctx, s.ticket.search, false, nil)
				s.coordinator.ctrl.pluginsMu.RUnlock()
				return
			}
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
