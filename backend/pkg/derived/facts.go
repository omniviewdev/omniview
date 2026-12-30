package derived

import (
	"errors"
	"hash/maphash"
	"maps"
	"slices"
	"strings"
	"unsafe"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type valueKind uint8

const (
	valueString valueKind = iota + 1
	valueStrings
	valueStringMap
	valueBool
	valueNumber
)

// Value is one retained fact value. It never shares backing storage with a
// decoded frame.
type Value struct {
	kind valueKind
	text string
	num  float64
	list []string
	dict map[string]string
}

func stringValue(text string) Value {
	return Value{kind: valueString, text: text, num: 0, list: nil, dict: nil}
}

func listValue(list []string) Value {
	return Value{kind: valueStrings, text: "", num: 0, list: list, dict: nil}
}

func dictValue(dict map[string]string) Value {
	return Value{kind: valueStringMap, text: "", num: 0, list: nil, dict: dict}
}

func boolValue(value bool) Value {
	var num float64
	if value {
		num = 1
	}
	return Value{kind: valueBool, text: "", num: num, list: nil, dict: nil}
}

func numberValue(num float64) Value {
	return Value{kind: valueNumber, text: "", num: num, list: nil, dict: nil}
}

// absent is a lookup's answer for a fact that is not there.
func absent() (Value, bool) {
	var unset Value
	return unset, false
}

// AllText checks every string in a fact without exposing its backing collections.
// For a map, accept receives each key and its value; for a scalar or list item the key is empty.
func (v Value) AllText(accept func(key, text string) bool) bool {
	switch v.kind {
	case valueString:
		return accept("", v.text)
	case valueStrings:
		for _, item := range v.list {
			if !accept("", item) {
				return false
			}
		}
	case valueStringMap:
		for key, item := range v.dict {
			if !accept(key, item) {
				return false
			}
		}
	case valueBool, valueNumber:
	}
	return true
}

// Plain is the value of a text, a number or a list of texts, as JSON would decode it; false for a map or a flag, which no
// condition of an extension tests. A list is a copy.
func (v Value) Plain() (any, bool) {
	switch v.kind {
	case valueString:
		return v.text, true
	case valueNumber:
		return v.num, true
	case valueStrings:
		list := make([]any, len(v.list))
		for i, item := range v.list {
			list[i] = item
		}
		return list, true
	case valueStringMap, valueBool:
	}
	return nil, false
}

// MarshalJSON encodes the plain JSON value, as the SDK's FactValue does.
func (v Value) MarshalJSON() ([]byte, error) {
	switch v.kind {
	case valueString:
		return jsonText(v.text), nil
	case valueStrings:
		return marshalJSON(v.list)
	case valueStringMap:
		return marshalJSON(v.dict)
	case valueBool:
		if v.num != 0 {
			return []byte("true"), nil
		}
		return []byte("false"), nil
	case valueNumber:
		return marshalJSON(v.num)
	}
	return nil, errors.New("unset fact value")
}

type fact struct {
	name  string
	value Value
}

// PartFacts are the retained facts of one part of an entity.
type PartFacts struct {
	Category string
	Name     string
	facts    []fact
}

// Link is a retained derived link. TargetKey is the target's canonical address key.
type Link struct {
	Relation  string
	Direction resourcev2.EdgeDirection
	Target    resourcev2.ResourceAddress
	TargetKey string
	UID       string
	facts     []fact
}

// FactSet is the immutable retained form of one observation's derived facts. An
// observation whose facts did not change keeps its predecessor's set, so
// unchanged facts cost no allocation and compare by pointer.
type FactSet struct {
	facts []fact // sorted by name
	parts []PartFacts
	links []Link
	bytes int
}

// LinkAuthorities binds a link to the authority the host gave its target's
// type on the observing route. A plugin stamps a link with the authority it
// read the linking resource under, but the host binds every type of a route
// to its own authority (types share one only when the plugin hints they do),
// so a link names its target only once rebound. A type the route does not
// bind keeps the authority the plugin gave.
type LinkAuthorities interface {
	LinkAuthority(provider, typ string) (string, bool)
}

func linkAuthority(authorities LinkAuthorities, address *resourcev2.ResourceAddress) string {
	if authorities != nil {
		if bound, ok := authorities.LinkAuthority(address.Provider, address.Type); ok {
			return bound
		}
	}
	return address.Authority
}

// NewFactSet retains derived (nil when it holds nothing), its links bound by
// authorities (nil: as given). The caller validated it against the type's
// declared facts. A link whose target is not a valid address fails the set.
func NewFactSet(derived *resourcev2.DerivedFacts, authorities LinkAuthorities) (*FactSet, error) {
	if derived == nil || (len(derived.Facts) == 0 && len(derived.Parts) == 0 && len(derived.Links) == 0) {
		return nil, nil //nolint:nilnil // no facts is not an error
	}
	set := retainFactsAndParts(derived)
	set.bytes = EstimateBytes(derived)
	if len(derived.Links) != 0 {
		set.links = make([]Link, len(derived.Links))
		for i := range derived.Links {
			link := &derived.Links[i]
			target := cloneAddress(link.Target.Address)
			if bound := linkAuthority(authorities, &link.Target.Address); bound != link.Target.Address.Authority {
				target.Authority = bound
			}
			key, err := resourcev2.AddressKey(target)
			if err != nil {
				return nil, err
			}
			set.links[i] = Link{Relation: strings.Clone(link.Relation), Direction: resourcev2.EdgeDirection(strings.Clone(string(link.Direction))), Target: target,
				TargetKey: key, UID: strings.Clone(link.UID), facts: retainFacts(link.Facts)}
		}
	}
	return set, nil
}

// retainFactsAndParts retains derived's own and part facts, not its links.
func retainFactsAndParts(derived *resourcev2.DerivedFacts) *FactSet {
	set := &FactSet{facts: retainFacts(derived.Facts), parts: nil, links: nil, bytes: 0}
	if len(derived.Parts) != 0 {
		set.parts = make([]PartFacts, len(derived.Parts))
		for i, part := range derived.Parts {
			set.parts[i] = PartFacts{Category: strings.Clone(part.Category), Name: strings.Clone(part.Name), facts: retainFacts(part.Facts)}
		}
	}
	return set
}

// Same reports whether derived, its links bound by authorities, holds exactly
// the facts of s (nil s: none). It never allocates: an unchanged observation
// keeps s.
func (s *FactSet) Same(derived *resourcev2.DerivedFacts, authorities LinkAuthorities) bool {
	if derived == nil || (len(derived.Facts) == 0 && len(derived.Parts) == 0 && len(derived.Links) == 0) {
		return s == nil
	}
	if s == nil || !sameFacts(s.facts, derived.Facts) || len(s.parts) != len(derived.Parts) || len(s.links) != len(derived.Links) {
		return false
	}
	for i := range derived.Parts {
		part, held := &derived.Parts[i], &s.parts[i]
		if part.Category != held.Category || part.Name != held.Name || !sameFacts(held.facts, part.Facts) {
			return false
		}
	}
	for i := range derived.Links {
		link, held := &derived.Links[i], &s.links[i]
		target := &link.Target.Address
		if link.Relation != held.Relation || link.Direction != held.Direction || link.UID != held.UID || held.Target.Authority != linkAuthority(authorities, target) ||
			held.Target.Provider != target.Provider || held.Target.Type != target.Type || held.Target.ID != target.ID ||
			!slices.Equal(held.Target.Scope, target.Scope) || !sameFacts(held.facts, link.Facts) {
			return false
		}
	}
	return true
}

// equal reports whether s and o retain the same facts: two sessions that hold
// one resource retain equal sets apart.
func (s *FactSet) equal(o *FactSet) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil || !sameFactList(s.facts, o.facts) || len(s.parts) != len(o.parts) || len(s.links) != len(o.links) {
		return false
	}
	for i := range s.parts {
		a, b := &s.parts[i], &o.parts[i]
		if a.Category != b.Category || a.Name != b.Name || !sameFactList(a.facts, b.facts) {
			return false
		}
	}
	for i := range s.links {
		a, b := &s.links[i], &o.links[i]
		if a.Relation != b.Relation || a.Direction != b.Direction || a.UID != b.UID || a.TargetKey != b.TargetKey || !sameFactList(a.facts, b.facts) {
			return false
		}
	}
	return true
}

