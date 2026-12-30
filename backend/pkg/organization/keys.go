package organization

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"unicode/utf8"
)

// The limits bind the write only: a larger value that is there already is read, and may shrink.
const (
	maxCards        = 4096 // of the connections that are or were listed here
	maxGroups       = 200
	maxMembers      = 4096 // that are in a folder, and as many that are kept out of one
	maxViews        = 200
	maxWords        = 32
	maxTags         = 64 // on a thing
	maxTagRunes     = 64
	maxLinks        = 16 // on a thing, and on a folder
	maxTests        = 16 // in a view
	maxTestValues   = 16
	maxSteps        = 2*maxMembers + 1 // all that can be in a folder, taken out of it and put into a new one
	maxNoteBytes    = 4 << 10
	maxAddressBytes = 2 << 10 // of a link
	maxTextBytes    = 256     // of every other text
	maxIconBytes    = 64      // of the name of an icon
	maxIDBytes      = 128     // of an operation, and of an id that a client chose

	keptOperations = 1000
	keptUndo       = 100
	keptUndoBytes  = 8 << 20 // of the largest change that there can be, and of what was before it
)

// The fields of a card and of a group, as a step names them.
const (
	fieldName        = "name"
	fieldColour      = "colour"
	fieldIcon        = "icon"
	fieldOwner       = "owner"
	fieldNote        = "note"
	fieldEnvironment = "environment"
	fieldCriticality = "criticality"
	fieldFavourite   = "favourite"
	fieldPlace       = "place"
	fieldParent      = "parent"
)

// value is a field of any type, as a change reads and writes it.
type value interface {
	set() bool
	stamp() Stamp
	// say sets the field to what raw holds and clear empties it. Members that this build does not know stay.
	say(raw jsontext.Value, by Stamp) error
	clear(by Stamp)
	image() (jsontext.Value, error)
	restore(raw jsontext.Value) error
	said() (jsontext.Value, error)
	// restamp says that the field was written at a revision, and leaves when its value was said.
	restamp(revision uint64)
	size() int
}

func (f *Field[T]) set() bool    { return f.Set }
func (f *Field[T]) stamp() Stamp { return f.Stamp }

func (f *Field[T]) say(raw jsontext.Value, by Stamp) error {
	var said T
	if err := json.Unmarshal(raw, &said); err != nil {
		return errValue
	}
	by.Unknown = f.Stamp.Unknown
	f.Set, f.Value, f.Stamp = true, said, by
	return nil
}

func (f *Field[T]) clear(by Stamp) {
	var nothing T
	by.Unknown = f.Stamp.Unknown
	f.Set, f.Value, f.Stamp = false, nothing, by
}

func (f *Field[T]) image() (jsontext.Value, error) { return json.Marshal(f, json.Deterministic(true)) }

func (f *Field[T]) restore(raw jsontext.Value) error {
	var was Field[T]
	err := json.Unmarshal(raw, &was)
	*f = was
	return err
}

func (f *Field[T]) said() (jsontext.Value, error) { return json.Marshal(f.Value) }

func (f *Field[T]) restamp(revision uint64) { f.Stamp.Rev = revision }

// size is the length of a text, and zero for everything else.
func (f *Field[T]) size() int {
	if text, ok := any(f.Value).(string); ok {
		return len(text)
	}
	return 0
}

// field is a field of a card by its name, and nil for a name that is none.
func (m *Marks) field(name string) value {
	switch name {
	case fieldOwner:
		return &m.Owner
	case fieldNote:
		return &m.Note
	case fieldEnvironment:
		return &m.Environment
	case fieldCriticality:
		return &m.Criticality
	case fieldFavourite:
		return &m.Favourite
	}
	return nil
}

func markFields() []string {
	return []string{fieldOwner, fieldNote, fieldEnvironment, fieldCriticality, fieldFavourite}
}

// field is a field of a group by its name, and nil for a name that is none.
func (g *Group) field(name string) value {
	switch name {
	case fieldName:
		return &g.Name
	case fieldColour:
		return &g.Colour
	case fieldIcon:
		return &g.Icon
	case fieldPlace:
		return &g.Place
	case fieldParent:
		return &g.Parent
	case fieldNote:
		return &g.Note
	case fieldOwner:
		return &g.Owner
	}
	return nil
}

func groupFields() []string {
	return []string{fieldName, fieldColour, fieldIcon, fieldPlace, fieldParent, fieldNote, fieldOwner}
}

func textLimit(name string) int {
	if name == fieldNote {
		return maxNoteBytes
	}
	return maxTextBytes
}

