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

// callerOfKind is a caller of the kind with the facts the rules ask of it: the plugin p1 for a plugin's UI and a plugin, the session of an agent, and the grant of
// the connection a of p1 for an automation. A kind that is exported and is not made here fails the test that walks the kinds: it has no row of facts either.
func callerOfKind(t *testing.T, kind invocation.Kind) invocation.Principal {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil).Principal()
	switch kind {
	case invocation.KindHost, invocation.KindWindow:
		return invocation.NewScope(kind).Principal()
	case invocation.KindPluginUI:
		return invocation.ForPluginUI("p1", window).Principal()
	case invocation.KindPlugin:
		return invocation.ForPlugin("p1").Principal()
	case invocation.KindAgent:
		return invocation.ForAgent("session-1").Principal()
	case invocation.KindAutomation:
		return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "a")).Principal()
	}
	require.Failf(t, "a kind that this table cannot make", "kind %q: add it to callerOfKind with the facts its rule asks", kind)
	return invocation.Principal{}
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
// default that a new kind falls into by being absent. The row says too whether the kind reads what the host records of itself.
func TestEveryCallerKindHasARow(t *testing.T) {
	agents := allowOnly{{"p1", "a"}: true, {"p2", "c"}: true}
	everything := probes()
	rows := map[invocation.Kind]struct {
		denied bool
		reads  []Key
		// host says that the kind reads the host's own source.
		host bool
	}{
		invocation.KindHost:       {denied: false, reads: everything, host: true},
		invocation.KindWindow:     {denied: false, reads: everything, host: true},
		invocation.KindPluginUI:   {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}, host: false},
		invocation.KindPlugin:     {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}, host: false},
		invocation.KindAgent:      {denied: false, reads: []Key{{"p1", "a"}, {"p2", "c"}}, host: false},
		invocation.KindAutomation: {denied: false, reads: []Key{{"p1", "a"}}, host: false},
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		row, found := rows[kind]
		require.True(t, found, "kind %q has no row: give it a rule in rules.go and a row in this table", kind)
		permit, err := ruleOf(callerOfKind(t, kind), agents)
		if row.denied {
			require.ErrorIs(t, err, ErrDenied, "kind %q", kind)
			continue
		}
		require.NoError(t, err, "kind %q", kind)
		require.Equal(t, row.reads, permitted(permit), "kind %q", kind)
		require.Equal(t, row.host, permit.permits(HostKey()), "kind %q", kind)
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
	for _, kind := range []invocation.Kind{"", "Host", "window ", "root", "automation/grant"} {
		require.Equal(t, readsNothing, extentOf(kind), "kind %q", kind)
	}
	_, err := ruleOf(invocation.Principal{}, allowOnly{{"p1", "a"}: true})
	require.ErrorIs(t, err, ErrDenied, "a principal that holds no kind")
}

func TestAPluginThatHasNoNameReadsNoConnectionAtAll(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil).Principal()
	for _, caller := range []invocation.Principal{invocation.ForPlugin("").Principal(), invocation.ForPluginUI("", window).Principal()} {
		permit, err := ruleOf(caller, allowOnly{})
		require.NoError(t, err)
		require.False(t, permit.permits(Key{Plugin: "", Connection: "a"}), "kind %q", caller.Kind())
		require.False(t, permit.permits(Key{Plugin: "p1", Connection: "a"}), "kind %q", caller.Kind())
	}
}

// A grant is for one connection: it reads that one among the probes, and neither another connection of its plugin, nor the same name of another plugin, nor
// what the policy for agents allows, which the grant is given no part of.
func TestAnAutomationReadsTheConnectionOfItsGrantAndNoOther(t *testing.T) {
	agents := allowOnly{{"p1", "a"}: true, {"p1", "b"}: true, {"p2", "c"}: true}
	for _, tc := range []struct {
		name  string
		grant Key
		reads []Key
	}{
		{name: "a connection among the probes", grant: Key{"p1", "a"}, reads: []Key{{"p1", "a"}}},
		{name: "another connection of the same plugin", grant: Key{"p1", "b"}, reads: []Key{{"p1", "b"}}},
		{name: "the name of a probe's connection under another plugin", grant: Key{"p2", "a"}, reads: nil},
		{name: "a connection that no probe names", grant: Key{"p9", "z"}, reads: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := invocation.NewGrantHandle("grant-0001", tc.grant.Plugin, tc.grant.Connection)
			permit, err := ruleOf(invocation.ForAutomation(grant).Principal(), agents)
			require.NoError(t, err, "an automation always has a rule: its grant")
			require.Equal(t, tc.reads, permitted(permit))
		})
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

func TestAnAgentWithNoPolicyIsDenied(t *testing.T) {
	_, err := ruleOf(invocation.ForAgent("session-1").Principal(), nil)
	require.ErrorIs(t, err, ErrDenied)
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
