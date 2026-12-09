package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The SDK exports the canonical types with their words, and nothing of the schema that a subtype has: the declarations of a plugin list the
// fields that a type declares itself. So the host merges the presentation of the fields that a subtype repeats, as the SDK does when it admits
// the declarations, and these tests hold the host's merge to the SDK's rules (the SDK documents them beside Field and in
// docs/credentials-proposal.md, "Describe types, fields, issuers and slots": inheritance).

// subtypeOf is the schema that a plugin that declares only this type has for it: the type, merged with its base.
func subtypeOf(t *testing.T, base credential.TypeDeclaration, subtype credential.TypeDeclaration) credential.TypeDeclaration {
	t.Helper()
	subtype.ID, subtype.Extends = "p.sub/v1", "p.base/v1"
	base.ID, base.Extends = "p.base/v1", ""
	inventory := credential.Inventory{Types: []credential.TypeDeclaration{base, subtype}}
	merged, ok := effectiveCredentialType(inventory, subtype.ID, len(inventory.Types))
	require.True(t, ok)
	return merged
}

func fieldNamed(t *testing.T, fields []credential.Field, name string) credential.Field {
	t.Helper()
	for _, field := range fields {
		if field.Name == name {
			return field
		}
	}
	require.FailNow(t, "the schema has no such field", name)
	return credential.Field{}
}

var regionChoices = []credential.Choice{{Value: "us-east-1", Label: "US East"}, {Value: "eu-west-1", Label: "EU West"}} //nolint:gochecknoglobals // A test's constant.

// presentedBase is a base type with a field that has every member of presentation, and one that has some.
func presentedBase() credential.TypeDeclaration {
	return credential.TypeDeclaration{
		Groups: []credential.FieldGroup{{Name: "account", Title: "Account"}, {Name: "advanced", Title: "Advanced", Collapsed: true}},
		Fields: []credential.Field{
			{
				Name: "region", Format: credential.FormatAWSRegion, Label: "Region", Help: "Where the account lives.", Placeholder: "us-east-1",
				Group: "account", Default: "us-east-1", Order: 2, Choices: regionChoices,
			},
			{Name: "name", Required: true, Label: "Account name", Group: "account", Order: 1},
		},
	}
}

// A type that repeats a field states only what it changes: every member of presentation that it leaves empty is the base's, and what it
// states replaces the base's, the choices as a whole list. An order of zero is none.
func TestATypeThatRepeatsAFieldHasTheBasesPresentationForEveryMemberItLeavesEmptyAndItsOwnForTheRest(t *testing.T) {
	merged := subtypeOf(t, presentedBase(), credential.TypeDeclaration{Fields: []credential.Field{
		{Name: "region", Required: true},
		{Name: "name", Required: true, Label: "Name", Help: "Shown in the list.", Order: 0},
	}})

	require.Equal(t, credential.Field{
		Name: "region", Required: true, Format: credential.FormatAWSRegion, Label: "Region", Help: "Where the account lives.", Placeholder: "us-east-1",
		Group: "account", Default: "us-east-1", Order: 2, Choices: regionChoices,
	}, fieldNamed(t, merged.Fields, "region"), "a field that states nothing but what it tightens is the base's with that")
	require.Equal(t, credential.Field{
		Name: "name", Required: true, Label: "Name", Help: "Shown in the list.", Group: "account", Order: 1,
	}, fieldNamed(t, merged.Fields, "name"), "what the type states replaces the base's, and an order of zero is none, so the base's stays")
}

func TestAChoiceListOfATypeReplacesTheBasesWholeAndItsDefaultReplacesTheBases(t *testing.T) {
	merged := subtypeOf(t, presentedBase(), credential.TypeDeclaration{Fields: []credential.Field{
		{Name: "region", Default: "ap-south-1", Choices: []credential.Choice{{Value: "ap-south-1", Label: "Mumbai"}}},
	}})

	region := fieldNamed(t, merged.Fields, "region")
	require.Equal(t, []credential.Choice{{Value: "ap-south-1", Label: "Mumbai"}}, region.Choices, "not the two lists together")
	require.Equal(t, "ap-south-1", region.Default)
	require.Equal(t, "Region", region.Label, "and what it states none of is still the base's")
}

