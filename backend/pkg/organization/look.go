package organization

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode/utf8"
)

// By is what the connections of Home are grouped by.
type By string

const (
	ByFolder By = "folder"
	ByApp    By = "app"
	// ByEnvironment is by what the person said, and the two others by what a plugin says of where its connections are.
	ByEnvironment By = "environment"
	ByAccount     By = "account"
	ByRegion      By = "region"
	// ByNone: one list without headings.
	ByNone By = "none"
)

// The headings of Home, as a person folds them. That of a folder is headingFolder and its key, and that of an app headingApp and its plugin.
const (
	HeadingFavourites = "favorites"
	// HeadingLoose is of the connections that are in no folder.
	HeadingLoose  = "loose"
	headingFolder = "folder:"
	headingApp    = "app:"
)

const (
	// fewConnections need no heading, as long as there is no folder, and with more than openConnections the headings are closed before a person said something of them.
	fewConnections  = 6
	openConnections = 30
	// mostOf is the share, in hundredths, above which a heading holds most of the connections. It is open then, or there is nothing to see.
	mostOf = 60
	// maxFolds is how many headings are remembered beyond those that are there: a limit takes nothing from a person that they can still see.
	maxFolds = 512
	// maxSaidFolds is far more headings than there can be.
	maxSaidFolds = 1 << 16
	// maxHeadingBytes is what the longest key of a folder that a plugin keeps takes.
	maxHeadingBytes = 1024
)

const errLook RefusalError = "Home cannot look like that."

// Look is what a person chose of how Home is shown: what it is grouped by, and which headings are closed or open. What it does not name stays.
type Look struct {
	By    By     `json:"by,omitempty"`
	Folds []Fold `json:"folds,omitempty"`
}

// look is what was chosen. by may be the word of a later build: it reads as no choice, and stays.
type look struct {
	by    By
	folds []Fold // the one used last first, each heading once
	// worked is how Home looked by itself when every plugin had said what it has: a start shows that until they have again.
	worked worked
}

// worked is a look that no person chose: what the connections are grouped by, and each heading there was with whether it is closed.
type worked struct {
	by    By
	folds []Fold
}

// Fold is a heading that a person closed, or opened.
type Fold struct {
	Heading string `json:"heading"`
	Closed  bool   `json:"closed"`
}

func heading(id string) bool {
	if len(id) > maxHeadingBytes || !utf8.ValidString(id) {
		return false
	}
	folder, isFolder := strings.CutPrefix(id, headingFolder)
	plugin, isApp := strings.CutPrefix(id, headingApp)
	return id == HeadingFavourites || id == HeadingLoose || isFolder && folder != "" || isApp && plugin != "" || sortedHeading(id)
}

// SetLook keeps how a person wants Home to look, for all windows. It changes nothing that they organized, so there is no undo, and like all that the cache holds it may be lost.
func (s *Service) SetLook(ctx context.Context, of Look) error {
	if _, err := actorOf(ctx); err != nil {
		return err
	}
	if of.By != "" && !of.By.known() || len(of.Folds) > maxSaidFolds || slices.ContainsFunc(of.Folds, func(f Fold) bool { return !heading(f.Heading) }) {
		return errLook
	}
	home := s.Home()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	was := s.around.Load().look
	next := look{worked: was.worked, by: cmp.Or(of.By, was.by), folds: make([]Fold, 0, len(of.Folds)+len(was.folds))}
	named := map[string]bool{}
	for _, one := range slices.Concat(of.Folds, was.folds) {
		if !named[one.Heading] {
			named[one.Heading], next.folds = true, append(next.folds, one)
		}
	}
	next.folds = home.remembered(next.folds)
	changed := next.by != was.by || !slices.Equal(next.folds, was.folds)
	if changed {
		s.learn(func(k *known) { k.look = next })
	}
	return nil
}

// remembered are the folds that are kept: of every heading that is there, and as many others as there is room for, folders before the rest. A folder that a plugin has not said again may still be there.
func (h *Home) remembered(folds []Fold) []Fold {
	if len(folds) <= maxFolds {
		return folds
	}
	there := map[string]bool{HeadingFavourites: true, HeadingLoose: true}
	for i := range h.Folders {
		there[headingFolder+h.Folders[i].Key] = true
	}
	for i := range h.Apps {
		there[headingApp+h.Apps[i].Plugin] = true
	}
	for i := range h.Headings {
		there[h.Headings[i].ID] = true
	}
	room := maxFolds
	for _, foldersOnly := range []bool{true, false} {
		for _, one := range folds {
			if room > 0 && !there[one.Heading] && (!foldersOnly || strings.HasPrefix(one.Heading, headingFolder)) {
				there[one.Heading], room = true, room-1
			}
		}
	}
	return slices.DeleteFunc(folds, func(one Fold) bool { return !there[one.Heading] })
}

