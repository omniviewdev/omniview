// Package organization keeps what a person says of their connections (names, colours, words, folders), and evidence of which systems were
// behind each connection. It calls no plugin and no window: the host tells it what plugins list, and its clients read snapshots.
package organization

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/systemdigest"
)

// ThingID names a thing: "c_" and 26 random characters. It is never used again and never shown.
type ThingID string

// Source is who a row is of. It is part of the key of each row that claims something.
type Source string

// Person is the one source of this build. "team/<id>" is reserved.
const Person Source = "person"

// Actor is who made a change, as their client says it: a word, no secret and nothing typed.
type Actor string

// WordID names a word for an environment.
type WordID string

// Criticality is how important a system is: critical, or nothing.
type Criticality string

// Critical is the one criticality.
const Critical Criticality = "critical"

// kindConnection is the kind of a thing that is a connection. "resource" and "scope" are reserved.
const kindConnection = "connection"

// Unknown holds the members of a stored object that this build does not know. Each stored type has it and writes it back.
type Unknown map[string]jsontext.Value

// Thing is an address that a person said something of. It claims nothing, so it has no source.
type Thing struct {
	ID         ThingID `json:"-"`
	Kind       string  `json:"kind"`
	Plugin     string  `json:"plugin"`
	Connection string  `json:"connection"`
	// PutAway is when the connection was removed. The address stays and the marks count.
	PutAway time.Time `json:"putAway,omitzero"`
	Unknown Unknown   `json:",embed"`
}

func (t Thing) address() AddressKey {
	return AddressKey{Plugin: t.Plugin, Connection: t.Connection}
}

// Stamp says who wrote a value and when.
type Stamp struct {
	// Rev is the revision of the last write, for conflicts. Said is the one at which the value was said: only an undo brings an older one back,
	// and with it the At and By of that time. Zero: an undo took back all that was ever said there.
	Rev     uint64    `json:"rev"`
	Said    uint64    `json:"said"`
	At      time.Time `json:"at"`
	By      Actor     `json:"by"`
	Unknown Unknown   `json:",embed"`
}

// Field is one value with its stamp. A cleared field keeps its stamp.
type Field[T any] struct {
	Set     bool    `json:"set,omitzero"`
	Value   T       `json:"value,omitzero"`
	Stamp   Stamp   `json:"stamp"`
	Unknown Unknown `json:",embed"`
}

// Marks is what one source says of one thing.
type Marks struct {
	Owner       Field[string]      `json:"owner,omitzero"`
	Note        Field[string]      `json:"note,omitzero"`
	Environment Field[WordID]      `json:"environment,omitzero"`
	Criticality Field[Criticality] `json:"criticality,omitzero"`
	Favourite   Field[Order]       `json:"favourite,omitzero"`
	Tags        map[string]Tag     `json:"tags,omitempty"`  // by folded text
	Links       map[string]Link    `json:"links,omitempty"` // by id
	Unknown     Unknown            `json:",embed"`
}

// Tag is a word on a card, as the person typed it.
type Tag struct {
	Text    string  `json:"text"`
	Stamp   Stamp   `json:"stamp"`
	Unknown Unknown `json:",embed"`
}

// Link is a page about a thing.
type Link struct {
	Title   string  `json:"title"`
	Address string  `json:"address"` // http or https
	Stamp   Stamp   `json:"stamp"`
	Unknown Unknown `json:",embed"`
}

// Group is a set of things. One with a place is a folder on Home.
type Group struct {
	ID     string        `json:"-"`
	Source Source        `json:"-"`
	Name   Field[string] `json:"name,omitzero"`
	Colour Field[string] `json:"colour,omitzero"`
	Icon   Field[string] `json:"icon,omitzero"`
	Place  Field[Order]  `json:"place,omitzero"`
	Rule   Field[[]Test] `json:"rule,omitzero"`  // carried only: no step of this build writes one
	Alias  string        `json:"alias,omitzero"` // the id of the folder that it was
	// Parent is the id of the folder that it stands in. A reader makes sense of what is there (parents): no document is refused for it.
	Parent Field[string]   `json:"parent,omitzero"`
	Note   Field[string]   `json:"note,omitzero"`
	Owner  Field[string]   `json:"owner,omitzero"`
	Links  map[string]Link `json:"links,omitempty"` // by id
	// From is the plugin whose folder it was, and Alias its id there: reserved for the move of what a plugin keeps.
	From    string  `json:"from,omitzero"`
	Unknown Unknown `json:",embed"`
}

