package graphhistory

import (
	"encoding/json"
	"slices"
	"unicode"
	"unicode/utf8"
)

// The bounds of what one fact of an edge is made of. An edge holds at most [MaxEdgeAttributeFacts] facts within [MaxEdgeAttributesBytes] bytes, and a fact is one of five shapes, each as
// small as the plugin's own fact values are: a string, a number, a boolean, a list of strings or a map of strings to strings. The texts are the texts that the SDK holds its fact values to.
const (
	// MaxEdgeFactItems is the most items of a fact that is a list of strings, and the most entries of one that is a map of strings to strings.
	MaxEdgeFactItems = 16
	// MaxEdgeFactTextBytes is the most bytes of one text of a fact: a string, an item of a list, a key or a value of a map.
	MaxEdgeFactTextBytes = 256
)

// ValidEdgeFactText reports whether a text may be a string, an item, a key or a value of a fact of an edge: valid UTF-8 of at most [MaxEdgeFactTextBytes] bytes that holds no control character
// (U+0000 to U+001F and U+007F to U+009F) and no character that sets the direction of text (U+061C, U+200E, U+200F, U+202A to U+202E and U+2066 to U+2069), which would make a text read as another.
func ValidEdgeFactText(text string) bool {
	if len(text) > MaxEdgeFactTextBytes || !utf8.ValidString(text) {
		return false
	}
	for _, c := range text {
		if unicode.IsControl(c) || bidirectionalControl(c) {
			return false
		}
	}
	return true
}

func bidirectionalControl(c rune) bool {
	return c == '\u061C' || c == '\u200E' || c == '\u200F' || (c >= '\u202A' && c <= '\u202E') || (c >= '\u2066' && c <= '\u2069')
}

// readEdgeFact reads the value of one fact of an edge from the decoder, and reports whether it is one that a fact holds: a string, a number, a boolean, a list of strings or a map of strings to strings,
// each text valid (see [ValidEdgeFactText]), a list or a map within [MaxEdgeFactItems] and a map that names no key twice. Null and every object or list that holds another is not one.
func readEdgeFact(decoder *json.Decoder) bool {
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	switch value := token.(type) {
	case string:
		return ValidEdgeFactText(value)
	case json.Number, bool:
		return true
	case json.Delim:
		switch value {
		case '[':
			return readEdgeFactList(decoder)
		case '{':
			return readEdgeFactMap(decoder)
		}
	}
	return false
}

// readEdgeFactList reads the items of a list that was opened, which must be texts.
func readEdgeFactList(decoder *json.Decoder) bool {
	items := 0
	for decoder.More() {
		token, err := decoder.Token()
		text, isText := token.(string)
		if err != nil || !isText || items == MaxEdgeFactItems || !ValidEdgeFactText(text) {
			return false
		}
		items++
	}
	_, err := decoder.Token() // the bracket that closes the list
	return err == nil
}

// readEdgeFactMap reads the entries of a map that was opened, whose keys and values must be texts and whose keys are all different.
func readEdgeFactMap(decoder *json.Decoder) bool {
	var keys [MaxEdgeFactItems]string
	entries := 0
	for decoder.More() {
		token, err := decoder.Token()
		key, isKey := token.(string)
		if err != nil || !isKey || entries == MaxEdgeFactItems || !ValidEdgeFactText(key) || slices.Contains(keys[:entries], key) {
			return false
		}
		keys[entries] = key
		entries++
		token, err = decoder.Token()
		text, isText := token.(string)
		if err != nil || !isText || !ValidEdgeFactText(text) {
			return false
		}
	}
	_, err := decoder.Token() // the brace that closes the map
	return err == nil
}
