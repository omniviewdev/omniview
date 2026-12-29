package repolayout

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The records (backend/pkg/plugin) are the one door to a plugin's records: OwnerView settles an erasure that an uninstall of
// the plugin left owed before it hands out a view. The store is held only by CredentialRecords, in a field that is not
// exported, and the wiring (backend/pkg/credentials) keeps none. What would make that a convention is something that either
// package exports and that hands the store, or a key custody, on: a method that returns it, an exported field, an embedded
// one, a type that is the store, a variable that holds it. The compiler lets any of them through, so these tests read the
// exported declarations of both packages and fail on one.

const (
	surfaceStorePath   = "github.com/omniviewdev/omniview/internal/credentialstore"
	surfaceCustodyPath = "github.com/omniviewdev/omniview/internal/keycustody"
)

// surfaceAudit reads the exported declarations of one file.
type surfaceAudit struct {
	name       string
	local      map[string]string // the name that an import of the store or the custody has in the file, and the package it is
	violations []string
}

// surfaceMay is what an exported declaration may name of the two packages: a view hands out records and their summaries, and
// the records are told the kind of the custody and of a record.
func surfaceMay() []string {
	return []string{"credentialstore.Kind", "credentialstore.Record", "credentialstore.Summary", "keycustody.Kind"}
}

// mentions records the names in the node that the declaration may not use. also is what this one may use besides.
func (a *surfaceAudit) mentions(declaration string, node ast.Node, also ...string) {
	ast.Inspect(node, func(n ast.Node) bool {
		found := ""
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && a.local[id.Name] != "" {
				found = a.local[id.Name] + "." + x.Sel.Name
			}
		case *ast.Ident:
			// The private interface that stands for the store is not to be named by an exported declaration either.
			if x.Name == "recordStore" {
				found = x.Name
			}
		}
		if found != "" && !slices.Contains(surfaceMay(), found) && !slices.Contains(also, found) {
			a.violations = append(a.violations, fmt.Sprintf("%s: %s mentions %s", a.name, declaration, found))
		}
		return true
	})
}

func (a *surfaceAudit) fields(declaration string, list *ast.FieldList, also ...string) {
	if list != nil {
		a.mentions(declaration, list, also...)
	}
}

// function reads what a function or a method takes and returns. The constructor of the records is given the source of a
// store: that, and only in a parameter of that constructor, is the store named.
func (a *surfaceAudit) function(d *ast.FuncDecl) {
	if !d.Name.IsExported() {
		return
	}
	var constructorMay []string
	if d.Name.Name == "NewCredentialRecords" {
		constructorMay = []string{"credentialstore.Store"}
	}
	a.fields(d.Name.Name, d.Type.Params, constructorMay...)
	a.fields(d.Name.Name, d.Type.Results)
}

// typeSpec reads an exported type: what it is made of, or the fields of a struct that are exported or embedded (an embedded
// field hands on every method of its type, whatever it is called).
func (a *surfaceAudit) typeSpec(s *ast.TypeSpec) {
	if !s.Name.IsExported() {
		return
	}
	structure, ok := s.Type.(*ast.StructType)
	if !ok {
		a.mentions(s.Name.Name, s.Type)
		return
	}
	for _, field := range structure.Fields.List {
		if len(field.Names) == 0 || slices.ContainsFunc(field.Names, (*ast.Ident).IsExported) {
			a.mentions(s.Name.Name, field.Type)
		}
	}
}

// valueSpec reads an exported variable or constant: its type and what it is set to.
func (a *surfaceAudit) valueSpec(s *ast.ValueSpec) {
	if !slices.ContainsFunc(s.Names, (*ast.Ident).IsExported) {
		return
	}
	if s.Type != nil {
		a.mentions(s.Names[0].Name, s.Type)
	}
	for _, value := range s.Values {
		a.mentions(s.Names[0].Name, value)
	}
}

// guardedImports says what name the file gives each import of the store and of the custody.
func guardedImports(file *ast.File) (map[string]string, error) {
	local := map[string]string{}
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		pkg := map[string]string{surfaceStorePath: "credentialstore", surfaceCustodyPath: "keycustody"}[imported]
		if pkg == "" || (spec.Name != nil && spec.Name.Name == "_") {
			continue
		}
		named := pkg
		if spec.Name != nil {
			named = spec.Name.Name
		}
		local[named] = pkg
	}
	return local, nil
}

