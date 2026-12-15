package access

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// exportedKinds reads the Kind constants out of the sources of the invocation package, so that a kind added there is
// seen by the tables below whether or not anybody told them. It maps the name of each constant to its kind.
func exportedKinds(t *testing.T) map[string]invocation.Kind {
	t.Helper()
	dir := filepath.Join("..", "invocation")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	kinds := map[string]invocation.Kind{}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		require.NoError(t, parseErr)
		for constant, kind := range kindConstants(file) {
			kinds[constant] = kind
		}
	}
	return kinds
}

// kindConstants returns the exported constants of type Kind that a file declares, written as `Name Kind = "x"` or as
// `Name = Kind("x")`.
func kindConstants(file *ast.File) map[string]invocation.Kind {
	kinds := map[string]invocation.Kind{}
	for _, decl := range file.Decls {
		block, isDecl := decl.(*ast.GenDecl)
		if !isDecl || block.Tok != token.CONST {
			continue
		}
		for _, spec := range block.Specs {
			value, isValue := spec.(*ast.ValueSpec)
			if !isValue {
				continue
			}
			for index, name := range value.Names {
				if text, found := kindLiteral(value, index); found && name.IsExported() {
					kinds[name.Name] = invocation.Kind(text)
				}
			}
		}
	}
	return kinds
}

func kindLiteral(value *ast.ValueSpec, index int) (string, bool) {
	if index >= len(value.Values) {
		return "", false
	}
	expr := value.Values[index]
	typed := named(value.Type, "Kind")
	if call, isCall := expr.(*ast.CallExpr); isCall && len(call.Args) == 1 && named(call.Fun, "Kind") {
		typed, expr = true, call.Args[0]
	}
	literal, isLiteral := expr.(*ast.BasicLit)
	if !typed || !isLiteral || literal.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(literal.Value)
	return text, err == nil
}

func named(expr ast.Expr, name string) bool {
	ident, isIdent := expr.(*ast.Ident)
	return isIdent && ident.Name == name
}

// kindsOf returns every kind the invocation package exports, once each and sorted.
func kindsOf(t *testing.T) []invocation.Kind {
	t.Helper()
	exported := exportedKinds(t)
	require.NotEmpty(t, exported, "the kinds were not found in the invocation package")
	kinds := make([]invocation.Kind, 0, len(exported))
	for _, kind := range exported {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

type allowOnly map[Key]bool

func (a allowOnly) Reads(plugin, connection string) bool {
	return a[Key{Plugin: plugin, Connection: connection}]
}

// probes are the connections the rules are asked about: two of one plugin, one of another and one that the agents'
// policy does not allow.
func probes() []Key {
	return []Key{{"p1", "a"}, {"p1", "b"}, {"p2", "c"}, {"p3", "d"}}
}

func permitted(permit rule) []Key {
	var keys []Key
	for _, key := range probes() {
		if permit.permits(key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// Every kind that the invocation package exports has one explicit answer here. A kind that is added there fails this test
// until it has a row, and the row says what it reads: nothing is the answer of a kind that has no rule, and it is never a
// default that a new kind falls into by being absent.
func TestEveryCallerKindHasARow(t *testing.T) {
	agents := allowOnly{{"p1", "a"}: true, {"p2", "c"}: true}
	everything := probes()
	rows := map[invocation.Kind]struct {
		denied bool
		reads  []Key
	}{
		invocation.KindHost:       {denied: false, reads: everything},
		invocation.KindWindow:     {denied: false, reads: everything},
		invocation.KindPluginUI:   {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}},
		invocation.KindPlugin:     {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}},
		invocation.KindAgent:      {denied: false, reads: []Key{{"p1", "a"}, {"p2", "c"}}},
		invocation.KindAutomation: {denied: true, reads: nil},
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		row, found := rows[kind]
		require.True(t, found, "kind %q has no row: give it a rule in rules.go and a row in this table", kind)
		permit, err := ruleOf(kind, "p1", agents)
		if row.denied {
			require.ErrorIs(t, err, ErrDenied, "kind %q", kind)
			continue
		}
		require.NoError(t, err, "kind %q", kind)
		require.Equal(t, row.reads, permitted(permit), "kind %q", kind)
	}
	for kind := range rows {
		require.Contains(t, declared, kind, "the row of %q is for a kind the invocation package does not export", kind)
	}
}

// The tables above are only as good as the list of kinds they walk, so the list is held to what a source declares.
func TestAKindDeclaredInASourceIsFound(t *testing.T) {
	source := `package invocation

const (
	KindHost Kind = "host"
	KindNew       = Kind("brand-new")
	kindHidden Kind = "hidden"
	Limit          = 5
	Name   string  = "text"
)`
	file, err := parser.ParseFile(token.NewFileSet(), "synthetic.go", source, 0)
	require.NoError(t, err)

	require.Equal(t, map[string]invocation.Kind{"KindHost": "host", "KindNew": "brand-new"}, kindConstants(file))
}

func TestAKindThatIsNotOneOfTheDeclaredReadsNothing(t *testing.T) {
	agents := allowOnly{{"p1", "a"}: true}
	for _, kind := range []invocation.Kind{"", "Host", "window ", "root", "automation/grant"} {
		_, err := ruleOf(kind, "p1", agents)
		require.ErrorIs(t, err, ErrDenied, "kind %q", kind)
	}
}

func TestAPluginThatHasNoNameReadsNoConnectionAtAll(t *testing.T) {
	for _, kind := range []invocation.Kind{invocation.KindPlugin, invocation.KindPluginUI} {
		permit, err := ruleOf(kind, "", allowOnly{})
		require.NoError(t, err)
		require.False(t, permit.permits(Key{Plugin: "", Connection: "a"}), "kind %q", kind)
		require.False(t, permit.permits(Key{Plugin: "p1", Connection: "a"}), "kind %q", kind)
	}
}

func TestTheCountKeepsNothingForAPrincipalThatRunsNoCall(t *testing.T) {
	calls := NewCalls(nil)
	principal := invocation.ForAgent("session-1").Principal()
	release, err := calls.Take(t.Context(), principal, nil)
	require.NoError(t, err)
	require.Len(t, calls.running, 1)

	release()

	require.Empty(t, calls.running)
}

func TestAnAgentWithNoPolicyReadsNothing(t *testing.T) {
	permit, err := ruleOf(invocation.KindAgent, "", nil)
	require.NoError(t, err)
	require.Empty(t, permitted(permit))
}

// A kind has a limit on the calls it runs at once, or none, and the limits are the table of the decision: a window keeps
// half of the pool, nobody else holds more than a quarter of it, and a kind that has no limit runs nothing.
func TestEveryCallerKindHasACallLimit(t *testing.T) {
	limits := map[invocation.Kind]int{
		invocation.KindHost:       16,
		invocation.KindWindow:     8,
		invocation.KindPluginUI:   4,
		invocation.KindPlugin:     4,
		invocation.KindAgent:      2,
		invocation.KindAutomation: 2,
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		limit, found := limits[kind]
		require.True(t, found, "kind %q has no call limit: give it one in limits.go and a row in this table", kind)
		require.Equal(t, limit, CallLimit(kind), "kind %q", kind)
	}
	for kind := range limits {
		require.Contains(t, declared, kind, "the limit of %q is for a kind the invocation package does not export", kind)
	}
	require.Equal(t, CallPool, CallLimit(invocation.KindHost), "the host may hold the whole pool")
	for _, kind := range []invocation.Kind{"", "Host", "root"} {
		require.Zero(t, CallLimit(kind), "kind %q", kind)
	}
}
