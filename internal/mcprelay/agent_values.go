package mcprelay

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What an agent is not shown of an object of a sensitive type, and what it may not write back.

// The kinds of the tagged values of the resource model.
const (
	kindString = "string"
	kindNull   = jsonNull
	kindMap    = "map"
	kindList   = "list"
)

// memberType is the member of a body that names what sort of its kind the object is.
const memberType = "type"

// withheldRecord is a record of a sensitive type as an agent reads it.
func withheldRecord(record resourcev2.Record) resourcev2.Record {
	record.Body, record.Derived = withheldBody(record.Body), nil
	return record
}

// withheldBody keeps every name of the body and none of its values, but those that say what the object is: the texts of
// apiVersion, kind and type, and the members of metadata that are one value. A map or a list under metadata is withheld as
// any other, since what is written there can repeat the whole object.
func withheldBody(body resourcev2.Value) resourcev2.Value {
	if body.Kind != kindMap {
		return withheld(body)
	}
	out := make(map[string]resourcev2.Value, len(body.Map))
	for name, member := range body.Map {
		switch {
		case (name == "apiVersion" || name == "kind" || name == memberType) && member.Kind == kindString:
			out[name] = member
		case name == "metadata" && member.Kind == kindMap:
			held := make(map[string]resourcev2.Value, len(member.Map))
			for key, value := range member.Map {
				if value.Kind == kindMap || value.Kind == kindList {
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

// hiddenRefusal is the answer to a call that would write the placeholder at the field.
func hiddenRefusal(field string) string {
	return codeInvalidRequest + ": " + field + ` holds "` + agentout.Redacted + `", which stands for a value the host does not show. Nothing was sent. ` +
		"If the operation changes only the fields you send, leave this field out. Otherwise ask the person for the value."
}

// hiddenWritten is the first field of the arguments of a call, in the order of the names, that holds [agentout.Redacted]: in
// a text, in a name, or in a document of JSON that a text holds. YAML writes the placeholder as it is, so its text holds it.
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

// mayHold says whether a document can hold the placeholder: as it is written, or behind an escape.
func mayHold(doc []byte) bool {
	return bytes.Contains(doc, []byte("REDACTED")) || bytes.Contains(doc, []byte(`\u`))
}

func decodedJSON(doc []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(doc))
	decoder.UseNumber()
	var value any
	return value, decoder.Decode(&value) == nil
}

func hiddenIn(value any, at resourcev2.FieldPath) (resourcev2.FieldPath, bool) {
	switch held := value.(type) {
	case string:
		return at, hiddenText(held)
	case []any:
		for i, item := range held {
			if found, ok := hiddenIn(item, append(at, strconv.Itoa(i))); ok {
				return found, true
			}
		}
	case map[string]any:
		// A tagged value of the resource model is named as the value it is, without its tag.
		if inner, ok := taggedMember(held); ok {
			return hiddenIn(inner, at)
		}
		for _, name := range slices.Sorted(maps.Keys(held)) {
			if strings.Contains(name, agentout.Redacted) {
				return append(at, name), true
			}
			if found, ok := hiddenIn(held[name], append(at, name)); ok {
				return found, true
			}
		}
	}
	return nil, false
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
	if strings.Contains(text, agentout.Redacted) {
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
