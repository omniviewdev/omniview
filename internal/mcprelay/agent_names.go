package mcprelay

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The names by which a record refers to a secret. An agent reads them, so that it can send back an object that refers to one.
// The rule is for the body of a record of a declared type only, and never under its metadata, where an annotation may hold
// anything. Every other reply hides what stands under a member that names a credential, whole.
//
// A text is shown when all of this holds: it is a plain name, it has no shape of a credential, and either
//   - its member names a credential and ends as a name or a reference does (secretName, tokenSecretRef), or
//   - it is the "name" of an object that refers to a secret (a secret, a ...Ref, an entry of a ...Secrets list), or
//   - it is the "key" of such an object that has a name, or the "key" or "path" of an entry of that object's "items".

// maxNameBytes is the longest text that is taken for a name.
const maxNameBytes = 253

const (
	memberName     = "name"
	memberKey      = "key"
	memberItems    = "items"
	memberPath     = "path"
	memberMetadata = "metadata"
)

// keptNames holds the values of a reply that stand under a member that names a credential and are read all the same: the
// member and the JSON of the value, in which every other text is already hidden.
type keptNames map[string]bool

func (kept keptNames) has(member string, value []byte) bool { return kept[member+"\x00"+string(value)] }

// readable is the value of a reply with the names that its records refer by left to be read.
func (kept keptNames) readable(value any) any {
	switch held := value.(type) {
	case ResourceRecord:
		held.Record.Body = kept.body(held.Record.Body)
		return held
	case ResourceCollection:
		held.Records = slices.Clone(held.Records)
		for i := range held.Records {
			held.Records[i].Record.Body = kept.body(held.Records[i].Record.Body)
		}
		return held
	case ResourceOperationResult:
		if held.Record != nil {
			record := *held.Record
			record.Body = kept.body(record.Body)
			held.Record = &record
		}
		return held
	}
	return value
}

// body is the body of a record, which is not changed, with each value under a member that names a credential replaced by
// its readable form when that shows a name.
func (kept keptNames) body(body resourcev2.Value) resourcev2.Value {
	if body.Kind != kindMap {
		return body
	}
	body, _ = kept.object(body, memberMetadata)
	return body
}

// object is a map with its members, but the one called skip, as [keptNames.member] reads them.
func (kept keptNames) object(value resourcev2.Value, skip string) (resourcev2.Value, bool) {
	var out map[string]resourcev2.Value
	for name, member := range value.Map {
		if name == skip && skip != "" {
			continue
		}
		if next, changed := kept.member(name, member); changed {
			if out == nil {
				out = maps.Clone(value.Map)
			}
			out[name] = next
		}
	}
	if out == nil {
		return value, false
	}
	value.Map = out
	return value, true
}

// member is the value of the member name, and whether a name in it was left to be read.
func (kept keptNames) member(name string, value resourcev2.Value) (resourcev2.Value, bool) {
	switch {
	case agentout.SecretKey(name):
		return kept.secret(name, value)
	case value.Kind == kindMap:
		return kept.object(value, "")
	case value.Kind == kindList:
		return kept.list(value)
	}
	return value, false
}

// secret is the value of a member that names a credential: its readable form, which is kept, when that shows a name.
func (kept keptNames) secret(name string, value resourcev2.Value) (resourcev2.Value, bool) {
	held, shown := referred(name, value, false)
	if !shown {
		return value, false
	}
	encoded, err := json.Marshal(held)
	if err != nil {
		return value, false // nothing is kept: the reply hides it whole
	}
	kept[name+"\x00"+string(encoded)] = true
	return held, true
}

func (kept keptNames) list(value resourcev2.Value) (resourcev2.Value, bool) {
	var out []resourcev2.Value
	for i := range value.List {
		// An entry of a list has no member name of its own.
		if next, changed := kept.member("", value.List[i]); changed {
			if out == nil {
				out = slices.Clone(value.List)
			}
			out[i] = next
		}
	}
	if out == nil {
		return value, false
	}
	value.List = out
	return value, true
}

// referred is the value of a member that stands under a name of a credential: every text in it hidden but the names that
// refer, and whether there is one. refers says that value is an entry of a list of secrets.
func referred(member string, value resourcev2.Value, refers bool) (resourcev2.Value, bool) {
	switch value.Kind {
	case kindString:
		if namesIt(member) && isDNSName(value) {
			return value, true
		}
	case kindList:
		each := listsSecrets(member)
		out, shown := make([]resourcev2.Value, len(value.List)), false
		for i := range value.List {
			held, found := referred(member, value.List[i], each)
			out[i], shown = held, shown || found
		}
		value.List = out
		return value, shown
	case kindMap:
		return referredObject(value, refers || refersTo(member))
	case kindNull, kindBool, kindDouble:
		return value, false
	}
	return placeholderValue(), false
}

