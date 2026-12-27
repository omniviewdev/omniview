package resource

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// maxReadNodes is the most values that are looked at to clear the reads of one fix.
	maxReadNodes = 10_000
	// maxReadBytes is the most bytes of strings that are looked at to clear the reads of one fix.
	maxReadBytes = 1 << 20
	// maxReadDocuments is how many documents held in strings may lie inside one another.
	maxReadDocuments = 2
	// minEncodedBytes is the shortest text that is read as base64.
	minEncodedBytes = 8
)

// clearedCalls is what the fixes of a subject would call, less the params of those that may read a secret, which are
// forbidden. subject is the one that was judged, held as it was judged.
//
// A fix has its params only when everything they read is told and none of it may be a secret. That is a limit on what a
// check can fix: a param that reads a binding other than a metric is forbidden, since a neighbour, a history, an event
// or a finding is text of its own that nothing here looks at.
func clearedCalls(ctx context.Context, subject checks.Subject, offer checks.Judged) []eval.FixCall {
	var value resourcev2.Value
	var failed error
	read := false
	// The body is read once, and only for a fix that reads it.
	body := func() (resourcev2.Value, error) {
		if !read {
			read = true
			if subject.Body == nil {
				failed = resourcev2.NewError("UNAVAILABLE", "The subject has no body.")
			} else {
				value, failed = subject.Body(ctx)
			}
		}
		return value, failed
	}
	for i := range offer.Calls {
		call := &offer.Calls[i]
		if call.Reason != "" {
			continue
		}
		if secret, _ := mayReadSecret(call.Reads, subject.Facts, body, offer.Bind); secret {
			call.Params, call.Rollback, call.Reason = nil, nil, check.ReasonForbidden
		}
	}
	return offer.Calls
}

// mayReadSecret says a param of a fix may hold a secret, from what the params read, and how many values it looked at.
// What cannot be told or looked at whole counts as a secret.
func mayReadSecret(reads eval.ParamReads, facts checks.FactReader, body func() (resourcev2.Value, error), bindings map[string]check.Binding) (bool, int) {
	switch {
	case !reads.Known || slices.ContainsFunc(reads.Facts, agentout.CredentialKey):
		return true, 0
	case slices.ContainsFunc(reads.Bindings, func(name string) bool { return bindings[name].Metric == nil }):
		return true, 0
	}
	walk := readWalk{looked: 0, read: 0, own: ""}
	if walk.secretFacts(facts, reads.Facts) {
		return true, walk.looked
	}
	if len(reads.Body) == 0 {
		return false, walk.looked
	}
	root, err := body()
	if err != nil {
		return true, walk.looked
	}
	// What a page of the object covers is bound into no param. The marks of the schema are withheld from the body already.
	covered, err := coveredOf(root, resourcecatalog.WriteOnly{Everything: false, Paths: nil})
	if err != nil {
		return true, walk.looked
	}
	if facts != nil {
		if name, found := facts.Lookup("name"); found && name.String != nil {
			walk.own = *name.String
		}
	}
	for _, path := range reads.Body {
		named := func(segment string) bool { return segment != eval.EveryElement && agentout.CredentialKey(segment) }
		if slices.ContainsFunc(path, named) || touches(covered, path) || walk.secretOn(root, path, walk.ownName(root, path)) {
			return true, walk.looked
		}
	}
	return false, walk.looked
}

// secretFacts says a secret may be among the facts that are read. A fact that the object does not have reads as
// nothing.
func (w *readWalk) secretFacts(facts checks.FactReader, names []string) bool {
	if facts == nil {
		return false
	}
	for _, name := range names {
		fact, found := facts.Lookup(name)
		if !found {
			continue
		}
		if value, told := factValue(fact); !told || w.secretWhole(value, 0) {
			return true
		}
	}
	return false
}

// factValue is a fact of the subject as a value of a body.
func factValue(fact resourcev2.FactValue) (resourcev2.Value, bool) {
	var native any
	switch fact.Kind() {
	case resourcev2.FactKindString:
		native = *fact.String
	case resourcev2.FactKindStrings:
		items := make([]any, len(fact.Strings))
		for i, item := range fact.Strings {
			items[i] = item
		}
		native = items
	case resourcev2.FactKindStringMap:
		members := make(map[string]any, len(fact.StringMap))
		for key, item := range fact.StringMap {
			members[key] = item
		}
		native = members
	case resourcev2.FactKindBool:
		native = *fact.Bool
	case resourcev2.FactKindNumber:
		native = *fact.Number
	default:
		var none resourcev2.Value
		return none, false
	}
	value, err := resourcev2.ValueFromNative(native)
	return value, err == nil
}

