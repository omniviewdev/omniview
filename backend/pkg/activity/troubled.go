package activity

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// maxObjectBytes is the longest name of the object of a run.
const maxObjectBytes = 256

// GraphHistoryOwner owns the upkeep of the graph history in the activity list: the host's own, and no action.
const GraphHistoryOwner = "native:graph-history"

// Troubled is what a person is to look at as one thing: a run of its own, or the members of one batch.
type Troubled struct {
	// Key is the id of the run, or of the batch whose members it stands for.
	Key string
	// Record is what describes it: the run, or of a batch its one troubled member, else the batch.
	Record Record
	// Object is the name of the object of a run whose record says none, where the host was told it (see
	// [Service.NameRunObject]).
	Object string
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

// NameRunObject says what object the run of id is on, where its record cannot: an agent's and an automation's. It is held
// in memory only, and goes with the record.
func (s *Service) NameRunObject(id, name string) {
	redactText(&name, maxObjectBytes)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Records[id]; !ok || name == "" {
		return
	}
	if s.objects == nil {
		s.objects = map[string]string{}
	}
	s.objects[id] = name
}

// TroubledRuns are the runs of actions that a person is to look at: those that failed or whose outcome is not known and
// that nobody has dealt with, and those that are stalled ([Stalled], the one meaning of stuck). A run that had ended
// before they were first listed on this machine is history. The members of a batch are one. A later run that succeeded on the same object, in the same system, deals with a failure that had ended before it began; a run
// whose record names no object is dealt with by a person alone.
//
// mended are those of held, by their keys, that are none of these because they got well: they succeeded, go on
// unstalled, or the same action succeeded on the same object afterwards. Any other that is troubled no more just ended
// being listed.
func (s *Service) TroubledRuns(held []string) ([]Troubled, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := troubles{ //nolint:exhaustruct // Filled as the runs are read.
		s: s, since: s.troubleSinceLocked(), moves: s.movesLocked(), listed: map[string]*Troubled{}, wanted: make(map[string]bool, len(held)), seen: map[string]bool{}, unwell: map[string]bool{},
	}
	for _, key := range held {
		t.wanted[key] = true
	}
	for id := range s.state.Records {
		v := s.state.Records[id]
		t.take(id, &v)
	}
	var mended []string
	for _, key := range held {
		if t.listed[key] == nil && t.seen[key] && !t.unwell[key] {
			mended = append(mended, key)
		}
	}
	troubled := make([]Troubled, len(t.order))
	for i, one := range t.order {
		troubled[i] = *one
	}
	return troubled, mended
}

// troubles gathers what [Service.TroubledRuns] lists, under the lock of the service.
type troubles struct {
	s *Service
	// since is what ended runs are listed since.
	since string
	// moves are the moves of the connections.
	moves  *savedMoves
	listed map[string]*Troubled
	order  []*Troubled
	// wanted are the held keys. seen are those of them that have a run that is not listed, and unwell those with such a
	// run that did not get well.
	wanted, seen, unwell map[string]bool
	// repairs is when the last run that succeeded began, for each object, and same that of each action on it. They are
	// read once, when a failure first asks.
	repairs map[workKey]string
	same    map[sameWork]string
}

// take lists one run, or says of a held key that it has a run and whether that one got well.
func (t *troubles) take(id string, v *storedRecord) {
	if !actionRun(v) || v.NativeAction != nil && (v.NativeAction.Superseded || v.NativeAction.BatchSize != 0) {
		return
	}
	key, member := id, v.NativeAction != nil && v.NativeAction.BatchChild
	if member {
		key = v.Record.ParentID
	}
	listed, well := t.judge(id, v)
	if listed {
		t.add(key, id, member, v.Record.Task.State)
		return
	}
	// A member of a batch that nothing was run of says nothing either way.
	if !t.wanted[key] || member && v.NativeAction.BatchSkipped {
		return
	}
	t.seen[key] = true
	if !well {
		t.unwell[key] = true
	}
}

// judge says whether a run is to be listed, and of one that is not whether it got well.
func (t *troubles) judge(id string, v *storedRecord) (bool, bool) {
	switch state := v.Record.Task.State; {
	case active(v.Record):
		stalled := t.s.runs[id].summary.Stalled
		return stalled, !stalled
	case state == stateSucceeded:
		return false, true
	// Nothing was run, so nothing failed.
	case state != stateFailed && state != stateUnknown, state == stateFailed && v.Record.Presentation.Details == QuestionExpired:
		return false, false
	// It ended before runs were first listed here: history.
	case !newer(v.Record.FinishedAt, t.since), t.s.dismissedLocked(v):
		return false, false
	}
	repair := t.repairOf(v)
	return repair == notRepaired, repair == repairedByTheSame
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
	one.Record, one.Object = t.s.viewRecordLocked(t.s.state.Records[describes], invocation.Principal{}, asEvent), t.s.objects[describes]
}

type repair uint8

const (
	notRepaired repair = iota
	repairedByAnother
	repairedByTheSame
)

// repairOf says whether a run that succeeded began on the object of v after v had ended.
func (t *troubles) repairOf(v *storedRecord) repair {
	key, keyed := t.keyOf(&v.Record)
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
		key, keyed := t.keyOf(r)
		if !keyed {
			continue
		}
		t.noteRepair(key, r)
		if key.authority == "" {
			// What failed before the moves were known looks for it by the authority.
			key.era, key.authority = 0, r.Source.Resource.Reference.Address.Authority
			t.noteRepair(key, r)
		}
	}
}

// noteRepair keeps when the last run that succeeded on an object began.
func (t *troubles) noteRepair(key workKey, r *sdk.Record) {
	if at := t.repairs[key]; at == "" || newer(r.CreatedAt, at) {
		t.repairs[key] = r.CreatedAt
	}
	for _, same := range [...]sameWork{{key, actionID(r), ""}, {key, "", r.Presentation.Title}} {
		if at := t.same[same]; at == "" || newer(r.CreatedAt, at) {
			t.same[same] = r.CreatedAt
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

// workKey is the object a task is on. The host issues another authority each time a connection is made, so two runs on one
// object may have two: which system the object is in is said by the moves of the connection (era), and by the authority
// alone for a run that began before those were kept.
type workKey struct {
	plugin, connection, provider, authority, kind, scope, id string
	era                                                      int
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

// keyOf is false for a record that names no object: an agent's and an automation's run, and an action on none.
func (t *troubles) keyOf(r *sdk.Record) (workKey, bool) {
	var key workKey
	resource := r.Source.Resource
	if resource == nil {
		return key, false
	}
	key.plugin, key.connection = r.Source.PluginID, r.Source.ConnectionID
	address := &resource.Reference.Address
	key.provider, key.kind, key.id = address.Provider, address.Type, address.ID
	key.era, key.authority = t.moves.eraOf(r)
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
