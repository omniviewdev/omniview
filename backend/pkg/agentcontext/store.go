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
	ID   invocation.WindowIdentity
	Name string
}

// Held is what the store holds of one window.
type Held struct {
	Record *Record
	// At is when the host took the record.
	At time.Time
}

type entry struct {
	id invocation.WindowIdentity
	Held
}

// Store keeps the last record of each window, in memory and nowhere else. It holds what the sharing level allows now:
// nothing while sharing is off, and no selection while only the page is shared.
type Store struct {
	now func() time.Time

	mu      sync.Mutex
	sharing Sharing
	windows map[string]entry
}

// NewStore makes a store that holds nothing and shares nothing until [Store.SetSharing] says otherwise.
func NewStore(now func() time.Time) *Store {
	store := new(Store)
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
	var record *Record
	var err error
	if encoded != "" && s.level() != SharingOff {
		record, err = Decode(encoded)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !current():
		return invocation.ErrWindowUnavailable
	case record == nil:
		delete(s.windows, window.Name)
		return err
	case s.sharing == SharingOff:
		return nil
	case s.sharing != SharingSelection:
		record.Selection = nil
	}
	if _, held := s.windows[window.Name]; !held && len(s.windows) >= MaxWindows {
		return nil
	}
	s.windows[window.Name] = entry{id: window.ID, Held: Held{Record: record, At: s.now()}}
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
func (s *Store) Retire(id invocation.WindowIdentity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, held := range s.windows {
		if held.id == id {
			delete(s.windows, name)
		}
	}
}

// SetSharing takes the level that a person has set and drops what it no longer allows, before it returns. A level that
// is not one shares nothing.
func (s *Store) SetSharing(level Sharing) {
	if level != SharingPage && level != SharingSelection {
		level = SharingOff
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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

func (s *Store) level() Sharing {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sharing
}
