package organization

import (
	"maps"
	"slices"
	"time"
)

// Rows are what a plugin still keeps itself of what a person said of its connections. They are laid over a snapshot to be shown: none of them is stored, none has a
// thing, and nothing here changes them.
type Rows struct {
	Words []Word
	// Marks are by the plugin's id of the connection. The favourites are apart: a plugin keeps them as one list in order.
	Marks map[string]Marks
	// Unreadable are the connections whose cards are there and cannot be read.
	Unreadable []string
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
		next := laid{Rows: rows, report: report, stale: slices.ContainsFunc(report, func(of Kind) bool { return of.Name == KindCards && of.Refused != "" })}
		// What cannot be read is not gone: a mark of production goes with a read that has none, and with nothing else.
		if was, there := k.laid[plugin]; there && next.stale {
			next.Marks, next.Words = was.Marks, was.Words
		} else if there {
			next.keepUnreadable(&was)
		}
		k.laid[plugin] = next
	})
	s.noteWords(plugin)
}

type laid struct {
	Rows
	report Report
	// stale says that the cards could not be read: the marks are those of the last time that they could.
	stale bool
}

// keepUnreadable keeps what was read last of the cards that cannot be read now, with their words.
func (l *laid) keepUnreadable(was *laid) {
	marks, words := maps.Clone(l.Marks), slices.Clone(l.Words)
	for _, key := range l.Unreadable {
		last, there := was.Marks[key]
		if !there {
			continue
		}
		if marks == nil {
			marks = map[string]Marks{}
		}
		marks[key] = last
		same := func(one Word) bool { return one.ID == last.Environment.Value }
		if at := slices.IndexFunc(was.Words, same); at >= 0 && !slices.ContainsFunc(words, same) {
			words = append(words, was.Words[at])
		}
	}
	l.Marks, l.Words = marks, words
}

// says is what a plugin that keeps the cards of its connections says of the environment of one.
func (k *known) says(key AddressKey, address Address) *KeptWord {
	of, read := k.laid[key.Plugin]
	out := &KeptWord{Word: "", Production: nil, Doubt: "", Unread: !read || of.stale || slices.Contains(of.Unreadable, key.Connection)}
	environment := of.Marks[key.Connection].Environment
	if !environment.Set {
		return out
	}
	if at := slices.IndexFunc(of.Words, func(one Word) bool { return one.ID == environment.Value }); at >= 0 {
		word := of.Words[at].shown()
		out.Word, out.Production = word.label, word.production
	}
	out.Doubt = address.doubtOfWord()
	return out
}

// shown is a word as it is told. One of a plugin's own is one that nobody classified.
func (w *Word) shown() shownWord {
	out := shownWord{label: shortWord(w.Label), production: nil}
	if _, usual := standardWord(w.ID); usual {
		out.production = new(w.Production)
	}
	return out
}

// doubtOfWord is the doubt about a word that a plugin keeps: nothing says when it was said but the first time that it was seen.
func (a Address) doubtOfWord() Doubt {
	if a.Word.Rev == 0 {
		return ""
	}
	return a.doubtSince(a.Word.Rev)
}
