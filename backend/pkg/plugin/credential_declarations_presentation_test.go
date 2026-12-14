package plugin

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The presentation that the credential service tells with the declarations of a plugin (credential_declarations.go): the words of the SDK
// for a canonical type, the plugin's own for the rest, the presentation that a subtype inherits, and what is never told. The plugin that
// declares it in a real process, and the plugin that does not (one built before SDK v0.35.0), are in credential_presentation_child_test.go.

// servedPlugin is the plugin that servedDeclarations runs. The types that these tests declare are in its namespace, as the SDK requires of a
// plugin's types: the host places a type with the plugin that its namespace names (declarerOf).
const servedPlugin = "acme"

// servedDeclarations is the credential service over a manager whose plugin pinned these declarations, as the bind of a plugin that declares
// them does.
func servedDeclarations(t *testing.T, inventory credential.Inventory) (*CredentialService, string) {
	t.Helper()
	f := newBindingFixture(t)
	f.install(servedPlugin, inventory)
	return NewCredentialService(f.pm, &testRecordingEmitter{}, nil, nil), servedPlugin
}

func typeDeclared(t *testing.T, declared CredentialDeclarations, id string) CredentialTypeDeclaration {
	t.Helper()
	for _, candidate := range declared.Types {
		if candidate.ID == id {
			return candidate
		}
	}
	require.FailNow(t, "the declarations have no such type", id)
	return CredentialTypeDeclaration{}
}

func fieldDeclared(t *testing.T, declared CredentialTypeDeclaration, name string) CredentialFieldDeclaration {
	t.Helper()
	for _, candidate := range declared.Fields {
		if candidate.Name == name {
			return candidate
		}
	}
	require.FailNow(t, "the type has no such field", name)
	return CredentialFieldDeclaration{}
}

// A canonical type is told as the SDK declares it, with its title, description, category and glyph, and a label for each field, and as the
// SDK's: that is the one place that a form gets the words of the types that no plugin declares, the AWS credentials among them.
func TestACanonicalTypeIsToldWithTheWordsOfTheSDKAndAsTheSDKsWhoeverTakesIt(t *testing.T) {
	canonical := credential.CanonicalTypes()
	ids := make([]string, 0, len(canonical))
	for _, declared := range canonical {
		ids = append(ids, declared.ID)
	}
	service, plugin := servedDeclarations(t, credential.Inventory{Slots: []credential.Slot{{Name: "any", Accepts: ids}}})

	told := service.GetCredentialDeclarations(plugin)

	require.Len(t, told.Types, len(canonical), "every canonical type that a slot takes")
	for at, want := range canonical {
		got := told.Types[at]
		require.Equal(t, want.ID, got.ID)
		require.Equal(t, CredentialTypeOriginCore, got.Origin, want.ID)
		require.Empty(t, got.Owner, "no plugin owns it: %s", want.ID)
		require.NotEmpty(t, want.Title, "a control: the SDK has words for %s", want.ID)
		require.Equal(t, []string{want.Title, want.Description, want.Category, want.Icon}, []string{got.Title, got.Description, got.Category, got.Icon}, want.ID)
		require.Equal(t, []CredentialFieldGroup{}, got.Groups)
		require.Len(t, got.Fields, len(want.Fields), want.ID)
		for index, field := range want.Fields {
			shown := got.Fields[index]
			require.NotEmpty(t, field.Label, "a control: the SDK has a label for %s of %s", field.Name, want.ID)
			require.Equal(t, []string{field.Name, field.Format, field.Label, field.Help, field.Placeholder, field.Group, field.Default},
				[]string{shown.Name, shown.Format, shown.Label, shown.Help, shown.Placeholder, shown.Group, shown.Default}, "%s of %s", field.Name, want.ID)
			require.Equal(t, []bool{field.Secret, field.Required, field.Multiline}, []bool{shown.Secret, shown.Required, shown.Multiline}, "%s of %s", field.Name, want.ID)
			require.Equal(t, field.Order, shown.Order)
			require.Len(t, shown.Choices, len(field.Choices))
		}
	}
}

