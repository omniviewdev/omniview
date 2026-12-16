package invocation

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// declaredKinds reads the Kind constants out of the package's own sources, so that a kind added or removed is seen
// whether or not Valid and the tests below were told about it.
func declaredKinds(t *testing.T) map[string]Kind {
	t.Helper()
	kinds := map[string]Kind{}
	for _, file := range sourceFiles(t) {
		maps.Copy(kinds, constantsOfKind(file))
	}
	return kinds
}

// sourceFiles parses the sources of the package, not its tests.
func sourceFiles(t *testing.T) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, parseErr)
		files = append(files, file)
	}
	return files
}

// constantsOfKind returns the constants of type Kind that a file declares, by name.
func constantsOfKind(file *ast.File) map[string]Kind {
	kinds := map[string]Kind{}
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
				if text, found := kindLiteral(value, index); found {
					kinds[name.Name] = Kind(text)
				}
			}
		}
	}
	return kinds
}

// kindLiteral returns the string a constant of type Kind is declared with, written as `Name Kind = "x"` or as `Name = Kind("x")`.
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

// named reports whether expr is the identifier name.
func named(expr ast.Expr, name string) bool {
	ident, isIdent := expr.(*ast.Ident)
	return isIdent && ident.Name == name
}

func TestThereAreExactlySixKinds(t *testing.T) {
	require.Equal(t, map[string]Kind{
		"KindHost":       "host",
		"KindWindow":     "window",
		"KindPluginUI":   "plugin-ui",
		"KindPlugin":     "plugin",
		"KindAgent":      "agent",
		"KindAutomation": "automation",
	}, declaredKinds(t))
}

func TestOnlyTheDeclaredKindsAreValid(t *testing.T) {
	for name, kind := range declaredKinds(t) {
		require.True(t, kind.Valid(), name)
	}
	for _, text := range []string{"", "Host", "window ", "pluginui", "automation/grant"} {
		require.False(t, Kind(text).Valid(), "%q", text)
	}
}

// facts is a principal with its owner left out: every scope has a new owner, and the rest is what the constructor set.
func facts(p Principal) Principal {
	p.owner = ""
	return p
}

func TestEachConstructorSetsItsKindAndItsOwnFacts(t *testing.T) {
	window := &realmWindow{id: 1}
	lookup := func(string) application.Window { return window }

	t.Run("window, native", func(t *testing.T) {
		scope := ForWindow(lookup, "", window)
		lifetime := scope.principal.window
		require.NotNil(t, lifetime)
		require.Nil(t, lifetime.current, "a native window has no socket to check")
		require.Equal(t, Principal{kind: KindWindow, generation: "initial", window: lifetime}, facts(scope.Principal()))
	})
	t.Run("window, browser page", func(t *testing.T) {
		scope := ForWindow(lookup, "page", window)
		lifetime := scope.principal.window
		require.NotNil(t, lifetime)
		require.True(t, lifetime.current(), "the page's socket is the window")
		require.False(t, ForWindow(func(string) application.Window { return &realmWindow{id: 2} }, "page", window).principal.window.current())
		require.Equal(t, Principal{kind: KindWindow, generation: "initial", window: lifetime}, facts(scope.Principal()))
	})
	t.Run("plugin UI", func(t *testing.T) {
		host := ForWindow(lookup, "", window)
		scope := ForPluginUI("plugin-a", host.Principal())
		require.Equal(t, Principal{kind: KindPluginUI, generation: "initial", window: host.principal.window, plugin: "plugin-a", held: host.Principal().Owner() + "/plugin-a"}, facts(scope.Principal()))
		require.Same(t, host.principal.window, scope.principal.window)
		require.NotEqual(t, host.Principal().Owner(), scope.Principal().Owner(), "a plugin's UI is not its window")
		host.principal.window.cancel()
		require.ErrorIs(t, scope.Principal().WindowLifetime().Err(), context.Canceled, "the UI ends with its window")
	})
	t.Run("plugin", func(t *testing.T) {
		scope := ForPlugin("plugin-a")
		require.Equal(t, Principal{kind: KindPlugin, generation: "initial", plugin: "plugin-a"}, facts(scope.Principal()))
		require.Equal(t, "plugin-a", scope.Principal().Plugin())
		require.Empty(t, scope.Principal().Session())
	})
	t.Run("agent", func(t *testing.T) {
		scope := ForAgent("session-1")
		require.Equal(t, Principal{kind: KindAgent, generation: "initial", session: "session-1"}, facts(scope.Principal()))
		require.Equal(t, "session-1", scope.Principal().Session())
		require.Empty(t, scope.Principal().Plugin())
	})
	t.Run("automation", func(t *testing.T) {
		grant := NewGrantHandle("grant-0001", "plugin-a", "connection-a")
		scope := ForAutomation(grant)
		require.Equal(t, Principal{kind: KindAutomation, generation: "initial", grant: grant}, facts(scope.Principal()))
		id, plugin, connection := scope.Principal().Grant()
		require.Equal(t, []string{"grant-0001", "plugin-a", "connection-a"}, []string{id, plugin, connection})
		require.Empty(t, scope.Principal().Plugin(), "the plugin of a grant is not the plugin of a caller that is one")
		require.Empty(t, scope.Principal().Session())
	})
	t.Run("host", func(t *testing.T) {
		require.Equal(t, Principal{kind: KindHost, generation: "initial"}, facts(NewScope(KindHost).Principal()))
	})
}

