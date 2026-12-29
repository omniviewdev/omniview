package organization

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

// The tables of the document, as a place names them.
const (
	tableThings  = "things"
	tableMarks   = "marks"
	tableGroups  = "groups"
	tableMembers = "members"
	tableWords   = "words"
	tableViews   = "views"

	// partTag and partLink stand before the key of a tag and of a link of a card. Each other part is the name of a field.
	partTag  = "tag:"
	partLink = "link:"
)

// place is something of the document that has one stamp: a row, or a field, a tag or a link of one.
type place struct {
	Table string `json:"table"`
	Key   string `json:"key"`
	Part  string `json:"part,omitzero"`
}

// cell is what was at a place before a change. No Before says that nothing was, and Gone that the change left nothing there.
type cell struct {
	place

	Before  jsontext.Value `json:"before,omitzero"`
	Gone    bool           `json:"gone,omitzero"`
	Unknown Unknown        `json:",embed"`
}

// environmentSaid is when the environment that the cell holds was said, if it holds one.
func (c *cell) environmentSaid() (uint64, bool) {
	if c.Table != tableMarks || c.Part != fieldEnvironment || c.Before == nil {
		return 0, false
	}
	var was Field[WordID]
	if json.Unmarshal(c.Before, &was) != nil || !was.Set {
		return 0, false
	}
	return was.Stamp.Said, true
}

func (u *undoable) size() int {
	size := 0
	for i := range u.Cells {
		c := &u.Cells[i]
		size += len(c.Table) + len(c.Key) + len(c.Part) + len(c.Before)
	}
	return size
}

// keep notes what is at a place before the change writes there for the first time.
func (d *draft) keep(at place) error {
	if d.touched[at] {
		return nil
	}
	before, _, _, err := d.doc.look(at)
	if err != nil {
		return fmt.Errorf("keep what a change writes over: %w", err)
	}
	d.touched[at] = true
	d.cells = append(d.cells, cell{place: at, Before: before, Gone: false, Unknown: nil})
	return nil
}

// stampAt is the newest stamp at a place, and whether anything is there. A thing has none.
func (d *document) stampAt(at place) (Stamp, bool) {
	_, stamp, there, _ := d.look(at)
	return stamp, there
}

// saidAt is the value at a place as a client reads it, without its stamps. Nil: none is set.
func (d *document) saidAt(at place) (jsontext.Value, error) {
	switch at.Table {
	case tableMarks:
		row := d.Marks[rowOf[ThingID](at)]
		if id, isLink := strings.CutPrefix(at.Part, partLink); isLink {
			if link, there := row.Links[id]; there {
				return linkSaid(link)
			}
			return nil, nil
		}
		return saidBy(row.field(at.Part))
	case tableGroups:
		row := d.Groups[rowOf[string](at)]
		if id, isLink := strings.CutPrefix(at.Part, partLink); isLink {
			if link, there := row.Links[id]; there {
				return linkSaid(link)
			}
			return nil, nil
		}
		return saidBy(row.field(at.Part))
	case tableWords:
		if row, there := d.Words[rowOf[WordID](at)]; there {
			return json.Marshal(map[string]any{"label": row.Label, "production": row.Production}, json.Deterministic(true))
		}
	case tableViews:
		if row, there := d.Views[rowOf[string](at)]; there {
			return json.Marshal(ViewValue{
				Name: row.Name, Tests: row.Tests, Words: row.Words, Group: row.Group, Sort: row.Sort, Presentation: row.Presentation,
			})
		}
	}
	return nil, nil
}

func linkSaid(link Link) (jsontext.Value, error) {
	return json.Marshal(map[string]string{"title": link.Title, "address": link.Address}, json.Deterministic(true))
}

func saidBy(field value) (jsontext.Value, error) {
	if field == nil || !field.set() {
		return nil, nil
	}
	return field.said()
}

func rowOf[ID ~string](at place) rowKey[ID] {
	id, source, _ := strings.Cut(at.Key, "/")
	return rowKey[ID]{ID: ID(id), Source: Source(source)}
}

func memberOf(at place) memberKey {
	var key memberKey
	_ = key.UnmarshalText([]byte(at.Key)) // It was written by text.
	return key
}

