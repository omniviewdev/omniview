package actions

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// WriteOnlyRefusal is why a write of stored is not made, "" when it may be: it would remove, replace or move a stored
// write-only value, which the caller was not shown. With one stored, only a patch is sent, and none of its changes may
// cover such a value but one that sets a new value at the marked leaf itself. A nil patch is the whole object. It is the
// one rule of both write lanes: the host's apply and the public update.
func WriteOnlyRefusal(places resourcecatalog.WriteOnly, stored resourcev2.Value, patch []resourcev2.FieldChange) string {
	root := places.Root()
	if !holdsWriteOnly(root, stored) {
		return ""
	}
	// The whole object writes every value again.
	if patch == nil {
		if places.Everything {
			return applyUnlistedWhole
		}
		return ApplyWriteOnlyRefusal
	}
	for _, change := range patch {
		place, held, found := root, stored, true
		for _, name := range change.Path {
			var member resourcev2.Value
			member, found = held.Map[name]
			if !found {
				break
			}
			place, held = place.Member(name, false), member
		}
		if !found || !holdsWriteOnly(place, held) {
			continue
		}
		// What is stored may be empty: it is the proposed value that must be one a person typed.
		if change.Remove || !place.Marked() || !scalarValue(held) || !leafValue(*change.Value) {
			if places.Everything {
				return fmt.Sprintf(applyUnlistedAt, FieldPointer(change.Path))
			}
			return ApplyWriteOnlyRefusal
		}
	}
	return ""
}

// setsWriteOnly says that a write puts a value where the type keeps one that can only be written. The host reads no such value, so it cannot say of
// another version of the object that the place still holds what it held when the person was asked.
func setsWriteOnly(places resourcecatalog.WriteOnly, write resourcev2.MutationRequest) bool {
	root := places.Root()
	if write.Patch == nil {
		return holdsWriteOnly(root, write.Input)
	}
	for _, change := range write.Patch {
		place := root
		for _, name := range change.Path {
			place = place.Member(name, false)
		}
		if change.Value != nil && holdsWriteOnly(place, *change.Value) {
			return true
		}
	}
	return false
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

// Where the write-only places cannot be listed, nothing says that a change would touch one: the refusal says only that.
const (
	applyUnlistedAt    = "The write-only values of this type cannot be listed, so %s cannot be changed here. Change the object outside Omniview."
	applyUnlistedWhole = "The write-only values of this type cannot be listed, so the whole object cannot be sent. Change the object outside Omniview."
)

// FieldPointer names a place as the change list would, or as no more than a field where its names cannot be shown.
func FieldPointer(path resourcev2.FieldPath) string {
	at := ""
	for _, segment := range path {
		next, ok := childPointer(at, segment)
		if !ok {
			return "a field"
		}
		at = next
	}
	return at
}

func scalarValue(value resourcev2.Value) bool {
	return value.Kind != mcpMapKind && value.Kind != applyListKind && value.Kind != valueKindNull
}

// leafValue says that the value is one a person types: a scalar, and not an empty text.
func leafValue(value resourcev2.Value) bool {
	return scalarValue(value) && (value.Kind != applyStringKind || value.String != "")
}