// RefusalError is a sentence that says why a change was not made. Nothing of the change is written.
type RefusalError string

func (r RefusalError) Error() string { return string(r) }

const (
	// ErrReadAgain refuses a change whose id is no longer kept, so that nobody can say whether it was made before.
	ErrReadAgain RefusalError = "It is not known whether this change was made before. Read again, and make it if it is not there."
	// ErrOtherSteps refuses an operation id that another change had.
	ErrOtherSteps RefusalError = "This change has the id of another one."
	// ErrNewer refuses every change of a document that a newer build wrote.
	ErrNewer RefusalError = "What you organized was saved by a newer version of Omniview. It is shown here and cannot be changed."
	// ErrClosed refuses a change after the end of the host began.
	ErrClosed RefusalError = "Omniview is closing."

	errValue     RefusalError = "This value cannot be saved here."
	errStep      RefusalError = "This change is not one that Omniview knows."
	errThing     RefusalError = "This connection has no card."
	errGroup     RefusalError = "This folder is not there."
	errView      RefusalError = "This view is not there."
	errWord      RefusalError = "This word is not there."
	errForeign   RefusalError = "A newer version of Omniview added something to this, so this change is not undone here."
	errTaken     RefusalError = "Another folder has this id."
	errThere     RefusalError = "This environment is there already."
	errInvisible RefusalError = "This holds characters that do not show, or more than one line. Take them out."
	errUsed      RefusalError = "Something else uses this now."
	errMissing   RefusalError = "This needs the revision that you saw. Read again."
)

// errActor is a fault of the caller, not of the person.
var errActor = errors.New("a change says who makes it (organization.As)")

type counted struct {
	before, after, most int
	sentence            string
}

// overLimits refuses a document in which something is over its limit and larger than it was.
func overLimits(before, after *document) error {
	wasIn, wasOut := before.memberCounts()
	in, out := after.memberCounts()
	for _, c := range []counted{
		{len(before.Groups), len(after.Groups), maxGroups, "You can have at most %d folders."},
		{wasIn, in, maxMembers, "Your folders can hold at most %d connections in all."},
		{wasOut, out, maxMembers, "Your folders can keep out at most %d connections in all."},
		{before.cards(after), after.cards(after), maxCards, "You can have at most %d cards."},
		{len(before.Views), len(after.Views), maxViews, "You can have at most %d views."},
		{len(before.Words), len(after.Words), maxWords, "You can have at most %d environments."},
	} {
		if err := c.refusal(); err != nil {
			return err
		}
	}
	for key, marks := range after.Marks {
		if err := overCardLimits(before.Marks[key], marks); err != nil {
			return err
		}
	}
	for key, group := range after.Groups {
		was := before.Groups[key]
		for _, name := range groupFields() {
			if err := overText(was.field(name).size(), group.field(name).size(), textLimit(name)); err != nil {
				return err
			}
		}
		if err := (counted{len(was.Links), len(group.Links), maxLinks, "A folder can have at most %d links."}).refusal(); err != nil {
			return err
		}
	}
	return nil
}

func (c counted) refusal() error {
	if c.after > c.most && c.after > c.before {
		return RefusalError(fmt.Sprintf(c.sentence, c.most))
	}
	return nil
}

func overText(before, after, most int) error {
	if after > most && after > before {
		return RefusalError(fmt.Sprintf("This text is too long: at most %d bytes.", most))
	}
	return nil
}

func overCardLimits(was, is Marks) error {
	for _, name := range markFields() {
		if err := overText(was.field(name).size(), is.field(name).size(), textLimit(name)); err != nil {
			return err
		}
	}
	if err := (counted{len(was.Tags), len(is.Tags), maxTags, "A connection can have at most %d tags."}).refusal(); err != nil {
		return err
	}
	return counted{len(was.Links), len(is.Links), maxLinks, "A connection can have at most %d links."}.refusal()
}

// memberCounts are how many connections are in the folders, and how many are kept out of them.
func (d *document) memberCounts() (int, int) {
	in := 0
	for _, member := range d.Members {
		if member.In {
			in++
		}
	}
	return in, len(d.Members) - in
}

// cards counts the connections of which something is said and that are or were listed here. One that only is in a folder has no card, and another one does not count: nobody can take it away by its connection.
func (d *document) cards(listed *document) int {
	said := map[ThingID]bool{}
	for key, marks := range d.Marks {
		if _, there := listed.Addresses[d.Things[key.ID].address()]; there && marks.said() {
			said[key.ID] = true
		}
	}
	return len(said)
}

func tagTooLong(text string) bool { return utf8.RuneCountInString(text) > maxTagRunes }