// A form shows a default and choices in a control that a secret or multiline field has not, so a field that a type makes one of inherits
// neither (the SDK admits a declaration that made a canonical field secret before presentation existed, and it stays valid), and still
// inherits the words.
func TestAFieldThatATypeMakesSecretOrMultilineInheritsNoDefaultAndNoChoicesButItsWords(t *testing.T) {
	for name, tightened := range map[string]credential.Field{
		"secret":    {Name: "token_type", Secret: true},
		"multiline": {Name: "token_type", Multiline: true},
	} {
		t.Run(name, func(t *testing.T) {
			inventory := credential.Inventory{Types: []credential.TypeDeclaration{
				{ID: "p.oauth/v1", Extends: credential.TypeOAuthTokenSet, Fields: []credential.Field{tightened}},
			}}

			merged, ok := effectiveCredentialType(inventory, "p.oauth/v1", 1)

			require.True(t, ok)
			canonical := canonicalField(t, credential.TypeOAuthTokenSet, "token_type")
			require.Equal(t, "Bearer", canonical.Default, "a control: the base has a default to inherit")
			tokenType := fieldNamed(t, merged.Fields, "token_type")
			require.Empty(t, tokenType.Default, "the default of a field that is secret or multiline now is not inherited")
			require.Empty(t, tokenType.Choices)
			require.Equal(t, canonical.Label, tokenType.Label)
			require.Equal(t, canonical.Help, tokenType.Help)
			require.True(t, tokenType.Required, "and it keeps the flags that its base gave it")
		})
	}
}

// A type never takes a flag away from a field that it repeats: the SDK refuses to admit a declaration that does, and the host, which does
// not rely on that for a secret, never shows such a field as one that is not.
func TestATypeNeverTakesTheSecrecyTheRequirementOrTheMultilineHintOfAFieldItRepeatsAway(t *testing.T) {
	inventory := credential.Inventory{Types: []credential.TypeDeclaration{
		{ID: "p.key/v1", Extends: credential.TypeX509, Fields: []credential.Field{
			{Name: "private_key", Secret: false, Required: false, Multiline: false, Label: "Key"},
			{Name: "certificate_chain", Required: false, Multiline: false},
		}},
		{ID: "p.bearer/v1", Extends: credential.TypeBearer, Fields: []credential.Field{{Name: "token", Secret: false, Required: false}}},
	}}

	key, ok := effectiveCredentialType(inventory, "p.key/v1", 1)
	require.True(t, ok)
	privateKey := fieldNamed(t, key.Fields, "private_key")
	require.True(t, privateKey.Secret)
	require.True(t, privateKey.Required)
	require.True(t, privateKey.Multiline)
	require.Equal(t, "Key", privateKey.Label, "the label that it states is its own")
	chain := fieldNamed(t, key.Fields, "certificate_chain")
	require.True(t, chain.Required)
	require.True(t, chain.Multiline)
	require.False(t, chain.Secret, "and a field that its base did not make secret is not one")

	bearer, ok := effectiveCredentialType(inventory, "p.bearer/v1", 1)
	require.True(t, ok)
	token := fieldNamed(t, bearer.Fields, "token")
	require.True(t, token.Secret)
	require.True(t, token.Required)
}

// What a base says of a field flows through a chain of declared types to the canonical type at its root, and each level may change it.
func TestPresentationFlowsThroughAChainOfDeclaredTypesFromTheCanonicalTypeAtItsRoot(t *testing.T) {
	inventory := credential.Inventory{Types: []credential.TypeDeclaration{
		{ID: "p.leaf/v1", Extends: "p.mid/v1", Fields: []credential.Field{{Name: "token_type", Required: true, Order: 5}}},
		{ID: "p.mid/v1", Extends: credential.TypeOAuthTokenSet, Fields: []credential.Field{{Name: "token_type", Required: true, Label: "Kind"}}},
	}}

	leaf, ok := effectiveCredentialType(inventory, "p.leaf/v1", len(inventory.Types))

	require.True(t, ok)
	canonical := canonicalField(t, credential.TypeOAuthTokenSet, "token_type")
	tokenType := fieldNamed(t, leaf.Fields, "token_type")
	require.Equal(t, "Kind", tokenType.Label, "the middle type's label")
	require.Equal(t, canonical.Help, tokenType.Help, "the root's help, through the middle")
	require.Equal(t, "Bearer", tokenType.Default, "and its default")
	require.Equal(t, uint32(5), tokenType.Order, "the leaf's own order")
	require.Equal(t, []string{"access_token", "refresh_token", "token_type"}, []string{leaf.Fields[0].Name, leaf.Fields[1].Name, leaf.Fields[2].Name},
		"in the order of the base, a canonical type's fields before the type's own")
}

