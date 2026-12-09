package plugin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The host's merge and check of a schema (credential_schema.go) are held to the SDK: these tests read the limits of the SDK's own source,
// the version that this build is made with, and fail when a limit that the host copies differs from it, and they run the SDK's own
// constructors and readers of the material of each canonical type against the host's check.

// sdkSourceFile is the path of a file of the SDK's module, which is found from where the build got one of its functions: the
// module cache, or wherever a replacement of the module points.
func sdkSourceFile(t *testing.T, relative string) string {
	t.Helper()
	pc := reflect.ValueOf(credential.ReadBearer).Pointer()
	file, _ := runtime.FuncForPC(pc).FileLine(pc)
	require.FileExists(t, file, "the SDK's source is not where the build found it: this test reads it, and cannot pin the host's copy without it")
	root := filepath.Dir(filepath.Dir(filepath.Dir(file))) // The file is pkg/credential/material.go.
	return filepath.Join(root, filepath.FromSlash(relative))
}

// sdkSource is the text of a file of the SDK's module.
func sdkSource(t *testing.T, relative string) string {
	t.Helper()
	data, err := os.ReadFile(sdkSourceFile(t, relative))
	require.NoError(t, err)
	return string(data)
}

// sdkConstants are the constants of a source text, string and integer, as the text of their values.
func sdkConstants(file *ast.File) map[string]string {
	values := map[string]string{}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value, isValue := spec.(*ast.ValueSpec)
			if !isValue || len(value.Values) != len(value.Names) {
				continue
			}
			for i, name := range value.Names {
				evaluated, err := types.Eval(token.NewFileSet(), nil, token.NoPos, types.ExprString(value.Values[i]))
				if err == nil && evaluated.Value != nil {
					values[name.Name] = evaluated.Value.ExactString()
				}
			}
		}
	}
	return values
}

func parseSource(source string) (*ast.File, error) {
	return parser.ParseFile(token.NewFileSet(), "source.go", source, parser.SkipObjectResolution)
}

func TestTheLimitsTheHostCopiesAreTheSDKs(t *testing.T) {
	file, err := parseSource(sdkSource(t, "internal/credentialwire/contract.go"))
	require.NoError(t, err)
	wire := sdkConstants(file)

	for name, copied := range map[string]int{
		"MaxMaterialFields": maxMaterialFields,
		"MaxMaterialBytes":  maxMaterialFieldBytes,
		"MaxLabelBytes":     maxStoredLabelBytes,
		"MaxTypeIDBytes":    maxStoredTypeBytes,
		"MaxIDBytes":        maxStoredNameBytes,
		"MaxParameters":     maxIssuerParameters,
		"MaxParameterBytes": maxIssuerParameterBytes,
	} {
		text, ok := wire[name]
		require.True(t, ok, "the SDK has no constant %s: the limit that the host copies is gone", name)
		limit, parseErr := strconv.Atoi(text)
		require.NoError(t, parseErr)
		require.Equal(t, limit, copied, "the host's copy of the SDK's %s is not the SDK's", name)
	}
}

// The SDK's own constructors make the material of each canonical type, and its readers say which fields of it they need: the host's check
// of a material agrees with both, for each field of each type.
func TestTheHostsCheckOfAMaterialOfACanonicalTypeAgreesWithWhatTheSDKsConstructorsAndReadersNeed(t *testing.T) {
	for _, c := range []struct {
		id    string
		build credential.Material
		read  func(credential.Material) error
	}{
		{credential.TypeBearer, credential.Bearer([]byte("t")), func(m credential.Material) error { _, err := credential.ReadBearer(m); return err }},
		{credential.TypeBasic, credential.Basic([]byte("u"), []byte("p")), func(m credential.Material) error { _, _, err := credential.ReadBasic(m); return err }},
		{credential.TypeX509, credential.X509([]byte("c"), []byte("k")), func(m credential.Material) error { _, _, err := credential.ReadX509(m); return err }},
		{credential.TypeSSHKey, credential.SSHKey([]byte("k")), func(m credential.Material) error { _, err := credential.ReadSSHKey(m); return err }},
		{credential.TypeSSHCert, credential.SSHCert([]byte("c"), []byte("k")), func(m credential.Material) error { _, _, err := credential.ReadSSHCert(m); return err }},
		{credential.TypeOAuthTokenSet, credential.OAuthTokenSet([]byte("a"), []byte("r"), []byte("Bearer")), func(m credential.Material) error { _, _, _, err := credential.ReadOAuthTokenSet(m); return err }},
		{credential.TypeOpaque, credential.Opaque([]byte("v")), func(m credential.Material) error { _, err := credential.ReadOpaque(m); return err }},
		{credential.TypeAWSCredentials, credential.AWSCredentials([]byte("k"), []byte("s"), []byte("t")), func(m credential.Material) error { _, _, _, err := credential.ReadAWSCredentials(m); return err }},
	} {
		t.Run(c.id, func(t *testing.T) {
			inventory := credential.Inventory{Slots: []credential.Slot{{Name: "s", Accepts: []string{c.id}}}}
			schema, ok := enterableFields(inventory, c.id)
			require.True(t, ok)
			kept, err := checkCredentialMaterial(schema, c.build)
			require.NoError(t, err, "what the SDK's constructor makes is a material of the type")
			require.Len(t, kept, len(c.build))
			require.NoError(t, c.read(c.build))

			for name := range c.build {
				without := credential.Material{}
				for other, value := range c.build {
					if other != name {
						without[other] = value
					}
				}
				_, hostErr := checkCredentialMaterial(schema, without)
				sdkErr := c.read(without)
				require.Equal(t, sdkErr != nil, hostErr != nil, "without %s the host and the SDK's reader do not agree on whether the material is complete", name)
			}
		})
	}
}

