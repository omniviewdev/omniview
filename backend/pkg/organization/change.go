package organization

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
	"github.com/omniviewdev/omniview/internal/systemdigest"
)

// Verb is what a step does.
type Verb string

// The verbs. Tags, links and members are added and taken away one at a time, so two people who do it do not conflict.
const (
	Set         Verb = "set"         // Thing or Group, Field, Value, Was
	Clear       Verb = "clear"       // Thing or Group, Field, Was
	AddTag      Verb = "addTag"      // Thing, Value: the text
	DropTag     Verb = "dropTag"     // Thing, Value: the text
	PutLink     Verb = "putLink"     // Thing or Group, Field: its id or nothing for a new one, Value: {title, address}, Was when it is there or was
	DropLink    Verb = "dropLink"    // Thing or Group, Field: its id, Was when it is there
	CreateGroup Verb = "createGroup" // Group: its id or nothing, Value: as of groupValue
	DeleteGroup Verb = "deleteGroup" // Group. Its members and the views of it end with it, and no connection does. The folders in it move up
	AddMember   Verb = "addMember"   // Group, Thing
	KeepOut     Verb = "keepOut"     // Group, Thing: a member that no rule brings in
	DropMember  Verb = "dropMember"  // Group, Thing
	PutWord     Verb = "putWord"     // Field: its id, Value: {label, production}, Was
	DropWord    Verb = "dropWord"    // Field: its id
	PutView     Verb = "putView"     // View: its id or nothing for a new one, Value: as of ViewValue, Was
	DropView    Verb = "dropView"    // View
	Move        Verb = "move"        // one of the lists, Beside or BesideAt: the neighbour that the person saw, Value: "before" or "after"
)

// Step is one part of a change. A thing is named by its id, or by its address: a connection that has no card yet gets one.
type Step struct {
	Do    Verb           `json:"do"`
	Thing ThingID        `json:"thing,omitzero"`
	At    *AddressKey    `json:"at,omitzero"`
	Group string         `json:"group,omitzero"`
	View  string         `json:"view,omitzero"`
	Field string         `json:"field,omitzero"`
	Value jsontext.Value `json:"value,omitzero"`
	// Was is the revision of the value that the caller saw, zero for one that was never written. A value of which there is one needs it.
	Was    *uint64 `json:"was,omitzero"`
	Beside string  `json:"beside,omitzero"`
	// BesideAt is the neighbour of a member, named by its address as At names the member.
	BesideAt *AddressKey `json:"besideAt,omitzero"`
}

// Change is made whole or not at all.
type Change struct {
	// Operation names the change: the same one again gets the first answer and is not made twice.
	Operation string `json:"operation"`
	// Seen is the revision that the caller had read: what it says of a system is of the one that was there then.
	Seen  uint64 `json:"seen"`
	Steps []Step `json:"steps"`
}

// Result is the answer to a change.
type Result struct {
	// Revision is the one that the change made. It is zero when the change conflicts, and nothing is written.
	Revision  uint64     `json:"revision"`
	Conflicts []Conflict `json:"conflicts,omitempty"`
	// Again says that the change was made before.
	Again bool `json:"again,omitzero"`
	// Made are the ids of what the steps made, in their order.
	Made []string `json:"made,omitempty"`
	// Final says that the change is too large to be undone.
	Final bool `json:"final,omitzero"`
	// Nothing says that all of it was so before: there is nothing to undo.
	Nothing bool `json:"nothing,omitzero"`
	// Count is how many connections the change put in a folder or took out, as long as it can be undone.
	Count int `json:"count,omitzero"`
}

// Conflict is a value that is not the one that the caller saw: what it is now, who wrote it and when.
type Conflict struct {
	Step int `json:"step"`
	// Doubt says that the step is of the system that the caller saw, and that there may be another one since. Revision is then the one that this is known at: a change that has seen it
	// is of the system that is there now. The members after it are empty.
	Doubt Doubt `json:"doubt,omitempty"`
	// Taken is the folder that stands beside and has the name already. The members after it are empty.
	Taken    string         `json:"taken,omitempty"`
	Set      bool           `json:"set"`
	Value    jsontext.Value `json:"value,omitzero"`
	Revision uint64         `json:"revision"`
	By       Actor          `json:"by"`
	At       time.Time      `json:"at,omitzero"`
}