func TestOneSessionDoesNotMakeOnePrincipal(t *testing.T) {
	first, second := ForAgent("session-1"), ForAgent("session-1")
	require.NotEmpty(t, first.Principal().Owner())
	require.NotEqual(t, first.Principal(), second.Principal())
	ctx, err := NewBoundary(AuthorizeFunc(func(Principal, string, Target) error { return nil })).Admit(first.Context(context.Background()), "resource.get", Target{})
	require.NoError(t, err)
	request, ok := FromContext(ctx)
	require.True(t, ok)
	require.True(t, request.OwnedBy(first.Context(context.Background())))
	require.False(t, request.OwnedBy(second.Context(context.Background())), "a second scope of the same session does not own the call")
}

// What a caller holds from one call to the next is held by its holder: the owner of its principal for every kind, except an agent, whose every call is a principal of its own and whose holder is
// its session, and the UI of a plugin, whose every call is a principal of its own and whose holder is its window and its plugin. An agent that names no session holds by its own owner and so shares
// with no other principal.
func TestTheHolderOfACallerIsItsOwnerExceptForTheSessionOfAnAgent(t *testing.T) {
	newWindow := func() *Scope {
		return ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 1})
	}
	grant := NewGrantHandle("grant-0001", "plugin-a", "connection-a")
	scopes := map[Kind]func() *Scope{
		KindHost:       func() *Scope { return NewScope(KindHost) },
		KindWindow:     newWindow,
		KindPluginUI:   func() *Scope { return ForPluginUI("plugin-a", newWindow().Principal()) },
		KindPlugin:     func() *Scope { return ForPlugin("plugin-a") },
		KindAgent:      func() *Scope { return ForAgent("session-1") },
		KindAutomation: func() *Scope { return ForAutomation(grant) },
	}
	for _, kind := range []Kind{KindHost, KindWindow, KindPluginUI, KindPlugin, KindAgent, KindAutomation} {
		scope, found := scopes[kind]
		require.True(t, found, "kind %q has no row: say who holds what its callers hold", kind)
		first, second := scope().Principal(), scope().Principal()
		require.Equal(t, kind, first.Kind())
		require.NotEqual(t, first.Owner(), second.Owner(), "two scopes of a kind are two principals")
		if kind == KindPluginUI {
			require.NotEqual(t, first.Owner(), first.Holder(), "a plugin's UI holds by its window and its plugin, and not by the owner of one call")
			require.NotEqual(t, first.Holder(), second.Holder(), "the UIs of one plugin in two windows hold apart")
			continue
		}
		if kind != KindAgent {
			require.Equal(t, first.Owner(), first.Holder(), "%q holds by its owner", kind)
			require.NotEqual(t, first.Holder(), second.Holder(), "%q: two principals of one kind hold apart", kind)
			continue
		}
		require.Equal(t, "session-1", first.Holder(), "an agent holds by its session")
		require.Equal(t, first.Holder(), second.Holder(), "every call of one session has one holder, though each is a principal of its own")
		require.NotEqual(t, ForAgent("session-2").Principal().Holder(), first.Holder(), "another session is another holder")
	}
	require.Len(t, scopes, 6, "every row of the table is walked above, and a kind that has none is not")

	nameless, other := ForAgent("").Principal(), ForAgent("").Principal()
	require.Equal(t, nameless.Owner(), nameless.Holder(), "an agent that names no session holds by its own owner")
	require.NotEqual(t, nameless.Holder(), other.Holder(), "so two of them never hold together")
	require.Empty(t, Principal{}.Holder(), "a principal that holds no owner holds nothing")
}