// look is what is at a place: its image, its newest stamp, and whether it is there. The field of a row that is there is there, set or not.
func (d *document) look(at place) (jsontext.Value, Stamp, bool, error) {
	var none Stamp
	switch at.Table {
	case tableThings:
		row, there := d.Things[ThingID(at.Key)]
		return imageOf(row, none, there)
	case tableMembers:
		row, there := d.Members[memberOf(at)]
		return imageOf(row, row.Stamp, there)
	case tableWords:
		row, there := d.Words[rowOf[WordID](at)]
		return imageOf(row, row.Stamp, there)
	case tableViews:
		row, there := d.Views[rowOf[string](at)]
		return imageOf(row, row.Stamp, there)
	case tableGroups:
		row, there := d.Groups[rowOf[string](at)]
		if at.Part == "" {
			return imageOf(row, none, there)
		}
		if key, isLink := strings.CutPrefix(at.Part, partLink); isLink {
			link, linked := row.Links[key]
			return imageOf(link, link.Stamp, linked)
		}
		return lookAtField(row.field(at.Part), there)
	case tableMarks:
		row, there := d.Marks[rowOf[ThingID](at)]
		if key, isTag := strings.CutPrefix(at.Part, partTag); isTag {
			tag, tagged := row.Tags[key]
			return imageOf(tag, tag.Stamp, tagged)
		}
		if key, isLink := strings.CutPrefix(at.Part, partLink); isLink {
			link, linked := row.Links[key]
			return imageOf(link, link.Stamp, linked)
		}
		return lookAtField(row.field(at.Part), there)
	}
	return nil, none, false, errStep
}

func imageOf[T any](row T, stamp Stamp, there bool) (jsontext.Value, Stamp, bool, error) {
	if !there {
		return nil, stamp, false, nil
	}
	raw, err := json.Marshal(row, json.Deterministic(true))
	return raw, stamp, true, err
}

func lookAtField(field value, there bool) (jsontext.Value, Stamp, bool, error) {
	if field == nil {
		return nil, Stamp{Rev: 0, Said: 0, At: time.Time{}, By: "", Unknown: nil}, false, errStep
	}
	if !there || field.stamp().Rev == 0 {
		return nil, field.stamp(), there, nil
	}
	raw, err := field.image()
	return raw, field.stamp(), there, err
}

func newer(a, b Stamp) Stamp {
	if b.Rev > a.Rev {
		return b
	}
	return a
}

// wrote says that what a stamp is of is what the change of a revision wrote: then, or by an undo of a later change that brought it back.
func (s Stamp) wrote(revision uint64) bool { return s.Rev == revision || s.Said == revision }

// notOf is the newest stamp of what a group says that the change of a revision did not write.
func (g *Group) notOf(revision uint64) Stamp {
	var stamp Stamp
	if g.Rule.Stamp.Said != 0 && !g.Rule.Stamp.wrote(revision) {
		stamp = g.Rule.Stamp
	}
	for _, name := range groupFields() {
		if field := g.field(name); field.stamp().Said != 0 && !field.stamp().wrote(revision) {
			stamp = newer(stamp, field.stamp())
		}
	}
	for _, link := range g.Links {
		if !link.Stamp.wrote(revision) {
			stamp = newer(stamp, link.Stamp)
		}
	}
	return stamp
}

// said is whether a person reads something of the connection in them.
func (m *Marks) said() bool {
	return m.Owner.Set || m.Note.Set || m.Environment.Set || m.Criticality.Set || m.Favourite.Set ||
		len(m.Tags)+len(m.Links) != 0
}

// newest is the newest stamp of what a card says.
func (m *Marks) newest() Stamp {
	var stamp Stamp
	for _, name := range markFields() {
		if field := m.field(name); field.stamp().Said != 0 {
			stamp = newer(stamp, field.stamp())
		}
	}
	for _, tag := range m.Tags {
		stamp = newer(stamp, tag.Stamp)
	}
	for _, link := range m.Links {
		stamp = newer(stamp, link.Stamp)
	}
	return stamp
}

// laterError refuses an undo for the change that came after the one to undo. It has the stamp of that one, or none when nobody knows it.
type laterError struct{ stamp Stamp }

func (laterError) Error() string { return "This was changed later. Undo that change first." }

func laterThan(stamp Stamp) error { return laterError{stamp} }

