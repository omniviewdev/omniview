package graphextract

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a type declares of its keys is read here, as the extractor of the SDK that a plugin's tests read it with reads it ([link.Extractor]): the fields are validated by it, and their paths and kinds
// are kept once for a type. A member is read through the [Doc] that its edges are read through, so that the body is scanned for a path once, and what the host decides is added to it: which values
// are stored as a keyed hash, what is counted of the values that no key is made of, and the shape of the second place the keys of a member go.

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
	// fields are the keys the type declares, in the order it declares them, each with its kind resolved once.
	fields []keyField
	// conditions are the distinct conditions of the fields, each of which holds its place among them: fields that share a condition read a member for it once.
	conditions []keyCondition
	paths      pathSet
	hint       int
	// sensitive holds the kinds whose values are stored as a keyed hash, sorted.
	sensitive []string
	hasher    KeyHasher
}

// keyField is a key a type declares, with its kind resolved.
type keyField struct {
	kind         link.Kind
	path         string
	split        byte
	relationship string
	// condition is the place of the condition of the field among the conditions of the reader, counted from 1. Zero says that the field has none.
	condition int
	// hashed says that the values of the field are stored as a keyed hash.
	hashed bool
}

// keyCondition says when the fields that hold it are read: only for a member that has, at path, a text that is one of values or, with prefix set, begins with one of them. It is the condition of the
// SDK ([link.KeyCondition]) as the reader keeps it: its path is one of the paths the member is scanned for, and the text it finds there is compared where it lies.
type keyCondition struct {
	path   string
	values []string
	prefix bool
}

// is reports whether the condition is the one that a field declares: the same path, the same values in the same order and the same comparison.
func (c *keyCondition) is(when *link.KeyCondition) bool {
	return c.path == when.Path && c.prefix == when.Prefix && slices.Equal(c.values, when.Values)
}

// verdict is what a member is known to say of one condition.
type verdict uint8

// The verdicts. A member is read for a condition the first time a field asks, and not again.
const (
	verdictUnknown verdict = iota
	verdictMet
	verdictNotMet
)

// metBy reports whether the member that doc holds meets the condition, and keeps what it found in known, so that the fields that share the condition read the member for it once.
func (c *keyCondition) metBy(doc *Doc, known *verdict) bool {
	if *known == verdictUnknown {
		*known = verdictNotMet
		if c.meets(doc) {
			*known = verdictMet
		}
	}
	return *known == verdictMet
}

// meets reports whether the text at the path of the condition is one of its values, or begins with one when the condition has a prefix. A path that reads no text does not meet it: the member has
// nothing there, or null, a number, a flag, an object or a list. The path is looked up as the path of a field is: one that the Doc scanned for is read where the scan found it, and any other is read by gjson.
func (c *keyCondition) meets(doc *Doc) bool {
	slot := doc.lookup(c.path)
	switch {
	case slot == nil:
		return c.holdsResult(doc.Get(c.path))
	case slot.result.Exists():
		return c.holdsResult(slot.result)
	case slot.end > 0:
		return c.holdsRaw(doc.body[slot.at-1 : slot.end])
	}
	return false
}

func (c *keyCondition) holdsResult(found gjson.Result) bool {
	return found.Type == gjson.String && c.holds(found.Str)
}

// holdsRaw is holds for the JSON of a value. A text with no escape is compared where it lies in the member and copied nowhere.
func (c *keyCondition) holdsRaw(raw []byte) bool {
	if raw[0] != '"' {
		return false
	}
	if bytes.IndexByte(raw, '\\') >= 0 {
		return c.holds(gjson.Parse(string(raw)).Str)
	}
	text := raw[1 : len(raw)-1]
	for _, value := range c.values {
		// A conversion to a string that is only compared copies nothing.
		if string(text) == value || c.prefix && len(text) >= len(value) && string(text[:len(value)]) == value {
			return true
		}
	}
	return false
}

func (c *keyCondition) holds(text string) bool {
	for _, value := range c.values {
		if text == value || c.prefix && strings.HasPrefix(text, value) {
			return true
		}
	}
	return false
}