// loose has the connections that are in no folder that is shown, app by app.
func (m *making) loose() {
	filed := map[int]bool{}
	for i := range m.Folders {
		for _, at := range m.Folders[i].Rows {
			filed[at] = true
		}
	}
	m.Loose.Rows = []int{}
	for i := range m.Apps {
		for _, at := range m.Apps[i].Rows {
			if !filed[at] {
				m.Loose.Rows = append(m.Loose.Rows, at)
			}
		}
		m.Loose.Waiting += m.Apps[i].Waiting
		m.Loose.Unlisted += m.Apps[i].Unlisted
	}
}

// looks says what the connections are grouped by, and which headings are closed: as the person said, and before that as many as there are ask for.
func (m *making) looks() {
	m.worked = m.work()
	m.By = m.worked.by
	if by := m.known.look.by; by.known() {
		m.Look.By, m.By = by, by
	}
	m.offers()
	said := make(map[string]Fold, len(m.known.look.folds))
	for _, one := range m.known.look.folds {
		said[one.Heading] = one
	}
	for i, one := range m.headings() {
		one.of.Closed = m.worked.folds[i].Closed
		if fold, there := said[one.id]; there {
			one.of.Closed = fold.Closed
			m.Look.Folds = append(m.Look.Folds, fold)
		}
	}
}

// known says that it is not the word of a later build.
func (b By) known() bool { return b == ByFolder || b == ByApp || b == ByNone || b.sorts() }

func (l *Look) weight() int {
	out := 0
	for _, one := range l.Folds {
		out += len(one.Heading)
	}
	return out
}

// headed is a heading, and what stands in it.
type headed struct {
	id string
	of *Shelf
}

func (m *making) headings() []headed {
	out := []headed{{HeadingFavourites, &m.Favourites}, {HeadingLoose, &m.Loose}}
	for i := range m.Folders {
		out = append(out, headed{headingFolder + m.Folders[i].Key, &m.Folders[i].Shelf})
	}
	for i := range m.Apps {
		out = append(out, headed{headingApp + m.Apps[i].Plugin, &m.Apps[i].Shelf})
	}
	for i := range m.Headings {
		out = append(out, headed{m.Headings[i].ID, &m.Headings[i].Shelf})
	}
	return out
}

// work is how Home looks before a person said something of it. While plugins are to say what they have, it is as it was when they all had, but for the first folder that the person makes.
func (m *making) work() worked {
	total := 0
	for i := range m.Apps {
		total += len(m.Apps[i].Rows)
	}
	was := m.known.look.worked
	isPartial := was.by.known() && !m.known.told(m.Keepers)
	before := make(map[string]bool, len(was.folds))
	if isPartial {
		for _, one := range was.folds {
			before[one.Heading] = one.Closed
		}
	}
	headings := m.headings()
	out := worked{by: ByNone, folds: make([]Fold, len(headings))}
	switch {
	case isPartial && !slices.ContainsFunc(m.Folders, func(one Folder) bool { return one.Keeper == "" }):
		out.by = was.by
	case len(m.Folders) != 0:
		out.by = ByFolder
	case total > fewConnections:
		out.by = ByApp
	}
	for i, one := range headings {
		closed, there := before[one.id]
		switch rows := len(one.of.Rows); {
		case there:
		case one.id == HeadingFavourites:
		case isPartial:
			closed = rows > openConnections
		default:
			closed = total > openConnections && rows*100 <= total*mostOf
		}
		out.folds[i] = Fold{Heading: one.id, Closed: closed}
	}
	return out
}

// told says that every plugin has said what it has, or is not about to. keepers are those that say folders too.
func (k *known) told(keepers []string) bool {
	if !k.settled {
		return false
	}
	for plugin := range k.apps {
		_, laid := k.laid[plugin]
		switch stands := k.stands(plugin); {
		case stands == PlaceStarting || stands == PlaceReading:
			return false
		case stands == PlaceListed && !laid && slices.Contains(keepers, plugin):
			return false
		}
	}
	return true
}