// doorSurfaceViolations lists what the Go source exports that mentions the credential store or a key custody beyond what the
// records need to say.
func doorSurfaceViolations(name string, source []byte) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	local, err := guardedImports(file)
	if err != nil {
		return nil, err
	}
	audit := &surfaceAudit{name: name, local: local, violations: nil}
	for _, declaration := range file.Decls {
		switch d := declaration.(type) {
		case *ast.FuncDecl:
			audit.function(d)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					audit.typeSpec(s)
				case *ast.ValueSpec:
					audit.valueSpec(s)
				}
			}
		}
	}
	return audit.violations, nil
}

// The packages that hold the store or a custody for someone else: the records, and the wiring.
func TestNothingThePackageExportsHandsOnTheCredentialStoreOrACustody(t *testing.T) {
	var violations, checked []string
	for _, directory := range []string{"backend/pkg/plugin", wiringDirectory} {
		entries, err := os.ReadDir(filepath.Join("..", "..", directory))
		require.NoError(t, err)
		for _, entry := range entries {
			name := directory + "/" + entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			source, readErr := os.ReadFile(filepath.Join("..", "..", name))
			require.NoError(t, readErr)
			found, parseErr := doorSurfaceViolations(name, source)
			require.NoError(t, parseErr, name)
			violations = append(violations, found...)
			checked = append(checked, name)
		}
	}

	assert.Contains(t, checked, "backend/pkg/plugin/credential_owed.go", "the audit must read the file that holds the door")
	assert.Contains(t, checked, "backend/pkg/plugin/credential_uninstall.go", "and the one that holds the records")
	assert.Contains(t, checked, wiringDirectory+"/credentials.go", "and the one that wires them")
	for _, violation := range violations {
		t.Error(violation + ": the store is reached only through CredentialRecords.OwnerView, which settles an owed erasure first. " +
			"Do not export a way to the store or to a custody; take what a reader needs from OwnerRecords, or add it there.")
	}
}

// exportedNames lists what a Go file exports: functions, each with the types it returns, types, variables, constants, and the
// methods of exported types.
func exportedNames(name string, source []byte) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var exported []string
	add := func(names ...*ast.Ident) {
		for _, id := range names {
			if id.IsExported() {
				exported = append(exported, id.Name)
			}
		}
	}
	for _, declaration := range file.Decls {
		switch d := declaration.(type) {
		case *ast.FuncDecl:
			if signature := exportedFunction(d); signature != "" {
				exported = append(exported, signature)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				add(specNames(spec)...)
			}
		}
	}
	return exported, nil
}

// exportedFunction is how exportedNames lists a function or a method of an exported type, or is empty.
func exportedFunction(d *ast.FuncDecl) string {
	if !d.Name.IsExported() {
		return ""
	}
	if d.Recv == nil {
		return d.Name.Name + resultTypes(d.Type)
	}
	if receiver := typeName(d.Recv.List[0].Type); ast.IsExported(receiver) {
		return receiver + "." + d.Name.Name
	}
	return ""
}

// resultTypes is a space and the source of each type a function returns.
func resultTypes(function *ast.FuncType) string {
	var results strings.Builder
	if function.Results != nil {
		for _, field := range function.Results.List {
			for range max(1, len(field.Names)) {
				results.WriteString(" " + types.ExprString(field.Type))
			}
		}
	}
	return results.String()
}

// specNames are the names that a type, variable or constant declaration gives.
func specNames(spec ast.Spec) []*ast.Ident {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return []*ast.Ident{s.Name}
	case *ast.ValueSpec:
		return s.Names
	}
	return nil
}

// The audit above reads what a declaration names, not what its type is inferred to be, so the wiring, which holds the store
// and the custody, is also held to what it exports by name. Every file counts, whatever its build constraints say.
func TestTheWiringExportsOnlyItsThreeFunctions(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("..", "..", wiringDirectory))
	require.NoError(t, err)
	var exported []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(filepath.Join("..", "..", wiringDirectory, entry.Name()))
		require.NoError(t, readErr)
		found, parseErr := exportedNames(entry.Name(), source)
		require.NoError(t, parseErr)
		exported = append(exported, found...)
	}
	assert.ElementsMatch(t, []string{
		"DevelopmentInstance bool", "GraphKeys *keyhash.Hasher", "Wire *plugin.CredentialRecords",
	}, exported,
		"%s exports these three, with these results, and no more: what else it holds can open the store or choose a custody", wiringDirectory)
}