// NewKeyReader makes the reader of the keys of a type from the fields it declares, which are validated as [link.Validate] validates them with the kinds of table. sensitive names the kinds
// whose values are stored as a keyed hash, and hasher makes the hash: a value of such a kind is sent only through it, and is left out when hasher is nil or has no key.
func NewKeyReader(table *link.Table, fields []link.KeyField, sensitive []string, hasher KeyHasher) (*KeyReader, error) {
	if _, err := link.NewExtractor(table, fields); err != nil {
		return nil, err
	}
	var paths pathSet
	reader := &KeyReader{fields: make([]keyField, len(fields)), conditions: nil, paths: paths, hint: len(fields), sensitive: slices.Sorted(slices.Values(sensitive)), hasher: hasher}
	for i, field := range fields {
		reader.paths.add(field.Path)
		kind, _ := table.Lookup(field.Kind)
		reader.fields[i] = keyField{kind: kind, path: field.Path, split: 0, relationship: field.Relationship, condition: 0, hashed: reader.sensitiveKind(kind.Name)}
		if field.Split != "" {
			reader.fields[i].split = field.Split[0]
			// Leave one spare for lists, not one per field that allows a list.
			reader.hint = len(fields) + 1
		}
		if field.When != nil {
			// The path of the condition is scanned for with the paths of the fields, so that the member is read once for both.
			reader.paths.add(field.When.Path)
			reader.fields[i].condition = reader.conditionOf(field.When)
		}
	}
	return reader, nil
}

// conditionOf returns the place of a condition among the conditions of the reader, counted from 1, and adds it when no field has one that is the same. The reader keeps its own copy of the values.
func (r *KeyReader) conditionOf(when *link.KeyCondition) int {
	for i := range r.conditions {
		if r.conditions[i].is(when) {
			return i + 1
		}
	}
	r.conditions = append(r.conditions, keyCondition{path: when.Path, values: slices.Clone(when.Values), prefix: when.Prefix})
	return len(r.conditions)
}

// maxKeyArrayDepth is how many arrays deep a path may reach: "#" over "#" reads an array of arrays. It is the bound of the SDK's extractor.
const maxKeyArrayDepth = 4

// Read appends to into the keys of a member whose body is JSON, as the history takes them, and returns the result. See [KeyReader.ReadDoc].
func (r *KeyReader) Read(body []byte, into []graphhistory.Key, marks *KeyMarks) []graphhistory.Key {
	doc := NewDoc(body)
	return r.ReadDoc(&doc, into, marks)
}

// ReadDoc appends to into the keys of a member whose body is looked up through doc, and returns the result: the paths of the fields and of their conditions are looked up in the Doc the edges of the
// member are read through, so that the body is scanned for a path once whichever of them asks. A key is held or referred to as its field says, its value is written as its kind writes it, a key that the
// body names twice is one, and a member holds at most [graphhistory.MaxKeys], counted from the length of into. A value that is no key is left out and counted in marks, which may be nil.
// A value of a sensitive kind is stored as the hash the hasher makes of it, and is left out when there is none: the plain value is in no result and in no mark.
//
// A field with a condition that the member does not meet is not read: it gives no key and leaves nothing out, as a path that the member does not have does, for a value that is not read is not one that its
// kind refuses.
//
// It reads as the SDK's extractor does ([link.Extractor.Extract]), and is held to it by a test that compares the two over bodies of every shape the SDK bounds.
func (r *KeyReader) ReadDoc(doc *Doc, into []graphhistory.Key, marks *KeyMarks) []graphhistory.Key {
	if doc.paths == nil && len(doc.extras) == 0 {
		doc.scan(doc.body, &r.paths, doc.valid)
	}
	run := keyRun{reader: r, keys: into, start: len(into), marks: marks, field: nil}
	// A type declares at most link.MaxKeyFieldsPerType fields, so it has at most that many conditions.
	var verdicts [link.MaxKeyFieldsPerType]verdict
	for i := range r.fields {
		run.field = &r.fields[i]
		if place := run.field.condition; place != 0 && !r.conditions[place-1].metBy(doc, &verdicts[place-1]) {
			continue
		}
		slot := doc.lookup(run.field.path)
		switch {
		case slot == nil:
			run.read(doc.Get(run.field.path), 0)
		case slot.result.Exists():
			run.read(slot.result, 0)
		case slot.end > 0:
			run.raw(slot, doc.body[slot.at-1:slot.end], 0)
		case len(slot.items) != 0:
			run.projected(doc, slot)
		}
	}
	return run.keys
}

