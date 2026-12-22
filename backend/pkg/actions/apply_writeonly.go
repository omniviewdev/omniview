package actions

import (
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// writeOnlyRefusal is why the write is not made: it would remove, replace or move a stored write-only value, which the
// person who asked was not shown. With one stored, only a patch is sent, and none of its changes may cover such a value
// but one that sets a new value at the marked leaf itself.
func writeOnlyRefusal(plan ApplyPlan, write applyWrite) string {
	root := plan.WriteOnly.Root()
	if !holdsWriteOnly(root, plan.Stored) {
		return ""
	}
	// The whole object writes every value again.
	if write.sent.Patch == nil {
		return ApplyWriteOnlyRefusal
	}
	for _, change := range write.sent.Patch {
		place, stored, found := root, plan.Stored, true
		for _, name := range change.Path {
			var member resourcev2.Value
			member, found = stored.Map[name]
			if !found {
				break
			}
			place, stored = place.Member(name, false), member
		}
		if !found || !holdsWriteOnly(place, stored) {
			continue
		}
		if change.Remove || !place.Marked() || !leafValue(stored) || !leafValue(*change.Value) {
			return ApplyWriteOnlyRefusal
		}
	}
	return ""
}

// holdsWriteOnly says that a write-only value is stored at or beneath the place.
func holdsWriteOnly(place resourcecatalog.WriteOnlyPlace, value resourcev2.Value) bool {
	if value.Kind == valueKindNull || !place.Within() {
		return false
	}
	if place.Marked() {
		return true
	}
	for name, member := range value.Map {
		if holdsWriteOnly(place.Member(name, false), member) {
			return true
		}
	}
	for _, item := range value.List {
		if holdsWriteOnly(place.Member("", true), item) {
			return true
		}
	}
	return false
}

// leafValue says that the value is one a person types: not a map, a list, a null or an empty text.
func leafValue(value resourcev2.Value) bool {
	switch value.Kind {
	case mcpMapKind, applyListKind, valueKindNull:
		return false
	case applyStringKind:
		return value.String != ""
	default:
		return true
	}
}