// A type that a plugin declares is told with the plugin's own words and as the plugin's, and a type that it makes of a canonical one has the
// words that it leaves out from its base.
func TestAPluginsTypeIsToldWithItsOwnWordsItsOwnerAndThePresentationItInheritsFromItsBase(t *testing.T) {
	service, plugin := servedDeclarations(t, credential.Inventory{Types: []credential.TypeDeclaration{{
		ID: "acme.login/v1", Extends: credential.TypeBasic,
		Title: "Acme login", Description: "An account of the Acme service.", Category: credential.CategoryLogin, Icon: "lock",
		Groups: []credential.FieldGroup{{Name: "account", Title: "Account"}, {Name: "advanced", Title: "Advanced", Collapsed: true}},
		Fields: []credential.Field{
			{Name: "username", Required: true, Label: "Account name", Help: "What you sign in with.", Placeholder: "alice", Group: "account", Order: 1},
			{Name: "password", Secret: true, Required: true, Group: "account", Order: 2},
			{
				Name: "region", Format: credential.FormatAWSRegion, Label: "Region", Group: "advanced", Default: "us-east-1",
				Choices: []credential.Choice{{Value: "us-east-1", Label: "US East"}, {Value: "eu-west-1", Label: "EU West"}},
			},
		},
	}}, Slots: []credential.Slot{{Name: "api", Accepts: []string{"acme.login/v1"}}}})

	told := typeDeclared(t, service.GetCredentialDeclarations(plugin), "acme.login/v1")

	require.Equal(t, CredentialTypeOriginPlugin, told.Origin)
	require.Equal(t, plugin, told.Owner, "the plugin that declared it")
	require.Equal(t, []string{"Acme login", "An account of the Acme service.", "login", "lock"}, []string{told.Title, told.Description, told.Category, told.Icon})
	require.Equal(t, []CredentialFieldGroup{{Name: "account", Title: "Account", Collapsed: false}, {Name: "advanced", Title: "Advanced", Collapsed: true}}, told.Groups)
	require.Equal(t, []string{"username", "password", "region"}, []string{told.Fields[0].Name, told.Fields[1].Name, told.Fields[2].Name})

	username := fieldDeclared(t, told, "username")
	require.Equal(t, CredentialFieldDeclaration{
		Name: "username", Required: true, Format: credential.FormatText, MaxBytes: maxMaterialFieldBytes,
		Label: "Account name", Help: "What you sign in with.", Placeholder: "alice", Group: "account", Order: 1, Choices: []CredentialChoice{},
	}, username, "the format is the base's, and each member that the type states is its own")
	password := fieldDeclared(t, told, "password")
	require.Equal(t, canonicalField(t, credential.TypeBasic, "password").Label, password.Label, "a label that the type states none of is its base's")
	require.NotEmpty(t, password.Label)
	require.True(t, password.Secret)
	require.Equal(t, uint32(2), password.Order)
	region := fieldDeclared(t, told, "region")
	require.Equal(t, "us-east-1", region.Default)
	require.Equal(t, []CredentialChoice{{Value: "us-east-1", Label: "US East"}, {Value: "eu-west-1", Label: "EU West"}}, region.Choices)
}

// A plugin that declares no presentation, as one built before SDK v0.35.0 does not, has types with no words of their own, and says nothing
// that it did not. What its types inherit from a canonical type, and what a canonical type that its slots take is told with, are the SDK's.
func TestAPluginThatDeclaresNoPresentationHasTypesWithNoWordsOfTheirOwnAndCanonicalTypesWithTheSDKs(t *testing.T) {
	service, plugin := servedDeclarations(t, credential.Inventory{
		Types: []credential.TypeDeclaration{{
			ID: "acme.token/v1", Extends: credential.TypeBearer, Fields: []credential.Field{{Name: "audience", Required: true, Format: "text"}},
		}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{"acme.token/v1", credential.TypeBasic}}},
	})

	told := service.GetCredentialDeclarations(plugin)

	own := typeDeclared(t, told, "acme.token/v1")
	require.Equal(t, CredentialTypeOriginPlugin, own.Origin)
	require.Empty(t, own.Title+own.Description+own.Category+own.Icon, "it declared none")
	require.Equal(t, []CredentialFieldGroup{}, own.Groups)
	audience := fieldDeclared(t, own, "audience")
	require.Empty(t, audience.Label+audience.Help+audience.Placeholder+audience.Group+audience.Default, "nor for its field")
	require.Zero(t, audience.Order)
	require.Equal(t, canonicalField(t, credential.TypeBearer, "token").Label, fieldDeclared(t, own, "token").Label, "but the field that it inherits has its base's")
	basic := typeDeclared(t, told, credential.TypeBasic)
	require.Equal(t, CredentialTypeOriginCore, basic.Origin)
	require.NotEmpty(t, basic.Title)
}

