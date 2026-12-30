// Package extmanifest is the host's one decoder of a plugin's extensions.v2.json. It holds a manifest to the shape of extensions.v2.schema.json (the members,
// their types and their bounds, generated into manifest_gen.go) and to the grammar the window's JSON reader holds it to (packages/omniviewdev-runtime/src/ui/
// extensions/json.ts). It takes no other decision: which members must be there, which words and ids are taken and how declarations refer to each other are the
// rules of whoever reads the result, and the window's (wire.ts) are the ones an author is told of.
package extmanifest

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"strconv"
	"unicode/utf16"
)

// Error says which member of a manifest was refused, by the path the schema names, and what it should have been. It holds nothing of the manifest: a member
// that the schema does not name, and the keys of a map, are no part of a path.
type Error struct {
	Path     string
	Expected string
}

func (e *Error) Error() string {
	return "extensions.v2.json " + e.Path + ": expected " + e.Expected
}

// rootPath is the path of the manifest itself.
const rootPath = "root"

// maxPlainName is the length of the longest name a path shows.
const maxPlainName = 128

var plainName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// itemDepth is how many containers a point, an offer or a binding is in: the manifest and its list.
const itemDepth = 2

type kind uint8

const (
	kindObject kind = iota
	kindMap
	kindList
	kindString
	kindScalar
	kindNumber
	kindBoolean
	kindAny
)

// shape is what a value of a manifest may be.
type shape struct {
	kind kind
	// max is the UTF-16 units of a string (0 is no bound of its own), the items of a list or the members of a map.
	max int
	// name is the UTF-16 units of the name of a map's member.
	name int
	// of is what a list or a map holds.
	of      *shape
	members map[string]*shape
	equals  *float64
}

func plainShape(of kind) *shape {
	return &shape{kind: of, max: 0, name: 0, of: nil, members: nil, equals: nil}
}

func stringShape(of kind, limit int) *shape {
	held := plainShape(of)
	held.max = limit
	return held
}

func constantShape(value float64) *shape {
	held := plainShape(kindNumber)
	held.equals = &value
	return held
}

func listShape(limit int, of *shape) *shape {
	held := plainShape(kindList)
	held.max, held.of = limit, of
	return held
}

func mapShape(limit, name int, of *shape) *shape {
	held := plainShape(kindMap)
	held.max, held.name, held.of = limit, name, of
	return held
}

func objectShape(members map[string]*shape) *shape {
	held := plainShape(kindObject)
	held.members = members
	return held
}

// Decode reads a manifest. It bounds the bytes, then walks the tokens, holding depth, counts, members, types and string lengths to the shape before anything
// is built of them; only then is the manifest decoded into its structs. Every refusal is an *Error.
func Decode(data []byte) (*Manifest, error) {
	if err := walkWhole(data, manifestShape); err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest, json.RejectUnknownMembers(true)); err != nil {
		return nil, &Error{Path: rootPath, Expected: "a manifest of the schema"}
	}
	return &manifest, nil
}

// Grammar holds a document to what any manifest is held to before anything is known of what its members are: its bytes, its depth and counts, JSON in UTF-8 and no name written twice.
func Grammar(data []byte) error {
	return walkWhole(data, plainShape(kindAny))
}

// Item reads one point, offer, binding or set of facts of a document that Grammar holds. An *Error names the first member of it that this host does not read, by its path within the
// item, which is empty for the item itself. The path holds the name of a member that the shape does not know: the list of what was left out names it.
func Item[T Point | Offer | Binding | FactSet](data jsontext.Value) (*T, *Error) {
	var item T
	var want *shape
	switch any(&item).(type) {
	case *Point:
		want = pointShape
	case *Offer:
		want = offerShape
	case *Binding:
		want = bindingShape
	case *FactSet:
		want = factSetShape
	}
	walk := walker{decoder: jsontext.NewDecoder(bytes.NewReader(data)), named: true}
	if err := walk.value(want, rootPath, itemDepth); err != nil {
		var refused *Error
		if !errors.As(err, &refused) {
			refused = &Error{Path: rootPath, Expected: "a manifest of the schema"}
		}
		if refused.Path == rootPath {
			refused.Path = ""
		}
		return nil, refused
	}
	if err := json.Unmarshal(data, &item, json.RejectUnknownMembers(true)); err != nil {
		return nil, &Error{Path: "", Expected: "a manifest of the schema"}
	}
	return &item, nil
}