// canonicalField is a field of a canonical type, as the SDK declares it with its words.
func canonicalField(t *testing.T, typeID, name string) credential.Field {
	t.Helper()
	for _, canonical := range credential.CanonicalTypes() {
		if canonical.ID != typeID {
			continue
		}
		if at := slices.IndexFunc(canonical.Fields, func(f credential.Field) bool { return f.Name == name }); at >= 0 {
			return canonical.Fields[at]
		}
	}
	require.FailNow(t, "the SDK has no such canonical field", "%s of %s", name, typeID)
	return credential.Field{}
}

func TestTheEffectiveFieldsOfATypeAreThoseOfItsBaseAndItsOwn(t *testing.T) {
	declared := func(id, extends string, fields ...credential.Field) credential.TypeDeclaration {
		return credential.TypeDeclaration{ID: id, Extends: extends, Fields: fields}
	}
	inventory := credential.Inventory{
		Types: []credential.TypeDeclaration{
			declared("p.jwt/v1", credential.TypeBearer, credential.Field{Name: "audience"}),
			declared("p.tightened/v1", credential.TypeBearer, credential.Field{Name: "token", Multiline: true, Format: ""}),
			declared("p.leaf/v1", "p.jwt/v1", credential.Field{Name: "scope", Required: true}),
			declared("p.loop-a/v1", "p.loop-b/v1"),
			declared("p.loop-b/v1", "p.loop-a/v1"),
			declared("p.foreign-base/v1", "q.base/v1"),
			declared("p.plain/v1", ""),
		},
		Slots:   []credential.Slot{{Name: "api", Accepts: []string{"q.accepted/v1", credential.TypeBasic}}},
		Issuers: []credential.IssuerDeclaration{{ID: "robot", Produces: "p.plain/v1", Requires: []credential.Slot{{Name: "key", Accepts: []string{credential.TypeOpaque}}}}},
	}

	fieldsOf := func(id string) ([]credential.Field, bool) { return enterableFields(inventory, id) }

	bearerToken := canonicalField(t, credential.TypeBearer, "token")
	jwt, ok := fieldsOf("p.jwt/v1")
	require.True(t, ok)
	require.Equal(t, []credential.Field{bearerToken, {Name: "audience"}}, jwt,
		"a type has the fields of its canonical base, with the SDK's words for them, and its own after them")

	tightened, ok := fieldsOf("p.tightened/v1")
	require.True(t, ok)
	multilineToken := bearerToken
	multilineToken.Multiline = true
	require.Equal(t, []credential.Field{multilineToken}, tightened,
		"a field that a type repeats keeps what its base said of it, and adds what it says")

	leaf, ok := fieldsOf("p.leaf/v1")
	require.True(t, ok)
	require.Equal(t, []string{"token", "audience", "scope"}, []string{leaf[0].Name, leaf[1].Name, leaf[2].Name}, "bases are followed through declared types")
	require.True(t, leaf[2].Required)

	plain, ok := fieldsOf("p.plain/v1")
	require.True(t, ok)
	require.Empty(t, plain, "a type with no fields has none")

	_, ok = fieldsOf("p.loop-a/v1")
	require.False(t, ok, "a chain of bases that does not end is not followed for ever")
	_, ok = fieldsOf("p.foreign-base/v1")
	require.False(t, ok, "a base of another plugin has no schema that the host could check against")
	_, ok = fieldsOf("q.accepted/v1")
	require.False(t, ok, "a type that a slot accepts and another plugin declares has none either")
	_, ok = fieldsOf(credential.TypeBasic)
	require.True(t, ok, "a canonical type that a slot accepts is one to enter")
	_, ok = fieldsOf(credential.TypeOpaque)
	require.True(t, ok, "and so is one that an input of an issuer accepts")
	_, ok = fieldsOf(credential.TypeX509)
	require.False(t, ok, "a canonical type that nothing of the plugin names is not")
	_, ok = fieldsOf("")
	require.False(t, ok)
}