type actorKey struct{}

// As is the context of a call that somebody makes. The host's own services know who calls: a client never says it.
func As(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func actorOf(ctx context.Context) (Actor, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if actor, _ := ctx.Value(actorKey{}).(Actor); actor != "" && utf8.ValidString(string(actor)) {
		return actor, nil
	}
	return "", errActor
}

// digestOfSteps tells two changes of one id apart, and holds nothing of what was typed.
func digestOfSteps(steps any) (string, error) {
	raw, err := json.Marshal(steps, json.Deterministic(true))
	if err != nil {
		return "", errValue
	}
	return systemdigest.Of(string(raw)).Hex(), nil
}

// draft is a change while it is made: the document before it, and the one after it.
type draft struct {
	base, doc *document
	by        Stamp
	cells     []cell // what it writes over, each place once
	touched   map[place]bool
	made      []string
	created   string                   // the folder that was made last
	done      []did                    // what each step did
	did       did                      // what they did together
	undoes    uint64                   // the revision that an undo takes back
	had       map[rowKey[ThingID]]bool // the cards that an undo gives a word back that was not there when they lost it
}

func newDraft(base *document, revision uint64, actor Actor, at time.Time) *draft {
	return &draft{
		base: base, doc: base.draftOf(), cells: nil, touched: map[place]bool{}, made: nil, had: map[rowKey[ThingID]]bool{}, created: "", done: nil, did: did{Verb: "", Count: 0, Group: "", Unknown: nil}, undoes: 0,
		by: Stamp{Rev: revision, Said: revision, At: at, By: actor, Unknown: nil},
	}
}

// stampOver is the stamp of the draft over an older one, whose unknown members stay.
func (d *draft) stampOver(old Stamp) Stamp {
	by := d.by
	by.Unknown = old.Unknown
	return by
}

// steps makes the steps. Conflicts are all of them; an error is of the first step that is refused.
func (d *draft) steps(steps []Step) ([]Conflict, error) {
	var conflicts []Conflict
	for i := range steps {
		conflict, err := d.step(steps[i])
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			conflict.Step = i
			conflicts = append(conflicts, *conflict)
		}
		d.done = append(d.done, d.doneBy(&steps[i]))
	}
	if len(conflicts) != 0 {
		return conflicts, nil // Not all of it was made: where the folders will stand is judged when it is.
	}
	taken, err := d.judged(steps)
	if taken != nil {
		conflicts = append(conflicts, *taken)
	}
	return conflicts, err
}

func (d *draft) step(s Step) (*Conflict, error) {
	switch s.Do {
	case Set, Clear:
		return d.setField(s)
	case AddTag, DropTag:
		return nil, d.tag(s)
	case PutLink, DropLink:
		return d.link(s)
	case CreateGroup:
		return nil, d.createGroup(s)
	case DeleteGroup:
		return nil, d.deleteGroup(s.Group)
	case AddMember, KeepOut, DropMember:
		return nil, d.member(s)
	case PutWord:
		return d.putWord(s)
	case DropWord:
		return nil, d.dropWord(WordID(s.Field))
	case PutView:
		return d.putView(s)
	case DropView:
		return nil, d.dropView(s.View)
	case Move:
		return nil, d.move(s)
	}
	return nil, errStep
}

