package agentout

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// Redacted is what stands in a reply for a value that the host does not show: what an agent sends back with it in is not the
// value that was there.
const Redacted = devdiag.Placeholder

// RedactJSON removes the credentials from the data in doc: see [RedactDocument].
func RedactJSON(doc []byte) []byte { return RedactDocument(doc, false) }

// RedactDocument removes the credentials from the strings of the JSON in doc, and answers doc itself when there are none. Under a
// member whose key names a credential, every string, in arrays and objects too, is replaced by "[REDACTED]", and the numbers,
// the booleans, the nulls and the structure stay: the shape of the value is a fact that an agent needs, and its strings are the
// secret. A string that is the value of a member called "kind" stays, so that a tagged value keeps its kind. A string anywhere
// else is redacted as the host redacts a log, and a string that is a JSON object or array (a line of a build log that a tool wrote
// as JSON) is redacted as a document, one level deep. A document of declarations (schemas) has no credential keys: a property that is
// called password declares one, and is not one; its strings are redacted as a log's.
func RedactDocument(doc []byte, declarations bool) []byte {
	return redactDocument(doc, declarations, true, nil, nil)
}

// RedactListing is [RedactDocument] for a listing that holds identifiers that a caller sends back: a string that identifies
// answers for, by the name of the member that it is the value of, or is listed under, stays as it is. An identifier is not
// a credential. One under a member whose key names a credential is hidden as any string there is.
//
// ruled is asked of the value of each member called body, as it is written. True says that the caller has applied the rule
// for keys that name a credential to it, so the rule is not applied again within it; its strings are still redacted for the
// shapes of credentials. ruled may be nil, and is not asked of a document that a string holds.
func RedactListing(doc []byte, declarations bool, identifies func(member, value string) bool, ruled func(body []byte) bool) []byte {
	return redactDocument(doc, declarations, true, identifies, ruled)
}

// redactDocument is [RedactDocument]; nested says whether a string that holds JSON is read as JSON, which the strings of that JSON
// are not: the work is bounded by the size of the document, whatever the strings hold.
func redactDocument(doc []byte, declarations, nested bool, identifies func(member, value string) bool, ruled func(body []byte) bool) []byte {
	edit := redaction{doc: doc, out: nil, copied: 0}
	spanEnd, ruledEnd := 0, 0    // the strings before spanEnd are under a key that names a credential; no key before ruledEnd is asked
	lastKey, lastValue := "", -1 // the last key that was read, and where its value starts
	var pairs map[int]int        // where a value that a pair names starts, and where it ends
	depth, afterFlag := 0, -1    // afterFlag is where the item after a flag that names a credential stands
	for i := 0; i < len(doc); {
		if end, named := pairs[i]; named {
			spanEnd = max(spanEnd, end)
		}
		switch doc[i] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		}
		if doc[i] == '{' && !declarations && depth <= maxPairDepth {
			pairs = pairValues(doc, i, pairs)
		}
		if doc[i] != '"' {
			i++
			continue
		}
		end, text := readString(doc, i)
		if start, isKey := valueStart(doc, end); isKey {
			// A key is read as it will be shown, for the test of a credential key only: its bytes are kept, since two keys can
			// become one when they are cleaned, and the envelope cleans what is displayed. An invisible character in a key does
			// not hide its value.
			shown := clean(text)
			lastKey, lastValue = shown, start
			if !declarations && i >= spanEnd && i >= ruledEnd {
				spanEnd, ruledEnd = openSpan(doc, start, shown, ruled)
			}
			i = end
			continue
		}
		if identifies != nil && i >= spanEnd && identifies(lastKey, text) {
			i = end
			continue
		}
		after := redactString(text, nested)
		if i == afterFlag {
			after = Redacted
		}
		if FlagNamesNext(text) {
			afterFlag = itemAfter(doc, end)
		}
		isTag := lastKey == "kind" && i == lastValue && isValueTag(text)
		if i < spanEnd && !isTag {
			after = Redacted
		}
		if after != text {
			edit.replace(i, end, appendString(nil, after))
		}
		i = end
	}
	return edit.bytes()
}

// CredentialKey says whether a member of a document, as it is written, names a credential: a character that hides in the
// name does not hide it.
func CredentialKey(name string) bool { return SecretKey(strings.Map(dropFormat, clean(name))) }

