package organization

import (
	"slices"
	"time"
)

// Rows are what a plugin still keeps itself of what a person said of its connections. They are laid over a snapshot to be shown: none of them is stored, none has a
// thing, and nothing here changes them.
type Rows struct {
	Words []Word
	// Marks are by the plugin's id of the connection. The favourites are apart: a plugin keeps them as one list in order.
	Marks map[string]Marks
	// Tags are the tags of each connection as the plugin has them, for the rules of its folders: two of them can be one to the host.
	Tags       map[string][]string
	Favourites []string
	// Folders are in the order in which they are shown.
	Folders []KeptFolder
	// Opened is when each connection was opened last.
	Opened map[string]time.Time
}

// KeptFolder is a folder of a plugin and the connections that were put into it by hand, in their order.
type KeptFolder struct {
	Group
	Members []string
}

// Report says for each kind of what a plugin keeps how much was read, and what became of it. The counts add up: Read is Taken and all that is Left. It holds nothing that a
// person typed.
type Report []Kind

// Kind is one kind of what a plugin keeps.
type Kind struct {
	Name        string
	Read, Taken int
	Left        []Left
	// Refused says why the whole document was not read, and then nothing of it is counted.
	Refused string
}

// Left is what was read and not taken: why, and how many.
type Left struct {
	Why   string
	Count int
}

// WhyTwice is why the second one of two that are the same is left. Nobody misses it.
const WhyTwice = "there twice"

// The kinds of a report that Home shows something of.
const (
	KindFolders    = "folders"
	KindMembers    = "members"
	KindCards      = "cards"
	KindFavourites = "favourites"
)

// Lay lays the rows of a plugin over what is shown, in the place of those that were laid before. What is stored of the connections of that plugin is not shown from
// then on: the plugin alone says it.
func (s *Service) Lay(plugin string, rows Rows, report Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.learn(func(k *known) {
		k.laid[plugin] = laid{rows, report, slices.ContainsFunc(rows.Folders, func(folder KeptFolder) bool { return folder.Rule.Set })}
	})
	s.noteWords(plugin)
}

type laid struct {
	Rows
	report Report
	// ruled says that one of the folders has a rule.
	ruled bool
}

// Shows has shows asked how the windows show the connections of a plugin now, for the rules of its folders. It answers from memory. ShownAgain is told of each change of what it answers.
func (s *Service) Shows(shows func(plugin string) []Shown) {
	s.deriving.Lock()
	defer s.deriving.Unlock()
	s.shows = shows
}

// ShownAgain notes that the windows show something else of the connections of a plugin. It changes memory only and waits for nothing.
func (s *Service) ShownAgain(plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.around.Load()
	if !was.laid[plugin].ruled {
		return
	}
	next := *was // Nothing of it is new that the cache holds.
	s.around.Store(&next)
	s.stir()
}
