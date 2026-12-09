package plugin

import (
	"cmp"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The schema of a credential type, as far as the host needs it to check a credential that a user enters by hand, and to tell a form how
// to draw one.
//
// The SDK is the source of truth: it holds the closed set of canonical types (credential.CanonicalTypes: their fields and the English
// words of each), merges the fields of a type with those of its base, and checks a material against the result whenever it sends or takes
// one (the lease of a stored credential is checked against it again on the way to the plugin, so a material that the host admitted here and
// the SDK would refuse fails at its first use). It exports the canonical types and nothing of the merge or the check: the declarations of
// a plugin list the fields that a type declares itself, and the effective schema of a subtype is the SDK's private. So the host holds no
// copy of a canonical schema, and merges and checks in this file, from the SDK's own types. When the SDK exports the effective fields and
// groups of a declared type, and the check of a material, the merge and the check go.
//
// The merge follows the SDK's (mergeFields in pkg/credential/manager_schema.go), member by member: a field that a type repeats keeps
// the secret, required and multiline flags of the field that it repeats (a type never takes one away), and its format, label, help,
// placeholder, group and order unless the type states one, and its default and choices as well unless the type makes the field secret or
// multiline, because a form shows them in a control that such a field has not. The groups of a type are those of its base and its own,
// an own group replacing the one of the same name.

const (
	// maxMaterialFields is the most fields that a material has, and maxMaterialFieldBytes the most bytes that one field
	// has: the SDK's limits of a credential's material (credentialwire.MaxMaterialFields and MaxMaterialBytes).
	maxMaterialFields     = 32
	maxMaterialFieldBytes = 64 << 10
)

// canonicalCredentialType returns the SDK's canonical type with the ID, which the caller owns, and says whether the SDK has it.
func canonicalCredentialType(id string) (credential.TypeDeclaration, bool) {
	for _, canonical := range credential.CanonicalTypes() {
		if canonical.ID == id {
			return canonical, true
		}
	}
	var none credential.TypeDeclaration
	return none, false
}

// enterableCredentialType says whether a user may enter a credential of the type for a plugin that pinned these declarations.
// The SDK does not mark a type as one to enter by hand, so it is one that the plugin could make use of or defines: one that it
// declares, or that a slot of it, or an input of one of its issuers, accepts.
func enterableCredentialType(inventory credential.Inventory, id string) bool {
	accepts := func(slot credential.Slot) bool { return slices.Contains(slot.Accepts, id) }
	return slices.ContainsFunc(inventory.Types, func(t credential.TypeDeclaration) bool { return t.ID == id }) ||
		slices.ContainsFunc(inventory.Slots, accepts) ||
		slices.ContainsFunc(inventory.Issuers, func(i credential.IssuerDeclaration) bool {
			return slices.ContainsFunc(i.Requires, accepts)
		})
}

// enterableType returns the type that a user may enter for a plugin that pinned these declarations, as the host merges it: the type as its
// owner declared it, for the presentation of the type itself, with the effective fields and groups of its schema in place of its own (the
// fields and groups of its base, canonical or declared by the plugin, with its own on top). It says no for a type that the user may not
// enter, and for one whose schema the host does not have: a type of another plugin, which a slot may accept, has none that the host could
// check a material against.
func enterableType(inventory credential.Inventory, id string) (credential.TypeDeclaration, bool) {
	if !enterableCredentialType(inventory, id) {
		var none credential.TypeDeclaration
		return none, false
	}
	return effectiveCredentialType(inventory, id, len(inventory.Types))
}

// enterableFields returns the effective fields of a type that a user may enter for a plugin that pinned these declarations (enterableType).
func enterableFields(inventory credential.Inventory, id string) ([]credential.Field, bool) {
	merged, ok := enterableType(inventory, id)
	return merged.Fields, ok
}

// effectiveCredentialType resolves a type through its bases. depth bounds the chain by the number of types that the plugin declared: the
// SDK refused a cycle when it admitted the declarations, and this does not rely on that. What it returns has no slice that the plugin's
// declarations or the SDK's table hold, but for the choices of a field, which are not to be changed.
func effectiveCredentialType(inventory credential.Inventory, id string, depth int) (credential.TypeDeclaration, bool) {
	var none credential.TypeDeclaration
	at := slices.IndexFunc(inventory.Types, func(t credential.TypeDeclaration) bool { return t.ID == id })
	if at < 0 {
		return canonicalCredentialType(id)
	}
	declared := inventory.Types[at]
	declared.Fields, declared.Groups = slices.Clone(declared.Fields), slices.Clone(declared.Groups)
	if declared.Extends == "" {
		return declared, true
	}
	if depth <= 0 {
		return none, false
	}
	base, ok := effectiveCredentialType(inventory, declared.Extends, depth-1)
	if !ok {
		return none, false
	}
	declared.Fields = mergeCredentialFields(base.Fields, declared.Fields)
	declared.Groups = mergeCredentialGroups(base.Groups, declared.Groups)
	return declared, true
}

// mergeCredentialFields puts the fields of a type on those of its base, as the SDK does: a field of the type that the base has takes the
// base's secret and required flags, and its format, multiline hint and presentation where the type states none (inheritPresentation).
func mergeCredentialFields(base, own []credential.Field) []credential.Field {
	merged := slices.Clone(base)
	for _, field := range own {
		at := slices.IndexFunc(merged, func(f credential.Field) bool { return f.Name == field.Name })
		if at < 0 {
			merged = append(merged, field)
			continue
		}
		inherited := merged[at]
		field.Secret = field.Secret || inherited.Secret
		field.Required = field.Required || inherited.Required
		field.Multiline = field.Multiline || inherited.Multiline
		if field.Format == "" {
			field.Format = inherited.Format
		}
		merged[at] = inheritPresentation(field, inherited)
	}
	return merged
}

// inheritPresentation gives a field that a type repeats the presentation that it states none of from the field that it repeats: what it
// states replaces the base's, the choices as a whole list, and an order of zero is none. A field that is secret or multiline now, which
// the type may have made so, inherits no default and no choices.
func inheritPresentation(field, base credential.Field) credential.Field {
	field.Label = cmp.Or(field.Label, base.Label)
	field.Help = cmp.Or(field.Help, base.Help)
	field.Placeholder = cmp.Or(field.Placeholder, base.Placeholder)
	field.Group = cmp.Or(field.Group, base.Group)
	field.Order = cmp.Or(field.Order, base.Order)
	if field.Secret || field.Multiline {
		return field
	}
	field.Default = cmp.Or(field.Default, base.Default)
	if len(field.Choices) == 0 {
		field.Choices = base.Choices
	}
	return field
}

// mergeCredentialGroups returns the groups of a type: those of its base and its own, an own group replacing the one of the same name.
func mergeCredentialGroups(base, own []credential.FieldGroup) []credential.FieldGroup {
	merged := slices.Clone(base)
	for _, group := range own {
		if at := slices.IndexFunc(merged, func(g credential.FieldGroup) bool { return g.Name == group.Name }); at >= 0 {
			merged[at] = group
			continue
		}
		merged = append(merged, group)
	}
	return merged
}

// storedField is one field of a material that is kept: its name and its value. The value is not a copy.
type storedField struct {
	name  string
	value []byte
}

// checkCredentialMaterial checks a material against the effective fields of its type, as the SDK does before it sends or takes
// one: only fields of the type, every required one with a value, and no field or material beyond the limits. It returns the
// fields to keep, in the order of their names: those that have a value, so that an optional field that was left empty is
// not kept. A refusal names a field only when the field is one that the schema declares.
func checkCredentialMaterial(fields []credential.Field, material credential.Material) ([]storedField, error) {
	if len(material) > maxMaterialFields {
		return nil, invalidCredential(StoredReasonTooManyFields, "")
	}
	kept := make([]storedField, 0, len(material))
	present := 0
	for _, field := range fields {
		value, found := material[field.Name]
		if found {
			present++
		}
		switch {
		case len(value) > maxMaterialFieldBytes:
			return nil, invalidCredential(StoredReasonFieldTooLarge, field.Name)
		case len(value) == 0 && field.Required:
			return nil, invalidCredential(StoredReasonFieldMissing, field.Name)
		case len(value) > 0:
			kept = append(kept, storedField{name: field.Name, value: value})
		}
	}
	if present != len(material) {
		return nil, invalidCredential(StoredReasonFieldUnknown, "")
	}
	slices.SortFunc(kept, func(a, b storedField) int { return strings.Compare(a.name, b.name) })
	return kept, nil
}