// The audit itself: it finds each way that an exported declaration can hand the store on, and nothing that a view hands out.
func TestTheAuditOfWhatThePackageExportsFindsEveryWayToHandOnTheStore(t *testing.T) {
	const imports = `import (
		"github.com/omniviewdev/omniview/internal/credentialstore"
		cs "github.com/omniviewdev/omniview/internal/credentialstore"
		"github.com/omniviewdev/omniview/internal/keycustody"
	)
	`
	for name, c := range map[string]struct {
		source string
		want   []string
	}{
		"a method that returns the store":     {`func (c *C) Store() *credentialstore.Store { return nil }`, []string{"Store mentions credentialstore.Store"}},
		"a function that returns the store":   {`func Open() (*credentialstore.Store, error) { return nil, nil }`, []string{"Open mentions credentialstore.Store"}},
		"the store under another import name": {`func Open() *cs.Store { return nil }`, []string{"Open mentions credentialstore.Store"}},
		"a function that is given a store":    {`func Use(store *credentialstore.Store) {}`, []string{"Use mentions credentialstore.Store"}},
		"a function that returns a custody":   {`func Custody() keycustody.Custody { return nil }`, []string{"Custody mentions keycustody.Custody"}},
		"a function that returns a key":       {`func Key() (keycustody.Key, error) { return keycustody.Key{}, nil }`, []string{"Key mentions keycustody.Key"}},
		"a function that returns the private interface of the store": {
			`func Hold() recordStore { return nil }`, []string{"Hold mentions recordStore"}},
		"an exported field":                   {`type C struct{ Store *credentialstore.Store }`, []string{"C mentions credentialstore.Store"}},
		"an embedded store":                   {`type C struct{ *credentialstore.Store }`, []string{"C mentions credentialstore.Store"}},
		"an embedded private interface":       {`type C struct{ recordStore }`, []string{"C mentions recordStore"}},
		"a field that is a function of one":   {`type C struct{ Open func() *credentialstore.Store }`, []string{"C mentions credentialstore.Store"}},
		"an alias of the store":               {`type S = credentialstore.Store`, []string{"S mentions credentialstore.Store"}},
		"a type that is made of the store":    {`type S credentialstore.Store`, []string{"S mentions credentialstore.Store"}},
		"an interface that returns the store": {`type I interface{ Store() *credentialstore.Store }`, []string{"I mentions credentialstore.Store"}},
		"a variable that holds the store":     {`var Shared *credentialstore.Store`, []string{"Shared mentions credentialstore.Store"}},
		"the constructor returning the store": {
			`func NewCredentialRecords(f func() (*credentialstore.Store, error)) *credentialstore.Store { return nil }`,
			[]string{"NewCredentialRecords mentions credentialstore.Store"}},
		"the constructor returning a source of the store": {
			`func NewCredentialRecords(root int) func() (*credentialstore.Store, error) { return nil }`,
			[]string{"NewCredentialRecords mentions credentialstore.Store"}},
		"what a view hands out": {`func (o *O) Get(ctx int, id string) (credentialstore.Record, error) { return credentialstore.Record{}, nil }
			func (o *O) List(ctx int, kind credentialstore.Kind) ([]credentialstore.Summary, error) { return nil, nil }`, nil},
		"the constructor of the records": {
			`func NewCredentialRecords(root int, storeFor func(ctx int) (*credentialstore.Store, error), custody keycustody.Kind) *C { return nil }`, nil},
		"an unexported field of the store": {`type C struct{ store *credentialstore.Store; custody keycustody.Custody }`, nil},
		"an unexported function":           {`func open() *credentialstore.Store { return nil }`, nil},
		"an unexported type":               {`type held struct{ Store *credentialstore.Store }`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			violations, err := doorSurfaceViolations("x.go", []byte("package p\n"+imports+c.source))

			require.NoError(t, err)
			want := make([]string, 0, len(c.want))
			for _, w := range c.want {
				want = append(want, "x.go: "+w)
			}
			assert.ElementsMatch(t, want, violations)
		})
	}
}
