package graphhistory

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Bounds on what a caller sends. They are the same for every implementation, and the host holds a request to them
// before it asks one.
const (
	// MaxNameBytes is the longest environment handle, resource type, scope key, resource name, label key and value,
	// relationship, origin, incarnation or source revision, in bytes.
	MaxNameBytes = 512
	// MaxEdgeLabelBytes is the longest label of an edge, in bytes: the words a person reads for it.
	MaxEdgeLabelBytes = 256
	// MaxLabels is the most labels a resource has.
	MaxLabels = 256
	// MaxAttributesBytes is the longest Upsert.Attributes, in bytes.
	MaxAttributesBytes = 256 << 10
	// MaxAttributesDepth is the deepest nesting of objects and arrays in Upsert.Attributes, the object itself being at
	// depth 1.
	MaxAttributesDepth = 64
	// MaxEdgeAttributeFacts is the most facts the attributes of an edge hold.
	MaxEdgeAttributeFacts = 8
	// MaxEdgeAttributesBytes is the longest Edge.Attributes, in bytes.
	MaxEdgeAttributesBytes = 512
	// MaxFingerprints is the most fingerprints an environment spec holds.
	MaxFingerprints = 16
	// MaxAllow is the most populations an allow list holds.
	MaxAllow = 1024
)

// Environment is an opaque handle to one real target, such as a cluster. The implementation issues it from
// [Sink.EnsureEnvironment] and recognises it again: the same fingerprints give the same handle in every run. The
// host keeps the handles of the connections it has ensured and hands them back; it never builds, parses or shows one.
type Environment string

// ScopeEntry is one identity dimension of a resource, as the host's resource address names it.
type ScopeEntry struct {
	Dimension string `json:"dimension"`
	Value     string `json:"value"`
}

// Ref names one resource in the recorded history: the environment it lives in, its type, its scope and its name. It
// carries no authority, no route and no plugin: those belong to a connection, and a recorded resource outlives the
// connections that observed it.
type Ref struct {
	Environment Environment `json:"environment"`
	// Type is the resource type token of the plugin's catalog.
	Type string `json:"type"`
	// Scope is the canonical text of the identity dimensions of the resource, as [ScopeKey] writes it: empty for a
	// type that has none. It is part of the identity of the resource.
	Scope string `json:"scope"`
	// Name is the identifier of the resource inside its type and scope: the ID of its host address.
	Name string `json:"name"`
}

// Validate refuses a reference that cannot name a resource: an empty environment, type or name, or text that is too
// long, not valid UTF-8 or holds a NUL byte.
func (r Ref) Validate() error {
	if r.Environment == "" || r.Type == "" || r.Name == "" {
		return fmt.Errorf("%w: a reference needs an environment, a type and a name", ErrInvalid)
	}
	if !ValidText(string(r.Environment)) || !ValidText(r.Type) || !ValidText(r.Scope) || !ValidText(r.Name) {
		return fmt.Errorf("%w: a reference holds text that is too long or not valid", ErrInvalid)
	}
	return nil
}

// Population is the unit of observation: one type, in one scope, of one environment.
type Population struct {
	Environment Environment `json:"environment"`
	Type        string      `json:"type"`
	// Scope is a scope key. In a population the empty scope means every scope of the type, as an observation of the
	// type that does not name one covers all of them, and in an allow list it admits every scope of the type.
	Scope string `json:"scope"`
}

// Validate refuses a population that has no environment or type, or text that is too long or not valid.
func (p Population) Validate() error {
	if p.Environment == "" || p.Type == "" {
		return fmt.Errorf("%w: a population needs an environment and a type", ErrInvalid)
	}
	if !ValidText(string(p.Environment)) || !ValidText(p.Type) || !ValidText(p.Scope) {
		return fmt.Errorf("%w: a population holds text that is too long or not valid", ErrInvalid)
	}
	return nil
}

// Covers reports whether the population holds the resource: the same environment and type, and the same scope or
// every scope.
func (p Population) Covers(ref Ref) bool {
	return p.Environment == ref.Environment && p.Type == ref.Type && (p.Scope == "" || p.Scope == ref.Scope)
}

