package main

import (
	"go/ast"
	"go/types"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/repolayout"
)

// The plugin manager disposes of a plugin's directory when the plugin is
// uninstalled, and the state service keeps the store and data roots it opened in
// it. Only the application can connect the two: without
// manager.SetPluginStateReleaser(stateService.ReleasePluginRoots) a plugin
// installed again under the same ID keeps writing through the roots of the
// deleted directory (plugin.TestReinstallWithoutAStateReleaserWritesThroughTheOldRoots
// shows the failure). This reads main.go the way the other audits here do.
func TestPluginManagerReleasesTheStateRootsOfAnUninstalledPlugin(t *testing.T) {
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)
	file := repolayout.ParseSource(t, "main.go", source)

	manager := variableAssignedFrom(file, "plugin", "NewManager")
	state := variableAssignedFrom(file, "appstate", "New")
	require.NotEmpty(t, manager, "main.go builds the plugin manager with plugin.NewManager")
	require.NotEmpty(t, state, "main.go opens the state service with appstate.New")

	wired := false
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "SetPluginStateReleaser" {
			return true
		}
		receiver, ok := method.X.(*ast.Ident)
		if !ok || receiver.Name != manager {
			return true
		}
		release, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok || release.Sel.Name != "ReleasePluginRoots" {
			return true
		}
		if owner, isIdent := release.X.(*ast.Ident); isIdent && owner.Name == state {
			wired = true
		}
		return true
	})
	require.True(t, wired, "main.go must call %s.SetPluginStateReleaser(%s.ReleasePluginRoots)", manager, state)
}

// variableAssignedFrom names the first variable that receives the result of a
// call of pkg.function, or returns "".
func variableAssignedFrom(file *ast.File, pkg, function string) string {
	name := ""
	ast.Inspect(file, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || name != "" || len(assign.Rhs) != 1 || len(assign.Lhs) == 0 {
			return true
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != function {
			return true
		}
		if owner, isIdent := selector.X.(*ast.Ident); isIdent && owner.Name == pkg {
			if variable, isVariable := assign.Lhs[0].(*ast.Ident); isVariable {
				name = variable.Name
			}
		}
		return true
	})
	return name
}

// mainCalls are the arguments of each call of function that main.go writes, as source text.
func mainCalls(t *testing.T, function string) [][]string {
	t.Helper()
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)
	var calls [][]string
	ast.Inspect(repolayout.ParseSource(t, "main.go", source), func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok && types.ExprString(call.Fun) == function {
			arguments := make([]string, len(call.Args))
			for i, argument := range call.Args {
				arguments[i] = types.ExprString(argument)
			}
			calls = append(calls, arguments)
		}
		return true
	})
	return calls
}

// The page's opener is told of every server of the host: main is one function that only a running app executes, so this is
// checked in its source.
func TestMainTellsTheBoundOpenerTheHostsOwnServers(t *testing.T) {
	require.Equal(t, [][]string{{"urlOpener"}}, mainCalls(t, "opener.NewService"), "the bound opener is the one that is told")
	require.Len(t, mainCalls(t, "urlOpener.SetOwn"), 1)
	require.Equal(t, [][]string{{"ownservers.Sources(diagnosticsHTTP.Address, (func() string literal), devServerManager.ListenAddresses)"}},
		mainCalls(t, "ownservers.Host"))
	require.Equal(t, [][]string{{"status.Running", "status.URL"}}, mainCalls(t, "ownservers.ProfilerAddress"))
}

// Without WireSharing the consent sheet is told that nothing can be sent, and does not ask.
func TestMainSaysWhatThisBuildCanSend(t *testing.T) {
	require.Equal(t, [][]string{{"telemetryBinding", "fieldInstall", "levelInputs.Policy", "crashReportGateway"}},
		mainCalls(t, "telemetry.WireSharing"))
}

// Which instance answers a grant by itself is decided from its descriptor and from nothing else (TestTheApproverOfAnInstanceFollowsItsKind):
// main hands the approver that decision, and no other value.
func TestTheApproverIsGivenTheDevelopmentDecisionOfTheInstance(t *testing.T) {
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)
	var decisions []string
	ast.Inspect(repolayout.ParseSource(t, "main.go", source), func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && len(call.Args) > 0 && types.ExprString(call.Fun) == "signalshost.CredentialApprover" {
			decisions = append(decisions, types.ExprString(call.Args[0]))
		}
		return true
	})
	require.Equal(t, []string{"credentials.DevelopmentInstance(profile.Descriptor)"}, decisions)
}
