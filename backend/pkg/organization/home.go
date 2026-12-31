package organization

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// shownRecents is how many of the connections that were opened last Home shows.
const shownRecents = 5

// Home is what the first page of the app shows, made of one snapshot and of what the host knows of the connections. It is shared: nobody writes to it. Each connection
// is one row, however many blocks name it, and the blocks hold the places of their rows in Rows.
type Home struct {
	Version Version
	// Asks need an answer of the person.
	Asks       []Ask
	Favourites Shelf
	// Folders are those that have a place, in their order.
	Folders []Folder
	// Loose are the connections that are in no folder.
	Loose Shelf
	// Headings are those of the connections by environment, account and region, in their order.
	Headings []Heading
	// Offers are what the connections can be grouped by beside folders and apps.
	Offers []By
	// By is what the connections are grouped by.
	By By
	// Look is what a person chose of it, and worked how it looks without that.
	Look   Look
	worked worked
	// Recents are those opened last.
	Recents Shelf
	// Apps are the plugins that have connections, by id: a window has them in the order of its rail.
	Apps []App
	// Unread is what a plugin keeps itself and could not be read.
	Unread []Unread
	// Keepers are the plugins that keep what is said of their connections themselves: nothing is changed of those here.
	Keepers []string
	// Last is what the next undo takes back, nil for nothing.
	Last *Last
	Rows []Row
}

// Row is one connection.
type Row struct {
	// ID is empty for a connection of which nothing is stored, and for each of a plugin that keeps the cards of its connections itself: such a row cannot be changed here.
	ID     ThingID `json:"id,omitempty"`
	Plugin string  `json:"plugin"`
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	// Word is the word of its environment. It is a label: nothing asks or blocks because of it.
	Word string `json:"word,omitempty"`
	// Whole is all of the word, where Word is cut: what it is compared and found by.
	Whole string `json:"whole,omitempty"`
	// Production says whether the word counts as production, and is absent where nobody said so.
	Production *bool `json:"production,omitempty"`
	// Unread says that the plugin that keeps the word cannot say it now: it is the one that was read last, or there is none.
	Unread bool `json:"unread,omitempty"`
	// Doubt says that the word may not be of the system that the connection reaches now.
	Doubt Doubt `json:"doubt,omitempty"`
	Place Place `json:"place"`
	// AsOf is when it was listed last, when it is not now.
	AsOf time.Time `json:"asOf,omitzero"`
	// Opened is when a person opened it last, zero for never and for longer ago than anybody noted.
	Opened time.Time `json:"opened,omitzero"`
	// Tags are the words that the person gave it.
	Tags []string `json:"tags,omitempty"`
	// Provider, Account and Region are where it is, as its plugin says.
	Provider string `json:"provider,omitempty"`
	Account  string `json:"account,omitempty"`
	Region   string `json:"region,omitempty"`
}

// Place says where a connection stands with its plugin.
type Place string

const (
	// PlaceListed: its plugin lists it.
	PlaceListed Place = "listed"
	// PlaceStarting: its plugin listed nothing yet in this run.
	PlaceStarting Place = "starting"
	// PlaceNotListed: its plugin lists others, and it is not among them.
	PlaceNotListed Place = "notListed"
	// PlaceTurnedOff: a person turned its plugin off.
	PlaceTurnedOff Place = "turnedOff"
	// PlaceNotStarted: its plugin is installed and turned on, and nothing starts it.
	PlaceNotStarted Place = "notStarted"
	// PlaceReading: its plugin runs, and has not said its connections yet.
	PlaceReading Place = "reading"
	// PlaceUnreadable: its plugin could not say its connections, or does not run although it should.
	PlaceUnreadable Place = "unreadable"
	// PlaceAppMissing: its plugin is not installed.
	PlaceAppMissing Place = "appMissing"
)