// thing is the thing of a step. One that only has an address is made.
func (d *draft) thing(s Step) (ThingID, error) {
	if s.At == nil {
		if _, there := d.doc.Things[s.Thing]; !there {
			return "", errThing
		}
		return s.Thing, nil
	}
	key := *s.At
	if id, there := d.doc.at[key]; there {
		return id, nil
	}
	if s.Thing != "" || !validAddress(key) {
		return "", errThing
	}
	id := ThingID("c_" + rand.Text())
	if err := d.keep(place{Table: tableThings, Key: string(id), Part: ""}); err != nil {
		return "", err
	}
	d.doc.Things[id] = Thing{ID: id, Kind: kindConnection, Plugin: key.Plugin, Connection: key.Connection, PutAway: time.Time{}, Unknown: nil}
	d.doc.at[key] = id
	d.made = append(d.made, string(id))
	return id, nil
}

// present is the thing of an address, or the one that is named by its id. It makes none: nothing for an address that has none.
func (d *draft) present(id ThingID, at *AddressKey) ThingID {
	if at == nil {
		return id
	}
	return d.doc.at[*at]
}

// checked is whether the value of a place is the one that the caller saw. It is asked of the document before the change.
func (d *draft) checked(s Step, at place) (*Conflict, error) {
	if s.Was == nil {
		return nil, errMissing
	}
	now, there := d.base.stampAt(at)
	if now.Rev == *s.Was {
		return nil, nil //nolint:nilnil // No conflict and no refusal.
	}
	raw, err := d.base.saidAt(at)
	return &Conflict{Step: 0, Doubt: "", Set: there && raw != nil, Value: raw, Revision: now.Rev, By: now.By, At: now.At}, err
}

func (d *draft) setField(s Step) (*Conflict, error) {
	if (s.Group == "") == (s.Thing == "" && s.At == nil) {
		return nil, errStep
	}
	if s.Group != "" {
		group := rowKey[string]{ID: s.Group, Source: Person}
		row, there := d.doc.Groups[group]
		if !there {
			return nil, errGroup
		}
		conflict, err := d.writeField(s, place{Table: tableGroups, Key: group.text(), Part: s.Field}, row.field(s.Field), d.places())
		d.doc.Groups[group] = row
		return conflict, err
	}
	id, err := d.thing(s)
	if err != nil {
		return nil, err
	}
	marks := rowKey[ThingID]{ID: id, Source: Person}
	row := d.doc.Marks[marks]
	conflict, err := d.writeField(s, place{Table: tableMarks, Key: marks.text(), Part: s.Field}, row.field(s.Field), d.favourites())
	d.doc.Marks[marks] = row
	return conflict, err
}

// writeField sets or clears one field. orders are the places of the list that a field with an order belongs to.
func (d *draft) writeField(s Step, at place, field value, orders []ordered) (*Conflict, error) {
	if field == nil {
		return nil, errStep
	}
	conflict, err := d.checked(s, at)
	if conflict != nil || err != nil {
		return conflict, err
	}
	raw := s.Value
	if s.Do == Set {
		if raw, err = d.valueOf(s, field, orders); err != nil {
			return nil, err
		}
	}
	if err = d.keep(at); err != nil {
		return nil, err
	}
	if s.Do == Clear {
		field.clear(d.by)
		return nil, nil //nolint:nilnil // No conflict and no refusal.
	}
	return nil, field.say(raw, d.by)
}

// valueOf is what a step sets a field to. A place in a list is said as true: it is the last one, or stays where it is.
func (d *draft) valueOf(s Step, field value, orders []ordered) (jsontext.Value, error) {
	if s.Field == fieldFavourite || s.Field == fieldPlace {
		if string(s.Value) != "true" {
			return nil, errValue
		}
		if field.set() {
			return field.said()
		}
		return json.Marshal(lastOf(orders))
	}
	text, err := textOf(s.Value)
	if err != nil {
		return nil, err
	}
	if said, saidErr := field.said(); saidErr == nil && field.set() && string(said) == string(s.Value) {
		return said, nil // It is said again, also where this build does not know what it is.
	}
	if s.Field != fieldNote {
		if err = shows(text, true); err != nil {
			return nil, err
		}
	}
	switch s.Field {
	case fieldEnvironment:
		if !d.doc.word(WordID(text)) {
			return nil, errWord
		}
	case fieldCriticality:
		if Criticality(text) != Critical {
			return nil, errValue
		}
	case fieldColour:
		if !slices.Contains(folderColours(), text) {
			return nil, errValue
		}
	case fieldIcon:
		if !iconName(text) {
			return nil, errValue
		}
	case fieldParent:
		if !d.doc.Groups[rowKey[string]{ID: text, Source: Person}].Place.Set {
			return nil, errGroup
		}
	}
	return json.Marshal(text)
}

