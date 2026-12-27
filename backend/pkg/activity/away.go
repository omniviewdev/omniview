package activity

import (
	"time"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// AwayRun is what the system may tell of a run while Omniview is not in front: that it ended badly, or that it asks.
type AwayRun struct {
	ID string
	// Question is the id of the question that it waits for the answer to, and is empty for an end.
	Question string
	// State is the state that it ended in.
	State   string
	EndedAt time.Time
	// News says that the system is to tell of it. What is none was told, or is the windows' to tell.
	News bool
	// Plugin and Connection are ids.
	Plugin, Connection string
	// Name is what was done, in the words of the plugin. No notice says it.
	Name string
}

// OnRunsChange has changed told when a run may have ended, asked, been answered, read or forgotten. It is called with the service held: it
// must not block or call back. The host has one such observer.
func (s *Service) OnRunsChange(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runsChanged = changed
}

func (s *Service) tellRunsChangedLocked() {
	if s.runsChanged != nil {
		s.runsChanged()
	}
}

// AwayRuns are the runs that a person started in a window of this host and has not dealt with: those that failed or whose outcome is not
// known, and those whose question is in front of the person. A run of an agent or of a plugin is none of them.
func (s *Service) AwayRuns() []AwayRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	var runs []AwayRun
	var idle map[string]int
	for id, v := range s.state.Records {
		if !s.awayLocked(&v) {
			continue
		}
		if v.NativeAction != nil && v.NativeAction.BatchSize > 0 && !active(v.Record) {
			if idle == nil {
				idle = s.idleMembersLocked()
			}
			if idle[id] >= v.NativeAction.BatchSize {
				continue
			}
		}
		run := AwayRun{
			ID: id, Question: "", State: v.Record.Task.State, EndedAt: time.Time{}, News: s.heldLocked(&v),
			Plugin: v.Record.Source.PluginID, Connection: v.Record.Source.ConnectionID, Name: v.Record.Presentation.Title,
		}
		if active(v.Record) {
			run.Question = s.asking[id]
		} else if ended, err := time.Parse(time.RFC3339Nano, v.Record.FinishedAt); err == nil {
			run.EndedAt = ended
		}
		runs = append(runs, run)
	}
	return runs
}

// awayLocked says whether the system may tell of a run.
func (s *Service) awayLocked(v *storedRecord) bool {
	r := &v.Record
	batch := s.batchOf(v)
	if r.Task == nil || s.runNotices[batch].starter.Owner() == "" {
		return false
	}
	if active(*r) {
		return s.asking[r.ID] != "" && s.asking[r.ID] != QuestionInLine
	}
	if r.Task.State != stateFailed && r.Task.State != stateUnknown || r.Visibility.Read || r.Visibility.ToastDismissed ||
		v.NativeAction != nil && v.NativeAction.Superseded {
		return false
	}
	// A member is told with its batch, but for one that went on after it.
	if batch == r.ID {
		return true
	}
	parent, ended := s.state.Records[batch].Record, endOf(r)
	return !active(parent) && !ended.IsZero() && newerThanTimestamp(ended, parent.FinishedAt)
}

func endOf(r *sdk.Record) time.Time {
	at, err := time.Parse(time.RFC3339Nano, r.FinishedAt)
	if err != nil {
		return time.Time{}
	}
	return at
}

// heldLocked says whether the system is to tell of a run, now or soon: the one rule for what it is given and for what the windows wait with.
func (s *Service) heldLocked(v *storedRecord) bool {
	if s.awaySince.IsZero() || !s.awayLocked(v) {
		return false
	}
	notice := s.runNotices[v.Record.ID]
	if active(v.Record) {
		return notice.passed != s.asking[v.Record.ID]
	}
	return !notice.end.told && notice.passed != passedEnd && !endOf(&v.Record).Before(s.awaySince)
}

// idleMembersLocked counts, of each batch, the members of which nothing was run: a batch of those alone has failed at nothing.
func (s *Service) idleMembersLocked() map[string]int {
	idle := map[string]int{}
	for _, v := range s.state.Records {
		if v.NativeAction != nil && v.NativeAction.BatchChild && (v.NativeAction.BatchSkipped || v.Record.Task != nil && v.Record.Task.State == stateCancelled) {
			idle[v.Record.ParentID]++
		}
	}
	return idle
}

// TakeAway says that the system begins to tell of the end of a run, and is false where that is not the system's to do. Until
// [Service.SettleAway] no window is given it, and none hears that it was told.
func (s *Service) TakeAway(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.state.Records[id]
	if !ok || active(v.Record) || !s.heldLocked(&v) {
		return false
	}
	notice := s.runNotices[id]
	notice.taken = true
	s.setRunNoticeLocked(id, notice)
	return true
}

// SettleAway says whether the system told of a run. What it did not tell is the windows' from then on.
func (s *Service) SettleAway(id string, told bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.state.Records[id]
	if !ok {
		return
	}
	notice := s.runNotices[id]
	notice.taken = false
	switch {
	case active(v.Record):
		if !told {
			notice.passed = s.asking[id]
		}
	case told:
		notice.end.told = true
	default:
		notice.passed = passedEnd
	}
	s.setRunNoticeLocked(id, notice)
}

// HoldNotices has the system tell of what [Service.AwayRuns] has: of the questions, and of what ended since then. The windows wait with
// that, and ask again. With the zero time they tell of all.
func (s *Service) HoldNotices(since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaySince = since
}