// Shelf is a list of connections. Waiting and Unlisted count those of which no name is known, because their plugin has not listed them yet, or does not. In a folder of the person one that nobody is about to name is a row without a name, so that they can take it out.
type Shelf struct {
	Rows     []int `json:"rows"`
	Waiting  int   `json:"waiting,omitempty"`
	Unlisted int   `json:"unlisted,omitempty"`
	// Closed says that the heading of it is closed.
	Closed bool `json:"closed,omitempty"`
}

// Folder is a folder and its connections: those that were put into it by hand, and those that the rule of a folder adds that a plugin keeps.
type Folder struct {
	Shelf
	Key    string `json:"key"`
	Name   string `json:"name"`
	Colour string `json:"colour,omitempty"`
	Icon   string `json:"icon,omitempty"`
	// Keeper is the plugin that keeps the folder itself. Count is how many connections its own page shows in it, nil where that is not known, Ruled says that a rule adds connections to it, and Rule why the rule of the folder does
	// not say all.
	Keeper string    `json:"keeper,omitempty"`
	Count  *int      `json:"count,omitempty"`
	Ruled  bool      `json:"ruled,omitempty"`
	Rule   RuleState `json:"rule,omitempty"`
	// Parent is the folder that it is shown in, and Noted says that there is a note: Folder reads it.
	Parent string `json:"parent,omitempty"`
	Noted  bool   `json:"noted,omitempty"`
}

// Last is the newest change of the person that is no undo and that no undo took back.
type Last struct {
	Revision uint64 `json:"revision"`
	// Verb is a word of the code, empty when nobody noted what the change did.
	Verb  string `json:"verb,omitempty"`
	Count int    `json:"count,omitempty"`
	// Name is that of the folder, as it is now, or was when it was deleted.
	Name string `json:"name,omitempty"`
	// Plugin, Key and Called are of the connection, when the change was of one alone.
	Plugin string `json:"plugin,omitempty"`
	Key    string `json:"key,omitempty"`
	Called string `json:"called,omitempty"`
}

// App is a plugin and its connections: those that are listed, by name, and then those that are not and that a person marked, which stay until the person puts them away.
type App struct {
	Shelf
	Plugin string `json:"plugin"`
	Name   string `json:"name"`
	// Last is the connection that was opened last, of those that are listed.
	Last string `json:"last,omitempty"`
}

// Ask is a recovery that a person has not confirmed. Noted names it.
type Ask struct {
	State State     `json:"state"`
	AsOf  time.Time `json:"asOf,omitzero"`
	Noted uint64    `json:"noted"`
}

// Unread is a kind of what a plugin keeps. Count is how many of it could not be read, and zero says all of it.
type Unread struct {
	Plugin string `json:"plugin"`
	Kind   string `json:"kind"`
	Count  int    `json:"count,omitempty"`
}

// Home is what Home shows now. It waits for no plugin and no disk, and it is the same value until something in it changes.
func (s *Service) Home() *Home {
	s.deriving.Lock()
	defer s.deriving.Unlock()
	snapshot, k := s.Snapshot(), s.around.Load()
	if s.home != nil && s.homeOf == snapshot && s.homeWith == k {
		return s.home
	}
	now := s.named(k)
	if s.worked.by != "" {
		now.look.worked = s.worked
	}
	next := homeOf(snapshot.doc, now, s.options.Keepers, s.shows, s.now())
	if now.told(s.options.Keepers) {
		s.worked = next.worked
	}
	s.homeOf, s.homeWith = snapshot, k
	if s.home != nil {
		next.Version = s.home.Version
		if reflect.DeepEqual(next, s.home) {
			return s.home
		}
	}
	// An epoch begins with the time of the start, so that no two runs have one in common.
	s.epoch = max(s.epoch+1, uint64(max(s.startedAt.UnixMilli(), 0)))
	next.Version = Version{Revision: snapshot.Revision(), Epoch: s.epoch}
	s.home = next
	return next
}

