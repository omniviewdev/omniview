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
// The rule for members that name a credential is applied to the body of each record of a declared type here, on its values,
// and the reply is told not to apply it to that body again: what is read is decided for each place in each record. Under
// metadata, at any depth, where an annotation may hold anything, nothing is read. Every other reply hides what stands under
// a member that names a credential, whole.
//
// A text is shown when it has no shape of a credential and
//   - its member names a credential, says "secret" or "credential" and ends as a name or a reference does (secretName), or
//   - it is the "name" of an object that refers to a secret (a secret, a ...Ref, an entry of a ...secrets list), or
//   - it is the "key" or the "namespace" of such an object that has a name, or the "key" or "path" of one of its "items".
//
// Of numbers, only the "defaultMode" of such an object and the "mode" of its items are read. A hidden value of any kind but
// a boolean, a double and null is a text, so that what an agent reads is still a value.

// maxNameBytes is the longest text that is taken for a name.
const maxNameBytes = 253

const (
	memberName     = "name"
	memberKey      = "key"
	memberItems    = "items"
	memberPath     = "path"
	memberMetadata = "metadata"
	// memberSpace is what a reference to an object of another space says beside its name.
	memberSpace       = "namespace"
	memberDefaultMode = "defaultMode"
	memberMode        = "mode"
)

// keptNames holds the bodies of a reply that the rule has been applied to and that leave something to be read under a member
// that names a credential, each as the JSON it is written as.
type keptNames map[string]bool

func (kept keptNames) has(body []byte) bool { return kept[string(body)] }

// readable is the value of a reply with the rule applied to what of it is a value of the resource model.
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
		if held.Value != nil {
			answer := withoutNames(*held.Value)
			held.Value = &answer
		}
		return held
	}
	return value
}

// body is the body of a record, which is not changed, as an agent reads it.
func (kept keptNames) body(body resourcev2.Value) resourcev2.Value {
	var r ruling
	out, _ := r.value(body, true)
	if r.left {
		kept.add(out)
	}
	return out
}

// add keeps a body as it is written first, and as the reply writes it once its texts are redacted for the shapes of
// credentials, which is what the reply holds when it is read a second time.
func (kept keptNames) add(body resourcev2.Value) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return // nothing is kept: the reply hides it whole
	}
	kept[string(encoded)] = true
	kept[string(agentout.RedactDocument(encoded, true))] = true
}

// withoutNames is a value in which nothing under a member that names a credential is read.
func withoutNames(value resourcev2.Value) resourcev2.Value {
	var r ruling
	out, _ := r.value(value, false)
	return out
}

// ruling is the rule applied to one value. left says that something is left to be read under a member that names a
// credential.
type ruling struct{ left bool }

// value applies the rule to a value that stands under no name of a credential; names says whether a name may be read. It
// says whether it changed anything.
func (r *ruling) value(value resourcev2.Value, names bool) (resourcev2.Value, bool) {
	switch value.Kind {
	case kindMap:
		return r.members(value, names)
	case kindList:
		return r.entries(value, names)
	}
	return value, false
}

func (r *ruling) members(value resourcev2.Value, names bool) (resourcev2.Value, bool) {
	var out map[string]resourcev2.Value
	for name, member := range value.Map {
		next, changed := r.member(name, member, names)
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(value.Map)
		}
		out[name] = next
	}
	if out == nil {
		return value, false
	}
	value.Map = out
	return value, true
}

func (r *ruling) entries(value resourcev2.Value, names bool) (resourcev2.Value, bool) {
	var out []resourcev2.Value
	for i := range value.List {
		next, changed := r.value(value.List[i], names)
		if !changed {
			continue
		}
		if out == nil {
			out = slices.Clone(value.List)
		}
		out[i] = next
	}
	if out == nil {
		return value, false
	}
	value.List = out
	return value, true
}

func (r *ruling) member(name string, value resourcev2.Value, names bool) (resourcev2.Value, bool) {
	switch {
	case !agentout.CredentialKey(name):
		return r.value(value, names && name != memberMetadata)
	case names:
		return r.referred(name, value, false), true
	}
	return hidden(value), true
}

