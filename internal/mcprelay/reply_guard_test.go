package mcprelay

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// A reply is built in one place. No code of the package makes a block of content for an agent except the reply path (reply.go), the host's own sentences (errorResult), the message of a prompt
// whose text a provider wrote and the relay quotes as data (promptResult) and the instructions. The guard type-checks the package against the real go-sdk, so that it finds a value of any type
// that implements mcp.Content however it is written: through an alias or a dot import, as a variable, with new or as a composite literal.

const sdkMCPPath = "github.com/modelcontextprotocol/go-sdk/mcp"

// sdkImporter reads the go-sdk from its source and gives every other package an empty stand-in. The guard needs the types of the SDK and nothing of the host's own packages: what it checks is
// the type of an expression, and an expression that uses a stand-in is untyped and is not a block of content.
type sdkImporter struct {
	source types.ImporterFrom
	dir    string
	cache  map[string]*types.Package
}

// sharedSDK is the one importer of the suite: the SDK is read from source once, and every check is made against the same package, so that the types of one check are the types of the next.
var sharedSDK = sync.OnceValue(func() *sdkImporter { //nolint:gochecknoglobals // the one place where the suite reads the SDK from source, once.
	source, ok := importer.ForCompiler(token.NewFileSet(), "source", nil).(types.ImporterFrom)
	if !ok {
		panic("the source importer reads a package from a directory")
	}
	return &sdkImporter{source: source, dir: ".", cache: map[string]*types.Package{}}
})

func (s *sdkImporter) Import(path string) (*types.Package, error) {
	return s.ImportFrom(path, s.dir, 0)
}

func (s *sdkImporter) ImportFrom(path, dir string, mode types.ImportMode) (*types.Package, error) {
	if cached, ok := s.cache[path]; ok {
		return cached, nil
	}
	var pkg *types.Package
	if strings.HasPrefix(path, sdkMCPPath) {
		var err error
		if pkg, err = s.source.ImportFrom(path, dir, mode); err != nil {
			return nil, err
		}
	} else {
		pkg = types.NewPackage(path, filepath.Base(path))
		pkg.MarkComplete()
	}
	s.cache[path] = pkg
	return pkg, nil
}

// contentBuilders is where the files build a value of a type that implements mcp.Content, outside allowed. A file is its name and its source; allowed says whether a function of a file may.
func contentBuilders(t testing.TB, files map[string]string, allowed func(file, function string) bool) []string {
	t.Helper()
	fset, names, parsed, info, isContent := typedFiles(t, files)
	var found []string
	for i, file := range parsed {
		for _, declaration := range file.Decls {
			name := ""
			function, isFunction := declaration.(*ast.FuncDecl)
			if isFunction {
				name = function.Name.Name
			}
			if allowed(names[i], name) {
				continue
			}
			found = append(found, buildsIn(declaration, names[i]+":"+name, fset, info, isContent)...)
			if isFunction {
				found = append(found, contentResults(function, names[i]+":"+name, fset, info, isContent)...)
			}
		}
	}
	return found
}

// contentResults is where a function answers a block of content, or a list of them.
func contentResults(function *ast.FuncDecl, where string, fset *token.FileSet, info *types.Info, isContent func(types.Type) bool) []string {
	var found []string
	if function.Type.Results == nil {
		return nil
	}
	for _, result := range function.Type.Results.List {
		if isContent(info.TypeOf(result.Type)) {
			found = append(found, fmt.Sprintf("%s: a result of a type of content at %s", where, fset.Position(result.Pos())))
		}
	}
	return found
}

// buildsIn is where a declaration builds a value that isContent says is a block of content.
func buildsIn(declaration ast.Decl, where string, fset *token.FileSet, info *types.Info, isContent func(types.Type) bool) []string {
	var found []string
	ast.Inspect(declaration, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CompositeLit:
			if isContent(info.TypeOf(n)) {
				found = append(found, fmt.Sprintf("%s: a composite literal at %s", where, fset.Position(n.Pos())))
			}
		case *ast.CallExpr:
			if function, ok := n.Fun.(*ast.Ident); ok && function.Name == "new" && isContent(info.TypeOf(n)) {
				found = append(found, fmt.Sprintf("%s: new at %s", where, fset.Position(n.Pos())))
			} else if isContent(info.TypeOf(n)) && !isTypeExpression(info, n.Fun) {
				found = append(found, fmt.Sprintf("%s: a call that answers a block of content at %s", where, fset.Position(n.Pos())))
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				if object := info.Defs[id]; object != nil && isContent(object.Type()) {
					found = append(found, fmt.Sprintf("%s: a variable %s at %s", where, id.Name, fset.Position(id.Pos())))
				}
			}
		}
		return true
	})
	return found
}

// isTypeExpression says whether e names a type, so that a call of it is a conversion.
func isTypeExpression(info *types.Info, e ast.Expr) bool {
	return info.Types[e].IsType()
}

