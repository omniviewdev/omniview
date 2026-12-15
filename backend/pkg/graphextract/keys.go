package graphextract

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a type declares of its keys is read here, with the same extractor of the SDK that a plugin's tests read it with ([link.Extractor]): the fields are validated and their paths
// kept once for a type, and each member is read with them. This file adds to it what only the host decides: which values are stored as a keyed hash, what is counted of the values that
// no key is made of, and the shape of the second place the keys of a member go.

// KeyHasher stores the value of a key of a sensitive kind: the keyed hash that goes to the history in its place. A hash of one kind is compared only with the hash of that kind. The
// plain value never leaves the call.
type KeyHasher interface {
	// Hash returns the stored form of a value of a kind, as the normalizer of the kind wrote it, and false when there is no key to hash with: the key custody of the host is not
	// available. The result is the same for the same kind and value for as long as the key lasts.
	Hash(kind, value string) (string, bool)
}

// KeyLeft says why a value that a member holds is not a key. It carries no part of the value: a value may be a secret.
type KeyLeft string

// The reasons that a value is left out of the keys of a member.
const (
	// KeyUnresolved: the kind does not accept the value, so it is not a value of the kind. A name in a list of identifiers, or an identifier of a form no kind knows, is counted here.
	KeyUnresolved = KeyLeft(link.DropUnresolved)
	// KeyNotText: the path reads something that is not text.
	KeyNotText = KeyLeft(link.DropNotText)
	// KeyTooLong: the value is longer than the history holds of a key.
	KeyTooLong = KeyLeft(link.DropTooLong)
	// KeyOverCap: the member already holds as many keys as the history takes, so the keys of the fields declared first stay.
	KeyOverCap = KeyLeft(link.DropOverCap)
	// KeyWithheld: the kind is sensitive and the host has no key to hash a value of it with, so it sends none: a plain value is never sent.
	KeyWithheld KeyLeft = "withheld"
	// KeyUnread: the body of the member is not held whole, so none of its fields is read. The kind of such a mark is empty: it is every kind the type declares.
	KeyUnread KeyLeft = "unread"
)

// KeyMark is a kind of key and a reason that values of it were left out.
type KeyMark struct {
	Kind   string
	Reason KeyLeft
}

// KeyMarks counts the values that reads of keys left out, by kind and reason. The zero value counts nothing and costs nothing until a value is left out. It never holds a value.
type KeyMarks map[KeyMark]int

// Add counts one value left out.
func (m *KeyMarks) Add(kind string, reason KeyLeft) {
	if *m == nil {
		*m = make(KeyMarks)
	}
	(*m)[KeyMark{Kind: kind, Reason: reason}]++
}

// Merge counts what other counted as well.
func (m *KeyMarks) Merge(other KeyMarks) {
	for mark, count := range other {
		if *m == nil {
			*m = make(KeyMarks, len(other))
		}
		(*m)[mark] += count
	}
}

// Total is how many values were left out, whatever the kind and the reason.
func (m KeyMarks) Total() int {
	total := 0
	for _, count := range m {
		total += count
	}
	return total
}

// KeyCount is a mark with its count.
type KeyCount struct {
	KeyMark
	Count int
}

// Counts lists the marks with their counts, sorted by kind and then by reason.
func (m KeyMarks) Counts() []KeyCount {
	counts := make([]KeyCount, 0, len(m))
	for mark, count := range m {
		counts = append(counts, KeyCount{KeyMark: mark, Count: count})
	}
	slices.SortFunc(counts, func(a, b KeyCount) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Reason, b.Reason))
	})
	return counts
}

// KeyReader reads the keys of the members of one type from the fields the type declares. It is made once for a type and read for every member. It holds no member, and is safe for
// concurrent use.
type KeyReader struct {
	extractor *link.Extractor
	// sensitive holds the kinds whose values are stored as a keyed hash, sorted.
	sensitive []string
	hasher    KeyHasher
	// droppers lend the function that counts the values the extractor drops, so that a read allocates none.
	droppers sync.Pool
}

// keyDropper counts the values a read drops into the marks it is lent.
type keyDropper struct {
	marks *KeyMarks
	fn    func(link.Drop)
}

// NewKeyReader makes the reader of the keys of a type from the fields it declares, which are validated as [link.Validate] validates them with the kinds of table. sensitive names the kinds
// whose values are stored as a keyed hash, and hasher makes the hash: a value of such a kind is sent only through it, and is left out when hasher is nil or has no key.
func NewKeyReader(table *link.Table, fields []link.KeyField, sensitive []string, hasher KeyHasher) (*KeyReader, error) {
	extractor, err := link.NewExtractor(table, fields)
	if err != nil {
		return nil, err
	}
	return &KeyReader{extractor: extractor, sensitive: slices.Sorted(slices.Values(sensitive)), hasher: hasher, droppers: sync.Pool{New: nil}}, nil
}

// newKeyDropper makes a function that counts the values an extractor drops, into the marks it is lent.
func newKeyDropper() *keyDropper {
	dropper := new(keyDropper)
	dropper.fn = func(drop link.Drop) { dropper.marks.Add(drop.Kind, KeyLeft(drop.Reason)) }
	return dropper
}

// dropper lends a function that counts the values a read drops: the one a read before it gave back, and a new one when none is there.
func (r *KeyReader) dropper() *keyDropper {
	if dropper, ok := r.droppers.Get().(*keyDropper); ok {
		return dropper
	}
	return newKeyDropper()
}