func (d *document) word(id WordID) bool {
	if _, usual := standardWord(id); usual {
		return true
	}
	for key := range d.Words {
		if key.ID == id {
			return true
		}
	}
	return false
}

func (d *document) group(id string) bool {
	for key := range d.Groups {
		if key.ID == id {
			return true
		}
	}
	return false
}

// textOf is a text that says something, without the space around it.
func textOf(raw jsontext.Value) (string, error) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", errValue
	}
	if text = strings.TrimSpace(text); text == "" {
		return "", errValue
	}
	return text, nil
}

// Joiners are in emoji and in some scripts, where they change what is seen.
const joiners = "\u200c\u200d"

// blanks are letters and marks that nobody sees.
const blanks = "\u034f\u115f\u1160\u2800\u3164\uffa0"

// shows refuses a text of one line that holds something that a person does not see: two that look alike would not be the same.
func shows(text string, joined bool) error {
	if strings.ContainsFunc(text, func(r rune) bool {
		if joined && strings.ContainsRune(joiners, r) {
			return false
		}
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || strings.ContainsRune(blanks, r)
	}) {
		return errInvisible
	}
	return nil
}

func withoutJoiners(text string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(joiners, r) {
			return -1
		}
		return r
	}, text)
}

func (d *draft) tag(s Step) error {
	text, err := textOf(s.Value)
	if err != nil {
		return err
	}
	id, err := d.thing(s)
	if err != nil {
		return err
	}
	key, folded := rowKey[ThingID]{ID: id, Source: Person}, textfold.Fold(text)
	row := d.doc.Marks[key]
	old, there := row.Tags[folded]
	if s.Do == DropTag && !there {
		return nil
	}
	if s.Do == AddTag && tagTooLong(text) {
		return RefusalError("A tag has at most 64 characters.")
	}
	if err = shows(text, true); s.Do == AddTag && !there && err != nil {
		return err
	}
	if err = d.keep(place{Table: tableMarks, Key: key.text(), Part: partTag + folded}); err != nil {
		return err
	}
	row.Tags = table(maps.Clone(row.Tags))
	if s.Do == DropTag {
		delete(row.Tags, folded)
	} else {
		old.Text, old.Stamp = text, d.stampOver(old.Stamp)
		row.Tags[folded] = old
	}
	d.doc.Marks[key] = row
	return nil
}

// linked are the links that a step is of, of a card or of a folder: where they are, and what puts them there.
type linked struct {
	at    place
	links map[string]Link
	put   func(map[string]Link)
}

func (d *draft) linksOf(s Step) (linked, error) {
	var none linked
	if (s.Group == "") == (s.Thing == "" && s.At == nil) {
		return none, errStep
	}
	if s.Group != "" {
		key := rowKey[string]{ID: s.Group, Source: Person}
		row, there := d.doc.Groups[key]
		if !there {
			return none, errGroup
		}
		return linked{at: place{Table: tableGroups, Key: key.text(), Part: ""}, links: row.Links, put: func(links map[string]Link) {
			row.Links = links
			d.doc.Groups[key] = row
		}}, nil
	}
	thing, err := d.thing(s)
	if err != nil {
		return none, err
	}
	key := rowKey[ThingID]{ID: thing, Source: Person}
	return linked{at: place{Table: tableMarks, Key: key.text(), Part: ""}, links: d.doc.Marks[key].Links, put: func(links map[string]Link) {
		row := d.doc.Marks[key]
		row.Links = links
		d.doc.Marks[key] = row
	}}, nil
}