// Test is one condition of a rule or a view.
type Test struct {
	Key     string   `json:"key"`
	Op      string   `json:"op"`
	Values  []string `json:"values"`
	Not     bool     `json:"not,omitzero"`
	Unknown Unknown  `json:",embed"`
}

// Member says that a thing is in a group, or is kept out of it.
type Member struct {
	Group   string  `json:"-"`
	Thing   ThingID `json:"-"`
	Source  Source  `json:"-"`
	In      bool    `json:"in"`
	Order   Order   `json:"order"`
	Stamp   Stamp   `json:"stamp"`
	Unknown Unknown `json:",embed"`
}

// Word is a word for an environment. Production says that it counts as production.
type Word struct {
	ID         WordID  `json:"-"`
	Source     Source  `json:"-"`
	Label      string  `json:"label"`
	Production bool    `json:"production"`
	Stamp      Stamp   `json:"stamp"`
	Unknown    Unknown `json:",embed"`
}

// View is a saved way to look at the connections.
type View struct {
	ID           string   `json:"-"`
	Source       Source   `json:"-"`
	Name         string   `json:"name"`
	Order        Order    `json:"order"`
	On           string   `json:"on"`
	Tests        []Test   `json:"tests,omitempty"`
	Words        []string `json:"words,omitempty"`
	Group        string   `json:"group,omitzero"`
	Sort         string   `json:"sort,omitzero"`
	Presentation string   `json:"presentation,omitzero"`
	Stamp        Stamp    `json:"stamp"`
	Unknown      Unknown  `json:",embed"`
}

// onConnections is what a view of this build is over.
const onConnections = "connections"

// Address is the evidence of one connection that a plugin listed. Evidence is only added: nothing that happens to a file, a plugin or a listing
// takes any of it away, but for a limit, which it counts. It has no exported form, and a log that is given one says only that there is one.
type Address struct {
	// Given are the former ids of the connection, and the names that its source gave it: the first ones.
	Given []string `json:"given,omitempty"`
	// Seen is what was behind the address. The one without Last is the present one.
	Seen []Sighting `json:"seen,omitempty"`
	// Dropped counts how often something of it, or of what had something in common with it, went over a limit or was lost with a file, and DroppedAt is the
	// revision of the last time. With DroppedAt alone nobody knows whether something did: it did before of the store.
	Dropped   uint64 `json:"dropped,omitzero"`
	DroppedAt uint64 `json:"droppedAt,omitzero"`
	// Word is the word for its environment that the plugin keeps itself.
	Word    saidWord `json:"word,omitzero"`
	Unknown Unknown  `json:",embed"`
}

// Sighting is one system as evidence, for one stretch of time. It is a value: what differs is another one, and so is the same system that comes back,
// so that the time between is no time at which it was there.
type Sighting struct {
	// First and Last are the revisions between which it was the present one.
	First uint64    `json:"first"`
	Last  uint64    `json:"last,omitzero"`
	At    time.Time `json:"at"`
	// Hidden says that a profile of a person changed how the connection is reached, and that nobody says which system that is. It has no target and no
	// keys then, and the ids that a sign-in reads are of that system, never of the one that the plugin reads itself.
	Hidden bool `json:"hidden,omitzero"`
	// Way stands for how that profile has the connection reached, without its secrets: the same one at the next start is the same sighting.
	Way systemdigest.Digest `json:"way,omitzero"`
	// Target is of types.Connection.Target.
	Target systemdigest.Digest `json:"target,omitzero"`
	// Loopback says that an origin on this machine was stated. It names no system, so it is no key and two sightings do not have it in common.
	Loopback bool `json:"loopback,omitzero"`
	// Keys are of types.Connection.Keys, but for such an origin. Exclusive are the keys that a sign-in read, of
	// the kinds that one system alone has. Both are sorted and hold nothing twice.
	Keys      []KeyDigest `json:"keys,omitempty"`
	Exclusive []KeyDigest `json:"exclusive,omitempty"`
	// Form is systemdigest.Form when it was made. Only sightings of one form are compared.
	Form          uint16  `json:"form"`
	PluginVersion string  `json:"pluginVersion,omitzero"`
	Unknown       Unknown `json:",embed"`
}