// referred is the value of a member that stands under a name of a credential: every value in it hidden but the names that
// refer. refers says that value is an entry of a list of secrets.
func (r *ruling) referred(member string, value resourcev2.Value, refers bool) resourcev2.Value {
	switch value.Kind {
	case kindString:
		if showsBare(member) && isDNSName(value) {
			return r.keep(value)
		}
	case kindList:
		each := listsSecrets(member)
		out := make([]resourcev2.Value, len(value.List))
		for i := range value.List {
			out[i] = r.referred(member, value.List[i], each)
		}
		value.List = out
		return value
	case kindMap:
		return r.object(value, refers || refersTo(member))
	case kindNull, kindBool, kindDouble:
		return value
	}
	return placeholderValue()
}

// object is an object under a name of a credential; refers says that it refers to a secret.
func (r *ruling) object(value resourcev2.Value, refers bool) resourcev2.Value {
	named := refers && hasName(value.Map)
	out := make(map[string]resourcev2.Value, len(value.Map))
	for key, member := range value.Map {
		switch {
		case key == memberMetadata:
			out[key] = hidden(member)
		case refers && key == memberName && isDNSName(member),
			named && key == memberSpace && isDNSName(member),
			named && key == memberKey && isName(member, keyByte),
			refers && key == memberDefaultMode && isInteger(member):
			out[key] = r.keep(member)
		case named && key == memberItems && member.Kind == kindList:
			out[key] = r.items(member)
		default:
			out[key] = r.referred(key, member, false)
		}
	}
	value.Map = out
	return value
}

// items are the entries that an object that refers to a secret takes of it: which key, at which path, with which mode.
func (r *ruling) items(value resourcev2.Value) resourcev2.Value {
	out := make([]resourcev2.Value, len(value.List))
	for i := range value.List {
		item := value.List[i]
		if item.Kind != kindMap {
			out[i] = hidden(item)
			continue
		}
		members := make(map[string]resourcev2.Value, len(item.Map))
		for key, member := range item.Map {
			switch {
			case key == memberMetadata:
				members[key] = hidden(member)
			case key == memberKey && isName(member, keyByte),
				key == memberPath && isName(member, pathByte),
				key == memberMode && isInteger(member):
				members[key] = r.keep(member)
			default:
				members[key] = r.referred(key, member, false)
			}
		}
		item.Map = members
		out[i] = item
	}
	value.List = out
	return value
}

func (r *ruling) keep(value resourcev2.Value) resourcev2.Value {
	r.left = true
	return value
}

// hidden is a value that stands under a name of a credential and of which nothing is read: its names, the lengths of its
// lists, its booleans, doubles and nulls stay.
func hidden(value resourcev2.Value) resourcev2.Value {
	switch value.Kind {
	case kindNull, kindBool, kindDouble:
		return value
	case kindMap:
		out := make(map[string]resourcev2.Value, len(value.Map))
		for name, member := range value.Map {
			out[name] = hidden(member)
		}
		value.Map = out
		return value
	case kindList:
		out := make([]resourcev2.Value, len(value.List))
		for i := range value.List {
			out[i] = hidden(value.List[i])
		}
		value.List = out
		return value
	}
	return placeholderValue()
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
		if (key == memberName || showsBare(key)) && isDNSName(member) {
			return true
		}
	}
	return false
}

// showsBare says that the text of a member that names a credential is a name or a reference of a secret and not the
// credential: the member says which of the two it is, and that it is a secret or a credential.
func showsBare(member string) bool {
	lower := strings.ToLower(member)
	return (strings.Contains(lower, "secret") || strings.Contains(lower, "credential")) &&
		agentout.CredentialKey(member) && endsAs(member, "Name", "Names", "Ref", "Refs")
}

// refersTo says that the object under member refers to a secret.
func refersTo(member string) bool {
	return strings.EqualFold(member, "secret") || agentout.CredentialKey(member) && endsAs(member, "Ref", "Refs")
}

// listsSecrets says that each entry of the list under member refers to a secret.
func listsSecrets(member string) bool {
	return agentout.CredentialKey(member) && strings.HasSuffix(strings.ToLower(member), "secrets")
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