// A field that only the subtype declares is added after the base's, with its own presentation and nothing of the base's.
func TestAFieldThatOnlyTheSubtypeDeclaresIsAddedAfterTheBasesWithItsOwnPresentation(t *testing.T) {
	merged := subtypeOf(t, presentedBase(), credential.TypeDeclaration{Fields: []credential.Field{
		{Name: "note", Label: "Note", Group: "advanced", Placeholder: "Anything"},
	}})

	require.Equal(t, []string{"region", "name", "note"}, []string{merged.Fields[0].Name, merged.Fields[1].Name, merged.Fields[2].Name})
	require.Equal(t, credential.Field{Name: "note", Label: "Note", Group: "advanced", Placeholder: "Anything"}, merged.Fields[2])
}

// The groups of a type are those of its base and its own: an own group replaces the base's of the same name where it stands, and a new one
// follows. The type's own presentation (a title, a description, a category, a glyph) is not inherited: it names the type, and a subtype is
// another one.
func TestTheGroupsOfATypeAreItsBasesAndItsOwnAnOwnGroupReplacingTheBasesOfTheSameNameAndTheTypesOwnWordsAreNotInherited(t *testing.T) {
	base := presentedBase()
	base.Title, base.Description, base.Category, base.Icon = "Base", "The base.", credential.CategoryCloud, "cloud"

	merged := subtypeOf(t, base, credential.TypeDeclaration{
		Title: "Sub",
		Groups: []credential.FieldGroup{
			{Name: "advanced", Title: "Advanced settings", Collapsed: false}, {Name: "extra", Title: "Extra"},
		},
	})

	require.Equal(t, []credential.FieldGroup{
		{Name: "account", Title: "Account"}, {Name: "advanced", Title: "Advanced settings"}, {Name: "extra", Title: "Extra"},
	}, merged.Groups)
	require.Equal(t, "Sub", merged.Title, "what the subtype states of itself")
	require.Empty(t, merged.Description, "and none of the base's")
	require.Empty(t, merged.Category)
	require.Empty(t, merged.Icon)

	alone := subtypeOf(t, base, credential.TypeDeclaration{})
	require.Equal(t, base.Groups, alone.Groups, "a subtype with no groups has its base's")
}

// What the host merges is its own: a change to the fields and the groups that it returns changes nothing that the bind pinned of the
// plugin's declarations, whether the type has a base or not.
func TestWhatTheHostMergesIsItsOwnAndTheDeclarationsThatTheBindPinnedAreWhatTheyWere(t *testing.T) {
	inventory := credential.Inventory{Types: []credential.TypeDeclaration{
		{
			ID: "p.plain/v1", Groups: []credential.FieldGroup{{Name: "g", Title: "Group"}},
			Fields: []credential.Field{{Name: "a", Label: "A"}},
		},
		{
			ID: "p.sub/v1", Extends: credential.TypeOAuthTokenSet,
			Groups: []credential.FieldGroup{{Name: "h", Title: "Heading"}},
			Fields: []credential.Field{{Name: "token_type", Required: true, Label: "Kind"}},
		},
	}}

	for _, id := range []string{"p.plain/v1", "p.sub/v1"} {
		merged, ok := effectiveCredentialType(inventory, id, len(inventory.Types))
		require.True(t, ok)
		for at := range merged.Fields {
			merged.Fields[at].Label = "changed"
		}
		merged.Groups[0].Title = "changed"
	}

	require.Equal(t, "A", inventory.Types[0].Fields[0].Label)
	require.Equal(t, "Group", inventory.Types[0].Groups[0].Title)
	require.Equal(t, "Kind", inventory.Types[1].Fields[0].Label)
	require.Equal(t, "Heading", inventory.Types[1].Groups[0].Title)
	require.Equal(t, "Access token", canonicalField(t, credential.TypeOAuthTokenSet, "access_token").Label)
}