// walkWhole holds a whole document to a shape, and to being one value.
func walkWhole(data []byte, want *shape) error {
	if len(data) > MaxBytes {
		return &Error{Path: rootPath, Expected: "at most 256 KiB"}
	}
	walk := walker{decoder: jsontext.NewDecoder(bytes.NewReader(data)), named: false}
	if err := walk.value(want, rootPath, 0); err != nil {
		return err
	}
	if _, err := walk.decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return &Error{Path: rootPath, Expected: "one JSON value and nothing after it"}
	}
	return nil
}

// walker reads a manifest token by token. The decoder refuses what is not JSON, a name written twice and text that is not Unicode.
type walker struct {
	decoder *jsontext.Decoder
	// named says that the path of a member the shape does not know ends in its name.
	named bool
}

// token answers the next token. The decoder's own error quotes the text, so it is not passed on.
func (w walker) token(path string) (jsontext.Token, error) {
	token, err := w.decoder.ReadToken()
	switch {
	case errors.Is(err, jsontext.ErrDuplicateName):
		return token, &Error{Path: path, Expected: "JSON with no member written twice"}
	case err != nil:
		return token, &Error{Path: path, Expected: "JSON in UTF-8"}
	}
	return token, nil
}

// value reads the value at a path, which is depth containers in, and holds it to its shape.
func (w walker) value(want *shape, path string, depth int) error {
	token, err := w.token(path)
	if err != nil {
		return err
	}
	opens := token.Kind()
	if opens != jsontext.KindBeginObject && opens != jsontext.KindBeginArray {
		return scalar(want, path, token)
	}
	if depth >= MaxDepth {
		return &Error{Path: path, Expected: "at most " + strconv.Itoa(MaxDepth) + " nested containers"}
	}
	if opens == jsontext.KindBeginObject {
		return w.object(want, path, depth)
	}
	return w.array(want, path, depth)
}

// object reads the members of an object that has begun.
func (w walker) object(want *shape, path string, depth int) error {
	if want.kind != kindObject && want.kind != kindMap && want.kind != kindAny {
		return mismatch(want, path)
	}
	for count := 0; w.decoder.PeekKind() != jsontext.KindEndObject; count++ {
		token, err := w.token(path)
		if err != nil {
			return err
		}
		if count >= MaxMembers || want.kind == kindMap && count >= want.max {
			return &Error{Path: path, Expected: "at most " + strconv.Itoa(MaxMembers) + " members"}
		}
		name := token.String()
		member, at, err := memberOf(want, path, name, w.positionOf(count))
		if err != nil {
			return err
		}
		if err = w.value(member, at, depth+1); err != nil {
			return err
		}
	}
	_, err := w.token(path)
	return err
}

// memberOf is what the member of an object may be, and its path. A path holds only names the schema gives; where unknown is given, it also ends in an unknown member's name, or in unknown where that name is no plain id.
func memberOf(want *shape, path, name, unknown string) (*shape, string, error) {
	if name == "__proto__" || name == "constructor" || name == "prototype" {
		return nil, "", &Error{Path: path, Expected: "a safe member name"}
	}
	if want.kind == kindMap {
		if !within(name, want.name) {
			return nil, "", &Error{Path: path, Expected: "names of at most " + strconv.Itoa(want.name) + " UTF-16 units"}
		}
		return want.of, path, nil
	}
	// A value of any shape holds members of any shape.
	if want.kind != kindObject {
		return want, path, nil
	}
	member, known := want.members[name]
	if known {
		return member, join(path, name), nil
	}
	at := path
	if unknown != "" {
		// A name is the plugin's own text: a path shows one that is a plain id, and else the member's position.
		if !plain(name) {
			name = unknown
		}
		at = join(path, name)
	}
	return nil, "", &Error{Path: at, Expected: "no other member"}
}