// making is Home while it is made.
type making struct {
	*Home
	doc   *document
	known *known
	at    map[AddressKey]int
	// unnamed are the rows of connections without a name, which are in the folders of the person alone.
	unnamed map[AddressKey]int
	found   map[AddressKey]spot
	now     time.Time
	// environments has the word that was said of the environment of each row that has one.
	environments map[int]WordID
	// weight is about how much the folders hold, and cut how many of a plugin were too much.
	weight int
	cut    map[string]int
}

// shownWord is a word as a row says it. whole is all of a label that is cut.
type shownWord struct {
	whole      string
	label      string
	production *bool
}

func homeOf(doc *document, k *known, keepers []string, shows func(plugin string) []Shown, now time.Time) *Home {
	m := making{Home: new(Home), doc: doc, known: k, at: map[AddressKey]int{}, unnamed: map[AddressKey]int{}, found: map[AddressKey]spot{}, now: now, environments: map[int]WordID{}, weight: 0, cut: map[string]int{}}
	m.Keepers = keepers
	m.index()
	m.apps()
	m.Favourites = m.shelf(m.favourites(), false)
	m.folders(shows)
	m.loose()
	m.sorted()
	m.recents()
	m.looks()
	m.Last = m.last()
	for _, one := range doc.Recoveries {
		m.Asks = append(m.Asks, Ask{State: one.State, AsOf: one.AsOf, Noted: one.Noted})
	}
	for _, plugin := range slices.Sorted(maps.Keys(k.laid)) {
		m.Unread = append(m.Unread, unreadOf(plugin, k.laid[plugin].report, m.cut[plugin])...)
	}
	return m.Home
}

// index finds what is known of each connection, by its address.
func (m *making) index() {
	for plugin, of := range m.known.apps {
		stands := m.known.stands(plugin)
		for _, one := range of.connections {
			one.at = of.at
			m.found[AddressKey{Plugin: plugin, Connection: one.id}] = spot{one, stands}
		}
		if stands != PlaceAppMissing {
			stands = PlaceNotListed
		}
		for _, one := range of.gone {
			if one.at.IsZero() {
				one.at = of.at
			}
			m.found[AddressKey{Plugin: plugin, Connection: one.id}] = spot{one, stands}
		}
	}
}

type spot struct {
	called
	place Place
}

// isAway says that a person took a connection off Home. One that is listed is there all the same.
func (m *making) isAway(key AddressKey) bool {
	id, there := m.doc.at[key]
	return there && !m.doc.Things[id].PutAway.IsZero() && m.found[key].place != PlaceListed
}

// apps has every connection that is listed, or that an earlier run knew of a plugin that has not listed yet, and every one that is marked.
func (m *making) apps() {
	marked := m.marked()
	plugins := slices.AppendSeq(slices.Collect(maps.Keys(m.known.apps)), maps.Keys(marked))
	slices.Sort(plugins)
	for _, plugin := range slices.Compact(plugins) {
		of := m.known.apps[plugin]
		var keys, others []AddressKey
		if !of.missing {
			keys = keysOf(plugin, idsOf(of.connections))
		}
		m.byName(keys)
		for _, connection := range marked[plugin] {
			key := AddressKey{Plugin: plugin, Connection: connection}
			if one, named := m.found[key]; (!named || one.place == PlaceNotListed || one.place == PlaceAppMissing) && !m.isAway(key) {
				others = append(others, key)
			}
		}
		m.byName(others)
		if len(keys)+len(others) != 0 {
			m.Apps = append(m.Apps, App{Shelf: m.shelf(append(keys, others...), false), Plugin: plugin, Name: cmp.Or(of.name, plugin), Last: ""})
		}
	}
}

func idsOf(connections []called) []string {
	out := make([]string, len(connections))
	for i, one := range connections {
		out[i] = one.id
	}
	return out
}

