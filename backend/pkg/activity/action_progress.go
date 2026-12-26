package activity

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const actionProgressInterval = 250 * time.Millisecond

var errActivityStopping = errors.New("activity service is shutting down")

type actionProgressTimer interface {
	Stop() bool
}

type pendingActionProgress struct {
	report sdk.ReportTaskRequest
	timer  actionProgressTimer
}

func (p *pendingActionProgress) stop() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

// ReportActionProgress queues the latest progress for a native-owned active
// task and returns its current published record. The first fresh report opens a
// 250 ms window; subsequent reports replace its payload without moving the
// deadline. Explicit task reports and terminal outcomes do not wait for it.
func (s *Service) ReportActionProgress(owner string, req sdk.ReportTaskRequest) (sdk.Record, error) {
	if !strings.HasPrefix(owner, "native:") {
		return sdk.Record{}, errors.New("action progress requires a native owner")
	}
	if req.Data != nil {
		return sdk.Record{}, errTaskDataUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return sdk.Record{}, errActivityStopping
	}
	v, fresh, err := s.prepareTaskReportLocked(owner, &req)
	if err != nil {
		return sdk.Record{}, err
	}
	if fresh {
		id := req.ID
		p := s.actionProgress[id]
		if p != nil && p.timer != nil {
			p.report = req
		} else {
			p = &pendingActionProgress{report: req, timer: nil}
			if s.actionProgress == nil {
				s.actionProgress = make(map[string]*pendingActionProgress)
			}
			s.actionProgress[id] = p
			p.timer = s.afterActionProgress(actionProgressInterval, func() {
				s.flushActionProgress(id, p)
			})
		}
	}
	return cloneRecord(v.Record), nil
}

// SetActionProgressErrorHandler sets the callback for queued progress that
// could not be committed. It runs outside the service lock and may be called
// concurrently. With no callback, write failures are logged.
func (s *Service) SetActionProgressErrorHandler(handler func(owner, id string, err error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onActionProgressError = handler
}

func notifyActionProgressError(handler func(owner, id string, err error), owner, id string, err error) {
	if err == nil {
		return
	}
	if handler != nil {
		handler(owner, id, err)
		return
	}
	slog.Warn("Activity progress could not be recorded", "activityId", id, telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	slog.Debug("Activity progress could not be recorded", "activityId", id, telemetryutil.LogKeyErrorText, err)
}

func (s *Service) flushActionProgress(id string, p *pendingActionProgress) {
	s.mu.Lock()
	if s.actionProgress[id] != p || p.timer == nil {
		s.mu.Unlock()
		return
	}
	p.timer = nil
	v := s.state.Records[id]
	next := applyTaskReport(v, p.report)
	err := s.fitReportLocked(&next)
	if err == nil {
		_, err = s.commitProgressLocked(next)
	}
	if err == nil {
		delete(s.actionProgress, id)
	}
	// Keep a failed report for the next fresh report or terminal transaction.
	// Do not spin a timer retry while storage is unavailable.
	handler := s.onActionProgressError
	s.mu.Unlock()
	notifyActionProgressError(handler, v.Owner, id, err)
}

func (s *Service) dropActionProgressLocked(id string) {
	if pending := s.actionProgress[id]; pending != nil {
		pending.stop()
		delete(s.actionProgress, id)
	}
}

// commitObservationEndLocked folds pending progress into the terminal commit.
// A report that cannot fit the replay budget must not consume space reserved
// for recording the outcome. Only that pre-I/O failure allows a fallback.
func (s *Service) commitObservationEndLocked(v storedRecord, explicitPresentation bool, why string, at time.Time) (sdk.Record, error, error) {
	id := v.Record.ID
	v.Record.Presentation = endedPresentation(v.Record.Presentation, explicitPresentation, why)
	pending := s.actionProgress[id]
	end := func(v storedRecord, hasNewText bool) (sdk.Record, error) {
		if hasNewText {
			if err := s.fitEndLocked(&v); err != nil {
				return sdk.Record{}, err
			}
		}
		return s.persistAndPublishAtLocked(v, at)
	}
	if pending == nil {
		committed, err := end(v, explicitPresentation)
		return committed, nil, err
	}

	// A terminal write failure must not publish running progress later.
	// Keep its payload for the next terminal persistence attempt.
	pending.stop()
	next := v
	next.Record.ObservedAt = pending.report.ObservedAt
	if !explicitPresentation {
		next.Record.Presentation = pending.report.Presentation
		next.Record.Presentation = endedPresentation(next.Record.Presentation, false, why)
	}
	committed, err := end(next, true)
	var omitted error
	if errors.Is(err, errStorageLimit) && (!explicitPresentation || next.Record.ObservedAt != v.Record.ObservedAt) {
		omitted = err
		committed, err = end(v, explicitPresentation)
		if err != nil {
			return sdk.Record{}, nil, err
		}
	}
	if err == nil {
		delete(s.actionProgress, id)
	}
	return committed, omitted, err
}
