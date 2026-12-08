package plugin

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The host's copy of the SDK's schema (credential_schema.go) is held to the SDK: these tests read the SDK's own source, the
// version that this build is made with, and fail when the copy differs from it, whoever changed which. The reading is itself
// tried on copies of the SDK's source that are changed in each way that matters.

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

// canonicalFieldsIn reads the SDK's table of canonical fields, canonicalFields in pkg/credential/material.go, from the text of
// the file: for each of its types, by the name that the table gives the type, the fields with every one of their properties.
// A table, a form of a value or a property that it does not know is an error, so that it never reads less than is there.
func canonicalFieldsIn(source string) (map[string][]credential.Field, error) {
	file, err := parseSource(source)
	if err != nil {
		return nil, err
	}
	choice := canonicalSwitch(file)
	if choice == nil {
		return nil, errors.New("the SDK has no switch canonicalFields in material.go any more: if it exports the schema, delete the host's copy")
	}
	reader := tableReader{constants: sdkConstants(file)}
	fields := map[string][]credential.Field{}
	for _, clause := range choice.Body.List {
		branch, ok := clause.(*ast.CaseClause)
		if !ok || branch.List == nil {
			continue // The default has no type.
		}
		name, typeFields, caseErr := reader.caseFields(branch)
		if caseErr != nil {
			return nil, caseErr
		}
		fields[name] = typeFields
	}
	return fields, nil
}

// canonicalSwitch is the switch of the function canonicalFields, or nil when the file has none.
func canonicalSwitch(file *ast.File) *ast.SwitchStmt {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "canonicalFields" {
			continue
		}
		for _, statement := range function.Body.List {
			if found, isSwitch := statement.(*ast.SwitchStmt); isSwitch {
				return found
			}
		}
	}
	return nil
}

// tableReader reads the values of the SDK's table.
type tableReader struct{ constants map[string]string }

func (r tableReader) text(expr ast.Expr) (string, error) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		return strconv.Unquote(e.Value)
	case *ast.Ident:
		if value, ok := r.constants[e.Name]; ok {
			return strconv.Unquote(value)
		}
	}
	return "", errors.New("the SDK's table has a value of a form that this test cannot read")
}

func (tableReader) flag(expr ast.Expr) (bool, error) {
	if ident, ok := expr.(*ast.Ident); ok && (ident.Name == "true" || ident.Name == "false") {
		return ident.Name == "true", nil
	}
	return false, errors.New("the SDK's table has a flag that is not true or false")
}

// caseFields reads one case of the table: the name that the table gives the type, and its fields.
func (r tableReader) caseFields(branch *ast.CaseClause) (string, []credential.Field, error) {
	label, isIdent := branch.List[0].(*ast.Ident)
	if len(branch.List) != 1 || !isIdent || len(branch.Body) == 0 {
		return "", nil, errors.New("a case of the SDK's table is not one type with its fields")
	}
	result, isReturn := branch.Body[0].(*ast.ReturnStmt)
	if !isReturn {
		return "", nil, errors.New("a case of the SDK's table does not return its fields")
	}
	list, isList := result.Results[0].(*ast.CompositeLit)
	if !isList {
		return "", nil, errors.New("a case of the SDK's table does not return a list of fields")
	}
	var fields []credential.Field
	for _, element := range list.Elts {
		field, err := r.field(element)
		if err != nil {
			return "", nil, err
		}
		fields = append(fields, field)
	}
	return label.Name, fields, nil
}

// field reads one field of the table with every property that it sets.
func (r tableReader) field(element ast.Expr) (credential.Field, error) {
	var field credential.Field
	literal, isLiteral := element.(*ast.CompositeLit)
	if !isLiteral {
		return field, errors.New("a field of the SDK's table is not a literal")
	}
	for _, property := range literal.Elts {
		pair, isPair := property.(*ast.KeyValueExpr)
		if !isPair {
			return field, errors.New("a field of the SDK's table has a property that is not named")
		}
		key, isName := pair.Key.(*ast.Ident)
		if !isName {
			return field, errors.New("a field of the SDK's table has a property that is not named")
		}
		var err error
		switch key.Name {
		case "Name":
			field.Name, err = r.text(pair.Value)
		case "Format":
			field.Format, err = r.text(pair.Value)
		case "Secret":
			field.Secret, err = r.flag(pair.Value)
		case "Required":
			field.Required, err = r.flag(pair.Value)
		case "Multiline":
			field.Multiline, err = r.flag(pair.Value)
		default:
			err = fmt.Errorf("the SDK's table sets a property of a field that this test does not know: %s", key.Name)
		}
		if err != nil {
			return field, err
		}
	}
	return field, nil
}

