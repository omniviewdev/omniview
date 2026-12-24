package agentcontext

import (
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// MaxWindows is the number of windows whose records are held, as many as the window realm serves.
const MaxWindows = 64

// Window is the window that a record is of, as the authenticated call names it. No member of it comes from the record.
type Window struct {
	Name string
	// Scope is what the window realm issued for the window while it is open. It tells a window from one that was closed,
	// also from one whose number or name it has taken.
	Scope *invocation.Scope
}

// Held is what the store holds of one window.
type Held struct {
	Record *Record
	// At is when the host took the record.
	At time.Time
}

type entry struct {
	scope *invocation.Scope
	Held
}

// Store keeps the last record of each window, in memory and nowhere else. It holds what the sharing level allows now:
// nothing while sharing is off, and no selection while only the page is shared.
//
// It holds what arrives last. Two calls of one window that are served at once can arrive in either order, so a window
// keeps one call in flight.
type Store struct {
	now func() time.Time

	mu      sync.Mutex
	sharing Sharing
	// turnedOff and narrowed count the times that the level took the page, and the selection, away. A record that was
	// read before one of them is not held as it was sent.
	turnedOff, narrowed uint64
	windows             map[string]entry
	// changed is told, with no lock held, after what the store holds may have changed.
	changed func()
}

// NewStore makes a store that holds nothing and shares nothing until [Store.SetSharing] says otherwise.
func NewStore(now func() time.Time) *Store {
	store := new(Store)
	store.changed = func() {}
	store.now = now
	store.sharing = SharingOff
	store.windows = make(map[string]entry)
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
	switch {
	case !current():
		return invocation.ErrWindowUnavailable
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
	s.windows[window.Name] = entry{scope: window.Scope, Held: Held{Record: record, At: s.now()}}
	return nil
}

// Get is what is held of the window of that name.
func (s *Store) Get(name string) (Held, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.windows[name]
	return held.Held, ok
}

// Retire drops the record of a window that has closed.
func (s *Store) Retire(scope *invocation.Scope) {
	defer s.told()
	s.mu.Lock()
	defer s.mu.Unlock()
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
			if held.Record.Selection != nil {
				// A record that was handed out is not changed.
				stripped := *held.Record
				stripped.Selection = nil
				held.Record = &stripped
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