// projected reads # matches in place. It counts the synthetic array levels
// just as read does, without serializing the matches only to parse them again.
func (k *keyRun) projected(doc *Doc, slot *docSlot) {
	depth := 0
	for _, item := range slot.items {
		switch item.start {
		case openArray:
			if depth == maxKeyArrayDepth {
				k.left(KeyNotText)
			}
			depth++
		case closeArray:
			depth--
		case calculated:
			if depth <= maxKeyArrayDepth {
				k.read(doc.computed[item.end], depth)
			}
		default:
			if depth <= maxKeyArrayDepth {
				k.raw(slot, doc.body[item.start:item.end], depth)
			}
		}
	}
}

// keyRun is the reading of one member.
type keyRun struct {
	reader *KeyReader
	keys   []graphhistory.Key
	start  int
	marks  *KeyMarks
	field  *keyField
}

// raw avoids a second parse for ordinary strings. Copy only the text that
// can leave the document, never the member, quotes or array surrounding it.
func (k *keyRun) raw(slot *docSlot, raw []byte, depth int) {
	switch raw[0] {
	case '"':
		text := raw[1 : len(raw)-1]
		// Only unescaped, canonical public values enter the memo. An
		// exact match needs neither unescaping nor another normalization.
		if slot.previous == k.field && string(text) == slot.public {
			k.emit(slot.public)
			return
		}
		if bytes.IndexByte(text, '\\') < 0 {
			k.plain(slot, text)
			return
		}
		k.text(gjson.Parse(string(raw)).Str, false)
	case '[':
		k.array(slot, raw, depth)
	case 'n':
	default:
		k.left(KeyNotText)
	}
}

// array walks a validated array without converting it to one large string.
// Only individual accepted values can survive the member, not their siblings.
func (k *keyRun) array(slot *docSlot, raw []byte, depth int) {
	if depth >= maxKeyArrayDepth {
		k.left(KeyNotText)
		return
	}
	for i := space(raw, 1); raw[i] != ']'; {
		end := skipValue(raw, i)
		k.raw(slot, raw[i:end], depth+1)
		i = space(raw, commaEnd(raw, end))
	}
}

// plain splits before copying, so keeping one key never keeps the rest of
// a list. The normalizer and hasher still see every sensitive value.
func (k *keyRun) plain(slot *docSlot, text []byte) {
	if k.field.hashed || k.field.kind.Sensitive {
		k.text(string(text), false)
		return
	}
	sep := k.field.split
	if sep == 0 {
		k.public(slot, text)
		return
	}
	for {
		end := bytes.IndexByte(text, sep)
		if end < 0 {
			k.public(slot, bytes.TrimSpace(text))
			return
		}
		k.public(slot, bytes.TrimSpace(text[:end]))
		text = text[end+1:]
	}
}

// public reuses only canonical outputs on an exact match for the same
// field. Duplicate detection and the per-member limit always apply.
func (k *keyRun) public(slot *docSlot, text []byte) {
	if len(text) == 0 {
		return
	}
	if len(text) > link.MaxKeyValueBytes {
		k.left(KeyTooLong)
		return
	}
	// raw already compared the whole token. Check the first memo again
	// only for an item taken from a list.
	if slot.previous == k.field {
		if k.field.split != 0 && string(text) == slot.public {
			k.emit(slot.public)
			return
		}
		if string(text) == slot.second {
			k.emit(slot.second)
			return
		}
	}
	if k.field.kind.Name == link.KindOCIRepository && k.repository(slot, text) {
		return
	}
	before := len(k.keys)
	k.add(string(text))
	if len(k.keys) > before && k.keys[before].Value == string(text) {
		slot.remember(k.field, k.keys[before].Value)
	}
}