// canonicalDifferences says how the host's copy of the canonical fields differs from what the SDK's table says: a type or a
// field that one has and the other does not, and a property of a field that is not the same.
func canonicalDifferences(sdk map[string][]credential.Field) []string {
	// The types that the SDK has, by the name that its table gives them, and the ID of each.
	canonical := map[string]string{
		"TypeBearer": credential.TypeBearer, "TypeBasic": credential.TypeBasic, "TypeX509": credential.TypeX509,
		"TypeSSHKey": credential.TypeSSHKey, "TypeSSHCert": credential.TypeSSHCert, "TypeOAuthTokenSet": credential.TypeOAuthTokenSet,
		"TypeOpaque": credential.TypeOpaque, "TypeAWSCredentials": credential.TypeAWSCredentials,
	}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(canonical)) {
		if _, ok := sdk[name]; !ok {
			problems = append(problems, "the SDK no longer has "+name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sdk)) {
		id, known := canonical[name]
		if !known {
			problems = append(problems, "the SDK has a canonical type that the host does not copy: "+name)
			continue
		}
		if copied, ok := canonicalCredentialFields(id); !ok || !slices.Equal(copied, sdk[name]) {
			problems = append(problems, "the host's copy of the fields of "+name+" is not the SDK's")
		}
	}
	if _, ok := canonicalCredentialFields("core.nothing/v1"); ok {
		problems = append(problems, "the host has a type that the SDK does not")
	}
	return problems
}

func TestTheCanonicalSchemasTheHostCopiesAreTheSDKs(t *testing.T) {
	sdk, err := canonicalFieldsIn(sdkSource(t, "pkg/credential/material.go"))
	require.NoError(t, err)

	require.Empty(t, canonicalDifferences(sdk),
		"the host's copy of the SDK's canonical schemas is not the SDK's: a type or a field was added, removed or changed")
	require.Len(t, sdk, 8, "a control: the SDK's table was read, all of it")

	// A field that the SDK gives a property the host does not copy is a change that the host would not notice.
	properties := reflect.TypeFor[credential.Field]()
	var names []string
	for i := range properties.NumField() {
		names = append(names, properties.Field(i).Name)
	}
	require.Equal(t, []string{"Name", "Secret", "Required", "Format", "Multiline"}, names, "the SDK's Field has a property that the host does not copy")
}

// The negative controls of the pin: the SDK's source, changed in each way that the host must notice, is read and compared, and
// each change is found. A change that the comparison did not find would pass undetected when the SDK is bumped.
func TestTheComparisonWithTheSDKsTableFindsEachWayTheTableCanChange(t *testing.T) {
	original := sdkSource(t, "pkg/credential/material.go")
	for _, c := range []struct {
		name, from, to string
		wantParseError bool
	}{
		{name: "a field becomes required", from: `{Name: fieldRefreshToken, Secret: true, Format: "oauth-token"}`, to: `{Name: fieldRefreshToken, Secret: true, Required: true, Format: "oauth-token"}`},
		{name: "a field stops being secret", from: `{Name: fieldPassword, Secret: true, Required: true, Format: "text"}`, to: `{Name: fieldPassword, Required: true, Format: "text"}`},
		{name: "a format changes", from: `Format: "bearer-token"`, to: `Format: "bearer-token/2"`},
		{name: "a field is added", from: `{Name: fieldToken, Secret: true, Required: true, Format: "bearer-token"}`, to: `{Name: fieldToken, Secret: true, Required: true, Format: "bearer-token"}, {Name: "expires_at", Format: "time"}`},
		{name: "a field is renamed", from: `= "certificate_chain"`, to: `= "certificate_chains"`},
		{name: "a field is removed", from: `{Name: fieldTokenType, Required: true, Format: "oauth-token-type"},`, to: ``},
		{name: "a type is added", from: "\tcase TypeOpaque:", to: "\tcase TypeNewKind:\n\t\treturn []Field{{Name: fieldValue}}, true\n\tcase TypeOpaque:"},
		{name: "a type is removed", from: "\tcase TypeOpaque:\n\t\treturn []Field{{Name: fieldValue, Secret: true, Required: true, Format: \"bytes\"}}, true\n", to: ""},
		{name: "a property is added", from: `Format: "bearer-token"`, to: `Format: "bearer-token", Minimum: 8`, wantParseError: true},
		{name: "the table is moved", from: "func canonicalFields(", to: "func canonicalFieldsOf(", wantParseError: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Contains(t, original, c.from, "the SDK's source no longer has the text that this control changes: change the control")
			changed := strings.Replace(original, c.from, c.to, 1)

			sdk, err := canonicalFieldsIn(changed)

			if c.wantParseError {
				require.Error(t, err, "a table that is not read as it was is an error, which fails the pin")
				return
			}
			require.NoError(t, err)
			require.NotEmpty(t, canonicalDifferences(sdk), "the change was not found")
		})
	}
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

// The SDK's own constructors make the material of each canonical type, and its readers say which fields of it they need: the
// host's copy agrees with both, for each field of each type.
func TestTheHostsCopyOfACanonicalSchemaAgreesWithWhatTheSDKsConstructorsAndReadersNeed(t *testing.T) {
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
			fields, ok := canonicalCredentialFields(c.id)
			require.True(t, ok)
			inventory := credential.Inventory{Slots: []credential.Slot{{Name: "s", Accepts: []string{c.id}}}}
			schema, ok := enterableFields(inventory, c.id)
			require.True(t, ok)
			require.Equal(t, fields, schema)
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

	jwt, ok := fieldsOf("p.jwt/v1")
	require.True(t, ok)
	require.Equal(t, []credential.Field{
		{Name: "token", Secret: true, Required: true, Format: "bearer-token"}, {Name: "audience"},
	}, jwt, "a type has the fields of its canonical base, and its own after them")

	tightened, ok := fieldsOf("p.tightened/v1")
	require.True(t, ok)
	require.Equal(t, []credential.Field{{Name: "token", Secret: true, Required: true, Format: "bearer-token", Multiline: true}}, tightened,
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