// typedFiles parses the files and checks them against the SDK. It answers the files in order, their names, what the checker knew, and the test of a type: is it a block of content.
func typedFiles(t testing.TB, files map[string]string) (*token.FileSet, []string, []*ast.File, *types.Info, func(types.Type) bool) {
	t.Helper()
	fset := token.NewFileSet()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	parsed := make([]*ast.File, 0, len(names))
	for _, name := range names {
		file, err := parser.ParseFile(fset, name, files[name], parser.SkipObjectResolution)
		require.NoError(t, err)
		parsed = append(parsed, file)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}}
	imports := sharedSDK()
	config := types.Config{Importer: imports, Error: func(error) {}, FakeImportC: true}
	pkg, _ := config.Check("mcprelay", fset, parsed, info) // errors are the stand-ins' and are not read: what is typed is typed
	require.NotNil(t, pkg)
	sdk, err := imports.Import(sdkMCPPath) // the one package that the files were checked against: its types are the types of the files
	require.NoError(t, err)
	content, isInterface := sdk.Scope().Lookup("Content").Type().Underlying().(*types.Interface)
	require.True(t, isInterface, "mcp.Content is an interface")

	isContent := func(typ types.Type) bool {
		if typ == nil {
			return false
		}
		typ = types.Unalias(typ)
		if slice, ok := typ.(*types.Slice); ok {
			typ = types.Unalias(slice.Elem()) // a list of blocks is built where its blocks are
		}
		if pointer, ok := typ.(*types.Pointer); ok {
			typ = types.Unalias(pointer.Elem())
		}
		// The interface itself counts: a value that is typed as mcp.Content, a helper that returns one, a list of them, is a block built by something, and the guard asks where.
		// A type of a stand-in package is not known to have a method, and a struct that embeds one is not known to have the SDK's: only the SDK's own types, and a type of the package that embeds one, count.
		return implementsContent(typ, content, true)
	}
	return fset, names, parsed, info, isContent
}

// implementsContent says whether typ is a type of the SDK that implements content, or a struct that embeds one. A struct is read through its direct embeddings only.
func implementsContent(typ types.Type, content *types.Interface, direct bool) bool {
	typ = types.Unalias(typ)
	if pointer, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(pointer.Elem())
	}
	if named, ok := typ.(*types.Named); ok && named.Obj().Pkg() != nil && strings.HasPrefix(named.Obj().Pkg().Path(), sdkMCPPath) {
		return types.Implements(types.NewPointer(typ), content) || types.Implements(typ, content)
	}
	if !direct {
		return false
	}
	structure, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for field := range structure.Fields() {
		if field.Embedded() && implementsContent(field.Type(), content, false) {
			return true
		}
	}
	return false
}

func replyPathMay(file, function string) bool {
	switch {
	case file == "reply.go" || file == "reply_schema.go":
		return true
	case file == "server.go" && function == "errorResult":
		return true
	case file == "prompts.go" && function == "promptResult":
		return true
	default:
		return strings.HasPrefix(file, "instructions")
	}
}

func TestNoReplyIsBuiltOutsideTheReplyPath(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	sources := map[string]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		sources[file] = string(source)
	}
	require.Contains(t, sources, "reply.go")
	require.Empty(t, contentBuilders(t, sources, replyPathMay), "a block of content for an agent is built outside the reply path: use reply.go")
	require.NotEmpty(t, contentBuilders(t, sources, func(string, string) bool { return false }), "the guard finds the blocks that the reply path builds: it would find nothing if it could not read the SDK")
}

// The guard finds a block however it is written, and lets the allowed functions be.
func TestTheGuardFindsABlockWhateverItsSpelling(t *testing.T) {
	const header = "package p\n\n"
	for name, source := range map[string]string{
		"a literal":                           header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return &mcp.TextContent{Text: \"x\"} }\n",
		"a value literal":                     header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return mcp.TextContent{Text: \"x\"} }\n",
		"new":                                 header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return new(mcp.TextContent) }\n",
		"a variable":                          header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { var b mcp.TextContent; return &b }\n",
		"an import alias":                     header + "import m \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return &m.TextContent{} }\n",
		"a dot import":                        header + "import . \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return &TextContent{} }\n",
		"a type alias":                        header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\ntype text = mcp.TextContent\nfunc f() any { return &text{} }\n",
		"a package level var":                 header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nvar block = mcp.TextContent{}\n",
		"an image":                            header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return &mcp.ImageContent{} }\n",
		"an embedded resource":                header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return &mcp.EmbeddedResource{} }\n",
		"a helper that returns the interface": header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc helper() mcp.Content { return nil }\n",
		"a call of such a helper":             header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f(g func() mcp.Content) any { return g() }\n",
		"a variable of the interface":         header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nvar c mcp.Content\n",
		"a slice of the interface":            header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() any { return []mcp.Content{nil} }\n",
	} {
		found := contentBuilders(t, map[string]string{"x.go": source}, func(string, string) bool { return false })
		require.NotEmpty(t, found, name)
	}
	allowed := header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc errorResult() any { return &mcp.TextContent{} }\nfunc other() any { return &mcp.CallToolResult{} }\n"
	require.Empty(t, contentBuilders(t, map[string]string{"server.go": allowed}, replyPathMay), "an allowed function and a result that is not a block")
	require.Empty(t, contentBuilders(t, map[string]string{"x.go": header + "import \"github.com/modelcontextprotocol/go-sdk/mcp\"\nfunc f() *mcp.CallToolResult { return &mcp.CallToolResult{IsError: true} }\n"},
		func(string, string) bool { return false }))
}