// Bytes is the retained size charged to the observation's owner.
func (s *FactSet) Bytes() int {
	if s == nil {
		return 0
	}
	return s.bytes
}

// Parts lists the parts in observation order.
func (s *FactSet) Parts() []PartFacts {
	if s == nil {
		return nil
	}
	return s.parts
}

// Links lists the links in observation order.
func (s *FactSet) Links() []Link {
	if s == nil {
		return nil
	}
	return s.links
}

// Lookup reads one entity fact.
func (s *FactSet) Lookup(name string) (Value, bool) {
	if s == nil {
		return absent()
	}
	return pluginFact(s.facts, name)
}

// Lookup reads one part fact; the part's name is the fact "name".
func (p *PartFacts) Lookup(name string) (Value, bool) {
	if name == nameFact {
		return stringValue(p.Name), true
	}
	return pluginFact(p.facts, name)
}

// Lookup reads one link fact.
func (l *Link) Lookup(name string) (Value, bool) { return pluginFact(l.facts, name) }

// pluginFact reads a fact a plugin derived, which is never one of the host's names.
func pluginFact(facts []fact, name string) (Value, bool) {
	if hostSaid(name) {
		return absent()
	}
	return lookupFact(facts, name)
}

// owner reports whether l names the carrying object's controlling owner: the
// carrier is the owned end, so the link is incoming.
func (l *Link) owner() bool {
	return l.Relation == resourcev2.LinkRelationOwns && l.Direction == resourcev2.EdgeIncoming
}

