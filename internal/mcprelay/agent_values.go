package mcprelay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What an agent is not shown of an object of a type whose values agents may not read, and what it may not write back.

// The kinds of the tagged values of the resource model.
const (
	kindString = "string"
	kindNull   = jsonNull
	kindMap    = "map"
	kindList   = "list"
	kindBool   = "bool"
	kindInt    = "int64"
	kindUint   = "uint64"
	kindDouble = "double"
)

// memberType is the member of a body that names what sort of its kind the object is.
const memberType = "type"

// withholdsValues says that no value of an object of the type leaves for an agent. It is the one place the relay asks: what
// the plugin says of agents (ResourceType.AgentValues), and where it says nothing whether history marks the type sensitive.
func withholdsValues(descriptor *resourcev2.ResourceType) bool {
	return descriptor.HiddenFromAgents()
}

// withheldRecord is a record of such a type as an agent reads it.
func withheldRecord(record resourcev2.Record) resourcev2.Record {
	record.Body, record.Derived = withheldBody(record.Body, identityOf(&record.Reference)), nil
	return record
}

// identityOf are the texts that say which object the reference names: its id and the values of its scope.
func identityOf(reference *resourcev2.ResourceReference) []string {
	if reference == nil {
		return nil
	}
	out := make([]string, 1, 1+len(reference.Address.Scope))
	out[0] = reference.Address.ID
	for _, entry := range reference.Address.Scope {
		out = append(out, entry.Value)
	}
	return out
}

// identityMember is the list of the members of metadata that say which object it is, and which version of it.
func identityMember(name string) bool {
	switch name {
	case memberName, "generateName", "uid", "resourceVersion", "generation", "creationTimestamp", "deletionTimestamp":
		return true
	}
	return false
}

// withheldBody keeps every name of the body and none of its values, but those that say what the object is: the texts of
// apiVersion, kind and type, and of metadata the members of [identityMember] and those that repeat identity, the texts the
// reference already says.
func withheldBody(body resourcev2.Value, identity []string) resourcev2.Value {
	if body.Kind != kindMap {
		return withheld(body)
	}
	out := make(map[string]resourcev2.Value, len(body.Map))
	for name, member := range body.Map {
		switch {
		case (name == "apiVersion" || name == "kind" || name == memberType) && member.Kind == kindString:
			out[name] = member
		case name == memberMetadata && member.Kind == kindMap:
			held := make(map[string]resourcev2.Value, len(member.Map))
			for key, value := range member.Map {
				scalar := value.Kind != kindMap && value.Kind != kindList
				if !scalar || !identityMember(key) && (value.Kind != kindString || !slices.Contains(identity, value.String)) {
					value = withheld(value)
				}
				held[key] = value
			}
			member.Map = held
			out[name] = member
		default:
			out[name] = withheld(member)
		}
	}
	body.Map = out
	return body
}

// withheld is value with each of its values replaced by [agentout.Redacted]: the names, the lengths of the lists and the
// nulls stay.
func withheld(value resourcev2.Value) resourcev2.Value {
	var out resourcev2.Value
	out.Kind = value.Kind
	switch value.Kind {
	case kindNull:
	case kindMap:
		out.Map = make(map[string]resourcev2.Value, len(value.Map))
		for name, member := range value.Map {
			out.Map[name] = withheld(member)
		}
	case kindList:
		out.List = make([]resourcev2.Value, len(value.List))
		for i := range value.List {
			out.List[i] = withheld(value.List[i])
		}
	default:
		out.Kind, out.String = kindString, agentout.Redacted
	}
	return out
}

// verbUpdate is the verb of the mutation that sends the whole object.
const verbUpdate = "update"

// replacesWhole is what an agent is told of an update, where it is offered and where one is refused.
const replacesWhole = "An update replaces the whole object, so a field left out is removed."

// answerWithheld is what the answer of an action of a type that agents may not read says, so that the placeholder is not read
// as the answer.
const answerWithheld = "Agents may not read the values of this type: they are withheld."

