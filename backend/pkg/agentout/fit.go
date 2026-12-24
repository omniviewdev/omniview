package agentout

import (
	"bytes"
	"encoding"
	"encoding/json"
	"reflect"
	"strings"
)

// Result is a reply as the agent gets it.
type Result struct {
	// Text is what the agent reads: the compact JSON of Structured and, when something was
	// left out, a second line that says so (the JSON of the Truncation).
	Text string
	// Structured is the value that Text shows, as it is: the value that [Fit] was given, or
	// that list cut to the entries that Text shows, which shares its entries with the
	// list that was given and is not a copy of it. It is nil when Fit could show nothing
	// of a value that is not a list.
	Structured any
}

// Truncation says whether a reply is whole and, when it is not, how much it left out and
// the budget that cut it. The text of a reply that was cut ends in its JSON.
type Truncation struct {
	// Truncated is true when the reply does not show everything.
	Truncated bool `json:"truncated"`
	// Omitted is how many entries the reply left out. It is 0 when that is not known: a
	// value that is not a list has no entries to count.
	Omitted int `json:"omitted,omitempty"`
	// Budget is the budget that held: its size is the size that [Fit] used, which is not
	// always the size that was asked for.
	Budget Budget `json:"budget"`
}

// unencodableText is the whole reply to a value that cannot be written as JSON, a channel
// or a NaN. That is a fault of the caller and not a property of the data, and it does
// not name the type, which an agent has no use for.
const unencodableText = `{"error":"the result cannot be shown as JSON"}`

// decimal is the base of the counts in a notice.
const decimal = 10

// Fit makes v into a reply that holds within b: [Result.Text] is never longer than the
// size of the budget, the notice that ends it when it was cut included, and a list has
// no more entries than the item limit.
//
// The text is the compact JSON of v. It is written without the HTML escapes of the
// standard library, so that a value of <none> reads as <none> and not as \u003cnone\u003e.
// A value that fits is the whole reply and its Truncation is the zero value but for the
// budget.
//
// A list (a slice that is not bytes and that encodes as a JSON array) is cut to its
// longest run of first entries that fits the budget and the item limit. The entries it
// keeps are whole, and it never shortens one into a different fact. It ends its text with a
// line that is the JSON of the Truncation, which says that it was cut, how many entries
// it left out and the budget that cut it. The list in [Result.Structured] has the same
// entries as the text.
//
// Any other value is not cut: it is shown whole or, when it is larger than the budget, not
// at all, and the whole reply is the line with the Truncation, whose Omitted is 0 because
// nothing was counted. A tool whose result is larger than its budget has to return a
// list, or to bound its result at its source.
//
// Fit does not redact: strings that hold a credential have to be redacted before they are
// put in v (see [Redact]).
func Fit(v any, b Budget) (Result, Truncation) {
	b = b.effective()
	if list, ok := entriesOf(v); ok {
		return fitList(v, list, b)
	}
	return fitValue(v, b)
}

// fitValue is Fit for a value that is not a list.
func fitValue(v any, b Budget) (Result, Truncation) {
	var buf bytes.Buffer
	enc := newEncoder(&buf)
	if enc.Encode(v) != nil {
		return unencodable(b)
	}
	text := strings.TrimSuffix(buf.String(), "\n") // Encode ends what it writes with a newline
	if len(text) > b.ResponseBytes {
		return TooLarge(b)
	}
	return Result{Text: text, Structured: v}, Truncation{Truncated: false, Omitted: 0, Budget: b}
}

// TooLarge is the reply to a value that does not fit b and cannot be cut: no value, and the
// line with the Truncation as its text, whose Omitted is 0 because nothing was counted.
// It is what [Fit] returns for a value that is not a list and is larger than the budget,
// exported so that a caller with text of its own, which is never shortened into a
// different fact, makes the same reply.
func TooLarge(b Budget) (Result, Truncation) {
	t := Truncation{Truncated: true, Omitted: 0, Budget: b.effective()}
	return Result{Text: notice(t), Structured: nil}, t
}

