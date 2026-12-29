package writegate_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	hostModule = "github.com/omniviewdev/omniview"
	sdkModule  = "github.com/omniviewdev/plugin-sdk"
)

// use is one place where the host's code names a method that hands something to a plugin: a call of it, or the method taken as a value.
type use struct {
	// method is the method as its interface or type declares it: "pkg/resource/v2.Mutator.Mutate" for the SDK's, "host backend/pkg/actions.Host.Admit" for the host's own.
	method, name string
	sdk          bool
	// concrete says that it is a method of a type of the host's own, and of no interface.
	concrete bool
	// speaksSDK says that a type of the SDK is among what the method takes and answers, as in an interface of the host's that a plugin's client stands behind.
	speaksSDK bool
	// in is the file and the function around it, and fn that function.
	in, at string
	fn     *ast.FuncDecl
	pos    token.Pos
	info   *types.Info
}

type listedPackage struct {
	ImportPath string            `json:"ImportPath"`
	Dir        string            `json:"Dir"`
	Export     string            `json:"Export"`
	GoFiles    []string          `json:"GoFiles"`
	CgoFiles   []string          `json:"CgoFiles"`
	ImportMap  map[string]string `json:"ImportMap"`
	DepOnly    bool              `json:"DepOnly"`
}

// host is the source of the host, and the compiled export of everything that it is built from.
type host struct {
	root     string
	packages []listedPackage
	exports  map[string]string
	// asked is the names of the methods by which the SDK asks a plugin.
	asked map[string]bool
}

//nolint:gochecknoglobals // The tests of this package read the host once.
var (
	readOnce sync.Once
	readHost *host
)

func loadHost(t *testing.T) *host {
	t.Helper()
	readOnce.Do(func() { readHost = listHost(t) })
	require.NotNil(t, readHost, "the host could not be read, as another test says")
	return readHost
}

// listHost lists the packages of the host as this platform builds them. The build cache has their exports once the host was built.
func listHost(t *testing.T) *host {
	t.Helper()
	root, err := filepath.Abs("../../..")
	require.NoError(t, err)
	// The go command answers the directories without the links on the way.
	root, err = filepath.EvalSymlinks(root)
	require.NoError(t, err)
	list := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,CgoFiles,ImportMap,DepOnly", ".", "./backend/...", "./internal/...")
	list.Dir = root
	list.Env = append(os.Environ(), "GOWORK=off")
	var stderr bytes.Buffer
	list.Stderr = &stderr
	out, err := list.Output()
	require.NoError(t, err, stderr.String())
	h := &host{root: root, packages: nil, exports: map[string]string{}, asked: nil}
	for decoder := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listedPackage
		if err = decoder.Decode(&p); errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		h.exports[p.ImportPath] = p.Export
		if !p.DepOnly {
			h.packages = append(h.packages, p)
		}
	}
	h.asked = sdkMethods(t, h.exports)
	return h
}

// fixture is a directory of testdata as a package of the host.
func (h *host) fixture(t *testing.T, name string) *listedPackage {
	t.Helper()
	dir := filepath.Join(h.root, "backend/pkg/writegate/testdata", name)
	return &listedPackage{ImportPath: hostModule + "/backend/pkg/writegate/testdata/" + name, Dir: dir, Export: "", GoFiles: []string{name + ".go"}, CgoFiles: nil, ImportMap: nil, DepOnly: false}
}

// uses type-checks every package of the host from its source, and answers each use of a method that takes a context.
func (h *host) uses(t *testing.T) []use {
	t.Helper()
	found := make([][]use, len(h.packages))
	var next atomic.Int64
	var running sync.WaitGroup
	for range min(8, runtime.GOMAXPROCS(0)) {
		running.Go(func() {
			r := h.reader()
			for i := next.Add(1) - 1; i < int64(len(h.packages)); i = next.Add(1) - 1 {
				found[i] = r.usesOf(t, &h.packages[i])
			}
		})
	}
	running.Wait()
	return slices.Concat(found...)
}

// reader type-checks packages one after another. It reads what they import once.
type reader struct {
	host    *host
	files   *token.FileSet
	imports types.Importer
}

func (h *host) reader() *reader {
	files := token.NewFileSet()
	return &reader{host: h, files: files, imports: importer.ForCompiler(files, "gc", func(path string) (io.ReadCloser, error) { return os.Open(h.exports[path]) })}
}

// mapped is an importer for a package that knows some of its imports by another path.
type mapped struct {
	paths map[string]string
	types.Importer
}

func (m mapped) Import(path string) (*types.Package, error) {
	if other, ok := m.paths[path]; ok {
		path = other
	}
	return m.Importer.Import(path)
}

// sdkMethods is the names of every exported method of the SDK, of an interface or of a type, that takes a context: what a plugin can be asked.
func sdkMethods(t *testing.T, exports map[string]string) map[string]bool {
	t.Helper()
	packages := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	names := map[string]bool{}
	for path := range exports {
		if !speaksToPlugins(path) {
			continue
		}
		pkg, err := packages.Import(path)
		require.NoError(t, err, path)
		for _, name := range pkg.Scope().Names() {
			typ, ok := pkg.Scope().Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			receiver := typ.Type()
			if !types.IsInterface(receiver) {
				receiver = types.NewPointer(receiver)
			}
			methods := types.NewMethodSet(receiver)
			for i := range methods.Len() {
				if method, isMethod := methods.At(i).Obj().(*types.Func); isMethod && method.Exported() && takesContext(method) {
					names[method.Name()] = true
				}
			}
		}
	}
	return names
}