// byName sorts connections by the names that a person reads.
func (m *making) byName(keys []AddressKey) {
	type sorted struct {
		key          AddressKey
		folded, name string
	}
	all := make([]sorted, len(keys))
	for i, key := range keys {
		name := m.found[key].name
		all[i] = sorted{key: key, folded: textfold.Fold(name), name: name}
	}
	slices.SortFunc(all, func(a, b sorted) int {
		return cmp.Or(cmp.Compare(a.folded, b.folded), cmp.Compare(a.name, b.name), a.key.compare(b.key))
	})
	for i, one := range all {
		keys[i] = one.key
	}
}

// marked are the connections of each plugin of which something is said and that nobody put away.
func (m *making) marked() map[string][]string {
	out := map[string][]string{}
	for key, marks := range m.doc.Marks {
		thing := m.doc.Things[key.ID]
		if _, itself := m.known.laid[thing.Plugin]; key.Source == Person && !itself && thing.PutAway.IsZero() && marks.said() {
			out[thing.Plugin] = append(out[thing.Plugin], thing.Connection)
		}
	}
	for plugin, laid := range m.known.laid {
		all := slices.Clone(laid.Favourites)
		for connection, marks := range laid.Marks {
			if marks.said() {
				all = append(all, connection)
			}
		}
		slices.Sort(all)
		out[plugin] = slices.Compact(all)
	}
	return out
}

func (m *making) add(key AddressKey, one called, place Place) int {
	at := m.row(key, one, place)
	m.at[key] = at
	return at
}

func (m *making) row(key AddressKey, one called, place Place) int {
	row := Row{ID: "", Plugin: key.Plugin, Key: key.Connection, Name: one.name, Word: "", Whole: "", Production: nil, Unread: false, Doubt: "", Place: place, AsOf: time.Time{}, Opened: time.Time{}, Tags: nil, Provider: one.facts.Provider, Account: one.facts.Account, Region: one.facts.Region}
	if place != PlaceListed {
		row.AsOf = one.at
	}
	marks := m.marks(key, &row)
	row.Tags = m.tags(key, &marks)
	m.Rows = append(m.Rows, row)
	at := len(m.Rows) - 1
	if marks.Environment.Set {
		m.environments[at] = marks.Environment.Value
	}
	return at
}

// marks are what is said of a connection: by its plugin alone, when that keeps it itself.
func (m *making) marks(key AddressKey, row *Row) Marks {
	var marks Marks
	if laid, itself := m.known.laid[key.Plugin]; itself || slices.Contains(m.Keepers, key.Plugin) {
		marks = laid.Marks[key.Connection]
		row.says(m.known.says(key, m.doc.Addresses[key]))
		return marks
	}
	id, there := m.doc.at[key]
	if !there {
		return marks
	}
	marks = m.doc.Marks[rowKey[ThingID]{ID: id, Source: Person}]
	row.ID = id
	row.says(m.doc.says(key, marks.Environment))
	return marks
}

func (r *Row) says(environment *KeptWord) {
	r.Word, r.Whole, r.Production, r.Doubt, r.Unread = environment.Word, environment.Whole, environment.Production, environment.Doubt, environment.Unread
}

// says is what a person said of the environment of a connection whose card the host keeps.
func (d *document) says(key AddressKey, environment Field[WordID]) *KeptWord {
	out := &KeptWord{Word: "", Whole: "", Production: nil, Doubt: "", Unread: false}
	if !environment.Set {
		return out
	}
	out.Word, out.Doubt = UnknownWord, d.Addresses[key].doubtSince(environment.Stamp.Said)
	if word := d.wordOf(environment.Value); word.Label != "" {
		out.Word, out.Whole = shortWord(word.Label)
		out.Production = new(word.Production)
	}
	return out
}

