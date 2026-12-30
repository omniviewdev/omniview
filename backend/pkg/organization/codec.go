package organization

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/systemdigest"
)

// format is the version of the document. A member that protects something raises it, because an older build that only carries the member would
// ignore it. A document of a newer format is shown and never written over.
const format = 1

// sumBytes is the length of the first line, without its end: the SHA-256 of all that follows, in hex.
const sumBytes = 2 * sha256.Size

var (
	errDamaged = errors.New("the organization file is damaged")
	// The parts of a damaged document are named by what they are, never by their text: a person typed it.
	errDangling = errors.New("a row names something that is not there")
	errRow      = errors.New("a row is not one that this host writes")
)

// document is everything that is stored. One that was published is never changed: a change makes a copy of it.
type document struct {
	Format   int    `json:"format"`
	Revision uint64 `json:"revision"`
	// Forgotten is the revision of the newest operation whose id was dropped.
	Forgotten uint64                    `json:"forgotten,omitzero"`
	Things    map[ThingID]Thing         `json:"things"`
	Addresses map[AddressKey]Address    `json:"addresses"`
	Words     map[rowKey[WordID]]Word   `json:"words"`
	Views     map[rowKey[string]]View   `json:"views"`
	Marks     map[rowKey[ThingID]]Marks `json:"marks"`
	Groups    map[rowKey[string]]Group  `json:"groups"`
	Members   map[memberKey]Member      `json:"members"`
	// Dropped counts what of the evidence was dropped, not taken, or lost with a file, and DroppedAt is the revision of the last time.
	Dropped    uint64      `json:"dropped,omitzero"`
	DroppedAt  uint64      `json:"droppedAt,omitzero"`
	Undo       []undoable  `json:"undo"`
	Operations []operation `json:"operations"`
	// Recoveries are what a person has not confirmed yet.
	Recoveries []Recovery `json:"recoveries,omitempty"`
	Unknown    Unknown    `json:",embed"`

	// at finds the thing of an address. It is made of Things.
	at map[AddressKey]ThingID
}

// operation is a change that was made: the same id again gets the same answer.
type operation struct {
	ID       string   `json:"id"`
	Revision uint64   `json:"revision"`
	Steps    string   `json:"steps"` // their digest
	Made     []string `json:"made,omitempty"`
	Kept     bool     `json:"kept"` // whether it could be undone when it was made
	Nothing  bool     `json:"nothing,omitzero"`
	Unknown  Unknown  `json:",embed"`
}

// undoable is what a change wrote over.
type undoable struct {
	Revision uint64    `json:"revision"`
	At       time.Time `json:"at"`
	By       Actor     `json:"by"`
	Cells    []cell    `json:"cells"`
	// Did is what the person did, and Undoes the revision of the change that this one took back.
	Did     did     `json:"did,omitzero"`
	Undoes  uint64  `json:"undoes,omitzero"`
	Unknown Unknown `json:",embed"`
}

// did is what a change did, in a word of the code: it holds nothing that a person typed.
type did struct {
	Verb  string `json:"verb"`
	Count int    `json:"count,omitzero"`
	// Group is the id of the folder that it was done to.
	Group   string  `json:"group,omitzero"`
	Unknown Unknown `json:",embed"`
}

func emptyDocument() *document {
	d := &document{Format: format} //nolint:exhaustruct // fill makes the rest.
	d.fill()
	return d
}

// fill makes what a decoded document does not say: the tables that are absent, the ids that only the keys hold, and the index.
func (d *document) fill() {
	d.Things, d.Addresses, d.Words, d.Views = table(d.Things), table(d.Addresses), table(d.Words), table(d.Views)
	d.Marks, d.Groups, d.Members = table(d.Marks), table(d.Groups), table(d.Members)
	d.at = make(map[AddressKey]ThingID, len(d.Things))
	for id, thing := range d.Things {
		thing.ID = id
		d.Things[id] = thing
		d.at[thing.address()] = id
	}
	for key, word := range d.Words {
		word.ID, word.Source = key.ID, key.Source
		d.Words[key] = word
	}
	for key, view := range d.Views {
		view.ID, view.Source = key.ID, key.Source
		d.Views[key] = view
	}
	for key, group := range d.Groups {
		group.ID, group.Source = key.ID, key.Source
		d.Groups[key] = group
	}
	for key, member := range d.Members {
		member.Group, member.Thing, member.Source = key.Group, key.Thing, key.Source
		d.Members[key] = member
	}
}

func table[K comparable, V any](rows map[K]V) map[K]V {
	if rows == nil {
		return map[K]V{}
	}
	return rows
}

// draftOf is a copy of the document that a change may write: its tables are its own, its rows are still shared. The evidence is no change's to
// write.
func (d *document) draftOf() *document {
	next := *d
	next.Things, next.Words, next.Views = maps.Clone(d.Things), maps.Clone(d.Words), maps.Clone(d.Views)
	next.Marks, next.Groups, next.Members = maps.Clone(d.Marks), maps.Clone(d.Groups), maps.Clone(d.Members)
	next.at = maps.Clone(d.at)
	return &next
}