func (d *draft) link(s Step) (*Conflict, error) {
	of, err := d.linksOf(s)
	if err != nil {
		return nil, err
	}
	id, at := s.Field, of.at
	at.Part = partLink + id
	old, there := of.links[id]
	if s.Do == DropLink && !there {
		return nil, nil //nolint:nilnil // No conflict and no refusal.
	}
	if there || s.Was != nil {
		conflict, checkErr := d.checked(s, at)
		if conflict != nil && !there {
			gone := d.base.tookAwayAt(at)
			conflict.By, conflict.At = gone.By, gone.At
		}
		if conflict != nil || checkErr != nil {
			return conflict, checkErr
		}
	}
	if s.Do == PutLink {
		if id, err = d.idOf(id, "l_"); err != nil {
			return nil, err
		}
		if old, err = linkOf(s.Value, old); err != nil {
			return nil, err
		}
		at.Part = partLink + id
	}
	if err = d.keep(at); err != nil {
		return nil, err
	}
	links := table(maps.Clone(of.links))
	if s.Do == DropLink {
		delete(links, id)
	} else {
		old.Stamp = d.stampOver(old.Stamp)
		links[id] = old
	}
	of.put(links)
	return nil, nil //nolint:nilnil // No conflict and no refusal.
}

func linkOf(raw jsontext.Value, link Link) (Link, error) {
	var said struct {
		Title   string `json:"title"`
		Address string `json:"address"`
	}
	if json.Unmarshal(raw, &said) != nil {
		return link, errValue
	}
	link.Title, link.Address = strings.TrimSpace(said.Title), strings.TrimSpace(said.Address)
	address, err := url.Parse(link.Address)
	if err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Host == "" || len(link.Address) > maxAddressBytes {
		return link, RefusalError("A link needs an http or https address.")
	}
	if err = errors.Join(shows(link.Title, true), shows(link.Address, false)); err != nil {
		return link, errInvisible
	}
	if address.User != nil {
		return link, RefusalError("A link can't hold a user name or a password.")
	}
	return link, overText(0, len(link.Title), maxTextBytes)
}

// idOf is an id that a client chose, or a new one.
func (d *draft) idOf(id, prefix string) (string, error) {
	if id == "" {
		id = prefix + rand.Text()
		d.made = append(d.made, id)
		return id, nil
	}
	if len(id) > maxIDBytes || strings.ContainsFunc(id, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-'
	}) {
		return "", errValue
	}
	return id, nil
}

// groupValue is what a step says of a new group: a name, whether it is a folder, and how it looks. Each is judged as the step that sets it is.
type groupValue struct {
	Name   jsontext.Value `json:"name"`
	Folder bool           `json:"folder"`
	Colour jsontext.Value `json:"colour,omitzero"`
	Icon   jsontext.Value `json:"icon,omitzero"`
	Parent jsontext.Value `json:"parent,omitzero"`
}

func (d *draft) createGroup(s Step) error {
	var said groupValue
	if json.Unmarshal(s.Value, &said) != nil {
		return errValue
	}
	id, err := d.idOf(s.Group, "g_")
	if err != nil {
		return err
	}
	if d.doc.group(id) {
		return errTaken
	}
	key := rowKey[string]{ID: id, Source: Person}
	if err = d.keep(place{Table: tableGroups, Key: key.text(), Part: ""}); err != nil {
		return err
	}
	group := Group{ID: id, Source: Person} //nolint:exhaustruct // The other fields are not said.
	for _, one := range []struct {
		name  string
		value jsontext.Value
	}{{fieldName, said.Name}, {fieldColour, said.Colour}, {fieldIcon, said.Icon}, {fieldParent, said.Parent}} {
		if one.value == nil && one.name != fieldName {
			continue
		}
		field := group.field(one.name)
		value, valueErr := d.valueOf(Step{Field: one.name, Value: one.value}, field, nil) //nolint:exhaustruct // Only the value is judged.
		if valueErr != nil {
			return valueErr
		}
		if err = field.say(value, d.by); err != nil {
			return err
		}
	}
	if said.Folder {
		group.Place.Set, group.Place.Value, group.Place.Stamp = true, lastOf(d.places()), d.by
	}
	d.doc.Groups[key] = group
	d.created = id
	return nil
}

