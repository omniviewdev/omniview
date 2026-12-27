package window

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A window says what it holds unsaved: its tabs with unsaved changes, and beside them what is typed in a dialog or a form on no tab, each under an
// id of its own. A close of a window that holds some is held until the person has said yes to losing them, and the end of the host asks about
// those of every window.

// UnsavedTab is a tab of a window that holds unsaved changes: the id the window knows it by, and its title.
type UnsavedTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Plugin is the plugin whose page holds the changes: the end of its process drops them.
	Plugin string `json:"plugin,omitempty"`
	// Owner is the plugin of the page that a form of another plugin is on: its end takes the page, and the form with it.
	Owner string `json:"owner,omitempty"`
	// Kept is text that the window keeps for a plugin: an end after which the plugin runs again does not lose it.
	Kept bool `json:"kept,omitempty"`
	// Stays is text that the window holds for a plugin's load, so that a new load of the page's plugin, another, does not lose it.
	Stays bool `json:"stays,omitempty"`
}

// A window's word is held with so many tabs, so many of them with their titles, each so long: a question names the titled ones and counts the rest.
const (
	maxUnsavedTabs   = 4096
	maxUnsavedTitles = 64
	maxUnsavedTitle  = 256
)

// Called is what a person is told the window of this name is, at the start of a sentence. A window that has no name of its
// own is told by the title of its tab in front, as far as the window has saved it.
func Called(s *Service, name string) string {
	switch name {
	case MainWindowName:
		return "Omniview’s main window"
	case SettingsWindowName:
		return "The Settings window"
	case ReportWindowName:
		return "The report window"
	}
	s.mu.Lock()
	var saved string
	if entry, ok := s.registry.get(name); ok {
		saved = entry.states[sessionSlot]
	}
	s.mu.Unlock()
	if title := frontTitle(saved); title != "" {
		return "The window with “" + title + "”"
	}
	return "Another Omniview window"
}

// sessionSlot is the slot of a window that holds its session (ui-next, shell/session).
const sessionSlot = "session"

// maxCalledTitle is the most characters of a tab's title that name its window.
const maxCalledTitle = 60

// frontTitle is the title of the tab on screen in a saved session, or nothing when the session does not say one.
func frontTitle(session string) string {
	var saved struct {
		Tabs struct {
			Active string `json:"active"`
			Tabs   []struct {
				ID   string `json:"id"`
				Face struct {
					Title string `json:"title"`
				} `json:"face"`
			} `json:"tabs"`
		} `json:"tabs"`
	}
	if json.Unmarshal([]byte(session), &saved) != nil {
		return ""
	}
	for _, tab := range saved.Tabs.Tabs {
		if tab.ID != saved.Tabs.Active {
			continue
		}
		// A plugin words the title: nothing in it may break the line or turn the words around.
		clean := apperror.CleanDisplayText(tab.Face.Title)
		if title := []rune(clean); len(title) > maxCalledTitle {
			return string(title[:maxCalledTitle]) + "…"
		}
		return clean
	}
	return ""
}

// UnsavedNames names what these tabs held in one line, those with no title counted: "Unsaved: web, api and 2 more".
func UnsavedNames(tabs []UnsavedTab) string {
	named := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		if tab.Title != "" {
			named = append(named, tab.Title)
		}
	}
	line := "Unsaved: " + strings.Join(named, ", ")
	switch more := len(tabs) - len(named); {
	case more == 0:
	case len(named) == 0:
		line += "changes in " + strconv.Itoa(more) + " places"
	default:
		line += " and " + strconv.Itoa(more) + " more"
	}
	return line
}

// DropUnsaved lets go of what the named window held unsaved, for the page that held it is gone, and answers what that was.
// It is the host's to say, so it is no method that a page could call.
func DropUnsaved(s *Service, name string) []UnsavedTab {
	s.mu.Lock()
	entry, ok := s.registry.get(name)
	if !ok || len(entry.unsaved) == 0 {
		s.mu.Unlock()
		return nil
	}
	lost, changed := entry.unsaved, s.unsavedChanged
	entry.unsaved, entry.leaving = nil, false
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return lost
}

// GuardUnsaved has a window that holds unsaved changes ask before it closes. It returns what every window holds, which the end of the host would
// lose. ask is one attempt at a close: it reads what the window holds, as often as it needs, and says whether the window may close. It is called
// from a goroutine of its own.
func GuardUnsaved(s *Service, ask func(window string, unsaved func() []UnsavedTab) (bool, error)) func() []UnsavedTab {
	s.mu.Lock()
	s.askDiscard = ask
	s.mu.Unlock()
	return s.unsaved
}