// speaksToPlugins says that a package is of the SDK, and none of its [aids].
func speaksToPlugins(path string) bool {
	below, isSDK := strings.CutPrefix(path, sdkModule+"/")
	return isSDK && !slices.ContainsFunc(aids, func(aid string) bool { return strings.HasPrefix(below+".", aid) || strings.HasPrefix(below+"/", aid) })
}

func speaksSDK(method *types.Func) bool {
	signature := method.Signature()
	for _, tuple := range []*types.Tuple{signature.Params(), signature.Results()} {
		for i := range tuple.Len() {
			if name := tuple.At(i).Type().String(); strings.Contains(name, sdkModule) && !strings.HasSuffix(name, "/pkg/types.PluginContext") {
				return true
			}
		}
	}
	return false
}

func (r *reader) usesOf(t *testing.T, p *listedPackage) []use {
	parsed := make([]*ast.File, 0, len(p.GoFiles)+len(p.CgoFiles))
	for _, name := range slices.Concat(p.GoFiles, p.CgoFiles) {
		file, err := parser.ParseFile(r.files, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return nil
		}
		r.host.dropBodies(file)
		parsed = append(parsed, file)
	}
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}}
	var broken error
	config := types.Config{FakeImportC: true, Importer: mapped{p.ImportMap, r.imports}, Error: func(err error) {
		// An import that only a dropped body used is a soft error.
		if problem, ok := errors.AsType[types.Error](err); broken == nil && (!ok || !problem.Soft) {
			broken = err
		}
	}}
	if _, _ = config.Check(p.ImportPath, r.files, parsed, info); broken != nil {
		t.Errorf("%s does not type-check here: %v", p.ImportPath, broken)
		return nil
	}
	var found []use
	for _, file := range parsed {
		for _, declaration := range file.Decls {
			ast.Inspect(declaration, func(node ast.Node) bool {
				if selector, ok := node.(*ast.SelectorExpr); ok {
					if one, asks := useOf(r.host.root, r.files, declaration, selector, info); asks {
						found = append(found, one)
					}
				}
				return true
			})
		}
	}
	return found
}

// dropBodies leaves out each function that names no method by which a plugin is asked: there is no use in it, and most of the time goes into checking them.
func (h *host) dropBodies(file *ast.File) {
	for _, declaration := range file.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		asks := false
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			if selector, isSelector := node.(*ast.SelectorExpr); isSelector {
				asks = asks || h.asked[selector.Sel.Name]
			}
			return !asks
		})
		if !asks {
			fn.Body = nil
		}
	}
}

// useOf answers the use that a selector in a declaration is, if what it names is a method that can ask a plugin.
func useOf(root string, files *token.FileSet, declaration ast.Decl, selector *ast.SelectorExpr, info *types.Info) (use, bool) {
	method, ok := info.Uses[selector.Sel].(*types.Func)
	if !ok || !takesContext(method) {
		return use{}, false
	}
	owner, concrete := receiverOf(method)
	if owner == "" {
		return use{}, false
	}
	position := files.Position(selector.Sel.Pos())
	at, _ := filepath.Rel(root, position.Filename)
	fn, _ := declaration.(*ast.FuncDecl)
	around := "package"
	if fn != nil {
		around = fn.Name.Name
	}
	path := ""
	if method.Pkg() != nil {
		path = method.Pkg().Path()
	}
	return use{
		method: strings.TrimPrefix(strings.TrimPrefix(path, sdkModule+"/"), hostModule+"/") + "." + owner + "." + method.Name(), name: method.Name(),
		sdk: strings.HasPrefix(path, sdkModule), concrete: concrete, speaksSDK: speaksSDK(method),
		in: filepath.ToSlash(at) + " " + around, at: fmt.Sprintf("%s:%d", filepath.ToSlash(at), position.Line), fn: fn, pos: selector.Pos(), info: info,
	}, true
}

// takesContext says that a method is given the context of a call first: the SDK's own, or the plugin context that carries one.
func takesContext(method *types.Func) bool {
	parameters := method.Signature().Params()
	if parameters.Len() == 0 {
		return false
	}
	first := parameters.At(0).Type().String()
	return first == "context.Context" || strings.HasSuffix(first, "/pkg/types.PluginContext")
}

// receiverOf is the name of the interface or the type that declares the method, and whether it is a type of the host's own. It is empty for a function and for a method of neither the host nor the SDK
// that no interface declares.
func receiverOf(method *types.Func) (string, bool) {
	receiver := method.Signature().Recv()
	if receiver == nil {
		return "", false
	}
	typ := receiver.Type()
	if pointer, ok := typ.(*types.Pointer); ok {
		typ = pointer.Elem()
	}
	name := "interface"
	if named, ok := typ.(*types.Named); ok {
		name = named.Obj().Name()
	}
	path := ""
	if method.Pkg() != nil {
		path = method.Pkg().Path()
	}
	switch {
	case types.IsInterface(typ), strings.HasPrefix(path, sdkModule):
		return name, false
	case strings.HasPrefix(path, hostModule):
		return name, true
	}
	return "", false
}
