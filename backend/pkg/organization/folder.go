package organization

import (
	"cmp"
	"encoding/json/v2"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// maxLevels is how many folders stand in one another at most.
const maxLevels = 3

const (
	errLevels RefusalError = "Folders can be three levels deep."
	errNoName RefusalError = "A folder needs a name."
	errCircle RefusalError = "A folder cannot stand in itself."
)

// folderColours are the colors that a folder can have.
func folderColours() []string {
	return []string{"blue", "green", "amber", "red", "purple", "cyan", "gray"}
}

// iconName says that a text can be the name of an icon. Which ones there are is a matter of the window.
func iconName(text string) bool {
	return len(text) <= maxIconBytes && !strings.ContainsFunc(text, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' })
}

// parents are the folders that others stand in, as they are stored. A folder whose parent is not there, or that is in a circle, stands at the top and is not among the keys.
func (d *document) parents() map[string]string {
	said := map[string]string{}
	for key, group := range d.Groups {
		if key.Source != Person || !group.Place.Set || !group.Parent.Set {
			continue
		}
		if d.Groups[rowKey[string]{ID: group.Parent.Value, Source: Person}].Place.Set {
			said[key.ID] = group.Parent.Value
		}
	}
	var circles []string
	for id := range said {
		if within(said, id, id) {
			circles = append(circles, id)
		}
	}
	for _, id := range circles {
		delete(said, id)
	}
	return said
}

// within says that a folder stands in another one, at any depth.
func within(parents map[string]string, id, in string) bool {
	seen := map[string]bool{}
	for above, there := parents[id]; there && !seen[above]; above, there = parents[above] {
		if above == in {
			return true
		}
		seen[above] = true
	}
	return false
}

// shownParents are the parents as a person sees them: a folder that is stored too deep stands under the nearest one of the second level.
func (d *document) shownParents() map[string]string {
	parents := d.parents()
	shown := make(map[string]string, len(parents))
	for id := range parents {
		var chain []string
		for above, there := parents[id]; there; above, there = parents[above] {
			chain = append(chain, above)
		}
		shown[id] = chain[max(0, len(chain)-(maxLevels-1))]
	}
	return shown
}

func folderName(group *Group) string { return textfold.Fold(withoutJoiners(group.Name.Value)) }

// level is on which level a folder is stored, from 1: none for what is no folder, and math.MaxInt in a circle or below one.
func (d *document) level(id string) int {
	level := 0
	for seen := map[string]bool{}; ; level++ {
		group := d.Groups[rowKey[string]{ID: id, Source: Person}]
		if !group.Place.Set {
			return level
		}
		if seen[id] {
			return math.MaxInt
		}
		seen[id] = true
		id = group.Parent.Value
		if !group.Parent.Set {
			return level + 1
		}
	}
}

// judged looks at the groups as a change or an undo leaves them, whichever steps and fields led there. It refuses only what is worse than before: what another build stored stays, and can be put right.
// The conflict is with a folder that has the name already that one of the steps gave to one beside it. An undo has no steps, and brings names back as they were.
func (d *draft) judged(steps []Step) (*Conflict, error) {
	if !slices.ContainsFunc(d.cells, func(c cell) bool { return c.Table == tableGroups }) {
		return nil, nil //nolint:nilnil // No conflict and no refusal.
	}
	keys := slices.SortedFunc(maps.Keys(d.doc.Groups), func(a, b rowKey[string]) int { return cmp.Compare(a.ID, b.ID) })
	keys = slices.DeleteFunc(keys, func(key rowKey[string]) bool { return key.Source != Person })
	for _, key := range keys {
		if err := d.worse(key); err != nil {
			return nil, err
		}
	}
	if d.undoes != 0 {
		return nil, nil //nolint:nilnil // No conflict and no refusal.
	}
	return d.twin(keys, steps), nil
}

// worse refuses a group that lost its name or its parent, stands in itself or stands too deep, and did not before.
func (d *draft) worse(key rowKey[string]) error {
	was, there := d.base.Groups[key]
	is := d.doc.Groups[key]
	if d.undoes == 0 && !is.Name.Set && (was.Name.Set || !there) {
		return errNoName
	}
	if d.undoes == 0 && is.Parent.Set && is.Parent.Value != was.Parent.Value && !d.doc.group(is.Parent.Value) {
		return errGroup
	}
	level := d.doc.level(key.ID)
	switch {
	case level <= maxLevels || level <= d.base.level(key.ID):
		return nil
	case level == math.MaxInt:
		return errCircle
	}
	return errLevels
}

// twin is the first folder that the change put beside one of its name.
func (d *draft) twin(keys []rowKey[string], steps []Step) *Conflict {
	shown := d.doc.shownParents()
	for _, key := range keys {
		is := d.doc.Groups[key]
		if !is.Place.Set || !d.put(key, steps) {
			continue
		}
		for _, other := range keys {
			beside := d.doc.Groups[other]
			if other != key && beside.Place.Set && shown[other.ID] == shown[key.ID] && folderName(&beside) == folderName(&is) {
				taken := &Conflict{Taken: other.ID} //nolint:exhaustruct // No value is in its way.
				for i := range steps {
					if steps[i].Group == key.ID {
						taken.Step = i // The last one that was about the folder.
					}
				}
				return taken
			}
		}
	}
	return nil
}

// put says that the steps made a folder, named it or put it where it stands. One that only moved up, because the one that it stood in is none now, was not put there: nobody is stopped by its name.
func (d *draft) put(key rowKey[string], steps []Step) bool {
	was, is := d.base.Groups[key], d.doc.Groups[key]
	if !was.Place.Set || folderName(&was) != folderName(&is) {
		return true
	}
	return (was.Parent.Set != is.Parent.Set || was.Parent.Value != is.Parent.Value) &&
		slices.ContainsFunc(steps, func(s Step) bool { return s.Group == key.ID && (s.Field == fieldParent || s.Do == CreateGroup) })
}

// moveUp puts the folders that stand in one that is deleted where that one stood. Their order is that of all folders, so it stays.
func (d *draft) moveUp(id string) error {
	above := d.doc.parents()[id]
	for key, row := range d.doc.Groups {
		if !row.Parent.Set || row.Parent.Value != id || key.ID == id {
			continue
		}
		if err := d.keep(place{Table: tableGroups, Key: key.text(), Part: fieldParent}); err != nil {
			return err
		}
		row.Parent.Set, row.Parent.Value, row.Parent.Stamp = above != "", above, d.stampOver(row.Parent.Stamp)
		d.doc.Groups[key] = row
	}
	return nil
}

// inTheWay is the newest stamp after a revision of what puts a folder in itself or too deep, once the change of that revision is undone: of such a folder, or of one that it stands in.
func (d *draft) inTheWay(revision uint64) Stamp {
	var later Stamp
	for key := range d.doc.Groups {
		if key.Source != Person || d.worse(key) == nil {
			continue
		}
		seen := map[string]bool{}
		for id := key.ID; id != "" && !seen[id]; id = d.doc.Groups[rowKey[string]{ID: id, Source: Person}].Parent.Value {
			seen[id] = true
			group := d.base.Groups[rowKey[string]{ID: id, Source: Person}]
			for _, stamp := range []Stamp{group.Parent.Stamp, group.Place.Stamp} {
				if stamp.Rev > revision && !stamp.wrote(revision) {
					later = newer(later, stamp)
				}
			}
		}
	}
	return later
}

// FolderCard is everything that the person said of a folder, with who said each of it and when. Its connections are on Home.
type FolderCard struct {
	// Revision is that of what the card was made of: a change that is made of it says it as what it saw.
	Revision uint64 `json:"revision"`
	// Locked says why nothing can be changed now, if it cannot.
	Locked string `json:"locked,omitempty"`
	// Gone says that the folder is not there, and then nothing else is said.
	Gone bool `json:"gone,omitempty"`
	// Final says that its deletion would be too large to be undone.
	Final bool `json:"final,omitempty"`

	Name   CardField `json:"name"`
	Colour CardField `json:"colour"`
	Icon   CardField `json:"icon"`
	Parent CardField `json:"parent"`
	Note   CardField `json:"note"`
	Owner  CardField `json:"owner"`
	// Links are in the order of their letters.
	Links []CardLink `json:"links"`
}

// Folder is the card of a folder as it is now. It waits for nothing.
func (s *Service) Folder(id string) FolderCard {
	doc := s.Snapshot().doc
	card := FolderCard{Revision: doc.Revision, Links: []CardLink{}} //nolint:exhaustruct // Nothing else is said yet.
	if s.readOnly() {
		card.Locked = ErrNewer.Error()
	}
	group, there := doc.Groups[rowKey[string]{ID: id, Source: Person}]
	if !there {
		card.Gone = true
		return card
	}
	card.fill(&group)
	deleted := newDraft(doc, doc.Revision, hostActor, s.now())
	if err := deleted.deleteGroup(id); err == nil {
		undo := undoable{Cells: deleted.cells} //nolint:exhaustruct // Only its size is asked for.
		card.Final = undo.size() > keptUndoBytes
	}
	return card
}

func (c *FolderCard) fill(group *Group) {
	var address Address // A folder is no system: nothing of it is in doubt.
	c.Name, c.Colour, c.Icon, c.Parent = cardField(group.Name), cardField(group.Colour), cardField(group.Icon), cardField(group.Parent)
	c.Note, c.Owner, c.Links = cardField(group.Note), cardField(group.Owner), cardLinks(group.Links, address)
}

// folderBytes is how much the card of a folder takes at most when it is told, as cardBytes is for a connection.
const folderBytes = 31 << 10

func (d *draft) overFolderBytes(key rowKey[string]) error {
	size := func(of *document) int {
		var card FolderCard
		group := of.Groups[key]
		card.fill(&group)
		raw, err := json.Marshal(card)
		if err != nil {
			return 0
		}
		return len(raw)
	}
	if after := size(d.doc); after > folderBytes && after > size(d.base) {
		return RefusalError("There is too much in the details of this folder. Take something off first.")
	}
	return nil
}

// What a change did to a folder or a connection, as Home is told it.
const (
	didCreate      = "created"
	didAdd         = "added"
	didRemove      = "removed"
	didRefile      = "refiled"
	didRename      = "renamed"
	didChange      = "changed"
	didMove        = "moved"
	didDelete      = "deleted"
	didDetails     = "details"
	didFavourite   = "favourite"
	didUnfavourite = "unfavourite"
)

// doneBy is what one step does, and to which folder. No word: Home has none for it.
func (d *draft) doneBy(s *Step) did {
	of := func(verb string) did { return did{Verb: verb, Count: 0, Group: s.Group, Unknown: nil} }
	switch s.Do {
	case CreateGroup:
		done := of(didCreate)
		done.Group = d.created
		return done
	case DeleteGroup:
		return of(didDelete)
	case AddMember:
		return of(didAdd)
	case DropMember:
		return of(didRemove)
	case Set, Clear, AddTag, DropTag, PutLink, DropLink:
		switch {
		case s.Group != "" && s.Field == fieldName:
			return of(didRename)
		case s.Group != "":
			return of(didChange)
		case s.Do == Set && s.Field == fieldFavourite:
			return of(didFavourite)
		case s.Do == Clear && s.Field == fieldFavourite:
			return of(didUnfavourite)
		}
		return of(didDetails)
	case PutWord:
		return of(didDetails) // A card brings the word that it uses.
	case Move:
		if s.Group != "" && s.Thing == "" && s.At == nil {
			return of(didMove)
		}
	case KeepOut, DropWord, PutView, DropView:
	}
	return of("")
}

// noted is what a change did, when that is one thing.
func (d *draft) noted() did {
	var none did
	done, left := d.done[0], "" // left is the folder that connections were moved out of.
	for _, next := range d.done[1:] {
		looks := func(verb string) bool { return verb == didRename || verb == didChange }
		switch {
		case done.Verb == didAdd && next.Verb == didRemove && next.Group != done.Group:
			done.Verb, left = didRefile, next.Group
		case done.Verb == didRefile && next.Verb == didRemove && next.Group == left:
		case next.Group != done.Group:
			return none
		case next.Verb == done.Verb:
		case done.Verb == didCreate && next.Verb == didAdd:
			done.Verb = didAdd
		case looks(done.Verb) && looks(next.Verb):
			done.Verb = didChange
		default:
			return none
		}
	}
	cards, entered := map[ThingID]bool{}, 0
	for i := range d.cells {
		c := &d.cells[i]
		switch c.Table {
		case tableMarks:
			cards[rowOf[ThingID](c.place).ID] = true
		case tableMembers:
			member := memberOf(c.place)
			if left != "" && member.Group != left {
				entered++
				continue
			}
			if done.Verb == didDelete && !d.base.Members[member].In {
				continue
			}
			done.Count++
		}
	}
	if done.Verb == didRefile && done.Count == 0 { // They had left the folder before.
		done.Verb, done.Count = didAdd, entered
	}
	if len(cards) != 0 {
		done.Count = len(cards)
	}
	if done.Verb == "" || done.Verb == didDetails && done.Count == 0 {
		return none
	}
	return done
}

// moved is how many connections a change put in a folder or took out.
func (d did) moved() int {
	if d.Verb == didAdd || d.Verb == didRemove {
		return d.Count
	}
	return 0
}

// last is the change that the next undo takes back: the newest one that is no undo and was not taken back.
func (m *making) last() *Last {
	if made := len(m.doc.Operations); made != 0 {
		// The newest change was too large to be undone, and one before it could be refused for it.
		if newest := &m.doc.Operations[made-1]; !newest.Kept && !newest.Nothing {
			return nil
		}
	}
	takenBack := map[uint64]bool{}
	for i := len(m.doc.Undo) - 1; i >= 0; i-- {
		change := &m.doc.Undo[i]
		switch {
		case change.Undoes != 0:
			takenBack[change.Undoes] = true
		case change.By != hostActor && len(change.Cells) != 0 && !takenBack[change.Revision]: // 0.38 kept those that did nothing too.
			return m.saidOf(change)
		}
	}
	return nil
}

func (m *making) saidOf(change *undoable) *Last {
	out := &Last{Revision: change.Revision, Verb: change.Did.Verb, Count: change.Did.Count} //nolint:exhaustruct // The names follow.
	if change.Did.Group != "" {
		if out.Name = m.doc.nameThen(change); out.Name == "" {
			out.Verb = ""
		}
	}
	if out.Verb == didDelete || out.Count != 1 {
		return out
	}
	for i := range change.Cells {
		var id ThingID
		switch c := &change.Cells[i]; c.Table {
		case tableMarks:
			id = rowOf[ThingID](c.place).ID
		case tableMembers:
			id = memberOf(c.place).Thing
		}
		if thing, there := m.doc.Things[id]; there {
			key := thing.address()
			out.Plugin, out.Key, out.Called = key.Plugin, key.Connection, m.found[key].name
			return out
		}
	}
	return out
}

// nameThen is the name of the folder that a change was made to: as it is now, or as it was when the change deleted it.
func (d *document) nameThen(change *undoable) string {
	key := rowKey[string]{ID: change.Did.Group, Source: Person}
	if group, there := d.Groups[key]; there {
		return shortName(group.Name.Value)
	}
	for i := range change.Cells {
		if c := &change.Cells[i]; c.Table == tableGroups && c.Key == key.text() && c.Part == "" && c.Before != nil {
			var was Group
			if json.Unmarshal(c.Before, &was) == nil {
				return shortName(was.Name.Value)
			}
		}
	}
	return ""
}

// byPlace are the folders of the person in their order.
func (d *document) byPlace() []Group {
	var placed []Group
	for key, group := range d.Groups {
		if key.Source == Person && group.Place.Set {
			placed = append(placed, group)
		}
	}
	slices.SortFunc(placed, func(a, b Group) int {
		return cmp.Or(cmp.Compare(a.Place.Value, b.Place.Value), cmp.Compare(a.ID, b.ID))
	})
	return placed
}
