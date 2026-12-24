package apperror

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// raised is a code that a file raises, and where.
type raised struct {
	code string
	at   token.Position
}

// raisedCodes is every code that the files of the packages under root give an error of a resource or a state of a view: the first argument of NewError and NewStateError, where it is
// a string or a constant of the package. A code that is a variable there was raised, and is found, somewhere else.
func raisedCodes(t *testing.T, root string) []raised {
	t.Helper()
	files := token.NewFileSet()
	packages := make(map[string][]*ast.File)
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], file)
		return nil
	}))
	var out []raised
	for _, sources := range packages {
		constants := stringConstants(sources)
		for _, file := range sources {
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 || !raises(call.Fun) {
					return true
				}
				if code, known := stringOf(call.Args[0], constants); known {
					out = append(out, raised{code: code, at: files.Position(call.Pos())})
				}
				return true
			})
		}
	}
	return out
}

func raises(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name == "NewStateError"
	case *ast.SelectorExpr:
		from, ok := f.X.(*ast.Ident)
		return ok && (f.Sel.Name == "NewStateError" || f.Sel.Name == "NewError" && (from.Name == "resourcev2" || from.Name == "resource"))
	}
	return false
}

// stringConstants is each name that the files give a string, by the string.
func stringConstants(sources []*ast.File) map[string]string {
	out := make(map[string]string)
	for _, file := range sources {
		ast.Inspect(file, func(node ast.Node) bool {
			if spec, ok := node.(*ast.ValueSpec); ok {
				for i := range min(len(spec.Names), len(spec.Values)) {
					if value, known := stringOf(spec.Values[i], nil); known {
						out[spec.Names[i].Name] = value
					}
				}
			}
			return true
		})
	}
	return out
}

func stringOf(expr ast.Expr, constants map[string]string) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		value, err := strconv.Unquote(e.Value)
		return value, e.Kind == token.STRING && err == nil
	case *ast.Ident:
		value, ok := constants[e.Name]
		return value, ok
	}
	return "", false
}

func TestEveryCodeThatTheHostRaisesHasAClass(t *testing.T) {
	codes := raisedCodes(t, "..")
	require.NotEmpty(t, codes)
	for _, r := range codes {
		assert.Contains(t, classes, r.code, "%s raises a code that has no class: say what it asks of whoever meets it in classes (class.go)", r.at)
	}
}

func TestAHostThatIsAtALimitOfWhatItDoesAtOnceSaysNothingOfTheRequest(t *testing.T) {
	limit := resource.NewError("RESOURCE_LIMIT", "Source interest limit reached.")
	tooLarge := requireResource(t, ForResource(limit, "req-1"))
	assert.Equal(t, ClassInvalid, tooLarge.Class)
	assert.Equal(t, "correctRequest", tooLarge.Recovery)

	busy := requireResource(t, ForResource(Busy(limit), "req-1"))
	assert.Equal(t, "RESOURCE_LIMIT", busy.Code)
	assert.Equal(t, ClassBusy, busy.Class)
	assert.Equal(t, "none", busy.Recovery, "no change of the request makes room")
}

func TestABusyErrorSaysSoHoweverItIsTold(t *testing.T) {
	busy := Busy(resource.NewError("RESOURCE_LIMIT", "Window view limit reached."))
	assert.JSONEq(t, `{"code":"RESOURCE_LIMIT","class":"busy","title":"","message":"Window view limit reached."}`, busy.Error())
	assert.Equal(t, "sockets are full", Busy(errors.New("sockets are full")).Error())
}

func TestACodeThatTheHostDoesNotKnowIsAnInternalFailure(t *testing.T) {
	assert.Equal(t, ClassInternal, ClassOf("A_CODE_OF_TOMORROW"))
}

func requireResource(t *testing.T, err error) *AppError {
	t.Helper()
	var app *AppError
	require.ErrorAs(t, err, &app)
	return app
}