// The slots and the issuers are told with the words of their plugin: a slot's title and description, an issuer's title, description,
// category and glyph, the presentation of each of its parameters, and the title and description of each input.
func TestTheSlotsAndTheIssuersAreToldWithTheirPluginsWords(t *testing.T) {
	service, plugin := servedDeclarations(t, credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: "acme.token/v1", Extends: credential.TypeBearer}, {ID: "acme.login/v1", Extends: credential.TypeBasic}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{"acme.token/v1"}, Title: "API access", Description: "What the connection signs in with."}},
		Issuers: []credential.IssuerDeclaration{{
			ID: "robot", Produces: "acme.token/v1", Revocation: credential.TTLBound,
			Title: "Acme robot", Description: "Makes a token for a robot account.", Category: credential.CategoryToken, Icon: "key-round",
			Requires: []credential.Slot{{Name: "account", Accepts: []string{"acme.login/v1"}, Title: "Account", Description: "The account that the robot acts for."}},
			Parameters: []credential.Field{
				{
					Name: "role", Required: true, Format: credential.FormatText, Label: "Role", Help: "What the robot may do.", Placeholder: "reader",
					Default: "reader", Order: 2, Choices: []credential.Choice{{Value: "reader", Label: "Reader"}, {Value: "writer", Label: "Writer"}},
				},
				{Name: "lifetime", Format: credential.FormatDuration, Label: "Lifetime", Order: 1},
				{Name: "bare"},
			},
		}},
	})

	declared := service.GetCredentialDeclarations(plugin)
	issuers := service.ListCredentialIssuers()

	require.Equal(t, []CredentialSlotDeclaration{
		{Name: "api", Accepts: []string{"acme.token/v1"}, Title: "API access", Description: "What the connection signs in with."},
	}, declared.Slots)
	require.Len(t, issuers, 1)
	issuer := issuers[0]
	require.Equal(t, []string{"Acme robot", "Makes a token for a robot account.", "token", "key-round"}, []string{issuer.Title, issuer.Description, issuer.Category, issuer.Icon})
	require.Equal(t, []CredentialIssuerInput{
		{Name: "account", Accepts: []string{"acme.login/v1"}, Title: "Account", Description: "The account that the robot acts for."},
	}, issuer.Inputs)
	require.Equal(t, []CredentialIssuerParameter{
		{
			Name: "role", Required: true, Format: "text", Label: "Role", Help: "What the robot may do.", Placeholder: "reader", Default: "reader", Order: 2,
			Choices: []CredentialChoice{{Value: "reader", Label: "Reader"}, {Value: "writer", Label: "Writer"}},
		},
		{Name: "lifetime", Format: "duration", Label: "Lifetime", Order: 1, Choices: []CredentialChoice{}},
		{Name: "bare", Choices: []CredentialChoice{}},
	}, issuer.Parameters, "in the order in which the issuer declares them, with the order that it gives each for a form to use")
}