// Environment is the word of a connection for its environment, as Home shows it beside its name. It waits for nothing. Where nobody can read
// now whether there is a word, it is the one that says so.
func (s *Service) Environment(plugin, connection string) KeptWord {
	key, doc, known := AddressKey{Plugin: plugin, Connection: connection}, s.Snapshot().doc, s.around.Load()
	said := &KeptWord{Word: "", Whole: "", Production: nil, Doubt: "", Unread: false}
	if _, itself := known.laid[plugin]; itself || s.keeps(plugin) {
		said = known.says(key, doc.Addresses[key])
	} else if id, there := doc.at[key]; there {
		said = doc.says(key, doc.Marks[rowKey[ThingID]{ID: id, Source: Person}].Environment)
	}
	if said.Unread && said.Word == "" {
		said.Word = UnknownWord
	}
	return *said
}

// nameless has the row of a connection without a name, unless its plugin is about to say it. One that never said any is not, once the host has started them all.
func (m *making) nameless(key AddressKey, stands Place) (int, bool) {
	if stands == PlaceStarting || stands == PlaceReading {
		if _, heard := m.known.apps[key.Plugin]; heard || !m.known.settled {
			return 0, false
		}
		stands = PlaceNotListed
	}
	at, there := m.unnamed[key]
	if !there {
		if stands == PlaceListed {
			stands = PlaceNotListed
		}
		at = m.row(key, called{}, stands) //nolint:exhaustruct // Nothing is known of it.
		m.unnamed[key] = at
	}
	return at, true
}

// shelf has a row for each connection of a list of which a name is known, and counts the others. With all, one that nobody is about to name has a row too.
func (m *making) shelf(keys []AddressKey, all bool) Shelf {
	out := Shelf{Rows: make([]int, 0, len(keys)), Waiting: 0, Unlisted: 0, Closed: false}
	for _, key := range keys {
		at, there := m.at[key]
		if !there {
			one, named := m.found[key]
			stands := m.known.stands(key.Plugin)
			if all && !named && !m.isAway(key) {
				at, there = m.nameless(key, stands)
			}
			switch {
			case there:
			case m.isAway(key):
				continue
			case named:
				at = m.add(key, one.called, one.place)
			case stands == PlaceListed || stands == PlaceAppMissing:
				out.Unlisted++
				continue
			default:
				out.Waiting++
				continue
			}
		}
		out.Rows = append(out.Rows, at)
	}
	return out
}

// favourites are those of the person in their order, and then those that plugins keep themselves.
func (m *making) favourites() []AddressKey {
	type placed struct {
		key   AddressKey
		order Order
	}
	var said []placed
	for key, marks := range m.doc.Marks {
		thing := m.doc.Things[key.ID]
		if _, itself := m.known.laid[thing.Plugin]; key.Source == Person && marks.Favourite.Set && !itself {
			said = append(said, placed{thing.address(), marks.Favourite.Value})
		}
	}
	slices.SortFunc(said, func(a, b placed) int { return cmp.Or(cmp.Compare(a.order, b.order), a.key.compare(b.key)) })
	out := make([]AddressKey, 0, len(said))
	for _, one := range said {
		out = append(out, one.key)
	}
	for _, plugin := range slices.Sorted(maps.Keys(m.known.laid)) {
		out = append(out, keysOf(plugin, m.known.laid[plugin].Favourites)...)
	}
	return out
}

func keysOf(plugin string, connections []string) []AddressKey {
	out := make([]AddressKey, len(connections))
	for i, connection := range connections {
		out[i] = AddressKey{Plugin: plugin, Connection: connection}
	}
	return out
}

// maxWordRunes is where a word for an environment is cut, so that it is never cut on the screen.
const maxWordRunes = 24

// shortWord is a word as there is room for it, and all of it where that is less.
func shortWord(word string) (string, string) {
	word = shortName(word)
	runes := []rune(word)
	if len(runes) <= maxWordRunes {
		return word, ""
	}
	return string(runes[:maxWordRunes-1]) + "…", word
}

