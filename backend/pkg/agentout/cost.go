package agentout

import (
	"encoding/json"
)

// BodyCost is how many bytes a body that a family of host tools wrote adds to the result of a call, which holds it twice: as the text block, quoted and written as a
// JSON string, and as the structured content, written as JSON. Both are written the way the standard library writes them, with the escapes of HTML. The person's size
// bounds that result, so a family that cuts its own answer adds up the cost of its entries and not their length.
//
// The cost is additive: the cost of a list is the cost of its entries, the brackets and one comma in each copy for each entry but the first. It does not
// include the frame, which is what the relay writes around any body (see [WithFrameBytes]).
//
// body is the compact JSON of a value. A body that is not JSON costs its length twice.
func BodyCost(body []byte) int {
	if cost, ok := plainCost(body); ok {
		return cost
	}
	text := string(body)
	cost := jsonStringLen(Quote(noSource, text)) - quotedEmptyLen
	structured, err := json.Marshal(json.RawMessage(body))
	if err != nil {
		return cost + len(body)
	}
	return cost + len(structured)
}

// plainCost is the cost of a body of printable ASCII that holds no "<", which is all that most JSON holds, counted byte by byte without making a copy. Each byte is written once
// as structured content and once in the text, and a quote or a backslash is a byte more in the text, and ">" and "&" are six bytes in each copy, as the standard library escapes
// HTML. A body with another byte, and any with a "<", which may start a tag that [Quote] defuses, is not counted here.
func plainCost(body []byte) (int, bool) {
	const (
		plain    = 2  // one byte in each copy
		escaped  = 3  // a quote or a backslash: one byte in the structured copy and two in the text
		htmlSafe = 12 // ">" and "&": six bytes in each copy
		del      = 0x7f
	)
	cost := 0
	for _, c := range body {
		switch {
		case c < ' ' || c >= del || c == '<':
			return 0, false
		case c == '"' || c == '\\':
			cost += escaped
		case c == '>' || c == '&':
			cost += htmlSafe
		default:
			cost += plain
		}
	}
	return cost, true
}

// quotedEmptyLen is the length of the empty text in its envelope, written as a JSON string: the part of a text block that no body adds to.
var quotedEmptyLen = jsonStringLen(Quote(noSource, ""))

// noSource is the source of a text whose envelope is measured only for the bytes that a body adds to it: the envelope is the same around every body.
var noSource = Source{Plugin: "", Kind: "", Connection: ""}

// jsonStringLen is the length of s written as a JSON string, with its quotes.
func jsonStringLen(s string) int {
	encoded, err := json.Marshal(s)
	if err != nil {
		return len(s) + len(`""`) // a string always encodes
	}
	return len(encoded)
}