func (d *draft) deleteGroup(id string) error {
	key := rowKey[string]{ID: id, Source: Person}
	if _, there := d.doc.Groups[key]; !there {
		return errGroup
	}
	if err := d.keep(place{Table: tableGroups, Key: key.text(), Part: ""}); err != nil {
		return err
	}
	if err := d.moveUp(id); err != nil {
		return err
	}
	delete(d.doc.Groups, key)
	if d.doc.group(id) {
		return nil // Another source has the group too.
	}
	for member := range d.doc.Members {
		if member.Group != id {
			continue
		}
		if err := d.keep(place{Table: tableMembers, Key: member.text(), Part: ""}); err != nil {
			return err
		}
	}
	maps.DeleteFunc(d.doc.Members, func(member memberKey, _ Member) bool { return member.Group == id })
	for view, row := range d.doc.Views {
		if row.Group != id {
			continue
		}
		if err := d.keep(place{Table: tableViews, Key: view.text(), Part: ""}); err != nil {
			return err
		}
		delete(d.doc.Views, view)
	}
	return nil
}

func (d *draft) member(s Step) error {
	if !d.doc.group(s.Group) {
		return errGroup
	}
	is, said := d.doc.Members[memberKey{Group: s.Group, Thing: d.present(s.Thing, s.At), Source: Person}]
	if said == (s.Do != DropMember) && (!said || is.In == (s.Do == AddMember)) {
		return nil // It is so already: what is not written is nobody's to undo.
	}
	id, err := d.thing(s)
	if err != nil {
		return err
	}
	key := memberKey{Group: s.Group, Thing: id, Source: Person}
	row, there := d.doc.Members[key]
	if err = d.keep(place{Table: tableMembers, Key: key.text(), Part: ""}); err != nil {
		return err
	}
	if s.Do == DropMember {
		delete(d.doc.Members, key)
		return nil
	}
	if !there {
		row.Group, row.Thing, row.Source, row.Order = key.Group, key.Thing, key.Source, lastOf(d.membersOf(s.Group))
	}
	row.In, row.Stamp = s.Do == AddMember, d.stampOver(row.Stamp)
	d.doc.Members[key] = row
	return nil
}

func (d *draft) putWord(s Step) (*Conflict, error) {
	var said struct {
		Label      string `json:"label"`
		Production bool   `json:"production"`
	}
	if json.Unmarshal(s.Value, &said) != nil || strings.TrimSpace(said.Label) == "" || s.Field == "" {
		return nil, errValue
	}
	label := strings.TrimSpace(said.Label)
	id, err := d.idOf(s.Field, "")
	if err != nil {
		return nil, err
	}
	if err = shows(label, true); err != nil {
		return nil, err
	}
	for _, other := range d.doc.words() {
		if other.ID != WordID(id) && textfold.Fold(withoutJoiners(other.Label)) == textfold.Fold(withoutJoiners(label)) {
			return nil, errThere
		}
	}
	key := rowKey[WordID]{ID: WordID(id), Source: Person}
	at := place{Table: tableWords, Key: key.text(), Part: ""}
	if conflict, checkErr := d.checked(s, at); conflict != nil || checkErr != nil {
		return conflict, checkErr
	}
	if err = d.keep(at); err != nil {
		return nil, err
	}
	row := d.doc.Words[key]
	row.ID, row.Source = key.ID, key.Source
	row.Label, row.Production, row.Stamp = label, said.Production, d.stampOver(row.Stamp)
	d.doc.Words[key] = row
	return nil, overText(0, len(row.Label), maxTextBytes)
}