// The calls of one plugin's UI in one window are principals of their own and hold together: the cursors, the places in the pool of calls and the watches that one call was given are the next call's. What is
// held is the window's and the plugin's, so another plugin in the same window, the same plugin in another window, and the window itself hold none of it.
func TestThePluginUIOfAWindowHoldsWithItsPluginAndNothingElse(t *testing.T) {
	window := ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 1})
	other := ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 2})

	first, again := ForPluginUI("plugin-a", window.Principal()).Principal(), ForPluginUI("plugin-a", window.Principal()).Principal()
	require.NotEqual(t, first.Owner(), again.Owner(), "every call of a plugin's UI is a principal of its own")
	require.NotEqual(t, first, again)
	require.Equal(t, first.Holder(), again.Holder(), "the calls of one plugin's UI in one window have one holder")
	require.NotEmpty(t, first.Holder())

	for name, apart := range map[string]Principal{
		"another plugin in the same window": ForPluginUI("plugin-b", window.Principal()).Principal(),
		"the same plugin in another window": ForPluginUI("plugin-a", other.Principal()).Principal(),
		"the window":                        window.Principal(),
		"the backend of the plugin":         ForPlugin("plugin-a").Principal(),
		"an agent":                          ForAgent("plugin-a").Principal(),
	} {
		require.NotEqual(t, first.Holder(), apart.Holder(), name)
	}
	require.NotEqual(t, ForPluginUI("a", window.Principal()).Principal().Holder(), ForPluginUI("a/b", window.Principal()).Principal().Holder(), "a plugin that names another plugin's prefix is not that plugin")
	require.NotEqual(t, ForPluginUI("a/b", window.Principal()).Principal().Holder(), ForPluginUI("b", window.Principal()).Principal().Holder())
}

func TestNewScopeRefusesWhatHasNoConstructor(t *testing.T) {
	for _, kind := range []Kind{"", "Host", KindAutomation} {
		require.Panics(t, func() { NewScope(kind) }, "%q", kind)
	}
	for _, kind := range []Kind{KindHost, KindWindow, KindPluginUI, KindPlugin, KindAgent} {
		require.Equal(t, kind, NewScope(kind).Principal().Kind())
	}
	require.Panics(t, func() { ForPluginUI("plugin-a", ForAgent("session-1").Principal()) }, "a plugin's UI is mounted in a window")
	require.Panics(t, func() { ForPluginUI("plugin-a", NewScope(KindWindow).Principal()) }, "a window with no lifetime has none to share")
}

func TestAZeroPrincipalIsInvalid(t *testing.T) {
	require.False(t, Principal{}.Kind().Valid())
	called := false
	boundary := NewBoundary(AuthorizeFunc(func(Principal, string, Target) error { called = true; return nil }))
	for _, forged := range []Principal{{}, {owner: "owner"}, {kind: KindHost}} {
		_, err := boundary.Admit(context.WithValue(context.Background(), principalKey{}, forged), "resource.get", Target{})
		require.Error(t, err, "%+v", forged)
	}
	require.False(t, called, "a principal that is not valid never reaches the authorizer")
}

func TestTheHostsOwnCallsShareOnePrincipal(t *testing.T) {
	ctx, err := NewBoundary(nil).Admit(HostContext(context.Background()), "resource.get", Target{})
	require.NoError(t, err)
	request, ok := FromContext(ctx)
	require.True(t, ok)
	require.Equal(t, KindHost, request.Principal().Kind())
	require.True(t, request.OwnedBy(HostContext(context.Background())), "the host owns what it asked for in an earlier call")
	require.False(t, request.OwnedBy(NewScope(KindHost).Context(context.Background())), "another scope of the host kind does not")
}

func TestEveryKindButHostAndWindowNeedsTheHostsAuthorizer(t *testing.T) {
	window := ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 1})
	scopes := []*Scope{
		NewScope(KindHost),
		window,
		ForPluginUI("plugin-a", window.Principal()),
		ForPlugin("plugin-a"),
		ForAgent("session-1"),
	}
	for _, scope := range scopes {
		kind := scope.Principal().Kind()
		_, err := NewBoundary(nil).Admit(scope.Context(context.Background()), "resource.get", Target{})
		if kind == KindHost || kind == KindWindow {
			require.NoError(t, err, "%q", kind)
		} else {
			require.Error(t, err, "%q is admitted without the host's authorizer", kind)
		}
		_, err = NewBoundary(AuthorizeFunc(func(Principal, string, Target) error { return nil })).Admit(scope.Context(context.Background()), "resource.get", Target{})
		require.NoError(t, err, "%q", kind)
	}
}