func (s *docSlot) remember(field *keyField, value string) {
	s.second = ""
	if s.previous == field {
		s.second = s.public
	}
	s.previous, s.public = field, value
}

func (k *keyRun) read(value gjson.Result, depth int) {
	switch {
	case !value.Exists() || value.Type == gjson.Null:
	case value.IsArray():
		if depth >= maxKeyArrayDepth {
			k.left(KeyNotText)
			return
		}
		value.ForEach(func(_, item gjson.Result) bool {
			k.read(item, depth+1)
			return true
		})
	case value.Type == gjson.String:
		k.text(value.Str, depth > 0)
	default:
		k.left(KeyNotText)
	}
}

// text reads the text of a field, which holds one value, or a list of them when the field has a separator.
func (k *keyRun) text(text string, borrowed bool) {
	before := len(k.keys)
	k.split(text)
	// Fallback and already-materialized arrays share one string for all
	// items. Split fields can likewise hold a large rejected sibling.
	// Detach only values that survived normalization, dedup and the cap.
	if !k.field.hashed && (borrowed || len(text) > link.MaxKeyValueBytes) {
		for i := before; i < len(k.keys); i++ {
			k.keys[i].Value = strings.Clone(k.keys[i].Value)
		}
	}
}

func (k *keyRun) split(text string) {
	sep := k.field.split
	if sep == 0 {
		k.add(text)
		return
	}
	for {
		end := strings.IndexByte(text, sep)
		if end < 0 {
			k.add(strings.TrimSpace(text))
			return
		}
		k.add(strings.TrimSpace(text[:end]))
		text = text[end+1:]
	}
}

func (k *keyRun) add(item string) {
	switch {
	case item == "":
		return
	case len(item) > link.MaxKeyValueBytes:
		k.left(KeyTooLong)
		return
	}
	value, ok := k.field.normalize(item)
	if !ok {
		k.left(KeyUnresolved)
		return
	}
	if k.field.hashed {
		hashed, hashes := "", false
		if k.reader.hasher != nil {
			hashed, hashes = k.reader.hasher.Hash(k.field.kind.Name, value)
		}
		if !hashes {
			k.left(KeyWithheld)
			return
		}
		value = hashed
	}
	k.emit(value)
}

func (k *keyRun) emit(value string) {
	key := graphhistory.Key{Kind: k.field.kind.Name, Value: value, Relationship: k.field.relationship}
	if k.keys == nil {
		// The first key needs its own storage, but no duplicate search.
		k.keys = make([]graphhistory.Key, 1, k.reader.hint)
		k.keys[0] = key
		return
	}
	if slices.Contains(k.keys[k.start:], key) {
		return
	}
	if len(k.keys)-k.start >= link.MaxKeysPerResource {
		k.left(KeyOverCap)
		return
	}
	k.keys = append(k.keys, key)
}

// normalize recognizes canonical ASCII names without rebuilding a string
// or splitting it into labels. The SDK handles other spellings, including IDNA.
func (f *keyField) normalize(item string) (string, bool) {
	if f.kind.Name == link.KindDNSName {
		name := strings.TrimSuffix(strings.TrimSpace(item), ".")
		if canonicalDNS(name) {
			return name, true
		}
	}
	return f.kind.Normalize(item)
}

func canonicalDNS(name string) bool {
	const maxName, maxLabel = 253, 63
	if len(name) == 0 || len(name) > maxName {
		return false
	}
	start, numeric := 0, true
	for i := range len(name) {
		c := name[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'z' || c == '_' || c == '-':
			numeric = false
		case c == '.':
			if i == start || i-start > maxLabel || name[start] == '-' || name[i-1] == '-' {
				return false
			}
			start, numeric = i+1, true
		default:
			return false
		}
	}
	return start != 0 && !numeric && len(name)-start <= maxLabel && name[start] != '-' && name[len(name)-1] != '-'
}