// hiddenRefusal is the answer to a call that would write the placeholder at the field.
func hiddenRefusal(field string) string {
	return codeInvalidRequest + ": " + field + ` holds "` + agentout.Redacted + `", which stands for a value the host does not show. Nothing was sent. ` +
		replacesWhole + " Ask the person for the value. If the text really holds this word, the person writes it in their own window."
}

// The placeholder as a client may write it back: in base64, as a secret value is often held, and as the one entry of a list,
// which is what YAML makes of it without quotes.
const (
	hiddenBase64 = "W1JFREFDVEVEXQ=="
	hiddenBare   = "REDACTED"
)

// hiddenWritten is the first field of the arguments of a call, in the order of the names, that holds the placeholder
// [agentout.Redacted]: in a text, in a name, in a document of JSON that a text holds, or as one of its two other writings.
// YAML writes the placeholder as it is, so its text holds it.
func hiddenWritten(args []byte) (resourcev2.FieldPath, bool) {
	if !mayHold(args) {
		return nil, false
	}
	decoded, ok := decodedJSON(args)
	if !ok {
		return nil, false
	}
	return hiddenIn(decoded, nil)
}

// mayHold says whether a document can hold the placeholder: as it is written, in base64, or behind an escape.
func mayHold(doc []byte) bool {
	return bytes.Contains(doc, []byte(hiddenBare)) || bytes.Contains(doc, []byte(hiddenBase64)) || bytes.Contains(doc, []byte(`\u`))
}

// decodedJSON is the value of a text that is one document of JSON and nothing after it.
func decodedJSON(doc []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(doc))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, false
	}
	_, err := decoder.Token()
	return value, errors.Is(err, io.EOF)
}

func hiddenIn(value any, at resourcev2.FieldPath) (resourcev2.FieldPath, bool) {
	switch held := value.(type) {
	case string:
		return at, hiddenText(held)
	case []any:
		return hiddenInList(held, at)
	case map[string]any:
		// A tagged value of the resource model is named as the value it is, without its tag.
		if inner, ok := taggedMember(held); ok {
			return hiddenIn(inner, at)
		}
		return hiddenInMembers(held, at)
	}
	return nil, false
}

func hiddenInList(list []any, at resourcev2.FieldPath) (resourcev2.FieldPath, bool) {
	if len(list) == 1 && isText(list[0], hiddenBare) {
		return at, true
	}
	for i, item := range list {
		if found, ok := hiddenIn(item, append(at, strconv.Itoa(i))); ok {
			return found, true
		}
	}
	return nil, false
}

func hiddenInMembers(members map[string]any, at resourcev2.FieldPath) (resourcev2.FieldPath, bool) {
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if strings.Contains(name, agentout.Redacted) || name == hiddenBase64 {
			return append(at, name), true
		}
		if found, ok := hiddenIn(members[name], append(at, name)); ok {
			return found, true
		}
	}
	return nil, false
}

// isText says whether a value, tagged or not, is the text.
func isText(value any, text string) bool {
	if held, ok := value.(map[string]any); ok {
		if inner, tagged := taggedMember(held); tagged {
			value = inner
		}
	}
	held, ok := value.(string)
	return ok && held == text
}

// taggedMember is the value of a tagged value, {"kind": ..., "value": ...}.
func taggedMember(held map[string]any) (any, bool) {
	kind, ok := held["kind"].(string)
	inner, valued := held["value"]
	if !ok || !valued || len(held) != 2 {
		return nil, false
	}
	switch kind {
	case kindString, kindMap, kindList:
		return inner, true
	}
	return nil, false
}

// hiddenText says whether a text holds the placeholder, as it is or in a document of JSON that it holds. Each document that a
// text holds is shorter than the text, so this ends.
func hiddenText(text string) bool {
	if strings.Contains(text, agentout.Redacted) || text == hiddenBase64 {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || trimmed[0] != '{' && trimmed[0] != '[' && trimmed[0] != '"' || !mayHold([]byte(trimmed)) {
		return false
	}
	decoded, ok := decodedJSON([]byte(trimmed))
	if !ok {
		return false
	}
	_, found := hiddenIn(decoded, nil)
	return found
}
