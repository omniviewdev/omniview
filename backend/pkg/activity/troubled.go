package activity

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// OnTroubleChange has changed told when [Service.TroubledRuns] may answer otherwise. It is called with the service held:
// it must not block or call back. The host has one such observer.
func (s *Service) OnTroubleChange(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.troubleChanged = changed
}

// TroubledRuns are the runs of actions that a person is to look at: those that failed or whose outcome is not known and
// that nobody has dealt with, by the rule of the operations list, and those that are stalled ([Stalled], the one meaning
// of stuck). mended are those of held, by their ids, that are none of these because they got well: the run succeeded or
// goes on unstalled, or a later run on the same object succeeded.
func (s *Service) TroubledRuns(held []string) (troubled []Record, mended []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var repairs map[workKey]string
	repaired := func(v *storedRecord) bool {
		key, keyed := keyOfWork(&v.Record)
		if !keyed {
			return false
		}
		if repairs == nil {
			repairs = s.repairsLocked()
		}
		at, ok := repairs[key]
		return ok && newer(at, v.Record.CreatedAt)
	}
	for id := range s.state.Records {
		v := s.state.Records[id]
		if !actionRun(&v) || v.NativeAction != nil && (v.NativeAction.Superseded || v.NativeAction.BatchSize != 0) {
			continue
		}
		switch state := v.Record.Task.State; {
		case active(v.Record):
			if !s.runs[id].summary.Stalled {
				continue
			}
		case state != stateFailed && state != stateUnknown:
			continue
		// Nothing was run, so nothing failed.
		case state == stateFailed && v.Record.Presentation.Details == QuestionExpired:
			continue
		case s.dismissedLocked(&v) || repaired(&v):
			continue
		}
		troubled = append(troubled, s.viewRecordLocked(v, invocation.Principal{}, asEvent))
	}
	for _, id := range held {
		v, ok := s.state.Records[id]
		if !ok || !actionRun(&v) || v.NativeAction != nil && v.NativeAction.Superseded {
			continue
		}
		switch state := v.Record.Task.State; {
		case active(v.Record):
			if !s.runs[id].summary.Stalled {
				mended = append(mended, id)
			}
		case state == stateSucceeded:
			mended = append(mended, id)
		case (state == stateFailed || state == stateUnknown) && !s.dismissedLocked(&v) && repaired(&v):
			mended = append(mended, id)
		}
	}
	return troubled, mended
}

// actionRun says that a record is of a run of the hub's: an action, a delete, an apply or an agent's write. What a
// plugin reports of its own work is none.
func actionRun(v *storedRecord) bool {
	return v.Record.Task != nil && strings.HasPrefix(v.Owner, "native:")
}

// dismissedLocked says that a person cleared the run, or the batch that it ended with.
func (s *Service) dismissedLocked(v *storedRecord) bool {
	if v.Record.Visibility.ToastDismissed {
		return true
	}
	if v.NativeAction == nil || !v.NativeAction.BatchChild {
		return false
	}
	parent, ok := s.state.Records[v.Record.ParentID]
	// One that ended after its batch was cleared had not been seen.
	return ok && parent.Record.Visibility.ToastDismissed && !active(parent.Record) && !newer(v.Record.FinishedAt, parent.Record.FinishedAt)
}

// workKey is what a task is about: its object, or for a report with none what it does.
type workKey struct {
	plugin, connection, title, provider, authority, kind, scope, id string
}

// keyOfWork is false for an action on no single object, because its record does not say on which.
func keyOfWork(r *sdk.Record) (workKey, bool) {
	var key workKey
	resource := r.Source.Resource
	if r.Action != nil && resource == nil {
		return key, false
	}
	key.plugin, key.connection = r.Source.PluginID, r.Source.ConnectionID
	if resource == nil {
		key.title = r.Presentation.Title
		return key, true
	}
	address := &resource.Reference.Address
	key.provider, key.authority, key.kind, key.id = address.Provider, address.Authority, address.Type, address.ID
	var scope strings.Builder
	for _, entry := range address.Scope {
		scope.WriteString(entry.Dimension)
		scope.WriteByte(0)
		scope.WriteString(entry.Value)
		scope.WriteByte(0)
	}
	key.scope = scope.String()
	return key, true
}

// repairsLocked is when the last run that succeeded began, for each object. An action that only reads repairs nothing.
func (s *Service) repairsLocked() map[workKey]string {
	repairs := map[workKey]string{}
	for id := range s.state.Records {
		v := s.state.Records[id]
		r := &v.Record
		if r.Task == nil || r.Task.State != stateSucceeded || r.Action != nil && r.Action.Effect == sdkaction.EffectRead {
			continue
		}
		if key, keyed := keyOfWork(r); keyed && (repairs[key] == "" || newer(r.CreatedAt, repairs[key])) {
			repairs[key] = r.CreatedAt
		}
	}
	return repairs
}