// positionOf is how a path names the member at a position whose name it may not show; empty where unknown members are not named.
func (w walker) positionOf(position int) string {
	if !w.named {
		return ""
	}
	return "#" + strconv.Itoa(position)
}

func join(path, name string) string {
	if path == rootPath {
		return name
	}
	return path + "." + name
}

// plain reports whether a name is an id that a sentence may print as it was written, as the window's decoder has it (isExtensionIdSegment).
func plain(name string) bool {
	return len(name) <= maxPlainName && plainName.MatchString(name) && name != "__proto__" && name != "constructor" && name != "prototype"
}

// array reads the items of an array that has begun.
func (w walker) array(want *shape, path string, depth int) error {
	if want.kind != kindList && want.kind != kindAny {
		return mismatch(want, path)
	}
	item, limit := want, MaxItems
	if want.kind == kindList {
		item, limit = want.of, want.max
	}
	for count := 0; w.decoder.PeekKind() != jsontext.KindEndArray; count++ {
		if count >= limit {
			return &Error{Path: path, Expected: "at most " + strconv.Itoa(limit) + " items"}
		}
		if err := w.value(item, path+"["+strconv.Itoa(count)+"]", depth+1); err != nil {
			return err
		}
	}
	_, err := w.token(path)
	return err
}

// scalar holds a string, a number, true, false or null to a shape. Null is only ever a value of any shape.
func scalar(want *shape, path string, token jsontext.Token) error {
	fits := want.kind == kindAny
	switch token.Kind() {
	case jsontext.KindString:
		fits = fits || (want.kind == kindString || want.kind == kindScalar) && (want.max == 0 || within(token.String(), want.max))
	case jsontext.KindNumber:
		// A number past what a float64 holds is one the window reads as no number.
		number, err := strconv.ParseFloat(token.String(), 64)
		if err != nil {
			return &Error{Path: path, Expected: "a finite number"}
		}
		fits = fits || want.kind == kindScalar || want.kind == kindNumber && (want.equals == nil || number == *want.equals)
	case jsontext.KindTrue, jsontext.KindFalse:
		fits = fits || want.kind == kindBoolean
	case jsontext.KindNull, jsontext.KindInvalid, jsontext.KindBeginObject, jsontext.KindEndObject, jsontext.KindBeginArray, jsontext.KindEndArray:
		// Null is only a value of any shape; the others never arrive here.
	}
	if !fits {
		return mismatch(want, path)
	}
	return nil
}

func mismatch(want *shape, path string) error {
	var expected string
	switch want.kind {
	case kindObject, kindMap:
		expected = "an object"
	case kindList:
		expected = "a list"
	case kindString:
		expected = "a string of at most " + strconv.Itoa(want.max) + " UTF-16 units"
		if want.max == 0 {
			expected = "a string"
		}
	case kindScalar:
		expected = "a number, or a string of at most " + strconv.Itoa(want.max) + " UTF-16 units"
	case kindNumber:
		expected = "a number"
		if want.equals != nil {
			expected = strconv.FormatFloat(*want.equals, 'g', -1, 64)
		}
	case kindBoolean:
		expected = "true or false"
	case kindAny:
		expected = "a value"
	}
	return &Error{Path: path, Expected: expected}
}

// within reports whether a text is at most limit UTF-16 units, the units the window counts.
func within(text string, limit int) bool {
	for _, r := range text {
		limit -= utf16.RuneLen(r)
		if limit < 0 {
			return false
		}
	}
	return true
}