// refusal is what a person reads: who changed it and when, in the time of this machine.
func (e laterError) refusal(now time.Time) RefusalError {
	if e.stamp.Rev == 0 || e.stamp.At.IsZero() {
		return RefusalError(e.Error())
	}
	who := string(e.stamp.By)
	switch e.stamp.By {
	case "person":
		who = "You"
	case hostActor:
		who = "Omniview"
	}
	at, now := e.stamp.At.Local(), now.Local()
	when := at.Format(time.DateOnly)
	switch when {
	case now.Format(time.DateOnly):
		when = at.Format("today 15:04")
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		when = at.Format("yesterday 15:04")
	}
	return RefusalError(who + " changed this again " + when + ". Undo that change first.")
}

// undo takes back the change of a revision. Each place must still hold what the change wrote, by its stamp: the same value said again is another
// saying, and what an undo brought back is not.
func (d *draft) undo(revision uint64) error {
	i := slices.IndexFunc(d.base.Undo, func(u undoable) bool { return u.Revision == revision })
	if i < 0 {
		return RefusalError("This change can no longer be undone.")
	}
	cells := d.base.Undo[i].Cells
	for j := range cells {
		if err := d.base.stands(&cells[j], &d.base.Undo[i]); err != nil {
			return err
		}
	}
	for j := range cells {
		if cells[j].Before == nil && d.base.foreign(cells[j].place) {
			return errForeign
		}
	}
	for j := len(cells) - 1; j >= 0; j-- {
		if err := d.keep(cells[j].place); err != nil {
			return err
		}
		if err := d.restore(&cells[j]); err != nil {
			return fmt.Errorf("undo a change: %w", err)
		}
	}
	if err := d.orphans(cells, revision); err != nil {
		return err
	}
	if err := d.allThere(cells, revision); err != nil {
		return err
	}
	if _, err := d.judged(nil); err != nil {
		if later := d.inTheWay(revision); later.Rev != 0 {
			return laterThan(later)
		} // It was so before: another build stored it.
	}
	return nil
}

// allThere says that what the places of an undo need was not taken away after the change.
func (d *draft) allThere(cells []cell, revision uint64) error {
	for j := range cells {
		if table, id := d.missing(&cells[j]); table != "" {
			gone := d.base.tookAway(table, id, revision)
			if table == tableWords && gone.Rev == 0 {
				d.had[rowOf[ThingID](cells[j].place)] = true
				continue
			}
			if cells[j].Table == tableGroups && gone.Rev == 0 {
				continue // It stood in one that was not there: at the top.
			}
			return laterThan(gone)
		}
	}
	return nil
}

// foreign says that a row that an undo would take away holds something that this build does not know: a newer one said it, and no stamp tells of it.
func (d *document) foreign(at place) bool {
	switch at.Table {
	case tableThings:
		id := ThingID(at.Key)
		for key, marks := range d.Marks {
			if key.ID == id && holdsUnknown(reflect.ValueOf(marks)) {
				return true
			}
		}
		return holdsUnknown(reflect.ValueOf(d.Things[id]))
	case tableMembers:
		return holdsUnknown(reflect.ValueOf(d.Members[memberOf(at)]))
	case tableWords:
		return holdsUnknown(reflect.ValueOf(d.Words[rowOf[WordID](at)]))
	case tableViews:
		return holdsUnknown(reflect.ValueOf(d.Views[rowOf[string](at)]))
	case tableGroups:
		row := d.Groups[rowOf[string](at)]
		return at.Part == "" && holdsUnknown(reflect.ValueOf(row)) || foreignPart(at.Part, partLink, row.Links)
	case tableMarks:
		row := d.Marks[rowOf[ThingID](at)]
		return foreignPart(at.Part, partTag, row.Tags) || foreignPart(at.Part, partLink, row.Links)
	}
	return false
}

// foreignPart says it of one of the tags or links. A field is none of them, also where one has its name for an id.
func foreignPart[V any](part, prefix string, of map[string]V) bool {
	id, is := strings.CutPrefix(part, prefix)
	return is && holdsUnknown(reflect.ValueOf(of[id]))
}

// holdsUnknown looks for unknown members at every depth.
func holdsUnknown(v reflect.Value) bool {
	if v.Type() == reflect.TypeFor[Unknown]() {
		return v.Len() != 0
	}
	for part := range partsOf(v) {
		if holdsUnknown(part) {
			return true
		}
	}
	return false
}

