package activity

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// GraphHistoryOwner owns the upkeep of the graph history in the activity list: the host's own, and no action.
const GraphHistoryOwner = "native:graph-history"

// Troubled is what a person is to look at as one thing: a run of its own, or the members of one batch.
type Troubled struct {
	// Key is the id of the run, or of the batch whose members it stands for.
	Key string
	// Record is what describes it: the run, or of a batch its one troubled member, else the batch.
	Record Record
	// Failed, Unknown and Stalled are how many members of a batch are each. They are zero for a run of its own.
	Failed, Unknown, Stalled int
}

// OnTroubleChange has changed told when [Service.TroubledRuns] may answer otherwise. It is called with the service held:
// it must not block or call back. The host has one such observer.
func (s *Service) OnTroubleChange(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.troubleChanged = changed
}

// TroubledRuns are the runs of actions that a person is to look at: those that failed or whose outcome is not known and
// that nobody has dealt with, and those that are stalled ([Stalled], the one meaning of stuck). The members of a batch
// are one. A later run that succeeded on the same object deals with a failure that had ended before it began; a run
// whose record names no object is dealt with by a person alone.
//
// mended are those of held, by their keys, that are none of these because they got well: they succeeded, go on
// unstalled, or the same action succeeded on the same object afterwards. Any other that is troubled no more just ended
// being listed.
func (s *Service) TroubledRuns(held []string) (troubled []Troubled, mended []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := troubles{s: s, listed: map[string]*Troubled{}}
	wanted := make(map[string]bool, len(held))
	for _, key := range held {
		wanted[key] = true
	}
	// The held keys that have a run, and of those the ones that have a run which did not get well.
	seen, unwell := map[string]bool{}, map[string]bool{}
	for id := range s.state.Records {
		v := s.state.Records[id]
		if !actionRun(&v) || v.NativeAction != nil && (v.NativeAction.Superseded || v.NativeAction.BatchSize != 0) {
			continue
		}
		key, member := id, v.NativeAction != nil && v.NativeAction.BatchChild
		if member {
			key = v.Record.ParentID
		}
		repair := notRepaired
		switch state := v.Record.Task.State; {
		case active(v.Record):
			if s.runs[id].summary.Stalled {
				t.add(key, id, member, state)
				continue
			}
		case state == stateSucceeded:
		// Nothing was run, so nothing failed.
		case state == stateFailed && v.Record.Presentation.Details == QuestionExpired:
		case state == stateFailed || state == stateUnknown:
			dismissed := s.dismissedLocked(&v)
			if !dismissed {
				repair = t.repairOf(&v)
			}
			if !dismissed && repair == notRepaired {
				t.add(key, id, member, state)
				continue
			}
		}
		if !wanted[key] {
			continue
		}
		// A member of a batch that nothing was run of says nothing either way.
		if member && v.NativeAction.BatchSkipped {
			continue
		}
		seen[key] = true
		if state := v.Record.Task.State; !active(v.Record) && state != stateSucceeded && repair != repairedByTheSame {
			unwell[key] = true
		}
	}
	for _, key := range held {
		if t.listed[key] == nil && seen[key] && !unwell[key] {
			mended = append(mended, key)
		}
	}
	for _, one := range t.order {
		troubled = append(troubled, *one)
	}
	return troubled, mended
}

// troubles gathers what [Service.TroubledRuns] lists, under the lock of the service.
type troubles struct {
	s      *Service
	listed map[string]*Troubled
	order  []*Troubled
	// repairs is when the last run that succeeded began, for each object, and same that of each action on it. They are
	// read once, when a failure first asks.
	repairs map[workKey]string
	same    map[sameWork]string
}

// add counts one troubled run under key.
func (t *troubles) add(key, id string, member bool, state string) {
	one := t.listed[key]
	first := one == nil
	if first {
		one = &Troubled{Key: key} //nolint:exhaustruct // Filled below.
		t.listed[key] = one
		t.order = append(t.order, one)
	}
	if member {
		switch state {
		case stateFailed:
			one.Failed++
		case stateUnknown:
			one.Unknown++
		default:
			one.Stalled++
		}
	}
	describes := id
	if !first {
		// Several of a batch are described by the batch, where it is still held.
		if _, ok := t.s.state.Records[key]; !ok || one.Record.ID == key {
			return
		}
		describes = key
	}
	one.Record = t.s.viewRecordLocked(t.s.state.Records[describes], invocation.Principal{}, asEvent)
}

type repair uint8

const (
	notRepaired repair = iota
	repairedByAnother
	repairedByTheSame
)

// repairOf says whether a run that succeeded began on the object of v after v had ended.
func (t *troubles) repairOf(v *storedRecord) repair {
	key, keyed := keyOfWork(&v.Record)
	if !keyed {
		return notRepaired
	}
	if t.repairs == nil {
		t.readRepairs()
	}
	// A run that pins no action, as a delete and a member of a batch, is told by what it is called.
	same := sameWork{key, actionID(&v.Record), ""}
	if same.id == "" {
		same.title = v.Record.Presentation.Title
	}
	if at, ok := t.same[same]; ok && newer(at, v.Record.FinishedAt) {
		return repairedByTheSame
	}
	if at, ok := t.repairs[key]; ok && newer(at, v.Record.FinishedAt) {
		return repairedByAnother
	}
	return notRepaired
}

// readRepairs reads the runs that succeeded. An action that only reads repairs nothing.
func (t *troubles) readRepairs() {
	t.repairs, t.same = map[workKey]string{}, map[sameWork]string{}
	for id := range t.s.state.Records {
		v := t.s.state.Records[id]
		r := &v.Record
		if r.Task == nil || r.Task.State != stateSucceeded || r.Action != nil && r.Action.Effect == sdkaction.EffectRead {
			continue
		}
		key, keyed := keyOfWork(r)
		if !keyed {
			continue
		}
		if at := t.repairs[key]; at == "" || newer(r.CreatedAt, at) {
			t.repairs[key] = r.CreatedAt
		}
		for _, same := range [...]sameWork{{key, actionID(r), ""}, {key, "", r.Presentation.Title}} {
			if at := t.same[same]; at == "" || newer(r.CreatedAt, at) {
				t.same[same] = r.CreatedAt
			}
		}
	}
}

// actionRun says that a record is of a run of the hub's: an action, a delete, an apply or an agent's write. What a
// plugin reports of its own work is none, and neither is the host's upkeep.
func actionRun(v *storedRecord) bool {
	return v.Record.Task != nil && strings.HasPrefix(v.Owner, "native:") && v.Owner != GraphHistoryOwner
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

// workKey is the object a task is on.
type workKey struct {
	plugin, connection, provider, authority, kind, scope, id string
}

// sameWork is one action on one object, by its id or by what its run is called.
type sameWork struct {
	object    workKey
	id, title string
}

// actionID is the id of the action that a run pins, or "".
func actionID(r *sdk.Record) string {
	if r.Action != nil {
		return r.Action.ID
	}
	return ""
}

// keyOfWork is false for a record that names no object: an agent's and an automation's run, and an action on none.
func keyOfWork(r *sdk.Record) (workKey, bool) {
	var key workKey
	resource := r.Source.Resource
	if resource == nil {
		return key, false
	}
	key.plugin, key.connection = r.Source.PluginID, r.Source.ConnectionID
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