// repository accepts only already-qualified lower-case repositories with
// an optional tag. Validate in place, then copy the name alone. Schemes,
// short names, digests, ports and aliases go to the SDK.
func (k *keyRun) repository(slot *docSlot, text []byte) bool {
	const maxImage = 1024
	image := bytes.TrimSpace(text)
	if len(image) > maxImage {
		return false
	}
	if colon := bytes.IndexByte(image, ':'); colon >= 0 {
		if bytes.ContainsAny(image[colon+1:], ":/@") {
			return false
		}
		image = image[:colon]
	}
	if slot.previous == k.field && string(image) == slot.public {
		k.emit(slot.public)
		return true
	}
	if !canonicalRepository(image) {
		return false
	}
	before := len(k.keys)
	k.emit(string(image))
	if len(k.keys) > before {
		slot.remember(k.field, k.keys[before].Value)
	}
	return true
}

func canonicalRepository(image []byte) bool {
	slash := bytes.IndexByte(image, '/')
	if slash < 0 {
		return false
	}
	registry, path := image[:slash], image[slash+1:]
	if bytes.IndexByte(registry, '.') < 0 || string(registry) == "index.docker.io" || string(registry) == "registry-1.docker.io" {
		return false
	}
	for _, c := range registry {
		if !lowerDigit(c) && c != '-' && c != '.' {
			return false
		}
	}
	first := true
	for _, c := range path {
		switch {
		case lowerDigit(c):
			first = false
		case first:
			return false
		case c == '/':
			first = true
		case c != '.' && c != '_' && c != '-':
			return false
		}
	}
	return !first
}

func lowerDigit(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

func (k *keyRun) left(reason KeyLeft) {
	if k.marks != nil {
		k.marks.Add(k.field.kind.Name, reason)
	}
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

// KeySource names the type of a connection that a source follows, to the place its keys go besides the history, and the source that follows it.
type KeySource struct {
	Plugin     string
	Connection string
	Type       string
	// Session numbers the source: a source that replaces another that followed the same type of the same connection has a greater number, so that a feed that is told late of the end of
	// the first never takes it for the end of the second. Every call of one source carries its number.
	Session uint64
	// Polled says that the type has no source of updates: what the feed holds of it is as of the last list that ended, and no later.
	Polled bool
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
	// Follow says that a source follows a type, and has listed none of it yet. It is the first call a source makes, so that a feed knows the types it has been given to follow before any of
	// them has said a word, and says that it knows nothing of them, which is not that they hold no key.
	Follow(source KeySource)
	// Begin says that a listing of a unit of the type starts. A unit is a scope of the type, or the whole of it (empty) as the history names it.
	Begin(source KeySource, unit string)
	// Part adds members of the listing.
	Part(source KeySource, unit string, members []KeyMember)
	// End ends the listing of a unit of an update source. complete says that the members of this unit that no part named are gone.
	End(source KeySource, unit string, complete bool, listed time.Time)
	// EndPoll ends all units of one poll together, even when there were none. A whole poll enumerated the type without uncertainty,
	// so it also closes members of scopes that no longer appear. The history's per-unit completeness is independent of this.
	EndPoll(source KeySource, whole bool, listed time.Time)
	// FailPoll reports a failed poll, even when opening the session failed before the first unit began. No absence is a deletion.
	FailPoll(source KeySource)
	// Update tells the members that appeared or changed and the members that were removed.
	Update(source KeySource, unit string, upserts []KeyMember, removes []KeyGone)
	// Reset says that the source stopped observing the unit, and why. What the feed holds stays as the last that was seen.
	Reset(source KeySource, unit string, reason graphhistory.ResetReason)
	// Forget says that the source ended: the feed holds nothing of the type of the connection any more, unless a source with a greater session has taken it over since.
	Forget(source KeySource)
}
