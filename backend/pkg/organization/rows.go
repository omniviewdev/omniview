package organization

import "time"

// Rows are what a plugin still keeps itself of what a person said of its connections. They are laid over a snapshot to be shown: none of them is stored, none has a
// thing, and nothing here changes them.
type Rows struct {
	Words []Word
	// Marks are by the plugin's id of the connection. The favourites are apart: a plugin keeps them as one list in order.
	Marks      map[string]Marks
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
	s.learn(func(k *known) { k.laid[plugin] = laid{rows, report} })
	s.noteWords(plugin)
}

type laid struct {
	Rows
	report Report
}