func (d *draft) dropWord(id WordID) error {
	key := rowKey[WordID]{ID: id, Source: Person}
	if _, there := d.doc.Words[key]; !there {
		return errWord
	}
	if err := d.keep(place{Table: tableWords, Key: key.text(), Part: ""}); err != nil {
		return err
	}
	delete(d.doc.Words, key)
	if d.doc.word(id) {
		return nil
	}
	for _, marks := range d.doc.Marks {
		if marks.Environment.Set && marks.Environment.Value == id {
			return errUsed
		}
	}
	return nil
}

// ViewValue is what a step says of a view.
type ViewValue struct {
	Name         string   `json:"name"`
	Tests        []Test   `json:"tests,omitempty"`
	Words        []string `json:"words,omitempty"`
	Group        string   `json:"group,omitzero"`
	Sort         string   `json:"sort,omitzero"`
	Presentation string   `json:"presentation,omitzero"`
}

func (v ViewValue) refusal() error {
	if strings.TrimSpace(v.Name) == "" || len(v.Tests) > maxTests || len(v.Words) > maxTests {
		return errValue
	}
	for _, text := range slices.Concat([]string{v.Name, v.Sort, v.Presentation}, v.Words) {
		if err := overText(0, len(text), maxTextBytes); err != nil {
			return err
		}
	}
	for _, test := range v.Tests {
		if test.Key == "" || test.Op == "" || len(test.Values) > maxTestValues {
			return errValue
		}
		for _, text := range append(slices.Clone(test.Values), test.Key, test.Op) {
			if err := overText(0, len(text), maxTextBytes); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *draft) putView(s Step) (*Conflict, error) {
	var said ViewValue
	if json.Unmarshal(s.Value, &said) != nil {
		return nil, errValue
	}
	if err := said.refusal(); err != nil {
		return nil, err
	}
	if said.Group != "" && !d.doc.group(said.Group) {
		return nil, errGroup
	}
	id, err := d.idOf(s.View, "v_")
	if err != nil {
		return nil, err
	}
	key := rowKey[string]{ID: id, Source: Person}
	at := place{Table: tableViews, Key: key.text(), Part: ""}
	if conflict, checkErr := d.checked(s, at); conflict != nil || checkErr != nil {
		return conflict, checkErr
	}
	if err = d.keep(at); err != nil {
		return nil, err
	}
	row, there := d.doc.Views[key]
	if !there {
		row.ID, row.Source, row.On, row.Order = key.ID, key.Source, onConnections, lastOf(d.views())
	}
	row.Name, row.Tests, row.Words = strings.TrimSpace(said.Name), said.Tests, said.Words
	row.Group, row.Sort, row.Presentation, row.Stamp = said.Group, said.Sort, said.Presentation, d.stampOver(row.Stamp)
	d.doc.Views[key] = row
	return nil, nil //nolint:nilnil // No conflict and no refusal.
}

func (d *draft) dropView(id string) error {
	key := rowKey[string]{ID: id, Source: Person}
	if _, there := d.doc.Views[key]; !there {
		return errView
	}
	if err := d.keep(place{Table: tableViews, Key: key.text(), Part: ""}); err != nil {
		return err
	}
	delete(d.doc.Views, key)
	return nil
}

// ordered is an item of a list that a person put in order.
type ordered struct {
	id string
	at Order
}

func inOrder(items []ordered) []ordered {
	slices.SortFunc(items, func(a, b ordered) int { return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.id, b.id)) })
	return items
}

func lastOf(items []ordered) Order {
	if len(items) == 0 {
		return orderAfter("")
	}
	return orderAfter(items[len(items)-1].at)
}

func (d *draft) favourites() []ordered {
	var items []ordered
	for key, marks := range d.doc.Marks {
		if key.Source == Person && marks.Favourite.Set {
			items = append(items, ordered{string(key.ID), marks.Favourite.Value})
		}
	}
	return inOrder(items)
}

func (d *draft) places() []ordered {
	var items []ordered
	for key, group := range d.doc.Groups {
		if key.Source == Person && group.Place.Set {
			items = append(items, ordered{key.ID, group.Place.Value})
		}
	}
	return inOrder(items)
}