// A form shows a default and choices in a control that a secret or multiline field has not, and a default beside the secret of a field would
// put a value of it on a screen. The SDK refuses a declaration that has one, and the host does not rely on that: none is told, of a field
// of a type or of a parameter of an issuer, whatever the declarations say. What a form may say of such a field (its label, its help, an
// example) is told.
func TestNoSecretOrMultilineFieldIsToldWithADefaultOrChoicesWhateverTheDeclarationsSay(t *testing.T) {
	choices := []credential.Choice{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}
	service, plugin := servedDeclarations(t, credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: "acme.t/v1", Fields: []credential.Field{
			{Name: "secret", Secret: true, Label: "Secret", Help: "Where to find it.", Placeholder: "example", Default: "hunter2", Choices: choices},
			{Name: "lines", Multiline: true, Label: "Lines", Default: "hunter2", Choices: choices},
			{Name: "plain", Label: "Plain", Default: "a", Choices: choices},
		}}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{"acme.t/v1"}}},
		Issuers: []credential.IssuerDeclaration{{
			ID: "robot", Produces: "acme.t/v1", Revocation: credential.TTLBound,
			Parameters: []credential.Field{
				{Name: "secret", Secret: true, Placeholder: "example", Default: "hunter2", Choices: choices},
				{Name: "plain", Default: "a", Choices: choices},
			},
		}},
	})

	declared := service.GetCredentialDeclarations(plugin)
	issuers := service.ListCredentialIssuers()

	told := typeDeclared(t, declared, "acme.t/v1")
	for _, name := range []string{"secret", "lines"} {
		field := fieldDeclared(t, told, name)
		require.Empty(t, field.Default, name)
		require.Equal(t, []CredentialChoice{}, field.Choices, name)
	}
	secret := fieldDeclared(t, told, "secret")
	require.Equal(t, []string{"Secret", "Where to find it.", "example"}, []string{secret.Label, secret.Help, secret.Placeholder}, "the words are told")
	plain := fieldDeclared(t, told, "plain")
	require.Equal(t, "a", plain.Default, "a control: a field that is neither keeps its hints")
	require.Len(t, plain.Choices, 2)

	require.Len(t, issuers, 1)
	require.Empty(t, issuers[0].Parameters[0].Default)
	require.Equal(t, []CredentialChoice{}, issuers[0].Parameters[0].Choices)
	require.Equal(t, "example", issuers[0].Parameters[0].Placeholder)
	require.Equal(t, "a", issuers[0].Parameters[1].Default)
	require.Len(t, issuers[0].Parameters[1].Choices, 2)
	encoded, err := json.Marshal([]any{declared, issuers})
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "hunter2", "the value that was declared beside a secret is nowhere in the answers")
}

// A list of the declarations is a list on the wire, never null, whatever the plugin declares: a form reads each as it reads every other list
// of the service.
func TestTheListsOfPresentationAreListsOnTheWireAndNeverNull(t *testing.T) {
	service, plugin := servedDeclarations(t, credential.Inventory{
		Types:   []credential.TypeDeclaration{{ID: "acme.t/v1", Fields: []credential.Field{{Name: "f"}}}},
		Slots:   []credential.Slot{{Name: "api", Accepts: []string{"acme.t/v1"}}},
		Issuers: []credential.IssuerDeclaration{{ID: "robot", Produces: "acme.t/v1", Revocation: credential.TTLBound, Parameters: []credential.Field{{Name: "p"}}}},
	})

	encoded, err := json.Marshal([]any{service.GetCredentialDeclarations(plugin), service.ListCredentialIssuers()})

	require.NoError(t, err)
	require.NotContains(t, string(encoded), "null")
	require.Contains(t, string(encoded), `"groups":[]`)
	require.Contains(t, string(encoded), `"choices":[]`)
}

// Nothing that the service tells of what a plugin declares has a member that could hold material, a lease handle, a reference or a key,
// which is what the page's types promise (credential_service_types.go): every member is text, a flag or a number, or a list or a struct of
// those. A member of another kind (bytes, a map, a pointer, an interface) is a new place for a secret, and a test says so before a form does.
func TestNoTypeThatTheServiceTellsOfADeclarationHasAMemberThatCouldHoldMaterial(t *testing.T) {
	for _, declared := range []reflect.Type{
		reflect.TypeFor[CredentialDeclarations](), reflect.TypeFor[CredentialTypeDeclaration](), reflect.TypeFor[CredentialFieldDeclaration](),
		reflect.TypeFor[CredentialFieldGroup](), reflect.TypeFor[CredentialChoice](), reflect.TypeFor[CredentialSlotDeclaration](),
		reflect.TypeFor[CredentialIssuer](), reflect.TypeFor[CredentialIssuerParameter](), reflect.TypeFor[CredentialIssuerInput](),
	} {
		requirePlainMembers(t, declared, declared.Name())
	}
}

func requirePlainMembers(t *testing.T, typ reflect.Type, path string) {
	t.Helper()
	switch typ.Kind() { //nolint:exhaustive // The kinds that a member may have are listed; any other kind fails the test, which is the point.
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64:
	case reflect.Slice:
		require.NotEqual(t, reflect.Uint8, typ.Elem().Kind(), "%s is bytes", path)
		requirePlainMembers(t, typ.Elem(), path+"[]")
	case reflect.Struct:
		for member := range typ.NumField() {
			field := typ.Field(member)
			require.True(t, field.IsExported(), "%s.%s is a member that nothing outside the type could read", path, field.Name)
			requirePlainMembers(t, field.Type, path+"."+field.Name)
		}
	default:
		require.FailNow(t, "a member that could hold anything", "%s is a %s", path, typ.Kind())
	}
}
