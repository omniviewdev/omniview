package leftopen

import (
	"cmp"
	"slices"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The states of an entry.
const (
	StateOpen     = "open"
	StateNotRead  = "not_read"
	StateNotKnown = "not_known"
	noteMoved     = "moved"
)

// Listing is the list as a window reads it. It holds names that Activity keeps, and nothing of a record.
type Listing struct {
	Revision uint64 `json:"revision"`
	// Dropped counts the entries that were let go to stay within the bound.
	Dropped uint64 `json:"dropped"`
	Saved   bool   `json:"saved"`
	Damaged bool   `json:"damaged"`
	Entries []Row  `json:"entries"`
}

type Row struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	Since      string `json:"since"`
	At         string `json:"at"`
	Who        Who    `json:"who"`
	Plugin     string `json:"plugin"`
	Connection Named  `json:"connection"`
	Action     Act    `json:"action"`
	Reverse    Act    `json:"reverse"`
	Object     Object `json:"object"`
	RunID      string `json:"runId"`
	// Target is what the opposite runs on, present only while a held record answers.
	Target *Target `json:"target,omitempty"`
	Note   string  `json:"note,omitempty"`
}

type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Act struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Object struct {
	Type  string                  `json:"type"`
	Scope []resourcev2.ScopeEntry `json:"scope"`
	Name  string                  `json:"name"`
}

type Target struct {
	Reference resourcev2.ResourceReference `json:"reference"`
	Route     resourcev2.AccessRoute       `json:"route"`
}

// List judges what is held and answers what is open, newest first. A dismissed entry is not listed.
func (s *Store) List() Listing {
	s.learn()
	connections := map[[2]string]bool{}
	s.mu.Lock()
	for _, e := range s.entries {
		connections[[2]string{e.Plugin, e.Connection}] = true
	}
	s.mu.Unlock()
	open := map[string]resourcev2.ResourceReference{}
	for at := range connections {
		for id, reference := range s.look(at[0], at[1]) {
			open[id] = reference
		}
	}

	s.mu.Lock()
	held := make([]entry, 0, len(s.entries))
	for _, e := range s.entries {
		if !e.Dismissed {
			held = append(held, *e)
		}
	}
	list := Listing{Revision: s.revision, Dropped: s.dropped, Saved: s.config.Database != nil && !s.unsaved, Damaged: s.damaged, Entries: []Row{}}
	s.mu.Unlock()

	slices.SortFunc(held, func(a, b entry) int { return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.ID, b.ID)) })
	reaches, names := map[[2]string]Reach{}, map[[2]string]string{}
	for i := range held {
		e := &held[i]
		at := [2]string{e.connectionPlugin(), e.Connection}
		reach, known := reaches[at]
		if !known {
			reach = s.config.Connections.Reach(at[0], at[1])
			reaches[at] = reach
			names[at] = s.config.Connections.Name(at[0], at[1])
		}
		reference, shown := open[e.ID]
		list.Entries = append(list.Entries, s.row(e, reach, names[at], reference, shown))
	}
	return list
}

// runnable says that a person can be given a button for the opposite of an instance action.
func runnable(opposite sdkaction.Descriptor) bool {
	return opposite.Scope == sdkaction.ScopeInstance && opposite.PersonEligible() &&
		(opposite.Effect == sdkaction.EffectWrite || opposite.Effect == sdkaction.EffectDestructive)
}

// row is an entry as a window reads it. reference is what a held record shows open, where one does.
func (s *Store) row(e *entry, reach Reach, name string, reference resourcev2.ResourceReference, shown bool) Row {
	row := Row{
		ID: e.ID, State: StateNotRead, At: stamp(e.At), Who: e.Who, Plugin: e.Plugin,
		Connection: Named{ID: e.Connection, Name: cmp.Or(name, e.Connection)},
		Action:     Act{ID: e.Action, Label: e.ActionLabel}, Reverse: Act{ID: e.Reverse, Label: e.ReverseLabel},
		Object: Object{Type: e.Reference.Address.Type, Scope: e.Reference.Address.Scope, Name: e.Reference.Address.ID},
		RunID:  e.RunID, Since: "", Target: nil, Note: "",
	}
	if row.Object.Scope == nil {
		row.Object.Scope = []resourcev2.ScopeEntry{}
	}
	since := cmp.Or(e.Verdict, e.At)
	switch {
	case reach.Moved || e.Target != "" && reach.Target != e.Target:
		row.Note = noteMoved
	case shown:
		row.State, since = StateOpen, e.At
	}
	// The opposite is looked up each time: what a plugin declares now may not be what it declared at the run. With no list
	// held there is nothing to refuse it by: the window's path lists, checks and says why not.
	route := resourcev2.AccessRoute{Connection: e.Connection}
	opposite, listed := s.config.Descriptors(e.Plugin, route, e.Reference.Address.Type, e.Reverse)
	if opposite.ID != "" {
		row.Reverse.Label = opposite.Label
	}
	if row.State == StateOpen && (!listed || runnable(opposite)) {
		row.Target = &Target{Reference: reference, Route: route}
	}
	if e.Unknown && row.State != StateOpen && e.Verdict.IsZero() {
		row.State, since = StateNotKnown, e.At
	}
	row.Since = stamp(since)
	return row
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339) }

// learn fills the rules of the entries whose run found no opposite listed.
func (s *Store) learn() {
	s.mu.Lock()
	var unruled []entry
	for _, e := range s.entries {
		if e.Rule == nil {
			unruled = append(unruled, *e)
		}
	}
	s.mu.Unlock()
	for i := range unruled {
		e := &unruled[i]
		opposite, _ := s.config.Descriptors(e.Plugin, resourcev2.AccessRoute{Connection: e.Connection}, e.Reference.Address.Type, e.Reverse)
		if opposite.ID == "" {
			continue
		}
		rule, ok := declared(opposite, e.Action)
		s.mu.Lock()
		if current := s.entries[keyOf(e)]; current != nil && current.ID == e.ID {
			if ok {
				current.Rule, current.ReverseLabel = rule, opposite.Label
			} else {
				delete(s.entries, keyOf(e))
			}
			s.dirtyLocked()
		}
		s.mu.Unlock()
	}
}