// partsOf are the exported fields of a struct, and the items of a slice or a map.
func partsOf(v reflect.Value) iter.Seq[reflect.Value] {
	return func(yield func(reflect.Value) bool) {
		if v.Kind() == reflect.Struct {
			for field, part := range v.Fields() {
				if field.IsExported() && !yield(part) {
					return
				}
			}
		}
		if v.Kind() == reflect.Slice || v.Kind() == reflect.Map {
			for _, part := range v.Seq2() {
				if !yield(part) {
					return
				}
			}
		}
	}
}

// missing is what a place needs that is not there any more: its table and its id.
func (d *draft) missing(c *cell) (string, string) {
	thing := func(id ThingID) (string, string) {
		if _, there := d.doc.Things[id]; there {
			return "", ""
		}
		return tableThings, string(id)
	}
	switch c.Table {
	case tableMembers:
		key := memberOf(c.place)
		if _, there := d.doc.Members[key]; !there {
			return "", ""
		}
		if !d.doc.group(key.Group) {
			return tableGroups, key.Group
		}
		return thing(key.Thing)
	case tableViews:
		if group := d.doc.Views[rowOf[string](c.place)].Group; group != "" && !d.doc.group(group) {
			return tableGroups, group
		}
	case tableGroups:
		if parent := d.doc.Groups[rowOf[string](c.place)].Parent; parent.Set && !d.doc.group(parent.Value) {
			return tableGroups, parent.Value
		}
	case tableMarks:
		key := rowOf[ThingID](c.place)
		marks, there := d.doc.Marks[key]
		if there && marks.Environment.Set && !d.doc.word(marks.Environment.Value) {
			return tableWords, string(marks.Environment.Value)
		}
		if there {
			return thing(key.ID)
		}
	}
	return "", ""
}

// tookAway is the stamp of the newest change after a revision that took away a row.
func (d *document) tookAway(table, id string, revision uint64) Stamp {
	for i := len(d.Undo) - 1; i >= 0 && d.Undo[i].Revision > revision; i-- {
		later := &d.Undo[i]
		if slices.ContainsFunc(later.Cells, func(c cell) bool {
			return c.Table == table && c.Part == "" && c.Gone && (c.Key == id || strings.HasPrefix(c.Key, id+"/"))
		}) {
			return later.stamp()
		}
	}
	return Stamp{Rev: 0, Said: 0, At: time.Time{}, By: "", Unknown: nil}
}

// tookAwayAt is the stamp of the newest change that took away what was at a place: nothing when it is no longer kept.
func (d *document) tookAwayAt(at place) Stamp {
	for i := len(d.Undo) - 1; i >= 0; i-- {
		if slices.ContainsFunc(d.Undo[i].Cells, func(c cell) bool { return c.Gone && c.place == at }) {
			return d.Undo[i].stamp()
		}
	}
	var none Stamp
	return none
}

func (u *undoable) stamp() Stamp {
	return Stamp{Rev: u.Revision, Said: 0, At: u.At, By: u.By, Unknown: nil}
}

// stands says that nothing wrote at a place after the change did.
func (d *document) stands(c *cell, change *undoable) error {
	stamp, there := d.stampAt(c.place)
	stands := stamp.wrote(change.Revision)
	switch {
	case c.Table == tableThings:
		stands = true // It says nothing: what is said of it has places of its own.
	case c.Table == tableGroups && c.Part == "" && there:
		row := d.Groups[rowOf[string](c.place)]
		stamp = row.notOf(change.Revision)
		stands = stamp.Rev == 0
	}
	switch {
	case c.Gone && !there, !c.Gone && there && stands:
		return nil
	case there && stamp.Rev > change.Revision:
		return laterThan(stamp)
	}
	// What took it away left no stamp there.
	for i := len(d.Undo) - 1; i >= 0 && d.Undo[i].Revision > change.Revision; i-- {
		later := &d.Undo[i]
		if slices.ContainsFunc(later.Cells, func(other cell) bool { return other.place == c.place }) {
			return laterThan(later.stamp())
		}
	}
	return laterThan(Stamp{Rev: 0, Said: 0, At: time.Time{}, By: "", Unknown: nil})
}

