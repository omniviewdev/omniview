package invocation

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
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
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	kinds := map[string]Kind{}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			block, ok := decl.(*ast.GenDecl)
			if !ok || block.Tok != token.CONST {
				continue
			}
			for _, spec := range block.Specs {
				value := spec.(*ast.ValueSpec)
				for index, constant := range value.Names {
					if literal, ok := kindLiteral(value, index); ok {
						kinds[constant.Name] = Kind(literal)
					}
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
	typed := false
	if ident, ok := value.Type.(*ast.Ident); ok && ident.Name == "Kind" {
		typed = true
	}
	expr := value.Values[index]
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 {
		if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "Kind" {
			typed, expr = true, call.Args[0]
		}
	}
	literal, ok := expr.(*ast.BasicLit)
	if !typed || !ok || literal.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(literal.Value)
	return text, err == nil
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
		require.Equal(t, Principal{kind: KindPluginUI, generation: "initial", window: host.principal.window, plugin: "plugin-a"}, facts(scope.Principal()))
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

func TestNewScopeRefusesWhatHasNoConstructor(t *testing.T) {
	for _, kind := range []Kind{"", "Host", KindAutomation} {
		require.Panics(t, func() { NewScope(kind) }, "%q", kind)
	}
	for _, kind := range []Kind{KindHost, KindWindow, KindPluginUI, KindPlugin, KindAgent} {
		require.Equal(t, kind, NewScope(kind).Principal().Kind())
	}
	require.Panics(t, func() { ForPluginUI("plugin-a", ForAgent("session-1").Principal()) }, "a plugin's UI is mounted in a window")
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

func TestEveryKindButHostAndWindowNeedsTheHostsAuthorizer(t *testing.T) {
	window := ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 1})
	scopes := map[Kind]*Scope{
		KindHost:     NewScope(KindHost),
		KindWindow:   window,
		KindPluginUI: ForPluginUI("plugin-a", window.Principal()),
		KindPlugin:   ForPlugin("plugin-a"),
		KindAgent:    ForAgent("session-1"),
	}
	for kind, scope := range scopes {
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