// member reports whether l names an object the carrying grouping object (a
// release) rendered: the carrier is the destination, so the link is incoming.
func (l *Link) member() bool {
	return l.Relation == resourcev2.LinkRelationMemberOf && l.Direction == resourcev2.EdgeIncoming
}

func lookupFact(facts []fact, name string) (Value, bool) {
	i, found := slices.BinarySearchFunc(facts, name, func(f fact, name string) int { return strings.Compare(f.name, name) })
	if !found {
		return absent()
	}
	return facts[i].value, true
}

// text reads a string fact.
func text(source interface{ Lookup(string) (Value, bool) }, name string) (string, bool) {
	value, ok := source.Lookup(name)
	if !ok || value.kind != valueString {
		return "", false
	}
	return value.text, true
}

func retainFacts(values map[string]resourcev2.FactValue) []fact {
	if len(values) == 0 {
		return nil
	}
	facts := make([]fact, 0, len(values))
	for name, value := range values {
		facts = append(facts, fact{name: strings.Clone(name), value: retainValue(value)})
	}
	slices.SortFunc(facts, func(a, b fact) int { return strings.Compare(a.name, b.name) })
	return facts
}

func retainValue(value resourcev2.FactValue) Value {
	switch value.Kind() {
	case resourcev2.FactKindString:
		return stringValue(strings.Clone(*value.String))
	case resourcev2.FactKindStrings:
		list := make([]string, len(value.Strings))
		for i, item := range value.Strings {
			list[i] = strings.Clone(item)
		}
		return listValue(list)
	case resourcev2.FactKindStringMap:
		dict := make(map[string]string, len(value.StringMap))
		for key, item := range value.StringMap {
			dict[strings.Clone(key)] = strings.Clone(item)
		}
		return dictValue(dict)
	case resourcev2.FactKindBool:
		return boolValue(*value.Bool)
	case resourcev2.FactKindNumber:
		return numberValue(*value.Number)
	}
	var unset Value
	return unset
}

func sameFacts(held []fact, values map[string]resourcev2.FactValue) bool {
	if len(held) != len(values) {
		return false
	}
	for name, value := range values {
		retained, ok := lookupFact(held, name)
		if !ok || !sameValue(retained, value) {
			return false
		}
	}
	return true
}

func sameValue(held Value, value resourcev2.FactValue) bool {
	switch value.Kind() {
	case resourcev2.FactKindString:
		return held.kind == valueString && held.text == *value.String
	case resourcev2.FactKindStrings:
		return held.kind == valueStrings && slices.Equal(held.list, value.Strings)
	case resourcev2.FactKindStringMap:
		return held.kind == valueStringMap && sameDict(held.dict, value.StringMap)
	case resourcev2.FactKindBool:
		return held.kind == valueBool && (held.num != 0) == *value.Bool
	case resourcev2.FactKindNumber:
		return held.kind == valueNumber && held.num == *value.Number
	}
	return false
}

func sameDict(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || other != value {
			return false
		}
	}
	return true
}

func cloneAddress(address resourcev2.ResourceAddress) resourcev2.ResourceAddress {
	var scope []resourcev2.ScopeEntry
	if len(address.Scope) != 0 {
		scope = make([]resourcev2.ScopeEntry, len(address.Scope))
		for i, entry := range address.Scope {
			scope[i] = resourcev2.ScopeEntry{Dimension: strings.Clone(entry.Dimension), Value: strings.Clone(entry.Value)}
		}
	}
	return resourcev2.ResourceAddress{Provider: strings.Clone(address.Provider), Authority: strings.Clone(address.Authority),
		Type: strings.Clone(address.Type), ID: strings.Clone(address.ID), Scope: scope}
}

