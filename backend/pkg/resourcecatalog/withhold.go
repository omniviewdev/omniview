package resourcecatalog

import (
	"context"
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Withheld is the text that stands in a copy of a value for what was at a marked place.
const Withheld = "[withheld]"

// kindString is the kind of the Value that holds a text.
const kindString = "string"

// Sensitive lists the places of a record that schema marks sensitive: writeOnly, x-sensitive, or a password, binary or
// byte format. The listing has the shape and the bounds of WriteOnly, and says Everything on the same grounds.
func (s *Schema) Sensitive(ctx context.Context) WriteOnly {
	return s.places(ctx, s.Document.marksSensitive, (*Node).sensitive)
}

// Withhold returns a copy of value with the text Withheld in place of whatever was at a marked place. It reports false,
// with no value, when the places are Everything. What holds no marked value is shared with value, which is not changed,
// and the caller changes neither.
func Withhold(value resourcev2.Value, places WriteOnly) (resourcev2.Value, bool) {
	if places.Everything {
		var none resourcev2.Value
		return none, false
	}
	out, _ := withhold(&value, places.Root())
	return out, true
}

// withhold returns the value at a place with its marked values replaced, and whether any was.
func withhold(value *resourcev2.Value, place WriteOnlyPlace) (resourcev2.Value, bool) {
	if place.Marked() {
		return resourcev2.Value{
			Kind: kindString, String: Withheld, Bool: false, Int: "", Uint: "", Double: 0, Timestamp: "", List: nil, Map: nil,
		}, true
	}
	if !place.Within() {
		return *value, false
	}
	// The list and the members are both read whatever the kind says, so that no value goes past unread.
	out, changed := *value, false
	if len(value.List) > 0 {
		item := place.Member("", true)
		var list []resourcev2.Value
		for i := range value.List {
			next, replaced := withhold(&value.List[i], item)
			if !replaced {
				continue
			}
			if list == nil {
				list = slices.Clone(value.List)
			}
			list[i] = next
		}
		if list != nil {
			out.List, changed = list, true
		}
	}
	var members map[string]resourcev2.Value
	for name, member := range value.Map {
		next, replaced := withhold(&member, place.Member(name, false))
		if !replaced {
			continue
		}
		if members == nil {
			members = maps.Clone(value.Map)
		}
		members[name] = next
	}
	if members != nil {
		out.Map, changed = members, true
	}
	return out, changed
}