// bounded is a copy of what a window says, no longer than a question takes.
func bounded(tabs []UnsavedTab) []UnsavedTab {
	held := slices.Clone(tabs[:min(len(tabs), maxUnsavedTabs)])
	for i, tab := range held {
		if len(tab.Plugin) > maxUnsavedTitle {
			held[i].Plugin = "" // No plugin has an id that long.
		}
		if len(tab.Owner) > maxUnsavedTitle {
			held[i].Owner = ""
		}
		switch {
		case i >= maxUnsavedTitles:
			held[i].Title = ""
		case len(tab.Title) > maxUnsavedTitle:
			held[i].Title = strings.ToValidUTF8(tab.Title[:maxUnsavedTitle], "")
		}
	}
	return held
}

// DraftsAgreed tells the windows which drafts a person has agreed to lose, by the ids that GuardUnsaved answers them under. A window that draws
// them away says nothing more of them. It is the host's to say, so it is no method that a page could call.
func DraftsAgreed(s *Service, ids []string) {
	s.emitter.emit(EventDraftsAgreed, DraftsAgreedEvent{IDs: ids})
}

// WatchUnsaved has changed called, with no lock held, whenever what the windows hold unsaved may have changed.
func WatchUnsaved(s *Service, changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsavedChanged = changed
}

// SetUnsaved says which tabs of the named window hold unsaved changes, by their titles. An empty list says that none does.
func (s *Service) SetUnsaved(ctx context.Context, name string, tabs []UnsavedTab) error {
	name, err := stateWindow(ctx, name, browserWindow)
	if err != nil {
		return err
	}
	held := bounded(tabs)
	s.mu.Lock()
	// Deferred before the unlock, so told after it.
	defer func(changed func()) {
		if changed != nil {
			changed()
		}
	}(s.unsavedChanged)
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	if !ok {
		return nil // It closed while it said so.
	}
	// A tab that the yes to the close was not about: the close is asked about again.
	if entry.leaving && slices.ContainsFunc(held, func(tab UnsavedTab) bool {
		return !slices.ContainsFunc(entry.unsaved, func(known UnsavedTab) bool { return known.ID == tab.ID })
	}) {
		entry.leaving = false
	}
	entry.unsaved = held
	return nil
}

// ConfirmDiscard asks in the app's question window whether the unsaved changes of these tabs of the named window may be lost, for a close of them
// in the page: the same question as a close of the window. A host that has no window to ask in says no; one whose window could not be opened says so
// with an error, and the page asks itself.
func (s *Service) ConfirmDiscard(ctx context.Context, name string, tabs []UnsavedTab) (bool, error) {
	name, err := stateWindow(ctx, name, browserWindow)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	ask := s.askDiscard
	_, open := s.registry.get(name)
	s.mu.Unlock()
	if ask == nil || !open || len(tabs) == 0 {
		return false, nil
	}
	held := bounded(tabs)
	return ask(name, func() []UnsavedTab { return held })
}

// unsaved is what every window holds, each tab's id made one of the host by the name of its window.
func (s *Service) unsaved() []UnsavedTab {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tabs []UnsavedTab
	for _, name := range s.registry.creationOrder {
		for _, tab := range s.registry.entries[name].unsaved {
			tab.ID = name + "/" + tab.ID
			tabs = append(tabs, tab)
		}
	}
	return tabs
}

// keeps says whether a close of the window would be held, for a question of its own or as a quit that can be taken back. It asks nothing.
func (s *Service) keeps(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	return ok && (s.keptLocked(entry) || s.quitsLocked(name))
}

func (s *Service) keptLocked(entry *windowEntry) bool {
	return !s.shuttingDown && s.askDiscard != nil && !entry.leaving && len(entry.unsaved) != 0
}

// holdClose says that a close of the window is held, for the person is asked about it. It is called on the UI thread, so it asks from a goroutine.
func (s *Service) holdClose(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(name)
	if !ok || !s.keptLocked(entry) {
		return false
	}
	entry.shut = false // It stays.
	ask, native := s.askDiscard, entry.native
	read := func() []UnsavedTab {
		s.mu.Lock()
		defer s.mu.Unlock()
		return slices.Clone(entry.unsaved)
	}
	go func() {
		// A window that could not be asked about stays open.
		if yes, err := ask(name, read); err != nil || !yes {
			return
		}
		s.mu.Lock()
		entry.leaving = true
		s.mu.Unlock()
		native.Close()
	}()
	return true
}