// KeyDigest is a key of a connection: its kind, and the digest of the value as the kind writes it.
type KeyDigest struct {
	Kind   string              `json:"kind"`
	Digest systemdigest.Digest `json:"digest"`
}

// Recovery says that the document is not the one that was saved last. It stays until a person confirms what is there now.
type Recovery struct {
	// State is StateRecovered, StateLost or StateMissing.
	State State `json:"state"`
	// From is the file that was used, AsOf when it was written and Revision its revision: nothing when there was none.
	From     string    `json:"from,omitzero"`
	AsOf     time.Time `json:"asOf,omitzero"`
	Revision uint64    `json:"revision,omitzero"`
	// Known is the last revision that was known of, zero for nothing known. At is when this was noticed, and Noted the revision that says so.
	Known uint64    `json:"known,omitzero"`
	At    time.Time `json:"at"`
	Noted uint64    `json:"noted"`
	// Channel is the channel whose document it was, when it was not this one's.
	Channel string  `json:"channel,omitzero"`
	Unknown Unknown `json:",embed"`
}

var errPrivate = errors.New("the evidence of a system is private and has no exported form")

// MarshalJSON refuses.
func (Address) MarshalJSON() ([]byte, error) { return nil, errPrivate }

// Format writes no part of the evidence, whatever the verb.
func (Address) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "[private]") }

// MarshalJSON refuses.
func (Sighting) MarshalJSON() ([]byte, error) { return nil, errPrivate }

// Format writes no part of the evidence, whatever the verb.
func (Sighting) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "[private]") }

var errKey = errors.New("the text is no key")

// AddressKey is a connection of a plugin.
type AddressKey struct{ Plugin, Connection string }

// MarshalText writes the key as "plugin/connection". The id of a plugin has no slash.
func (k AddressKey) MarshalText() ([]byte, error) { return []byte(k.Plugin + "/" + k.Connection), nil }

// UnmarshalText reads what MarshalText wrote.
func (k *AddressKey) UnmarshalText(text []byte) error {
	return cutKey(string(text), &k.Plugin, &k.Connection)
}

// rowKey is the key of a row that a source says: "id/source". No id has a slash, and a source may have one.
type rowKey[ID ~string] struct {
	ID     ID
	Source Source
}

func (k rowKey[ID]) text() string { return string(k.ID) + "/" + string(k.Source) }

func (k rowKey[ID]) MarshalText() ([]byte, error) { return []byte(k.text()), nil }

func (k *rowKey[ID]) UnmarshalText(text []byte) error {
	var id, source string
	err := cutKey(string(text), &id, &source)
	k.ID, k.Source = ID(id), Source(source)
	return err
}

// memberKey is the key of a member: "group/thing/source".
type memberKey struct {
	Group  string
	Thing  ThingID
	Source Source
}

func (k memberKey) text() string {
	return k.Group + "/" + string(k.Thing) + "/" + string(k.Source)
}

func (k memberKey) MarshalText() ([]byte, error) { return []byte(k.text()), nil }

func (k *memberKey) UnmarshalText(text []byte) error {
	var rest, thing, source string
	err := errors.Join(cutKey(string(text), &k.Group, &rest), cutKey(rest, &thing, &source))
	k.Thing, k.Source = ThingID(thing), Source(source)
	return err
}

func cutKey(text string, first, rest *string) error {
	before, after, found := strings.Cut(text, "/")
	if !found || before == "" || after == "" {
		return errKey
	}
	*first, *rest = before, after
	return nil
}

func (k AddressKey) compare(other AddressKey) int {
	return cmp.Or(strings.Compare(k.Plugin, other.Plugin), strings.Compare(k.Connection, other.Connection))
}