// readWalk looks at the values that a fix reads.
type readWalk struct {
	// looked counts the values, and read the bytes of the strings.
	looked, read int
	// own is the name of the subject.
	own string
}

// past counts the bytes of a string, and says that too many have been read.
func (w *readWalk) past(text string) bool {
	w.read += len(text)
	return w.read > maxReadBytes
}

// ownName is the member of the metadata of the body that holds the name of the object, when the path goes through the
// metadata to a member: the name of an object says what the object is, not that what is beside it is a secret. It is
// empty when there is no such member, or metadata holds a value that the name could tell of.
func (w *readWalk) ownName(root resourcev2.Value, path []string) string {
	if w.own == "" || len(path) < 2 || path[0] != "metadata" || path[1] == eval.EveryElement {
		return ""
	}
	metadata := root.Map["metadata"]
	for name := range metadata.Map {
		if strings.EqualFold(name, "value") {
			return ""
		}
	}
	if member := metadata.Map["name"]; member.Kind != valueKindString || member.String != w.own {
		return ""
	}
	return "name"
}

// secretOn says a secret may be among what the path reads of the value: a member name that stands for a segment, a name
// that lies beside what is read, or anything under the end of the path. own is the member of the metadata that is not
// read as a name beside a value.
func (w *readWalk) secretOn(value resourcev2.Value, path []string, own string) bool {
	if len(path) == 0 {
		return w.secretWhole(value, 0)
	}
	segment, rest := path[0], path[1:]
	// A key that the walk cannot name may be the value of the object.
	valueRead := isValueName(segment) || segment == eval.EveryElement && holdsValueName(value)
	if w.looked++; w.looked > maxReadNodes || w.namedBeside(value, "", valueRead) || w.listsAName(value.List) {
		return true
	}
	if segment != eval.EveryElement {
		member, held := value.Map[segment]
		if !held {
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(value.List) {
				return false
			}
			return w.secretOn(value.List[index], rest, "")
		}
		if own != "" && segment == "metadata" {
			return w.secretInMetadata(member, rest, own)
		}
		return w.secretOn(member, rest, "")
	}
	for name, member := range value.Map {
		if agentout.CredentialKey(name) || w.secretOn(member, rest, "") {
			return true
		}
	}
	return slices.ContainsFunc(value.List, func(item resourcev2.Value) bool { return w.secretOn(item, rest, "") })
}

// secretInMetadata is secretOn at the metadata of the body, whose member own is not a name beside a value.
func (w *readWalk) secretInMetadata(metadata resourcev2.Value, path []string, own string) bool {
	if w.looked++; w.looked > maxReadNodes || w.namedBeside(metadata, own, isValueName(path[0])) {
		return true
	}
	member, held := metadata.Map[path[0]]
	return held && w.secretOn(member, path[1:], "")
}

// secretWhole says a secret may be in a value that is read whole. documents is how many strings it lies inside.
func (w *readWalk) secretWhole(value resourcev2.Value, documents int) bool {
	return w.secretUnder(value, documents) || changedByRedaction(value)
}

// secretUnder looks at everything that is read whole.
func (w *readWalk) secretUnder(value resourcev2.Value, documents int) bool {
	if w.looked++; w.looked > maxReadNodes || w.namedBeside(value, "", holdsValueName(value)) || w.listsAName(value.List) {
		return true
	}
	if value.Kind == valueKindString {
		return w.secretText(value.String, documents)
	}
	for name, member := range value.Map {
		if agentout.CredentialKey(name) || w.secretUnder(member, documents) {
			return true
		}
	}
	return slices.ContainsFunc(value.List, func(item resourcev2.Value) bool { return w.secretUnder(item, documents) })
}