// orphans refuses an undo that takes away a group or a word that a later change came to need, and takes away the card that nothing is left on. The record of a connection that is still needed
// stays: it says nothing, so no undo fails for it.
func (d *draft) orphans(cells []cell, revision uint64) error {
	taken := map[ThingID]bool{}
	for i := range cells {
		if cells[i].Before != nil || cells[i].Part != "" {
			continue
		}
		var needed Stamp
		switch cells[i].Table {
		case tableThings:
			taken[ThingID(cells[i].Key)] = true
		case tableGroups:
			needed = d.neededGroup(rowOf[string](cells[i].place).ID)
		case tableWords:
			needed = d.neededWord(rowOf[WordID](cells[i].place).ID)
		}
		if needed.Rev != 0 {
			return laterThan(needed)
		}
	}
	if len(taken) == 0 {
		return nil
	}
	needed := d.neededThings(revision)
	for id := range taken {
		if row, there := d.base.Things[id]; there && needed[id] {
			d.doc.Things[id], d.doc.at[row.address()] = row, id
			delete(taken, id)
		}
	}
	maps.DeleteFunc(d.doc.Marks, func(key rowKey[ThingID], _ Marks) bool { return taken[key.ID] })
	return nil
}

// neededThings are the things that an undo leaves: another change said something of them, they are in a folder, or another change that can be undone wrote at them.
func (d *draft) neededThings(revision uint64) map[ThingID]bool {
	needed := map[ThingID]bool{}
	for key, marks := range d.doc.Marks {
		if marks.newest().Rev != 0 {
			needed[key.ID] = true
		}
	}
	for key := range d.doc.Members {
		needed[key.Thing] = true
	}
	for i := range d.base.Undo {
		if d.base.Undo[i].Revision == revision {
			continue
		}
		for j := range d.base.Undo[i].Cells {
			switch c := &d.base.Undo[i].Cells[j]; c.Table {
			case tableThings:
				needed[ThingID(c.Key)] = true
			case tableMarks:
				needed[rowOf[ThingID](c.place).ID] = true
			case tableMembers:
				needed[memberOf(c.place).Thing] = true
			}
		}
	}
	return needed
}

func (d *draft) neededGroup(id string) Stamp {
	var needed Stamp
	if d.doc.group(id) {
		return needed
	}
	for key, member := range d.doc.Members {
		if key.Group == id {
			needed = newer(needed, member.Stamp)
		}
	}
	for _, view := range d.doc.Views {
		if view.Group == id {
			needed = newer(needed, view.Stamp)
		}
	}
	for _, group := range d.doc.Groups {
		if group.Parent.Set && group.Parent.Value == id {
			needed = newer(needed, group.Parent.Stamp)
		}
	}
	return needed
}

func (d *draft) neededWord(id WordID) Stamp {
	var needed Stamp
	if d.doc.word(id) {
		return needed
	}
	for _, marks := range d.doc.Marks {
		if marks.Environment.Set && marks.Environment.Value == id {
			needed = newer(needed, marks.Environment.Stamp)
		}
	}
	return needed
}

// restore puts back what a cell holds. The value was said when it was said; that it was written again is the news of this revision.
func (d *draft) restore(c *cell) error {
	switch c.Table {
	case tableThings:
		return d.restoreThing(c)
	case tableMembers:
		return restoreRow(d.doc.Members, memberOf(c.place), c, func(row *Member, key memberKey) {
			row.Group, row.Thing, row.Source, row.Stamp.Rev = key.Group, key.Thing, key.Source, d.by.Rev
		})
	case tableWords:
		return restoreRow(d.doc.Words, rowOf[WordID](c.place), c, func(row *Word, key rowKey[WordID]) {
			row.ID, row.Source, row.Stamp.Rev = key.ID, key.Source, d.by.Rev
		})
	case tableViews:
		return restoreRow(d.doc.Views, rowOf[string](c.place), c, func(row *View, key rowKey[string]) {
			row.ID, row.Source, row.Stamp.Rev = key.ID, key.Source, d.by.Rev
		})
	case tableGroups:
		key := rowOf[string](c.place)
		if c.Part == "" {
			return restoreRow(d.doc.Groups, key, c, d.restampGroup)
		}
		row, there := d.doc.Groups[key]
		if !there {
			return nil // The change made the group and deleted it: no part of it comes back alone.
		}
		var err error
		if id, isLink := strings.CutPrefix(c.Part, partLink); isLink {
			row.Links, err = d.restoreLink(row.Links, id, c)
		} else {
			err = d.restoreField(row.field(c.Part), c)
		}
		d.doc.Groups[key] = row
		return err
	case tableMarks:
		return d.restoreMark(c)
	}
	return errStep
}