func (m *making) folders(shows func(plugin string) []Shown) {
	placed, parents := m.doc.byPlace(), m.doc.shownParents()
	members := map[string][]Member{}
	for key, member := range m.doc.Members {
		if key.Source == Person && member.In {
			members[key.Group] = append(members[key.Group], member)
		}
	}
	for i := range placed {
		in := members[placed[i].ID]
		_, itself := m.known.laid[placed[i].From]
		slices.SortFunc(in, func(a, b Member) int { return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.Thing, b.Thing)) })
		keys := make([]AddressKey, 0, len(in))
		for _, member := range in {
			key := m.doc.Things[member.Thing].address()
			if !itself || key.Plugin != placed[i].From {
				keys = append(keys, key)
			}
		}
		if itself && len(keys) == 0 {
			continue // It was moved here from a plugin that keeps its own again: that one is shown.
		}
		m.folder(&placed[i], Folder{Key: placed[i].ID, Parent: parents[placed[i].ID]}, keys) //nolint:exhaustruct // The rest is of the group.
	}
	for _, plugin := range slices.Sorted(maps.Keys(m.known.laid)) {
		of := m.keptOf(plugin, shows)
		for i := range of.laid.Folders {
			folder := &of.laid.Folders[i]
			members, count, rule := of.members(m, folder)
			m.folder(&folder.Group, Folder{Key: plugin + "/" + folder.Alias, Keeper: plugin, Count: count, Rule: rule}, members) //nolint:exhaustruct // The rest is of the group.
		}
	}
}

func (m *making) folder(group *Group, folder Folder, members []AddressKey) {
	folder.Shelf = m.shelf(members, folder.Keeper == "")
	folder.Name, folder.Colour, folder.Icon = shortName(group.Name.Value), group.Colour.Value, group.Icon.Value
	folder.Noted, folder.Ruled = group.Note.Set, group.Rule.Set
	weight := folder.weight()
	if folder.Keeper != "" && m.weight+weight > foldersBytes {
		m.cut[folder.Keeper]++
		return
	}
	m.weight += weight
	m.Folders = append(m.Folders, folder)
}

// recents has the connections that were opened last, and which one of each app that was. One that is gone is passed over, and where there is one connection in all none was
// opened after another.
func (m *making) recents() {
	m.Recents.Rows = []int{}
	apps := make(map[string]*App, len(m.Apps))
	for i := range m.Apps {
		apps[m.Apps[i].Plugin] = &m.Apps[i]
	}
	listed := 0
	for i := range m.Rows {
		if m.Rows[i].Place != PlaceNotListed && m.Rows[i].Place != PlaceAppMissing {
			listed++
		}
	}
	for _, one := range m.known.recents(m.now) {
		at, there := m.at[one.key]
		if there {
			m.Rows[at].Opened = one.at
		}
		if of := apps[one.key.Plugin]; !there || of == nil || m.Rows[at].Place == PlaceNotListed || m.Rows[at].Place == PlaceAppMissing {
			continue
		} else if of.Last == "" {
			of.Last = one.key.Connection
		}
		if listed > 1 && len(m.Recents.Rows) < shownRecents {
			m.Recents.Rows = append(m.Recents.Rows, at)
		}
	}
}

// unreadOf is what of a report a person misses on Home. cut is how many folders were too much.
func unreadOf(plugin string, report Report, cut int) []Unread {
	var out []Unread
	for _, kind := range report {
		if kind.Name != KindFolders && kind.Name != KindMembers && kind.Name != KindCards && kind.Name != KindFavourites {
			continue
		}
		left := 0
		for _, one := range kind.Left {
			if one.Why != WhyTwice {
				left += one.Count
			}
		}
		if kind.Name == KindFolders {
			left += cut
		}
		if kind.Refused != "" || left != 0 {
			out = append(out, Unread{Plugin: plugin, Kind: kind.Name, Count: left})
		}
	}
	return out
}