// secretText says a secret may be in a string: a mark that something was withheld, or what a document or base64 that it
// holds says.
func (w *readWalk) secretText(text string, documents int) bool {
	if w.past(text) || strings.Contains(text, devdiag.Placeholder) || strings.Contains(text, resourcecatalog.Withheld) {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if holdsDocument(trimmed) {
		if documents == maxReadDocuments {
			return true
		}
		value, read := readDocument(trimmed)
		return !read || w.secretUnder(value, documents+1)
	}
	decoded, encoded := readBase64(trimmed)
	if !encoded {
		return false
	}
	return documents == maxReadDocuments || agentout.Redact(decoded) != decoded || w.secretText(decoded, documents+1)
}

// holdsDocument says a text begins as a JSON object or array does.
func holdsDocument(text string) bool {
	if len(text) < 2 || text[0] != '{' && text[0] != '[' {
		return false
	}
	rest := strings.TrimLeft(text[1:], " \t\r\n")
	if text[0] == '{' {
		return rest != "" && (rest[0] == '"' || rest[0] == '}')
	}
	return rest != "" && (rest[0] == '"' || rest[0] == '{' || rest[0] == '[' || rest[0] == ']') || json.Valid([]byte(text))
}

func readDocument(text string) (resourcev2.Value, bool) {
	var none resourcev2.Value
	if !json.Valid([]byte(text)) {
		return none, false
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var native any
	if err := decoder.Decode(&native); err != nil {
		return none, false
	}
	value, err := resourcev2.ValueFromNative(native)
	return value, err == nil
}

// readBase64 is the text that a string holds as base64, when it is one that a person could read.
func readBase64(text string) (string, bool) {
	if len(text) < minEncodedBytes {
		return "", false
	}
	encoding := base64.RawStdEncoding
	if strings.ContainsAny(text, "-_") {
		encoding = base64.RawURLEncoding
	}
	decoded, err := encoding.DecodeString(strings.TrimRight(text, "="))
	if err != nil || !utf8.Valid(decoded) {
		return "", false
	}
	out := string(decoded)
	unreadable := func(r rune) bool { return !unicode.IsPrint(r) && !unicode.IsSpace(r) }
	return out, !strings.ContainsFunc(out, unreadable)
}

// maxPairMembers is the most members of an object that is a name with its value, whatever its members are called.
const maxPairMembers = 3

// namedBeside says an object holds a member that tells its other members are a secret, as {name, value}, {Key, Value}
// and {ParameterKey, ParameterValue} pairs do. Only a small object, or one of which a value is read (valueRead), is
// such a pair: the fields of an ordinary object beside the name of a secret store are none. Where a value is read, any
// word beside it that names a secret tells it, whatever the member is called, as in {header, value}. The member called
// but is not asked.
func (w *readWalk) namedBeside(value resourcev2.Value, but string, valueRead bool) bool {
	if len(value.Map) > maxPairMembers && !valueRead {
		return false
	}
	for name, member := range value.Map {
		if member.Kind != valueKindString || name == but && but != "" {
			continue
		}
		tells := endsFold(name, "name") || endsFold(name, "key") || endsFold(name, "type") ||
			valueRead && !isValueName(name) && !strings.ContainsFunc(member.String, unicode.IsSpace)
		if tells && (w.past(member.String) || agentout.CredentialKey(member.String)) {
			return true
		}
	}
	return false
}

// isValueName says a member is called as the value of a pair is.
func isValueName(name string) bool {
	return slices.ContainsFunc(
		[]string{
			"value", "values", "valueFrom", "val", "data", "content", "contents", "default", "current", "text", "string",
			"literal", "secret", "payload", "body",
		},
		func(word string) bool { return endsWithWord(name, word) })
}

// holdsValueName says an object that is read whole has a member that is called as the value of a pair is.
func holdsValueName(value resourcev2.Value) bool {
	for name := range value.Map {
		if isValueName(name) {
			return true
		}
	}
	return false
}

// endsWithWord says a name ends in a word of its own: metadata does not end in data, nor securityContext in text.
func endsWithWord(name, word string) bool {
	at := len(name) - len(word)
	return endsFold(name, word) && (at == 0 || !unicode.IsLetter(rune(name[at-1])) || unicode.IsUpper(rune(name[at])))
}

func endsFold(text, suffix string) bool {
	return len(text) >= len(suffix) && strings.EqualFold(text[len(text)-len(suffix):], suffix)
}

// listsAName says a list holds a word that names a secret, which the item beside it may then be. A path, and a flag
// that holds its own value, name none.
func (w *readWalk) listsAName(list []resourcev2.Value) bool {
	return slices.ContainsFunc(list, func(item resourcev2.Value) bool {
		return item.Kind == valueKindString && (w.past(item.String) ||
			!strings.ContainsFunc(item.String, unicode.IsSpace) && !strings.ContainsAny(item.String, "=/") &&
				agentout.CredentialKey(item.String))
	})
}

// changedByRedaction says the host's redaction would take something out of a value that is read whole: a credential in
// a string, or in a document that a string holds. The value was walked, so its size is bounded.
func changedByRedaction(value resourcev2.Value) bool {
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return true
	}
	encoded, err := json.Marshal(native)
	if err != nil {
		return true
	}
	return string(agentout.RedactDocument(encoded, false)) != string(encoded)
}
