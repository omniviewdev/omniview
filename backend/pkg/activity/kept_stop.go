package activity

import (
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How soon a stop that did not reach its plugin is given again, and the longest that it then waits between two tries.
const (
	keptStopFirst   = time.Second
	keptStopLongest = 30 * time.Second
	stopTimedOut    = "TIMEOUT"
)

func stopCode(err error) string {
	var problem *apperror.AppError
	if errors.As(err, &problem) && problem != nil {
		return problem.Code
	}
	return resourcev2.ErrorCode(err)
}

// notGiven says that a stop did not reach the plugin, or that nobody knows whether it did. Any other error is the plugin's answer.
func notGiven(err error) bool {
	code := stopCode(err)
	return code == stopTimedOut || code == "UNAVAILABLE" || code == "CONNECTION_ERROR"
}

// setPendingLocked says that the plugin is not known to have the stop that the person asked for, and whether it may have heard of it.
func (s *Service) setPendingLocked(id string, heard bool) {
	if s.pendingStops == nil {
		s.pendingStops = make(map[string]bool)
	}
	s.pendingStops[id] = heard
}

func (s *Service) pendingLocked(id string) bool {
	_, pending := s.pendingStops[id]
	return pending
}

// mayHaveStoppedLocked says that a stop that was asked for can be why its run was cancelled.
func (s *Service) mayHaveStoppedLocked(id string) bool {
	heard, pending := s.pendingStops[id]
	return !pending || heard
}

// stopStandsLocked says that a run goes on that the person asked to stop.
func (s *Service) stopStandsLocked(id string) bool {
	v, ok := s.state.Records[id]
	return ok && active(v.Record) && !s.stopping && s.cancellations[id].actionState == cancellationRequested
}

// tryStop says whether the stop is to be given now, and what is known of it meanwhile.
func (s *Service) tryStop(id string, heard bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopStandsLocked(id) {
		delete(s.pendingStops, id)
		return false
	}
	s.setPendingLocked(id, heard)
	return true
}

// giveStop gives a stop again that did not reach the plugin, until it does or the run has ended. The run stays asked to stop meanwhile. A try whose answer was lost may have been heard.
func (s *Service) giveStop(id string, run func() error, heard bool) {
	for wait := keptStopFirst; ; wait = min(wait+wait, keptStopLongest) {
		time.Sleep(wait)
		if !s.tryStop(id, true) {
			return
		}
		err := run()
		if notGiven(err) {
			heard = heard || stopCode(err) == stopTimedOut
			if !s.tryStop(id, heard) {
				return
			}
			continue
		}
		if err == nil {
			s.stopGiven(id, invocation.Principal{})
		} else {
			_ = s.restoreFailedActionStop(id) // It withdraws a stop that it cannot offer again.
		}
		return
	}
}

// stopGiven tells the windows that the plugin has the stop, and answers the run as it is then. Nil: it has ended.
func (s *Service) stopGiven(id string, principal invocation.Principal) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pendingStops, id)
	if !s.stopStandsLocked(id) {
		return nil
	}
	record, err := s.commitViewLocked(s.state.Records[id], principal)
	if err != nil {
		return nil // The next change of the run says it.
	}
	return &record
}