// referredObject is an object under a name of a credential; refers says that it refers to a secret.
func referredObject(value resourcev2.Value, refers bool) (resourcev2.Value, bool) {
	named := refers && hasName(value.Map)
	out, shown := make(map[string]resourcev2.Value, len(value.Map)), false
	for key, member := range value.Map {
		var held resourcev2.Value
		var found bool
		switch {
		case refers && key == memberName && isDNSName(member), named && key == memberKey && isName(member, keyByte):
			held, found = member, true
		case refers && isInteger(member):
			held = member
		case named && key == memberItems && member.Kind == kindList:
			held, found = referredItems(member)
		default:
			held, found = referred(key, member, false)
		}
		out[key], shown = held, shown || found
	}
	value.Map = out
	return value, shown
}

// referredItems are the entries that an object that refers to a secret takes of it: which key, at which path.
func referredItems(value resourcev2.Value) (resourcev2.Value, bool) {
	out, shown := make([]resourcev2.Value, len(value.List)), false
	for i := range value.List {
		item := value.List[i]
		if item.Kind != kindMap {
			out[i] = placeholderValue()
			continue
		}
		members := make(map[string]resourcev2.Value, len(item.Map))
		for key, member := range item.Map {
			switch {
			case key == memberKey && isName(member, keyByte), key == memberPath && isName(member, pathByte):
				members[key], shown = member, true
			case isInteger(member):
				members[key] = member
			default:
				members[key], _ = referred(key, member, false)
			}
		}
		item.Map = members
		out[i] = item
	}
	value.List = out
	return value, shown
}

func placeholderValue() resourcev2.Value {
	var out resourcev2.Value
	out.Kind, out.String = kindString, agentout.Redacted
	return out
}

func isInteger(value resourcev2.Value) bool { return value.Kind == kindInt || value.Kind == kindUint }

// hasName says that an object names what it refers to.
func hasName(members map[string]resourcev2.Value) bool {
	for key, member := range members {
		if (key == memberName || namesIt(key)) && isDNSName(member) {
			return true
		}
	}
	return false
}

// namesIt says that a member names a credential and says that it holds a name or a reference, not the credential.
func namesIt(member string) bool {
	return agentout.SecretKey(member) && endsAs(member, "Name", "Names", "Ref", "Refs")
}

// refersTo says that the object under member refers to a secret.
func refersTo(member string) bool {
	return strings.EqualFold(member, "secret") || agentout.SecretKey(member) && endsAs(member, "Ref", "Refs")
}

// listsSecrets says that each entry of the list under member refers to a secret.
func listsSecrets(member string) bool {
	return agentout.SecretKey(member) && strings.HasSuffix(strings.ToLower(member), "secrets")
}

// endsAs says that the last word of member is one of words: as camel case writes it, or after a separator.
func endsAs(member string, words ...string) bool {
	for _, word := range words {
		if strings.HasSuffix(member, word) {
			return true
		}
		cut := len(member) - len(word)
		if cut > 0 && (member[cut-1] == '_' || member[cut-1] == '-') && strings.EqualFold(member[cut:], word) {
			return true
		}
	}
	return false
}

// isName says that value is a text of the bytes that allowed admits, no longer than a name, with no shape of a credential.
func isName(value resourcev2.Value, allowed func(byte) bool) bool {
	text := value.String
	if value.Kind != kindString || text == "" || len(text) > maxNameBytes {
		return false
	}
	for i := range len(text) {
		if !allowed(text[i]) {
			return false
		}
	}
	return agentout.RedactShown(text) == text
}

// isDNSName says that value is a plain name, as DNS writes one: no capital, and a letter or a digit at each end.
func isDNSName(value resourcev2.Value) bool {
	text := value.String
	return isName(value, dnsByte) && text[0] != '-' && text[0] != '.' && text[len(text)-1] != '-' && text[len(text)-1] != '.'
}

func dnsByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '.'
}

// keyByte admits the bytes of the name of a part of a secret, such as ".configuration" or "DB_LOGIN".
func keyByte(b byte) bool { return dnsByte(b) || b >= 'A' && b <= 'Z' || b == '_' }

// pathByte admits the bytes of the path of a file that a part is written to.
func pathByte(b byte) bool { return keyByte(b) || b == '/' }