// fitList is Fit for a list. It writes the entries one at a time, the way the standard
// library writes a slice (an array of the JSON of each element, with commas), and stops
// at the first entry that goes past the budget or at the item limit, so that it writes
// no more of a very long list than the budget holds.
//
// A list that is cut ends in the notice, and the notice takes room that the last entries
// might have had. So it keeps the entries up to the last one that leaves room for the
// notice, and goes on only to find out whether all of the list fits without it, in which
// case there is no notice and nothing is lost.
func fitList(v any, list reflect.Value, b Budget) (Result, Truncation) {
	total := list.Len()
	limit := total
	if b.ItemLimit > 0 {
		limit = min(limit, b.ItemLimit)
	}
	spare := noticeSpare(b)

	var buf bytes.Buffer
	enc := newEncoder(&buf)
	buf.WriteByte('[')
	kept, keptLen := 0, buf.Len() // the entries that leave room for the notice, and the text they make
	whole := true                 // whether the entries so far fit, without a notice
	for i := 0; i < limit && whole; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		// The address of the element, as the standard library encodes the elements of a
		// slice, which are addressable: a method on a pointer receiver is called.
		if enc.Encode(list.Index(i).Addr().Interface()) != nil {
			return unencodable(b)
		}
		buf.Truncate(buf.Len() - len("\n")) // Encode ends what it writes with a newline
		switch left := total - (i + 1); {
		case buf.Len()+len("]") > b.ResponseBytes:
			whole = false
		case left > 0 && buf.Len()+len("]\n")+spare+digits(left) <= b.ResponseBytes:
			kept, keptLen = i+1, buf.Len()
		}
	}
	if whole && limit == total {
		buf.WriteByte(']')
		return Result{Text: buf.String(), Structured: v}, Truncation{Truncated: false, Omitted: 0, Budget: b}
	}

	t := Truncation{Truncated: true, Omitted: total - kept, Budget: b}
	buf.Truncate(keptLen)
	buf.WriteString("]\n")
	buf.WriteString(notice(t))
	return Result{Text: buf.String(), Structured: list.Slice(0, kept).Interface()}, t
}

// unencodable is the reply to a value that cannot be written as JSON.
func unencodable(b Budget) (Result, Truncation) {
	return Result{Text: unencodableText, Structured: nil}, Truncation{Truncated: false, Omitted: 0, Budget: b}
}

// newEncoder returns an encoder of compact JSON that does not escape HTML.
func newEncoder(buf *bytes.Buffer) *json.Encoder {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	return enc
}

// notice is the line that ends the text of a reply that was cut.
func notice(t Truncation) string {
	line, _ := json.Marshal(t) // a bool and numbers: it always encodes
	return string(line)
}

// noticeSpare is the bytes of a notice for a list of this budget that do not depend on
// how many entries it says it left out: the length of the notice is this and the digits
// of that count, which is at least 1 for a notice that says anything.
func noticeSpare(b Budget) int {
	return len(notice(Truncation{Truncated: true, Omitted: 1, Budget: b})) - 1
}

// digits is how many decimal digits n has, for an n that is not negative.
func digits(n int) int {
	d := 1
	for ; n >= decimal; n /= decimal {
		d++
	}
	return d
}

// entriesOf returns the list that v is, when it is one that [Fit] can cut: a slice that is
// not nil and not bytes, and that encodes as the array of its elements and as nothing else.
func entriesOf(v any) (reflect.Value, bool) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Slice || rv.IsNil() || !encodesAsArray(rv.Type()) {
		return reflect.Value{}, false
	}
	return rv, true
}

// encodesAsArray reports whether the standard library writes a value of the slice type t as
// the JSON array of its elements. A slice of bytes is a string, and a type that writes
// itself, with MarshalJSON or MarshalText, is whatever it says.
func encodesAsArray(t reflect.Type) bool {
	if t.Elem().Kind() == reflect.Uint8 {
		return false
	}
	for _, writer := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Implements(writer) || reflect.PointerTo(t).Implements(writer) {
			return false
		}
	}
	return true
}
