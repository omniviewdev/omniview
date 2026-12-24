package graphhistory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"
)

// What the host sends the history is held to the bounds of this package before it is sent, as a request is before it is
// asked: a frame that breaks one is refused by an implementation, and a refused frame leaves the population to be listed
// again, which a frame that is always refused makes a loop. The Validate methods of the frames are the one statement of
// those bounds, so that the host and a test of it hold a frame to the same rules, and so that an implementation can check
// a frame it is given by the same.

// Validate refuses an edge the history cannot hold: no relationship, a sense that is none of the three, a label of more than MaxEdgeLabelBytes bytes or one that
// holds a control character (see [ValidLabelValue]), attributes that [ValidateEdgeAttributes] refuses, a target that is not a valid reference, or no origin. Text must be
// valid: see [ValidText].
func (e Edge) Validate() error {
	if e.Relationship == "" || !ValidText(e.Relationship) {
		return fmt.Errorf("%w: an edge needs a relationship the history can hold", ErrInvalid)
	}
	if !e.Sense.Valid() {
		return fmt.Errorf("%w: an edge reads forward, inverse or both ways", ErrInvalid)
	}
	if len(e.Label) > MaxEdgeLabelBytes || !ValidLabelValue(e.Label) {
		return fmt.Errorf("%w: the label of an edge is at most %d bytes of text the history can hold, with no control character", ErrInvalid, MaxEdgeLabelBytes)
	}
	if err := ValidateEdgeAttributes(e.Attributes); err != nil {
		return err
	}
	if err := e.Target.Validate(); err != nil {
		return err
	}
	if e.Origin == "" || !ValidText(e.Origin) {
		return fmt.Errorf("%w: an edge needs an origin the history can hold", ErrInvalid)
	}
	return nil
}

// Validate refuses a resource the history cannot hold: no name, text it cannot hold, more than MaxLabels labels (the ones
// it holds the values of and the withheld ones together), a label with no key or with a value that holds a control
// character (see [ValidLabelValue]), a withheld key that is also a key of the labels or is named twice, attributes that are
// not one JSON object within MaxAttributesBytes and MaxAttributesDepth, an event time that is not canonical, an invalid
// edge, an edge of an origin the resource does not list, or more than MaxKeys keys or a key that is not valid.
func (u Upsert) Validate() error {
	if u.Name == "" || !ValidText(u.Name) || !ValidText(u.Scope) || !ValidText(u.Incarnation) || !ValidText(u.SourceRevision) {
		return fmt.Errorf("%w: a resource needs a name, and every text of it must be one the history can hold", ErrInvalid)
	}
	if _, err := u.EventTime.Micros(); err != nil {
		return err
	}
	if len(u.Labels)+len(u.WithheldLabels) > MaxLabels {
		return fmt.Errorf("%w: a resource has at most %d labels", ErrInvalid, MaxLabels)
	}
	for key, value := range u.Labels {
		if key == "" || !ValidText(key) || !ValidLabelValue(value) {
			return fmt.Errorf("%w: a label needs a key and a value the history can hold, and a value holds no control character", ErrInvalid)
		}
	}
	if err := validWithheld(u.Labels, u.WithheldLabels); err != nil {
		return err
	}
	if err := validAttributes(u.Attributes); err != nil {
		return err
	}
	if err := validKeys(u.Keys); err != nil {
		return err
	}
	listed := make(map[string]struct{}, len(u.EdgeOrigins))
	for _, origin := range u.EdgeOrigins {
		if origin == "" || !ValidText(origin) {
			return fmt.Errorf("%w: an origin must be text the history can hold", ErrInvalid)
		}
		listed[origin] = struct{}{}
	}
	for i := range u.Edges {
		if err := u.Edges[i].Validate(); err != nil {
			return err
		}
		if _, ok := listed[u.Edges[i].Origin]; !ok {
			return fmt.Errorf("%w: an edge has an origin that the resource does not list", ErrInvalid)
		}
	}
	return nil
}

