package agentcontext

import (
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// MaxWindows is the number of windows whose records are held, as many as the window realm serves.
const MaxWindows = 64

// maxLeftDocuments bounds what is kept of a window's past documents: a call of a page older than that many reloads is
// long over.
const maxLeftDocuments = 16

// Window is the window that a record is of, as the authenticated call names it. No member of it comes from the record.
type Window struct {
	Name string
	// Scope is what the window realm issued for the window while it is open. It tells a window from one that was closed,
	// also from one whose number or name it has taken.
	Scope *invocation.Scope
	// Document names the page that the window shows, as the page names itself when it loads. A window that is reloaded
	// keeps its name and its scope, and shows another document.
	Document string
}

type entry struct {
	scope  *invocation.Scope
	record *Record
}

// documents are what a window's calls said of its pages: the one that it shows, and those that it has left, newest last.
type documents struct {
	current string
	left    []string
}

// Store keeps the last record of each window, in memory and nowhere else. It holds what the sharing level allows now:
// nothing while sharing is off, and no selection while only the page is shared.
//
// It holds what arrives last. Two calls of one window that are served at once can arrive in either order, so a window
// keeps one call in flight.
type Store struct {
	mu      sync.Mutex
	sharing Sharing
	// turnedOff and narrowed count the times that the level took the page, and the selection, away. A record that was
	// read before one of them is not held as it was sent.
	turnedOff, narrowed uint64
	windows             map[string]entry
	// documents are the pages that each open window has shown.
	documents map[*invocation.Scope]*documents
	// changed is told, with no lock held, after what the store holds may have changed.
	changed func()
}

// NewStore makes a store that holds nothing and shares nothing until [Store.SetSharing] says otherwise.
func NewStore() *Store {
	store := new(Store)
	store.changed = func() {}
	store.sharing = SharingOff
	store.windows = make(map[string]entry)
	store.documents = make(map[*invocation.Scope]*documents)
	return store
}

// Publish takes the record that a window sends. The empty string clears the window's record, and so does a record that
// is refused: what the window had no longer says what it shows. Nothing is read while sharing is off, and the record of
// a window past [MaxWindows] is not held.
//
// current says whether the window of the call is still open. It is asked under the store's lock, so that a window that
// closes while its call is served leaves no record: a window that is closed already is answered
// [invocation.ErrWindowUnavailable], and one that closes after is retired after ([Store.Retire]). current must not call
// the store.
func (s *Store) Publish(window Window, encoded string, current func() bool) error {
	return s.hold(window, s.read(encoded), current)
}

// reading is a record as it was read, before the store holds it, and the level's counts when it began.
type reading struct {
	record              *Record
	err                 error
	turnedOff, narrowed uint64
}

// read decodes a record outside the store's lock. Nothing is read while sharing is off.
func (s *Store) read(encoded string) reading {
	s.mu.Lock()
	level := s.sharing
	out := reading{record: nil, err: nil, turnedOff: s.turnedOff, narrowed: s.narrowed}
	s.mu.Unlock()
	if encoded != "" && level != SharingOff {
		out.record, out.err = Decode(encoded)
	}
	return out
}

func (s *Store) hold(window Window, taken reading, current func() bool) error {
	record, err := taken.record, taken.err
	// Deferred first, so that it runs once the lock is let go.
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !current() {
		return invocation.ErrWindowUnavailable
	}
	if left := s.arriveLocked(window); left != nil {
		return left
	}
	switch {
	case record == nil:
		delete(s.windows, window.Name)
		return err
	case s.sharing == SharingOff || taken.turnedOff != s.turnedOff:
		return nil
	case s.sharing != SharingSelection || taken.narrowed != s.narrowed:
		record.Selection = nil
	}
	if _, held := s.windows[window.Name]; !held && len(s.windows) >= MaxWindows {
		return nil
	}
	s.windows[window.Name] = entry{scope: window.Scope, record: record}
	return nil
}

// Arrive notes the page that a window shows, when it says that it has loaded: what another page of the window sent no
// longer says what it shows. current is as for [Store.Publish]. A document that the window has left is answered
// [invocation.ErrWindowUnavailable], and takes nothing from the one that is there.
func (s *Store) Arrive(window Window, current func() bool) error {
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !current() {
		return invocation.ErrWindowUnavailable
	}
	return s.arriveLocked(window)
}

// arriveLocked makes the document of the window the one that calls, and drops the record of any other. s.mu is held.
func (s *Store) arriveLocked(window Window) error {
	held := s.documents[window.Scope]
	switch {
	case held == nil:
		held = &documents{current: window.Document, left: nil}
		s.documents[window.Scope] = held
	case held.current == window.Document:
		return nil
	case slices.Contains(held.left, window.Document):
		return invocation.ErrWindowUnavailable
	default:
		held.left = append(held.left, held.current)
		if over := len(held.left) - maxLeftDocuments; over > 0 {
			held.left = slices.Delete(held.left, 0, over)
		}
		held.current = window.Document
	}
	delete(s.windows, window.Name)
	return nil
}

// Unload drops the record of a window whose page has loaded, again or for the first time: also a page that never says
// anything leaves nothing of the one before it.
func (s *Store) Unload(name string) {
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.windows, name)
}

// Sharing is the level that the store holds records at.
func (s *Store) Sharing() Sharing {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sharing
}

// Get is what is held of the window of that name.
func (s *Store) Get(name string) (*Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.windows[name]
	return held.record, ok
}

// Retire drops the record of a window that has closed.
func (s *Store) Retire(scope *invocation.Scope) {
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.documents, scope)
	for name, held := range s.windows {
		if held.scope == scope {
			delete(s.windows, name)
		}
	}
}

// SetSharing takes the level that a person has set and drops what it no longer allows, before it returns. A level that
// is not one shares nothing.
func (s *Store) SetSharing(level Sharing) {
	if !level.Valid() {
		level = SharingOff
	}
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
	if level == SharingOff && s.sharing != SharingOff {
		s.turnedOff++
	}
	if level != SharingSelection && s.sharing == SharingSelection {
		s.narrowed++
	}
	s.sharing = level
	switch level {
	case SharingOff:
		clear(s.windows)
	case SharingPage:
		for name, held := range s.windows {
			if held.record.Selection != nil {
				// A record that was handed out is not changed.
				stripped := *held.record
				stripped.Selection = nil
				held.record = &stripped
				s.windows[name] = held
			}
		}
	case SharingSelection:
	}
}

// observe makes changed the function that the store tells. It must not block or call the store.
func (s *Store) observe(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = changed
}

func (s *Store) told() {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	changed()
}
