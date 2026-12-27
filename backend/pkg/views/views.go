// Package views holds the view files of running plugins that were admitted, and what was refused of the others, for the
// windows to draw from.
//
// A view file is the Overview of one type of object, written as data (`omniview.view/v1`, the SDK's `pkg/view`, the
// contract's `host/view-document@1`). The host reads no catalog of types: a view of a type that nothing serves waits
// here, and a window draws it where its connection's catalog has the type, in one of the representations it names.
package views

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/omniviewdev/plugin-sdk/pkg/view"
)

// ChangedEvent says that the views changed. It carries the revision and nothing of a view: every window and socket hears
// it, and a window asks for the views.
const ChangedEvent = "views:changed"

// View is an admitted view file.
type View struct {
	// Plugin ships the file.
	Plugin string `json:"plugin"`
	// Provider owns the type.
	Provider        string         `json:"provider"`
	Type            string         `json:"type"`
	Representations []string       `json:"representations,omitempty"`
	Sections        []view.Section `json:"sections"`
}

// Refusal is one problem of a view file: the file is not drawn, or, where a later version's word is all that is wrong
// with a section, it is drawn without that section (docs/contract/views.md).
type Refusal struct {
	Plugin string `json:"plugin"`
	// File is the path of the file in the plugin, as its manifest names it. It is empty for the line that counts the
	// problems that are not listed.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// Path is the place in the file, as an RFC 6901 pointer.
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// Listing is every admitted view of the plugins that run, and every problem of their files.
type Listing struct {
	// Revision rises with each change, so that a late answer is not taken for a newer one.
	Revision uint64    `json:"revision"`
	Views    []View    `json:"views"`
	Refused  []Refusal `json:"refused"`
	// Pending are the plugins that run and whose view files are not read yet: a window waits for theirs, and does not
	// take what is not listed for none.
	Pending []string `json:"pending"`
}

// Set is what one plugin ships.
type Set struct {
	Views   []View
	Refused []Refusal
}

// File is one view file of a plugin as the host read it.
type File struct {
	Name string
	Data []byte
	// Unread says why the file was not read. Its Data is then not looked at.
	Unread string
}

const maxFileNameBytes = 128

// Admit checks the view files of one plugin. A bad file costs only itself.
func Admit(plugin string, files []File) Set {
	var set Set
	read := make([]view.File, 0, len(files))
	for _, file := range files {
		if file.Unread != "" {
			set.Refused = append(set.Refused, Refusal{
				Plugin: plugin, File: named(file.Name), Line: 0, Path: "", Message: file.Unread, Hint: "",
			})
			continue
		}
		read = append(read, view.File{Name: file.Name, Data: file.Data})
	}
	results, issues := view.Check(plugin, read)
	// The files that are drawn without a section. An issue is LeftOut by its section alone, also in a file that another
	// fault refuses.
	partly := map[string]bool{}
	for i, result := range results {
		if result.Drawn && !result.OK && !foreign(plugin, result.View) {
			partly[read[i].Name] = true
		}
	}
	for _, issue := range issues {
		message := shown(issue.Message)
		if partly[issue.File] {
			message += " The section is left out."
		}
		set.Refused = append(set.Refused, Refusal{
			// Some sentences name a file.
			Plugin: plugin, File: named(issue.File), Line: issue.Line, Path: issue.Path,
			Message: message, Hint: shown(issue.Hint),
		})
	}
	for i, result := range results {
		if !result.Drawn {
			continue
		}
		admitted := result.View
		// A view of another plugin's type is a later step: it needs the rules of what may be lent.
		if foreign(plugin, admitted) {
			set.Refused = append(set.Refused, Refusal{
				Plugin: plugin, File: named(read[i].Name), Line: 0, Path: "/provider",
				Message: "This Omniview draws a view only for a type of the plugin's own.",
				Hint:    "Leave the file out until Omniview draws views of other plugins' types.",
			})
			continue
		}
		set.Views = append(set.Views, View{
			Plugin: plugin, Provider: plugin, Type: admitted.Type,
			Representations: admitted.Representations, Sections: admitted.Sections,
		})
	}
	return set
}

// foreign says whether a view is of a type that another plugin provides.
func foreign(plugin string, of view.View) bool {
	return of.Provider != "" && of.Provider != plugin
}

// named is the name of a file as it may be shown, cut where it is very long.
func named(file string) string {
	if len(file) > maxFileNameBytes {
		file = strings.ToValidUTF8(file[:maxFileNameBytes], "")
	}
	return shown(file)
}

// shown is text with no character that reorders or hides what is drawn around it.
func shown(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
}

// Store holds the set of each plugin that runs. The zero value holds none.
type Store struct {
	mu       sync.RWMutex
	sets     map[string]Set
	pending  map[string]bool
	revision uint64
}

// Await says that a plugin runs and that its files are still to be read, until its set is put or removed. It returns the
// revision, and whether anything changed.
func (s *Store) Await(plugin string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[plugin] {
		return s.revision, false
	}
	if s.pending == nil {
		s.pending = make(map[string]bool)
	}
	s.pending[plugin] = true
	s.revision++
	return s.revision, true
}

// Put replaces the set of a plugin. It returns the revision, and whether anything changed.
func (s *Store) Put(plugin string, set Set) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	awaited := s.pending[plugin]
	delete(s.pending, plugin)
	if !awaited && reflect.DeepEqual(s.sets[plugin], set) {
		return s.revision, false
	}
	if len(set.Views) == 0 && len(set.Refused) == 0 {
		delete(s.sets, plugin)
	} else {
		if s.sets == nil {
			s.sets = make(map[string]Set)
		}
		s.sets[plugin] = set
	}
	s.revision++
	return s.revision, true
}

// Remove withdraws the set of a plugin. It returns the revision, and whether anything changed.
func (s *Store) Remove(plugin string) (uint64, bool) {
	return s.Put(plugin, Set{Views: nil, Refused: nil})
}

// List answers every view and every refusal, the views by provider, type and plugin, the refusals by plugin and, within
// one, in the order of its check, and the plugins that are awaited. The views and what they hold are read, never written
// to.
func (s *Store) List() Listing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	listing := Listing{Revision: s.revision, Views: []View{}, Refused: []Refusal{}, Pending: []string{}}
	for plugin := range s.pending {
		listing.Pending = append(listing.Pending, plugin)
	}
	slices.Sort(listing.Pending)
	plugins := make([]string, 0, len(s.sets))
	for plugin := range s.sets {
		plugins = append(plugins, plugin)
	}
	slices.Sort(plugins)
	for _, plugin := range plugins {
		listing.Views = append(listing.Views, s.sets[plugin].Views...)
		listing.Refused = append(listing.Refused, s.sets[plugin].Refused...)
	}
	slices.SortStableFunc(listing.Views, func(a, b View) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Plugin, b.Plugin))
	})
	return listing
}