// Read appends to into the keys of a member whose body is JSON, as the history takes them, and returns the result. A key is held or referred to as its field says, its value is written as its
// kind writes it, a key that the body names twice is one, and a member holds at most [graphhistory.MaxKeys], counted from the length of into. A value that is no key is left out and counted in
// marks, which may be nil. A value of a sensitive kind is stored as the hash the hasher makes of it, and is left out when there is none: the plain value is in no result and in no mark.
func (r *KeyReader) Read(body []byte, into []graphhistory.Key, marks *KeyMarks) []graphhistory.Key {
	var found [8]link.Key
	var drop func(link.Drop)
	var dropper *keyDropper
	if marks != nil {
		dropper = r.dropper()
		dropper.marks, drop = marks, dropper.fn
	}
	keys := r.extractor.Extract(body, found[:0], drop)
	if dropper != nil {
		dropper.marks = nil
		r.droppers.Put(dropper)
	}
	for i := range keys {
		value := keys[i].Value
		if r.sensitiveKind(keys[i].Kind) {
			hashed, ok := "", false
			if r.hasher != nil {
				hashed, ok = r.hasher.Hash(keys[i].Kind, value)
			}
			if !ok {
				if marks != nil {
					marks.Add(keys[i].Kind, KeyWithheld)
				}
				continue
			}
			value = hashed
		}
		into = append(into, graphhistory.Key{Kind: keys[i].Kind, Value: value, Relationship: keys[i].Relationship})
	}
	return into
}

// Sensitive reports whether the values of a kind are stored as a keyed hash by this reader.
func (r *KeyReader) Sensitive(kind string) bool { return r.sensitiveKind(kind) }

func (r *KeyReader) sensitiveKind(kind string) bool {
	if len(r.sensitive) == 0 {
		return false
	}
	_, found := slices.BinarySearch(r.sensitive, kind)
	return found
}

// AdmitKeys refuses what a catalog declares of keys that the host may not take from the plugin it is for, beyond what the SDK refuses when it admits the catalog ([resourcev2.ValidateCatalog]).
// A catalog says the name of its own provider, which is the plugin's word, and the SDK holds the kinds it adds to that name: so the host holds them to the name it knows the plugin
// by, and a plugin that names itself as another cannot add a kind in the other's name. It refuses a kind the plugin adds that is not named under the plugin, and a reference under a
// relationship of the plugin's own (<plugin>.<name>) that is not named under the plugin: what a plugin's relation means is its own, and no plugin gives meaning to another's. The error
// names the kind or the type and the key by place, never a value.
func AdmitKeys(plugin string, catalog resourcev2.Catalog) error {
	prefix := plugin + "."
	for i := range catalog.KeyKinds {
		if !strings.HasPrefix(catalog.KeyKinds[i].Name, prefix) {
			return resourcev2.NewError("INVALID_REQUEST", "A plugin adds only the kinds of key it names under its own name.")
		}
	}
	for i := range catalog.Types {
		for _, field := range catalog.Types[i].Keys {
			if field.Relationship == "" {
				continue
			}
			if relationship := resourcev2.RelationshipType(field.Relationship); !relationship.Core() && !ownedBy(plugin, relationship) {
				return resourcev2.NewError("INVALID_REQUEST", "A reference of a key is under a relationship of the vocabulary or one the plugin names under its own name.")
			}
		}
	}
	return nil
}

// KeySource names the type of a connection that a source follows, to the place its keys go besides the history.
type KeySource struct {
	Plugin     string
	Connection string
	Type       string
}

// KeyMember is a member of a type and the keys it carries now: the complete set, as an [graphhistory.Upsert] says its keys.
type KeyMember struct {
	Scope string
	Name  string
	Keys  []graphhistory.Key
}

// KeyGone is a member of a type that no longer exists.
type KeyGone struct {
	Scope string
	Name  string
}

// KeyFeed is the second place the keys of what a source lists go, beside the history: the host's live key index. The source that follows a type tells it as it tells the history, frame by frame, in
// the same session, so that the two never disagree: a listing begins, is told in parts and ends, changes follow, and a source that stops observing says so. A feed is told only of the keys of a type that
// declares some, and whether or not the type is recorded. It owns the slices of its arguments: the source passes values it does not keep. Every call returns at once, and takes no lock that
// a call into the source, the host or a plugin could wait on.
type KeyFeed interface {
	// Begin says that a listing of a unit of the type starts. A unit is a scope of the type, or the whole of it (empty) as the history names it.
	Begin(source KeySource, unit string)
	// Part adds members of the listing.
	Part(source KeySource, unit string, members []KeyMember)
	// End ends the listing, at the time of the host that the listing was made. complete says that it was exhaustive: the members that no part named are gone.
	End(source KeySource, unit string, complete bool, listed time.Time)
	// Update tells the members that appeared or changed and the members that were removed.
	Update(source KeySource, unit string, upserts []KeyMember, removes []KeyGone)
	// Reset says that the source stopped observing the unit, and why. What the feed holds stays as the last that was seen.
	Reset(source KeySource, unit string, reason graphhistory.ResetReason)
	// Forget says that the source ended: the feed holds nothing of the type of the connection any more.
	Forget(source KeySource)
}
