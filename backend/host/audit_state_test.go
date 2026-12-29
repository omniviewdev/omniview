package host

import (
	"cmp"
	"go/ast"
	"testing"

	"github.com/stretchr/testify/require"
)

// The plugin manager disposes of a plugin's directory when the plugin is
// uninstalled, and the state service keeps the store and data roots it opened in
// it. Only the application can connect the two: without
// manager.SetPluginStateReleaser(stateService.ReleasePluginRoots) a plugin
// installed again under the same ID keeps writing through the roots of the
// deleted directory (plugin.TestReinstallWithoutAStateReleaserWritesThroughTheOldRoots
// shows the failure). This reads the composition the way the other audits here do.
func TestPluginManagerReleasesTheStateRootsOfAnUninstalledPlugin(t *testing.T) {
	manager, state := "", ""
	for _, file := range hostFiles(t) {
		manager = cmp.Or(manager, variableAssignedFrom(file, "plugin", "NewManager"))
		state = cmp.Or(state, variableAssignedFrom(file, "appstate", "New"))
	}
	require.NotEmpty(t, manager, "the composition builds the plugin manager with plugin.NewManager")
	require.NotEmpty(t, state, "the composition opens the state service with appstate.New")

	wired := false
	inspectAlways(t, func(node ast.Node) {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "SetPluginStateReleaser" {
			return
		}
		receiver, ok := method.X.(*ast.Ident)
		if !ok || receiver.Name != manager {
			return
		}
		release, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok || release.Sel.Name != "ReleasePluginRoots" {
			return
		}
		if owner, isIdent := release.X.(*ast.Ident); isIdent && owner.Name == state {
			wired = true
		}
	})
	require.True(t, wired, "the composition must call %s.SetPluginStateReleaser(%s.ReleasePluginRoots)", manager, state)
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

// The page's opener is told of every server of the host: checked in the source of the composition.
func TestMainTellsTheBoundOpenerTheHostsOwnServers(t *testing.T) {
	require.Equal(t, [][]string{{"urlOpener"}}, hostCalls(t, "opener.NewService"), "the bound opener is the one that is told")
	require.Len(t, alwaysCalls(t, "urlOpener.SetOwn"), 1)
	require.Equal(t, [][]string{{"ownservers.Sources(diagnosticsHTTP.Address, (func() string literal), devServerManager.ListenAddresses)"}},
		hostCalls(t, "ownservers.Host"))
	require.Equal(t, [][]string{{"status.Running", "status.URL"}}, hostCalls(t, "ownservers.ProfilerAddress"))
}

// Without WireSharing the consent sheet is told that nothing can be sent, and does not ask.
func TestMainSaysWhatThisBuildCanSend(t *testing.T) {
	require.Equal(t, [][]string{{"telemetryBinding", "fieldInstall", "levelInputs.Policy", "crashReportGateway"}},
		alwaysCalls(t, "telemetry.WireSharing"))
}

// Which instance answers a grant by itself is decided from its descriptor and from nothing else (TestTheApproverOfAnInstanceFollowsItsKind):
// main hands the approver that decision, and no other value.
func TestTheApproverIsGivenTheDevelopmentDecisionOfTheInstance(t *testing.T) {
	var decisions []string
	for _, arguments := range alwaysCalls(t, "signalshost.CredentialApprover") {
		decisions = append(decisions, arguments[0])
	}
	require.Equal(t, []string{"credentials.DevelopmentInstance(profile.Descriptor)"}, decisions)
}

// A service that nothing was wired into refuses every restart, so no update would ever be restarted into.
func TestMainWiresTheUpdateService(t *testing.T) {
	calls := alwaysCalls(t, "update.Wire")
	require.Len(t, calls, 1, "the composition calls update.Wire once")
	require.Equal(t, "updateService", calls[0][0], "on the service it registers")
}