// PairLabel says that a member of an object is the label of a pair: its name or its key.
func PairLabel(member string) bool {
	return strings.EqualFold(member, "name") || strings.EqualFold(member, "key")
}

// PairValue says that a member of an object is the value of a pair: see [PairLabel].
func PairValue(member string) bool { return strings.EqualFold(member, "value") }

// NamesPairValue says that a text, held by the label of a pair (see [PairLabel]), names a credential, so that the
// value beside it holds one, as in an entry of a list of settings: {"name": "DB_PASSWORD", "value": "x"}.
func NamesPairValue(label string) bool {
	lower := strings.ToLower(label)
	return CredentialKey(label) || strings.Contains(lower, "passphrase") || strings.Contains(lower, "pwd")
}

// FlagNamesNext says that an argument is a flag that names a credential and holds none, so that the argument after it
// holds one: ["--token", "x"].
func FlagNamesNext(arg string) bool {
	return strings.HasPrefix(arg, "-") && !strings.Contains(arg, "=") && NamesPairValue(strings.TrimLeft(arg, "-"))
}

// maxPairDepth is how deep in a document the entries that name their value are looked for: each level reads what it
// holds again.
const maxPairDepth = 64

// itemAfter is where the text of the item after the one that ends at end starts, in a list of strings or of tagged
// values that hold strings; -1 where there is none.
func itemAfter(doc []byte, end int) int {
	i := skipSpace(doc, end)
	tagged := i < len(doc) && doc[i] == '}'
	if tagged {
		i = skipSpace(doc, i+1)
	}
	if i >= len(doc) || doc[i] != ',' {
		return -1
	}
	if i = skipSpace(doc, i+1); !tagged || i >= len(doc) || doc[i] != '{' {
		return i
	}
	at := -1
	for i = skipSpace(doc, i+1); i < len(doc) && doc[i] == '"'; {
		keyEnd, key := readString(doc, i)
		start, isKey := valueStart(doc, keyEnd)
		if !isKey || start >= len(doc) {
			break
		}
		if key == "value" {
			at = start
		}
		if i = skipSpace(doc, valueEnd(doc, start)); i < len(doc) && doc[i] == ',' {
			i = skipSpace(doc, i+1)
		}
	}
	return at
}

// pairValues adds to pairs where the value of the object that opens at start stands, and where it ends, when its label
// says that it holds a credential (see [PairLabel]). An object can write its value in more than one way: each is added.
func pairValues(doc []byte, start int, pairs map[int]int) map[int]int {
	var room [2][2]int
	values, named := room[:0], false
	for i := skipSpace(doc, start+1); i < len(doc) && doc[i] == '"'; {
		end, key := readString(doc, i)
		at, isKey := valueStart(doc, end)
		if !isKey || at >= len(doc) {
			break
		}
		after := valueEnd(doc, at)
		switch {
		case PairValue(key):
			values = append(values, [2]int{at, after})
		case PairLabel(key):
			named = named || NamesPairValue(pairLabel(doc, at))
		}
		if i = skipSpace(doc, after); i < len(doc) && doc[i] == ',' {
			i = skipSpace(doc, i+1)
		}
	}
	if !named {
		return pairs
	}
	for _, value := range values {
		if pairs == nil {
			pairs = map[int]int{}
		}
		pairs[value[0]] = value[1]
	}
	return pairs
}

// pairLabel is the text of the value that starts at at: a string, or a tagged value that holds one.
func pairLabel(doc []byte, at int) string {
	if doc[at] == '"' {
		_, text := readString(doc, at)
		return text
	}
	var tagged struct {
		Value any `json:"value"`
	}
	if doc[at] != '{' || json.Unmarshal(doc[at:valueEnd(doc, at)], &tagged) != nil {
		return ""
	}
	text, _ := tagged.Value.(string)
	return text
}

// openSpan looks at the value of the member called key, which starts at start. It answers where what stands under a name of a
// credential ends, and where a body that ruled answers for ends; 0 for each that the member is not.
func openSpan(doc []byte, start int, key string, ruled func(body []byte) bool) (int, int) {
	if start >= len(doc) {
		return 0, 0
	}
	if ruled != nil && key == "body" {
		if end := valueEnd(doc, start); ruled(doc[start:end]) {
			return 0, end
		}
	}
	if !NamesPairValue(strings.Map(dropFormat, key)) {
		return 0, 0
	}
	return valueEnd(doc, start), 0
}