func (d *draft) restampGroup(row *Group, key rowKey[string]) {
	row.ID, row.Source = key.ID, key.Source
	for _, name := range groupFields() {
		if field := row.field(name); field.stamp().Rev != 0 {
			field.restamp(d.by.Rev)
		}
	}
	if row.Rule.Stamp.Rev != 0 {
		row.Rule.restamp(d.by.Rev)
	}
	for id, link := range row.Links {
		link.Stamp.Rev = d.by.Rev
		row.Links[id] = link
	}
}

func (d *draft) restoreLink(links map[string]Link, id string, c *cell) (map[string]Link, error) {
	out := table(maps.Clone(links))
	err := restoreRow(out, id, c, func(link *Link, _ string) { link.Stamp.Rev = d.by.Rev })
	return out, err
}

func (d *draft) restoreThing(c *cell) error {
	id := ThingID(c.Key)
	delete(d.doc.at, d.doc.Things[id].address())
	return restoreRow(d.doc.Things, id, c, func(row *Thing, key ThingID) {
		row.ID = key
		d.doc.at[row.address()] = key
	})
}

func restoreRow[K comparable, V any](rows map[K]V, key K, c *cell, finish func(*V, K)) error {
	if c.Before == nil {
		delete(rows, key)
		return nil
	}
	var row V
	if err := json.Unmarshal(c.Before, &row); err != nil {
		return err
	}
	finish(&row, key)
	rows[key] = row
	return nil
}

func (d *draft) restoreField(field value, c *cell) error {
	if field == nil {
		return errStep
	}
	if c.Before == nil {
		nothing := d.by
		nothing.Said = 0
		field.clear(nothing)
		return nil
	}
	if err := field.restore(c.Before); err != nil {
		return err
	}
	field.restamp(d.by.Rev)
	return nil
}

func (d *draft) restoreMark(c *cell) error {
	key := rowOf[ThingID](c.place)
	row := d.doc.Marks[key]
	var err error
	if name, isTag := strings.CutPrefix(c.Part, partTag); isTag {
		row.Tags = table(maps.Clone(row.Tags))
		err = restoreRow(row.Tags, name, c, func(tag *Tag, _ string) { tag.Stamp.Rev = d.by.Rev })
	} else if id, isLink := strings.CutPrefix(c.Part, partLink); isLink {
		row.Links, err = d.restoreLink(row.Links, id, c)
	} else {
		err = d.restoreField(row.field(c.Part), c)
	}
	d.doc.Marks[key] = row
	return err
}

// record notes the change in its document: its id with its answer, and what it wrote over. A change that is too large to keep cannot be undone.
func (d *draft) record(id, steps string) bool {
	kept := true
	if id != "" {
		for i := range d.cells {
			_, there := d.doc.stampAt(d.cells[i].place)
			d.cells[i].Gone = !there
		}
		undo := undoable{Revision: d.by.Rev, At: d.by.At, By: d.by.By, Cells: d.cells, Did: d.did, Undoes: d.undoes, Unknown: nil}
		if kept = undo.size() <= keptUndoBytes; kept && len(d.cells) != 0 {
			d.doc.Undo = trimUndo(append(slices.Clone(d.doc.Undo), undo))
		}
		d.doc.Operations = append(slices.Clone(d.doc.Operations), operation{
			ID: id, Revision: d.by.Rev, Steps: steps, Made: d.made, Kept: kept, Nothing: len(d.cells) == 0, Unknown: nil,
		})
		if over := len(d.doc.Operations) - keptOperations; over > 0 {
			d.doc.Forgotten = d.doc.Operations[over-1].Revision
			d.doc.Operations = d.doc.Operations[over:]
		}
	}
	return kept
}

func trimUndo(changes []undoable) []undoable {
	size, first := 0, len(changes)
	for first > 0 && len(changes)-first < keptUndo {
		if size += changes[first-1].size(); size > keptUndoBytes {
			break
		}
		first--
	}
	return changes[first:]
}
