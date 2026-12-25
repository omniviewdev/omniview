package window

import (
	"context"
	"slices"
	"strings"
)

// A window says which of its tabs hold unsaved changes. A close of a window that holds some is held until the person has said yes to losing
// them, and the end of the host asks about those of every window.

// UnsavedTab is a tab of a window that holds unsaved changes: the id the window knows it by, and its title.
type UnsavedTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// A window's word is held with so many titles, each so long: a question names two and counts the rest.
const (
	maxUnsavedTitles = 64
	maxUnsavedTitle  = 256
)

// GuardUnsaved has a window that holds unsaved changes ask before it closes. It returns the titles that the windows hold, which the end of the
// host would lose. ask says whether the window may close, and is called from a goroutine of its own.
func GuardUnsaved(s *Service, ask func(window string, unsaved []UnsavedTab) bool) func() []UnsavedTab {
	s.mu.Lock()
	s.askDiscard = ask
	s.mu.Unlock()
	return s.unsaved
}

// SetUnsaved says which tabs of the named window hold unsaved changes, by their titles. An empty list says that none does.
func (s *Service) SetUnsaved(ctx context.Context, name string, tabs []UnsavedTab) error {
	name, err := stateWindow(ctx, name, browserWindow)
	if err != nil {
		return err
	}
	held := slices.Clone(tabs[:min(len(tabs), maxUnsavedTitles)])
	for i, tab := range held {
		if len(tab.Title) > maxUnsavedTitle {
			held[i].Title = strings.ToValidUTF8(tab.Title[:maxUnsavedTitle], "")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	if !ok {
		return nil // It closed while it said so.
	}
	entry.unsaved = held
	return nil
}

// unsaved is what every window holds, each tab's id made one of the host by the name of its window.
func (s *Service) unsaved() []UnsavedTab {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tabs []UnsavedTab
	for _, name := range s.registry.creationOrder {
		for _, tab := range s.registry.entries[name].unsaved {
			tabs = append(tabs, UnsavedTab{ID: name + "/" + tab.ID, Title: tab.Title})
		}
	}
	return tabs
}

// keeps says whether a close of the window would be held. It asks nothing.
func (s *Service) keeps(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.keptLocked(name)
	return ok
}

func (s *Service) keptLocked(name string) (*windowEntry, bool) {
	entry, ok := s.registry.get(name)
	if !ok || s.shuttingDown || s.askDiscard == nil || len(entry.unsaved) == 0 || slices.Equal(entry.unsaved, entry.discard) {
		return nil, false
	}
	return entry, true
}

// holdClose says that a close of the window is held, for the person is asked about it. It is called on the UI thread, so it asks from a goroutine.
// A yes is about the tabs that its question named: the close that follows is held again if the window holds others by then.
func (s *Service) holdClose(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.keptLocked(name)
	if !ok {
		return false
	}
	ask, asked, native := s.askDiscard, slices.Clone(entry.unsaved), entry.native
	go func() {
		if !ask(name, asked) {
			return
		}
		s.mu.Lock()
		entry.discard = asked
		s.mu.Unlock()
		native.Close()
	}()
	return true
}