func (d *draft) membersOf(group string) []ordered {
	var items []ordered
	for key, member := range d.doc.Members {
		if key.Source == Person && key.Group == group {
			items = append(items, ordered{string(key.Thing), member.Order})
		}
	}
	return inOrder(items)
}

func (d *draft) views() []ordered {
	var items []ordered
	for key, view := range d.doc.Views {
		if key.Source == Person {
			items = append(items, ordered{key.ID, view.Order})
		}
	}
	return inOrder(items)
}

// movedPast is the place of an item that is put before or after another one, and whether that moves it. Nothing moves when either is gone, or when
// the item is on that side already: a move that two people make is made once.
func movedPast(items []ordered, id, beside string, after bool) (Order, bool) {
	from := slices.IndexFunc(items, func(o ordered) bool { return o.id == id })
	at := slices.IndexFunc(items, func(o ordered) bool { return o.id == beside })
	if from < 0 || at < 0 || from == at || (from > at) == after {
		return "", false
	}
	switch {
	case after && at == len(items)-1:
		return orderAfter(items[at].at), true
	case after:
		return orderBetween(items[at].at, items[at+1].at), true
	case at == 0:
		return orderBefore(items[at].at), true
	default:
		return orderBetween(items[at-1].at, items[at].at), true
	}
}

func (d *draft) move(s Step) error {
	var side string
	if json.Unmarshal(s.Value, &side) != nil || side != "before" && side != "after" {
		return errValue
	}
	after := side == "after"
	switch {
	case s.View != "":
		key := rowKey[string]{ID: s.View, Source: Person}
		return d.moveRow(movedTo(movedPast(d.views(), s.View, s.Beside, after)), place{Table: tableViews, Key: key.text(), Part: ""}, func(to Order) {
			row := d.doc.Views[key]
			row.Order, row.Stamp = to, d.stampOver(row.Stamp)
			d.doc.Views[key] = row
		})
	case s.Group != "" && (s.Thing != "" || s.At != nil):
		key := memberKey{Group: s.Group, Thing: d.present(s.Thing, s.At), Source: Person}
		beside := string(d.present(ThingID(s.Beside), s.BesideAt))
		return d.moveRow(movedTo(movedPast(d.membersOf(s.Group), string(key.Thing), beside, after)), place{Table: tableMembers, Key: key.text(), Part: ""}, func(to Order) {
			row := d.doc.Members[key]
			row.Order, row.Stamp = to, d.stampOver(row.Stamp)
			d.doc.Members[key] = row
		})
	case s.Group != "":
		key := rowKey[string]{ID: s.Group, Source: Person}
		return d.moveRow(movedTo(movedPast(d.places(), s.Group, s.Beside, after)), place{Table: tableGroups, Key: key.text(), Part: fieldPlace}, func(to Order) {
			row := d.doc.Groups[key]
			row.Place.Value, row.Place.Stamp = to, d.stampOver(row.Place.Stamp)
			d.doc.Groups[key] = row
		})
	case s.Thing != "":
		key := rowKey[ThingID]{ID: s.Thing, Source: Person}
		return d.moveRow(movedTo(movedPast(d.favourites(), string(s.Thing), s.Beside, after)), place{Table: tableMarks, Key: key.text(), Part: fieldFavourite}, func(to Order) {
			row := d.doc.Marks[key]
			row.Favourite.Value, row.Favourite.Stamp = to, d.stampOver(row.Favourite.Stamp)
			d.doc.Marks[key] = row
		})
	}
	return errStep
}

type destination struct {
	to    Order
	moves bool
}

func movedTo(to Order, moves bool) destination { return destination{to: to, moves: moves} }

func (d *draft) moveRow(to destination, at place, write func(Order)) error {
	if !to.moves {
		return nil
	}
	if err := d.keep(at); err != nil {
		return err
	}
	write(to.to)
	return nil
}