// Retained-size model: fixed headers per value, entry, part and link, plus the
// text. A link's key is charged sevenfold (JSON can escape sixfold) and its
// address once more; its authority at least boundAuthorityBytes, which bounds
// the host authority a link is rebound to, and each scope entry its header and
// scopeKeyBytes of key framing. NewFactSet charges exactly EstimateBytes of its
// input, so an unchanged set costs what its estimate reserved.
const (
	factSetBytes   = int(unsafe.Sizeof(FactSet{facts: nil, parts: nil, links: nil, bytes: 0})) + 64
	factEntryBytes = int(unsafe.Sizeof(fact{name: "", value: Value{kind: 0, text: "", num: 0, list: nil, dict: nil}})) + 48 // slice slot plus map bucket share while retaining
	partBytes      = int(unsafe.Sizeof(PartFacts{Category: "", Name: "", facts: nil}))
	linkBytes      = int(unsafe.Sizeof(Link{
		Relation: "", Direction: "", Target: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: "", ID: "", Scope: nil}, TargetKey: "", UID: "", facts: nil,
	})) + 64
	scopeBytes          = int(unsafe.Sizeof(resourcev2.ScopeEntry{Dimension: "", Value: ""}))
	scopeKeyBytes       = 96
	listItemBytes       = int(unsafe.Sizeof(""))
	mapEntryBytes       = 2*int(unsafe.Sizeof("")) + 16
	boundAuthorityBytes = 64
)

// EstimateBytes bounds the retained size of derived before it is retained.
func EstimateBytes(derived *resourcev2.DerivedFacts) int {
	if derived == nil {
		return 0
	}
	size := factSetBytes + factsBytes(derived.Facts)
	for i := range derived.Parts {
		part := &derived.Parts[i]
		size += partBytes + len(part.Category) + len(part.Name) + factsBytes(part.Facts)
	}
	for i := range derived.Links {
		link := &derived.Links[i]
		address := link.Target.Address
		text := len(address.Provider) + max(len(address.Authority), boundAuthorityBytes) + len(address.Type) + len(address.ID)
		for _, entry := range address.Scope {
			text += len(entry.Dimension) + len(entry.Value)
		}
		size += linkBytes + len(link.Relation) + len(link.Direction) + len(link.UID) + 8*text + len(address.Scope)*(scopeBytes+scopeKeyBytes) + factsBytes(link.Facts)
	}
	return size
}

func factsBytes(values map[string]resourcev2.FactValue) int {
	size := 0
	for name, value := range values {
		size += factEntryBytes + len(name)
		switch value.Kind() {
		case resourcev2.FactKindString:
			size += len(*value.String)
		case resourcev2.FactKindStrings:
			for _, item := range value.Strings {
				size += listItemBytes + len(item)
			}
		case resourcev2.FactKindStringMap:
			size += 48
			for key, item := range value.StringMap {
				size += mapEntryBytes + len(key) + len(item)
			}
		case resourcev2.FactKindBool, resourcev2.FactKindNumber:
			// Held in the value itself.
		}
	}
	return size
}

// Hash writes the facts that s retains into h: the same for two sets that retain the same facts.
func (s *FactSet) Hash(h *maphash.Hash) {
	if s == nil {
		return
	}
	hashFacts(h, s.facts)
	maphash.WriteComparable(h, len(s.parts))
	for i := range s.parts {
		maphash.WriteComparable(h, [2]string{s.parts[i].Category, s.parts[i].Name})
		hashFacts(h, s.parts[i].facts)
	}
	maphash.WriteComparable(h, len(s.links))
	for i := range s.links {
		l := &s.links[i]
		maphash.WriteComparable(h, [3]string{l.Relation, l.TargetKey, l.UID})
		maphash.WriteComparable(h, l.Direction)
		hashFacts(h, l.facts)
	}
}

func hashFacts(h *maphash.Hash, facts []fact) {
	maphash.WriteComparable(h, len(facts))
	for _, f := range facts {
		maphash.WriteComparable(h, f.name)
		maphash.WriteComparable(h, f.value.kind)
		maphash.WriteComparable(h, f.value.text)
		maphash.WriteComparable(h, f.value.num)
		maphash.WriteComparable(h, len(f.value.list))
		for _, item := range f.value.list {
			maphash.WriteComparable(h, item)
		}
		for _, key := range slices.Sorted(maps.Keys(f.value.dict)) {
			maphash.WriteComparable(h, [2]string{key, f.value.dict[key]})
		}
	}
}
