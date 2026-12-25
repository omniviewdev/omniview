package resource

import (
	"context"
	"errors"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Recovery follows surviving authenticated interests. It never reconstructs a
// connection-wide inventory or adds populations from catalog membership.
func (sc *sourceCoordinator) recoverBinding(pluginID, connection string, generation *pluginState, epoch uint64) {
	// Decide whether a session still has readers only under the recovery fence.
	// Its last reader may leave after the candidate list was collected.
	sc.mu.Lock()
	var candidates []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == connection {
			candidates = append(candidates, s)
		}
	}
	sc.mu.Unlock()
	for _, s := range candidates {
		sc.recoverBindingSession(s, generation, epoch)
	}
}

func (sc *sourceCoordinator) recoverBindingSession(s *sourceSession, generation *pluginState, epoch uint64) {
	s.mu.Lock()
	sc.mu.Lock()
	sc.ctrl.pluginsMu.RLock()
	current := sc.bindingRecoveryCurrentLocked(s, generation, epoch)
	if !current || sc.sessions[s.key] != s || s.closed || s.objectRetired {
		// A retired object session is never bound again (retireObjectReadLocked).
		sc.ctrl.pluginsMu.RUnlock()
		sc.mu.Unlock()
		s.mu.Unlock()
		return
	}
	if failure, ok := s.ctx.Value(sourceRecoveryFailureKey{}).(sourceRecoveryFailure); ok && failure.epoch == epoch {
		s.ctx = context.WithValue(s.ctx, sourceRecoveryFailureKey{}, nil)
	}
	readErr := sc.ctrl.sourceReadRetirementLocked(s.pluginID, captureCatalogAdmission(s.ctx, s.pluginGeneration))
	sc.ctrl.pluginsMu.RUnlock()
	if readErr != nil && len(s.readers) != 0 {
		s.retireMembersLocked()
		s.discardStagingLocked()
		s.endReadEpochLocked(readErr)
	}
	var interests []*sourceInterest
	for _, interest := range sc.interests {
		if !interest.closed && interest.session == s && (interest.read == nil || interest.read.end == nil) {
			interests = append(interests, interest)
		}
	}
	if len(interests) == 0 {
		// Neither an idle session nor a terminal native reservation owns a replacement.
		sc.removeSessionLocked(s)
		sc.mu.Unlock()
		s.mu.Unlock()
		s.closeWithoutJoin()
		return
	}
	target, oldCtx, mode := s.target, s.ctx, s.mode
	sc.mu.Unlock()
	s.mu.Unlock()
	ctx := context.WithValue(context.WithoutCancel(oldCtx), sourceEpochKey{}, sourceEpochSnapshot{Connection: target.Route.Connection, Epoch: epoch})
	admission, catalog, err := sc.ctrl.routeCatalog(ctx, s.pluginID, target.Route)
	if err == nil {
		err = sc.observeConnectionPolicies(ctx, s.pluginID, target.Route, catalog, admission.catalogAdmission)
	}
	if err == nil {
		var authority AuthorityResolution
		authority, err = sc.ctrl.resolveAuthority(ctx, s.pluginID, target.Route, catalog, admission, target.Type)
		if err == nil && s.object != nil && (target.Provider != catalog.Provider || target.Authority != authority.Authority) {
			err = resourcev2.NewError("RESET_REQUIRED", "The object reference no longer belongs to this route.")
		}
		if err == nil {
			target.Provider = catalog.Provider
			target.Authority = authority.Authority
		}
	}
	var retired, refused []*sourceInterest
	for _, interest := range interests {
		if err != nil {
			break
		}
		sc.mu.Lock()
		closed := interest.closed
		sc.mu.Unlock()
		if closed {
			continue
		}
		if observed, pinned := interest.ctx.Value(observationKey{}).(Observation); pinned && observed.admission != admission.catalogAdmission {
			retired = append(retired, interest)
			continue
		}
		if interest.part != nil && interest.part.object != nil {
			if address := interest.part.object.reference.Address; address.Provider != target.Provider || address.Authority != target.Authority {
				// The list is read on under its new authority. The object that the reader names is not of it, which the reader is told when it opens its binding again.
				retired = append(retired, interest)
				continue
			}
		}
		if interest.part != nil && interest.part.named != nil && (interest.target.Provider != target.Provider || interest.target.Authority != target.Authority) {
			// The rows that it names are of the former authority too (namedRowKeys).
			retired = append(retired, interest)
			continue
		}
		// A grant for the former authority or scope cannot silently acquire the
		// replacement. Every original operation must admit the actual target. A
		// reader that its own principal refuses leaves the session alone: its
		// interest is retired with its views, and the other readers keep reading.
		if admitErr := s.admitReader(context.WithoutCancel(interest.ctx), interest.operation, target); admitErr != nil {
			refused = append(refused, interest)
		}
	}
	updates := "none"
	if mode == resourcev2.SourceModeSnapshotAndUpdates {
		updates = "required"
	}
	var opener resourcev2.SourceStreamOpener
	var nextGeneration *pluginState
	var nextCtx context.Context
	var cancel context.CancelFunc
	var nextMode string
	if err == nil {
		opener, nextGeneration, nextCtx, cancel, nextMode, err = sc.prepare(ctx, s.pluginID, target, updates, s.object)
	}
	s.mu.Lock()
	sc.mu.Lock()
	sc.ctrl.pluginsMu.RLock()
	current = sc.bindingRecoveryCurrentLocked(s, generation, epoch)
	sc.ctrl.pluginsMu.RUnlock()
	// A retirement while the recovery ran unlocked kept the session's captured epoch and key entry, so it is checked again here.
	if !current || sc.sessions[s.key] != s || s.closed || s.objectRetired {
		// Another recovery replaced this one, or the session is gone: what this one found is about a binding that is not the session's, and retires nobody.
		sc.mu.Unlock()
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	// The readers that their own principals refuse leave with their views, in the step that finds the recovery current, so that no reader of a binding that is not the
	// current one is retired, and no view of a retired reader is published after (retireReadersLocked).
	for _, interest := range refused {
		interest.refused = true
	}
	retiredViews := sc.retireReadersLocked(s, append(retired, refused...))
	if !sc.hasRecoveryInterestsLocked(s) {
		empty := !sc.hasInterestsLocked(s)
		if empty {
			sc.removeSessionLocked(s)
		}
		sc.mu.Unlock()
		s.mu.Unlock()
		closeViews(retiredViews)
		if cancel != nil {
			cancel()
		}
		if empty {
			s.closeWithoutJoin()
		}
		return
	}
	if err == nil {
		nextBinding, _ := nextCtx.Value(sourceBindingKey{}).(sourceBinding)
		key := boundSourceKey(s.pluginID, s.audience, target, nextMode, nextBinding, s.selection, s.object)
		if existing := sc.sessions[key]; existing != nil && existing != s {
			err = resourcev2.NewError("RESET_REQUIRED", "A source session already exists for the new binding.")
		} else {
			delete(sc.sessions, s.key)
			s.key = key
			s.superseded = false
			sc.sessions[key] = s
			s.rebindLocked(target, opener, nextGeneration, nextCtx, cancel, nextMode)
			cancel = nil
		}
	}
	if err != nil {
		if errors.Is(err, errObjectReadChanged) {
			s.retireObjectReadLocked()
		} else {
			s.rebindFailedLocked(err)
		}
		s.ctx = context.WithValue(s.ctx, sourceRecoveryFailureKey{}, sourceRecoveryFailure{epoch: epoch, message: s.status.Error.Message})
	}
	sc.mu.Unlock()
	s.mu.Unlock()
	closeViews(retiredViews)
	if cancel != nil {
		cancel()
	}
}

// Caller holds the session and plugin generation locks.
func (sc *sourceCoordinator) bindingRecoveryCurrentLocked(s *sourceSession, generation *pluginState, epoch uint64) bool {
	if s.pluginGeneration != generation {
		return false
	}
	connection := s.target.Route.Connection
	captured := captureCatalogAdmission(s.ctx, generation).epoch
	if captured.Connection != connection || captured.Epoch == epoch {
		return false // A concurrent recovery may have already replaced this binding.
	}
	current, err := sc.ctrl.currentSourceEpochLocked(generation.ctx, s.pluginID, generation, connection)
	return err == nil && current == epoch
}

// Caller holds both the session and coordinator locks.
func (sc *sourceCoordinator) hasRecoveryInterestsLocked(s *sourceSession) bool {
	for _, interest := range sc.interests {
		if !interest.closed && interest.session == s && (interest.read == nil || interest.read.end == nil) {
			return true
		}
	}
	return false
}