// redactString is a string of a document, redacted as [RedactShown] says. A string that is a JSON object or array is a document of its own,
// when nested says that it may be read as one: it is parsed as it was given, before anything is cleaned (a line separator inside one of its
// strings is valid there), and each string of it is redacted in turn. It is written back as JSON, with no pattern run over its text, which
// would change its structure.
func redactString(text string, nested bool) string {
	if nested && isDocument(text) {
		return string(redactDocument([]byte(text), false, false, nil, nil))
	}
	return RedactShown(text)
}

// isDocument says whether text is a JSON object or array.
func isDocument(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid([]byte(trimmed))
}

// RedactText redacts the text of a block of a tool: as JSON, with its indentation kept, when it is a document (the SDK writes
// the value of a tool as indented JSON beside its structured content), and as a log otherwise.
func RedactText(text string) string {
	if isDocument(text) {
		return string(RedactJSON([]byte(text)))
	}
	return RedactShown(text)
}

// isValueTag says whether text is the tag of a value of the resource model: its kind. The kind of a value is a fixed word, so that a string
// under a key called kind that is anything else is data.
func isValueTag(text string) bool {
	switch text {
	case "null", "bool", "string", "int64", "uint64", "double", "timestamp", "list", "map":
		return true
	}
	return false
}

// valueStart is where the value of the member whose key ends at end starts, and whether the string that ends there is a key at all.
func valueStart(doc []byte, end int) (int, bool) {
	colon := skipSpace(doc, end)
	if colon >= len(doc) || doc[colon] != ':' {
		return 0, false
	}
	return skipSpace(doc, colon+1), true
}

// redaction is a document that is changed in a few places.
type redaction struct {
	doc    []byte
	out    []byte // set at the first change
	copied int    // doc[:copied] is in out
}

// replace puts with where doc[from:to] was.
func (r *redaction) replace(from, to int, with []byte) {
	if r.out == nil {
		r.out = make([]byte, 0, len(r.doc)+len(with))
	}
	r.out = append(r.out, r.doc[r.copied:from]...)
	r.out = append(r.out, with...)
	r.copied = to
}

func (r *redaction) bytes() []byte {
	if r.out == nil {
		return r.doc
	}
	return append(r.out, r.doc[r.copied:]...)
}

// skipSpace is the index of the first byte at or after i that is not white space.
func skipSpace(doc []byte, i int) int {
	for i < len(doc) && (doc[i] == ' ' || doc[i] == '\n' || doc[i] == '\t' || doc[i] == '\r') {
		i++
	}
	return i
}

// valueEnd is the index after the value of JSON that starts at doc[start].
func valueEnd(doc []byte, start int) int {
	switch doc[start] {
	case '"':
		return stringEnd(doc, start)
	case '{', '[':
		depth := 0
		for i := start; i < len(doc); i++ {
			switch doc[i] {
			case '"':
				i = stringEnd(doc, i) - 1
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					return i + 1
				}
			}
		}
		return len(doc)
	}
	i := start
	for i < len(doc) && !strings.ContainsRune(",}] \n\t\r", rune(doc[i])) {
		i++
	}
	return i
}

// readString reads the string that starts at doc[start], which is a quote: where it ends, and its text.
func readString(doc []byte, start int) (int, string) {
	end := stringEnd(doc, start)
	rawEnd := end
	if end-1 > start && doc[end-1] == '"' {
		rawEnd = end - 1
	}
	return end, unquote(doc[start:end], doc[start+1:rawEnd])
}

// stringEnd is the index after the string that starts at doc[start], which is a quote. A string that is not closed ends at the
// end of doc.
func stringEnd(doc []byte, start int) int {
	for i := start + 1; i < len(doc); i++ {
		switch doc[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(doc)
}

// unquote is the text of the JSON string quoted, whose characters between the quotes are raw.
func unquote(quoted, raw []byte) string {
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw)
	}
	var text string
	if json.Unmarshal(quoted, &text) != nil {
		return string(raw)
	}
	return text
}

// appendString appends text as a JSON string, without the escapes of HTML.
func appendString(dst []byte, text string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(text) != nil {
		return append(dst, `""`...)
	}
	return append(dst, bytes.TrimSuffix(buf.Bytes(), []byte("\n"))...)
}