// validKeys accepts no keys, or at most MaxKeys keys that are each valid.
func validKeys(keys []Key) error {
	if len(keys) > MaxKeys {
		return fmt.Errorf("%w: a resource carries at most %d keys", ErrInvalid, MaxKeys)
	}
	for _, key := range keys {
		if err := key.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// validWithheld accepts no withheld keys, or keys the history can hold that are each named once and are none of the keys
// of the labels whose values it holds: a label is withheld or recorded, never both.
func validWithheld(labels map[string]string, withheld []string) error {
	if len(withheld) == 0 {
		return nil
	}
	named := make(map[string]struct{}, len(withheld))
	for _, key := range withheld {
		_, recorded := labels[key]
		_, repeated := named[key]
		if key == "" || !ValidText(key) || recorded || repeated {
			return fmt.Errorf("%w: a withheld label needs a key the history can hold, named once and not among the labels it holds", ErrInvalid)
		}
		named[key] = struct{}{}
	}
	return nil
}

// Validate refuses a removal the history cannot hold: no name, text it cannot hold, or an event time that is not
// canonical.
func (r Remove) Validate() error {
	if r.Name == "" || !ValidText(r.Name) || !ValidText(r.Scope) || !ValidText(r.Incarnation) {
		return fmt.Errorf("%w: a removal needs a name, and every text of it must be one the history can hold", ErrInvalid)
	}
	_, err := r.EventTime.Micros()
	return err
}

// Validate refuses a spec the history cannot resolve: no fingerprint, more than MaxFingerprints, none strong, a
// fingerprint with no scheme or value, an exclusive one that is not strong, two with one scheme and value, two values of
// one scheme when either is exclusive, or a name that is not text the history can hold.
func (s EnvironmentSpec) Validate() error {
	if len(s.Fingerprints) == 0 || len(s.Fingerprints) > MaxFingerprints {
		return fmt.Errorf("%w: an environment has from one to %d fingerprints", ErrInvalid, MaxFingerprints)
	}
	if !ValidText(s.DisplayName) {
		return fmt.Errorf("%w: the name of an environment must be text the history can hold", ErrInvalid)
	}
	strong := false
	for i, fingerprint := range s.Fingerprints {
		if err := fingerprint.validAmong(s.Fingerprints[:i]); err != nil {
			return err
		}
		strong = strong || fingerprint.Strong
	}
	if !strong {
		return fmt.Errorf("%w: an environment needs a strong fingerprint", ErrInvalid)
	}
	return nil
}

// validAmong refuses a fingerprint the history cannot hold, or cannot hold with the ones before it in a spec: a scheme
// and a value are text it holds, an exclusive fingerprint is strong, and a scheme has one value, or two when neither is
// exclusive.
func (f Fingerprint) validAmong(before []Fingerprint) error {
	if f.Scheme == "" || f.Value == "" || !ValidText(f.Scheme) || !ValidText(f.Value) {
		return fmt.Errorf("%w: a fingerprint needs a scheme and a value the history can hold", ErrInvalid)
	}
	if f.Exclusive && !f.Strong {
		return fmt.Errorf("%w: an exclusive fingerprint must be strong", ErrInvalid)
	}
	for _, other := range before {
		if other.Scheme == f.Scheme && (other.Value == f.Value || other.Exclusive || f.Exclusive) {
			return fmt.Errorf("%w: a scheme has one value of a fingerprint, or two when neither is exclusive", ErrInvalid)
		}
	}
	return nil
}

var errEdgeAttributes = fmt.Errorf("%w: the attributes of an edge are one JSON object of from one to %d facts, each named once by the name of a fact, within %d bytes", ErrInvalid, MaxEdgeAttributeFacts, MaxEdgeAttributesBytes)

// ValidateEdgeAttributes accepts no attributes, or the attributes of an edge: one JSON object of valid UTF-8 of at most MaxEdgeAttributesBytes bytes that holds from one to MaxEdgeAttributeFacts facts, each named
// once, by a name that a recorded fact has (see [ValidateAttributeNames]), and each a string, a number, a boolean, a list of strings or a map of strings to strings. Null, an object or a list that holds another, a text
// that holds a control character or a character that sets the direction of text (see [ValidEdgeFactText]), a list or a map of more than MaxEdgeFactItems and a map that names a key twice are not accepted, nor is an object
// of no fact: none is empty, so that one state is one text. The host holds what it sends to it, and what a history returns to it.
func ValidateEdgeAttributes(attributes json.RawMessage) error {
	if len(attributes) == 0 {
		return nil
	}
	if len(attributes) > MaxEdgeAttributesBytes || !utf8.Valid(attributes) || !json.Valid(attributes) || !startsObject(attributes) {
		return errEdgeAttributes
	}
	decoder := json.NewDecoder(bytes.NewReader(attributes))
	decoder.UseNumber()
	if _, err := decoder.Token(); err != nil { // the brace that opens the object
		return errEdgeAttributes
	}
	var names [MaxEdgeAttributeFacts]string
	held := 0
	for decoder.More() {
		token, err := decoder.Token()
		name, isName := token.(string)
		if err != nil || !isName || held == MaxEdgeAttributeFacts || !validAttributeName(name) || slices.Contains(names[:held], name) || !readEdgeFact(decoder) {
			return errEdgeAttributes
		}
		names[held] = name
		held++
	}
	if held == 0 {
		return errEdgeAttributes
	}
	return nil
}

// validAttributes accepts no attributes, or one JSON object of valid UTF-8 within MaxAttributesBytes and
// MaxAttributesDepth.
func validAttributes(attributes json.RawMessage) error {
	if len(attributes) == 0 {
		return nil
	}
	if len(attributes) > MaxAttributesBytes || !utf8.Valid(attributes) || !json.Valid(attributes) || !startsObject(attributes) || attributesDepth(attributes) > MaxAttributesDepth {
		return fmt.Errorf("%w: attributes are one JSON object of at most %d bytes, nested at most %d deep", ErrInvalid, MaxAttributesBytes, MaxAttributesDepth)
	}
	return nil
}

// startsObject reports whether the first value of JSON text, after white space, is an object.
func startsObject(text []byte) bool {
	trimmed := bytes.TrimLeft(text, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// attributesDepth returns how deeply objects and arrays nest in JSON text that is valid, the outermost container being at
// depth 1.
func attributesDepth(text []byte) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for _, c := range text {
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{', '[':
			depth++
			deepest = max(deepest, depth)
		case '}', ']':
			depth--
		}
	}
	return deepest
}