// pageBytes is about how much of Home one page of it holds. A window is told each page by itself, and one that is told much at once shows it late.
const pageBytes = 48 << 10

// foldersBytes is about how much the folders of plugins hold at most: an answer has an end, and nobody reads that many.
const foldersBytes = 1 << 20

// rowBytes is about how much the place of a row takes in a block, and blockBytes what a block takes beside its rows and names.
const (
	rowBytes   = 6
	blockBytes = 120
)

func (s *Shelf) weight() int { return blockBytes + rowBytes*len(s.Rows) }

func (f *Folder) weight() int {
	return f.Shelf.weight() + len(f.Key) + len(f.Name) + len(f.Colour) + len(f.Icon) + len(f.Keeper) + len(f.Parent)
}

// weight is about how much the blocks hold.
func (h *Home) weight() int {
	out := h.Favourites.weight() + h.Loose.weight() + h.Look.weight() + h.Recents.weight() + blockBytes*(len(h.Asks)+len(h.Unread))
	for i := range h.Folders {
		out += h.Folders[i].weight()
	}
	for i := range h.Headings {
		out += h.Headings[i].weight() + len(h.Headings[i].ID) + len(h.Headings[i].Name) + len(h.Headings[i].Text)
	}
	for i := range h.Apps {
		out += h.Apps[i].weight() + len(h.Apps[i].Plugin) + len(h.Apps[i].Name) + len(h.Apps[i].Last)
	}
	return out
}

// HomePage is a part of Home: some of its rows, and with the first one the blocks. A reader puts pages of one version together, and no others.
type HomePage struct {
	Version Version `json:"version"`
	// Pages is how many there are.
	Pages int   `json:"pages"`
	Rows  []Row `json:"rows"`
	*Blocks
}

// Blocks are the blocks of Home. The rows that they name are counted over all pages.
type Blocks struct {
	Asks       []Ask     `json:"asks"`
	Favourites Shelf     `json:"favourites"`
	Folders    []Folder  `json:"folders"`
	Loose      Shelf     `json:"loose"`
	Headings   []Heading `json:"headings"`
	Offers     []By      `json:"offers"`
	By         By        `json:"by"`
	// Look is what of it a person chose.
	Look    Look     `json:"look"`
	Recents Shelf    `json:"recents"`
	Apps    []App    `json:"apps"`
	Unread  []Unread `json:"unread"`
	Keepers []string `json:"keepers,omitempty"`
	Last    *Last    `json:"last,omitempty"`
}

// Page is a part of Home, counted from zero. One that is past the last has no rows.
func (h *Home) Page(page int) HomePage {
	out := HomePage{Version: h.Version, Pages: 1, Rows: nil, Blocks: nil}
	start, size := 0, h.weight()
	for i := range h.Rows {
		row := &h.Rows[i]
		weight := 120 + len(row.ID) + len(row.Plugin) + len(row.Key) + len(row.Name) + len(row.Word) + len(row.Whole) + len(row.Provider) + len(row.Account) + len(row.Region)
		for _, tag := range row.Tags {
			weight += len(tag)
		}
		if size != 0 && size+weight > pageBytes {
			if out.Pages-1 == page {
				out.Rows = h.Rows[start:i]
			}
			out.Pages++
			start, size = i, 0
		}
		size += weight
	}
	if out.Pages-1 == page {
		out.Rows = h.Rows[start:]
	}
	if page == 0 {
		out.Blocks = &Blocks{Asks: h.Asks, Favourites: h.Favourites, Folders: h.Folders, Loose: h.Loose, Headings: h.Headings, Offers: h.Offers, By: h.By, Look: h.Look, Recents: h.Recents, Apps: h.Apps, Unread: h.Unread, Keepers: h.Keepers, Last: h.Last}
	}
	return out
}
