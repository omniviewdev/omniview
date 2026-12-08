package plugin

import (
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The schema of a credential type, as far as the host needs it to check a credential that a user enters by hand.
//
// All of it is the SDK's, and the SDK is the source of truth: it holds the closed set of canonical types, merges the fields
// of a type with those of its base, and checks a material against the result whenever it sends or takes one (the lease of a
// stored credential is checked against it again on the way to the plugin, so a material that the host admitted here and the
// SDK would refuse fails at its first use). The SDK exports none of that, so this file is the host's copy of it, and the only
// place that holds a copy: when the SDK exports the schema of a type and the check of a material, this file goes whole.
//
// TestTheCanonicalSchemasTheHostCopiesAreTheSDKs reads the SDK's own table of canonical fields and the limits of its wire
// admission, and fails when this file differs from them in any field of any type, or lacks a type that the SDK has.

const (
	// maxMaterialFields is the most fields that a material has, and maxMaterialFieldBytes the most bytes that one field
	// has: the SDK's limits of a credential's material (credentialwire.MaxMaterialFields and MaxMaterialBytes).
	maxMaterialFields     = 32
	maxMaterialFieldBytes = 64 << 10
)

// credentialField is a field of a schema, with every one of its properties set.
func credentialField(name string, secret, required bool, format string, multiline bool) credential.Field {
	return credential.Field{Name: name, Secret: secret, Required: required, Format: format, Multiline: multiline}
}

// canonicalCredentialFields returns the fields of a canonical type, which the caller owns, and says whether the SDK has the
// type. It is the SDK's canonicalFields (pkg/credential/material.go).
func canonicalCredentialFields(id string) ([]credential.Field, bool) {
	switch id {
	case credential.TypeBearer:
		return []credential.Field{credentialField("token", true, true, "bearer-token", false)}, true
	case credential.TypeBasic:
		return []credential.Field{
			credentialField("username", false, true, "text", false),
			credentialField("password", true, true, "text", false),
		}, true
	case credential.TypeX509:
		return []credential.Field{
			credentialField("certificate_chain", false, true, "pem-certificate-chain", true),
			credentialField("private_key", true, true, "pem-private-key", true),
		}, true
	case credential.TypeSSHKey:
		return []credential.Field{credentialField("private_key", true, true, "openssh-private-key", true)}, true
	case credential.TypeSSHCert:
		return []credential.Field{
			credentialField("certificate", false, true, "openssh-user-certificate", false),
			credentialField("private_key", true, true, "openssh-private-key", true),
		}, true
	case credential.TypeOAuthTokenSet:
		return []credential.Field{
			credentialField("access_token", true, true, "oauth-token", false),
			credentialField("refresh_token", true, false, "oauth-token", false),
			credentialField("token_type", false, true, "oauth-token-type", false),
		}, true
	case credential.TypeOpaque:
		return []credential.Field{credentialField("value", true, true, "bytes", false)}, true
	case credential.TypeAWSCredentials:
		// A plugin may declare this type, accept it in a slot or issue it, because the host negotiates credential.aws-credentials.v1;
		// the schema is copied so that the host's table is the SDK's.
		return []credential.Field{
			credentialField("access_key_id", false, true, "aws-access-key-id", false),
			credentialField("secret_access_key", true, true, "aws-secret-access-key", false),
			credentialField("session_token", true, false, "aws-session-token", false),
		}, true
	default:
		return nil, false
	}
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

// enterableFields returns the effective fields of a type that a user may enter for a plugin that pinned these declarations:
// the fields of its base, canonical or declared by the plugin, with its own on top. It says no for a type that the user may
// not enter, and for one whose schema the host does not have: a type of another plugin, which a slot may accept, has none
// that the host could check a material against.
func enterableFields(inventory credential.Inventory, id string) ([]credential.Field, bool) {
	if !enterableCredentialType(inventory, id) {
		return nil, false
	}
	return effectiveCredentialFields(inventory, id, len(inventory.Types))
}

// effectiveCredentialFields resolves the fields of a type through its bases. depth bounds the chain by the number of types
// that the plugin declared: the SDK refused a cycle when it admitted the declarations, and this does not rely on that.
func effectiveCredentialFields(inventory credential.Inventory, id string, depth int) ([]credential.Field, bool) {
	at := slices.IndexFunc(inventory.Types, func(t credential.TypeDeclaration) bool { return t.ID == id })
	if at < 0 {
		return canonicalCredentialFields(id)
	}
	declared := inventory.Types[at]
	if declared.Extends == "" {
		return slices.Clone(declared.Fields), true
	}
	if depth <= 0 {
		return nil, false
	}
	base, ok := effectiveCredentialFields(inventory, declared.Extends, depth-1)
	if !ok {
		return nil, false
	}
	return mergeCredentialFields(base, declared.Fields), true
}

// mergeCredentialFields puts the fields of a type on those of its base, as the SDK does: a field of the type that the base
// has takes the base's secret and required flags, and its format and multiline hint when it states none.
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
		merged[at] = field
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
