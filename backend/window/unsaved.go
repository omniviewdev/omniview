package window

import (
	"context"
	"slices"
	"strings"
)

// A window says which of its tabs hold unsaved changes. A close of a window that holds some is held until the person has said yes to losing
// them, and the end of the host asks about those of every window.

// A window's word is held with so many titles, each so long: a question names two and counts the rest.
const (
	maxUnsavedTitles = 64
	maxUnsavedTitle  = 256
)

// GuardUnsaved has a window that holds unsaved changes ask before it closes. It returns the titles that the windows hold, which the end of the
// host would lose. ask says whether the window may close, and is called from a goroutine of its own.
func GuardUnsaved(s *Service, ask func(window string, unsaved []string) bool) func() []string {
	s.mu.Lock()
	s.askDiscard = ask
	s.mu.Unlock()
	return s.unsaved
}

// SetUnsaved says which tabs of the named window hold unsaved changes, by their titles. An empty list says that none does.
func (s *Service) SetUnsaved(ctx context.Context, name string, titles []string) error {
	name, err := stateWindow(ctx, name, browserWindow)
	if err != nil {
		return err
	}
	held := slices.Clone(titles[:min(len(titles), maxUnsavedTitles)])
	for i, title := range held {
		if len(title) > maxUnsavedTitle {
			held[i] = strings.ToValidUTF8(title[:maxUnsavedTitle], "")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	if !ok {
		return nil // It closed while it said so.
	}
	entry.unsaved, entry.discard = held, false
	return nil
}

func (s *Service) unsaved() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var titles []string
	for _, name := range s.registry.creationOrder {
		titles = append(titles, s.registry.entries[name].unsaved...)
	}
	return titles
}

// holdClose says that a close of the window is held, for the person is asked about it. It is called on the UI thread, so it asks from a goroutine.
func (s *Service) holdClose(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	if !ok || s.shuttingDown || s.askDiscard == nil || entry.discard || len(entry.unsaved) == 0 {
		return false
	}
	ask, titles, native := s.askDiscard, slices.Clone(entry.unsaved), entry.native
	go func() {
		if !ask(name, titles) {
			return
		}
		s.mu.Lock()
		entry.discard = true
		s.mu.Unlock()
		native.Close()
	}()
	return true
}