// private has the types that have no exported form written, into the host's own file and nowhere else.
func private() json.Options {
	type address Address
	type sighting Sighting
	return json.JoinOptions(
		json.Deterministic(true),
		json.WithMarshalers(json.JoinMarshalers(
			json.MarshalToFunc(func(out *jsontext.Encoder, a Address) error { return json.MarshalEncode(out, address(a)) }),
			json.MarshalToFunc(func(out *jsontext.Encoder, s Sighting) error { return json.MarshalEncode(out, sighting(s)) }),
			json.MarshalToFunc(func(out *jsontext.Encoder, d systemdigest.Digest) error {
				return out.WriteToken(jsontext.String(d.Hex()))
			}),
		)),
		json.WithUnmarshalers(json.UnmarshalFunc(func(raw []byte, d *systemdigest.Digest) error {
			var text string
			if err := json.Unmarshal(raw, &text); err != nil {
				return err
			}
			parsed, err := systemdigest.Parse(text)
			*d = parsed
			return err
		})),
	)
}

// encode writes a document as its file holds it.
func encode(d *document) ([]byte, error) {
	body, err := json.Marshal(d, private())
	if err != nil {
		return nil, fmt.Errorf("write the organization document: %w", err)
	}
	return summed(body), nil
}

func summed(body []byte) []byte {
	sum := sha256.Sum256(body)
	out := make([]byte, 0, sumBytes+1+len(body))
	out = hex.AppendEncode(out, sum[:])
	return append(append(out, '\n'), body...)
}

// bodyOf is what follows the first line, if the line is of it.
func bodyOf(raw []byte) ([]byte, bool) {
	if len(raw) <= sumBytes || raw[sumBytes] != '\n' {
		return nil, false
	}
	body := raw[sumBytes+1:]
	return body, bytes.Equal(raw[:sumBytes], summed(body)[:sumBytes])
}

// decode reads what encode wrote. An error is errDamaged and says nothing of what the file holds. A sound document of a newer format of which this
// build can make nothing is an empty one of that format.
func decode(raw []byte) (*document, error) {
	body, sound := bodyOf(raw)
	if !sound {
		return nil, errDamaged
	}
	var head struct {
		Format   int    `json:"format"`
		Revision uint64 `json:"revision"`
	}
	if json.Unmarshal(body, &head) != nil || head.Format < 1 {
		return nil, errDamaged
	}
	d := &document{} //nolint:exhaustruct // It is read.
	err := json.Unmarshal(body, d, private())
	if err == nil {
		d.fill()
		err = d.validate()
	}
	switch {
	case err == nil:
		return d, nil
	case head.Format > format:
		d = emptyDocument()
		d.Format, d.Revision = head.Format, head.Revision
		return d, nil
	default:
		return nil, errDamaged
	}
}

// validate is asked before each write and at each open, so that nothing is written that the next start would refuse: what a row names is there.
func (d *document) validate() error {
	if len(d.at) != len(d.Things) {
		return errRow // Two things of one address.
	}
	for id, thing := range d.Things {
		if !soundKey(id, Person) || thing.Kind == "" || !validAddress(thing.address()) {
			return errRow
		}
	}
	for key, address := range d.Addresses {
		if !validAddress(key) || !address.sound(d.Revision) {
			return errRow
		}
	}
	if !soundKeys(d.Words) || !soundKeys(d.Views) || !soundKeys(d.Marks) || !soundKeys(d.Groups) {
		return errRow
	}
	for key := range d.Members {
		if !soundKey(key.Group, key.Source) {
			return errRow
		}
	}
	return d.dangling()
}

// soundKey says that the key of a row is read as it was written.
func soundKey[ID ~string](id ID, source Source) bool {
	return id != "" && source != "" && !strings.Contains(string(id), "/") && utf8.ValidString(string(id)) && utf8.ValidString(string(source))
}

func soundKeys[ID ~string, V any](rows map[rowKey[ID]]V) bool {
	for key := range rows {
		if !soundKey(key.ID, key.Source) {
			return false
		}
	}
	return true
}

// dangling refuses a row that names something that is not there. A mark with a word that is not there is no such row: it is shown as one that is not known, and costs nothing else. The sum of the
// file tells damage, and keepWords lets no change make one.
func (d *document) dangling() error {
	groups := map[string]bool{"": true} // A view of no group.
	for key := range d.Groups {
		groups[key.ID] = true
	}
	for key := range d.Marks {
		if _, there := d.Things[key.ID]; !there {
			return errDangling
		}
	}
	for key := range d.Members {
		if _, there := d.Things[key.Thing]; !there || !groups[key.Group] {
			return errDangling
		}
	}
	for _, view := range d.Views {
		if !groups[view.Group] {
			return errDangling
		}
	}
	return nil
}