// ValidateAllow refuses an allow list that a read may not use. An allow list is what a caller may read, so an
// empty one admits nothing: it is an error, never "every population", and an implementation that hands the list on to a
// backend that reads an empty list as unrestricted must refuse it first with this function.
func ValidateAllow(allow []Population) error {
	if len(allow) == 0 {
		return fmt.Errorf("%w: an empty allow list admits nothing", ErrInvalid)
	}
	if len(allow) > MaxAllow {
		return fmt.Errorf("%w: an allow list holds at most %d populations", ErrInvalid, MaxAllow)
	}
	for _, population := range allow {
		if err := population.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Unit is a population named without its environment, for a read that is about one environment: a type and a scope key.
// As in a [Population], the empty scope means every scope of the type.
type Unit struct {
	Type  string `json:"type"`
	Scope string `json:"scope"`
}

// Within reports whether the allow list permits the unit in the environment: an entry of the environment and type with
// the same scope, or with every scope. A unit of every scope is permitted only by an entry of every scope, so that
// naming a unit never reaches wider than the caller may read.
func (u Unit) Within(environment Environment, allow []Population) bool {
	for _, population := range allow {
		if population.Environment == environment && population.Type == u.Type && (population.Scope == "" || population.Scope == u.Scope) {
			return true
		}
	}
	return false
}

// AllowSet is an allow list laid out for a read that asks it about every resource of an answer. It says what [Population.Covers] and [Unit.Within] say of the list, in the
// time of one lookup however many populations the list holds, where those read the list through for each question. It is made once for a read, and the zero value holds nothing.
type AllowSet struct {
	held map[Population]struct{}
}

// NewAllowSet lays out an allow list.
func NewAllowSet(allow []Population) AllowSet {
	held := make(map[Population]struct{}, len(allow))
	for _, population := range allow {
		held[population] = struct{}{}
	}
	return AllowSet{held: held}
}

// Within is [Unit.Within] of the list the set was made from: an entry of the environment and type with the same scope, or with every scope.
func (s AllowSet) Within(environment Environment, unit Unit) bool {
	if _, every := s.held[Population{Environment: environment, Type: unit.Type, Scope: ""}]; every {
		return true
	}
	if unit.Scope == "" {
		return false
	}
	_, scoped := s.held[Population{Environment: environment, Type: unit.Type, Scope: unit.Scope}]
	return scoped
}

// Covers is [Population.Covers] of a population of the list the set was made from: it holds the resource when an entry has its environment and type, and its scope or every scope.
func (s AllowSet) Covers(ref Ref) bool {
	return s.Within(ref.Environment, Unit{Type: ref.Type, Scope: ref.Scope})
}

// ValidateUnits refuses a list of units that a coverage read may not use: more than MaxCoverageUnits, a unit with no
// type, or text that is too long or not valid. An empty list is valid: it asks to discover.
func ValidateUnits(units []Unit) error {
	if len(units) > MaxCoverageUnits {
		return fmt.Errorf("%w: a coverage read names at most %d units", ErrInvalid, MaxCoverageUnits)
	}
	for _, unit := range units {
		if unit.Type == "" || !ValidText(unit.Type) || !ValidText(unit.Scope) {
			return fmt.Errorf("%w: a unit needs a type, and holds text that is too long or not valid", ErrInvalid)
		}
	}
	return nil
}

// ValidText reports whether the history can hold the text as a name, a scope key, a label, a relationship or an origin: at
// most MaxNameBytes bytes of valid UTF-8 with no NUL byte. The host clamps what it sends with it, so that no frame is
// refused for text.
func ValidText(text string) bool {
	return len(text) <= MaxNameBytes && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// ValidLabelValue reports whether the history can hold the text as the value of a label it records: text it can hold, as
// [ValidText] says, that has no control character, none of U+0000 to U+001F and not U+007F. A value with control characters
// is not text a person reads in a history, and an implementation may reserve such values for itself, so the host withholds
// the value of a label that has one and sends its key in [Upsert.WithheldLabels], and [Upsert.Validate] refuses a frame that
// carries one.
func ValidLabelValue(value string) bool {
	if len(value) > MaxNameBytes || !utf8.ValidString(value) {
		return false
	}
	for i := range len(value) {
		// Every byte of a multi-byte character is above 0x7f, so a byte below a space, or a DEL, is a character of its own.
		if value[i] < ' ' || value[i] == '\x7f' {
			return false
		}
	}
	return true
}

// ScopeKey returns the canonical text of the identity dimensions of a resource: the entries in order of dimension,
// each written dimension=value with both parts escaped as in a URL query, joined by "&". A resource with no
// dimension has the empty key. The host writes the key of every population and every resource it records, and reads the
// key of every resource a read returns, so that both sides agree without a catalog. An implementation treats a
// key as opaque text.
func ScopeKey(entries []ScopeEntry) string {
	if len(entries) == 0 {
		return ""
	}
	values := make(url.Values, len(entries))
	for _, entry := range entries {
		values.Add(entry.Dimension, entry.Value)
	}
	return values.Encode()
}

// ParseScopeKey returns the entries of a scope key in order of dimension. It refuses text that [ScopeKey] would not
// have written: a repeated or empty dimension, a bad escape, or entries out of order.
func ParseScopeKey(key string) ([]ScopeEntry, error) {
	if key == "" {
		return nil, nil
	}
	values, err := url.ParseQuery(key)
	if err != nil {
		return nil, errScopeKey
	}
	entries := make([]ScopeEntry, 0, len(values))
	for dimension, list := range values {
		if dimension == "" || len(list) != 1 {
			return nil, errScopeKey
		}
		entries = append(entries, ScopeEntry{Dimension: dimension, Value: list[0]})
	}
	slices.SortFunc(entries, func(a, b ScopeEntry) int { return strings.Compare(a.Dimension, b.Dimension) })
	if ScopeKey(entries) != key {
		return nil, errScopeKey
	}
	return entries, nil
}

var errScopeKey = fmt.Errorf("%w: text is not a scope key", ErrInvalid)
