package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/internal/auditgate"
	"github.com/omniviewdev/omniview/internal/repolayout"
	"github.com/omniviewdev/omniview/internal/wkperf"
)

// These tests keep the audit gateway allowlist (internal/auditgate/policy.json)
// in step with the Go services the host binds to the page. A method that is
// bound but not classified, a stale row, a renumbered runtime call or a binding
// alias all fail here, so the allowlist cannot silently drift open.

func auditPolicy(t testing.TB) *auditgate.Policy {
	t.Helper()
	policy, err := auditgate.Default()
	require.NoError(t, err)
	return policy
}

// profilingServicePrefix starts the name of every method of the opt-in profiling binding (internal/wkperf.Service). Only a build with the wkperf tag binds them: the type of every other build has no
// methods, so its rows in policy.json name no bound method there, and the committed bindings, which are generated without the tag, hold no call to it.
const profilingServicePrefix = "github.com/omniviewdev/omniview/internal/wkperf.Service."

// profilingBindingBuilt says whether this build binds the profiling service's methods.
func profilingBindingBuilt() bool {
	return reflect.TypeFor[*wkperf.Service]().NumMethod() > 0
}

// reflectedFQNs lists every bound method of boundServiceTypes under the names
// the host binary reports. None of them is a type of package main, whose name
// differs between a test binary and the real one.
func reflectedFQNs(t testing.TB) []string {
	t.Helper()
	fqns, err := auditgate.BoundMethodFQNs(boundServiceTypes()...)
	require.NoError(t, err)
	return fqns
}

func TestEveryBoundMethodIsClassified(t *testing.T) {
	policy := auditPolicy(t)
	reflected := make(map[string]struct{})
	var unclassified []string
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
		if _, ok := policy.Method(fqn); !ok {
			unclassified = append(unclassified, fqn)
		}
	}
	require.Empty(t, unclassified,
		"bound methods missing from internal/auditgate/policy.json: "+
			"classify each as allow or deny (docs/development-audit-gateway.md)")

	// A build with the profiling tag classifies its methods by these rows, and only that build can tell they are missing: a build without it keeps them, and does not call them stale.
	for _, method := range []string{"Echo", "Record", "RevealTrace", "Status", "Unwatch", "Watch"} {
		_, ok := policy.Method(profilingServicePrefix + method)
		require.True(t, ok, "policy.json has no row for the profiling binding's %s: the build with the wkperf tag cannot start", method)
	}

	profiling := profilingBindingBuilt()
	var stale []string
	for _, rule := range policy.Methods() {
		if _, ok := reflected[rule.FQN]; ok || (!profiling && strings.HasPrefix(rule.FQN, profilingServicePrefix)) {
			continue
		}
		stale = append(stale, rule.FQN)
	}
	require.Empty(t, stale, "policy.json rows without a bound method: remove or rename them")
}

// The hook that main runs before registering services must accept the real
// services and refuse an unreviewed one.
func TestStartupAuditCheckCoversRegisteredServices(t *testing.T) {
	require.NoError(t, checkAuditPolicy(boundServiceTypes()...))

	err := checkAuditPolicy(&unreviewedService{})
	require.ErrorContains(t, err, "unreviewedService.Unreviewed")
	require.ErrorContains(t, err, "policy.json")
}

type unreviewedService struct{}

func (*unreviewedService) Unreviewed() {}

// boundServiceTypes is hand-maintained, so make it impossible to register a
// service in main without declaring it there, including services that expose
// no bound method and therefore leave no trace in the generated bindings.
func TestBoundServiceTypesDeclareEveryRegisteredService(t *testing.T) {
	registrations := 0
	inspectHost(t, func(node ast.Node) {
		if call, isCall := node.(*ast.CallExpr); isCall && repolayout.IsNewServiceCall(call) {
			registrations++
		}
	})
	require.Len(t, boundServiceTypes(), registrations,
		"the composition registers %d services: keep boundServiceTypes in step", registrations)
}

var byIDPattern = regexp.MustCompile(`\$Call\.ByID\((\d+)`)

// generatedBindingIDs returns the method IDs the Wails generator emitted, with
// one file that uses each ID.
func generatedBindingIDs(t testing.TB) map[uint32]string {
	t.Helper()
	root := filepath.Join("..", "..", "packages", "omniviewdev-runtime", "src", "bindings")
	ids := make(map[uint32]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".ts") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range byIDPattern.FindAllSubmatch(content, -1) {
			id, parseErr := strconv.ParseUint(string(match[1]), 10, 32)
			if parseErr != nil {
				return fmt.Errorf("%s: binding id %s: %w", path, match[1], parseErr)
			}
			ids[uint32(id)] = path
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, ids, "no generated bindings found under %s", root)
	return ids
}

// The generated bindings call every method by the FNV-1a hash of its fully
// qualified name, which is exactly what the policy hashes. A mismatch means a
// service is registered but missing from boundServiceTypes, the bindings are
// stale, the generator and reflection disagree about the bound set, or the
// name guessed for package main is wrong.
func TestPolicyMatchesGeneratedBindings(t *testing.T) {
	computed := make(map[uint32]string)
	for _, fqn := range reflectedFQNs(t) {
		// The profiling binding exists only in a build with the wkperf tag, and the committed bindings are generated without it: the page calls it by name.
		if strings.HasPrefix(fqn, profilingServicePrefix) {
			continue
		}
		computed[auditgate.MethodID(fqn)] = fqn
	}
	generated := generatedBindingIDs(t)

	var notGenerated, notBound []string
	for id, fqn := range computed {
		if _, ok := generated[id]; !ok {
			notGenerated = append(notGenerated, fqn)
		}
	}
	for id, path := range generated {
		if _, ok := computed[id]; !ok {
			notBound = append(notBound, fmt.Sprintf("%d in %s", id, path))
		}
	}
	sort.Strings(notGenerated)
	sort.Strings(notBound)
	require.Empty(t, notGenerated,
		"bound methods absent from the generated bindings: run `task bindings`")
	require.Empty(t, notBound,
		"generated bindings for methods the policy does not enumerate: "+
			"list the service in boundServiceTypes (backend/host) and classify its methods")
	require.Len(t, generated, len(computed))
}

// callBody builds a Call request whose method selector is the given member.
func callBody(selector string) string {
	return `{"object":0,"method":0,"args":{"call-id":"c1",` + selector + `,"args":[]}}`
}

const (
	auditClientID     = "audit-test-client"
	auditCallIDPrefix = "audit1/"
)

func runtimeRequest(body string) auditgate.RuntimeRequest {
	return auditgate.RuntimeRequest{
		Method:       "POST",
		Path:         "/wails/runtime",
		RawQuery:     "",
		Header:       map[string][]string{"Content-Type": {"application/json"}, "X-Wails-Client-Id": {auditClientID}},
		Body:         []byte(body),
		ClientID:     auditClientID,
		CallIDPrefix: auditCallIDPrefix,
	}
}

// Where nothing was wired to decide, the plugin service refuses the person's own window too (localAccess in backend/pkg/plugin), so main has to say
// who may install a plugin and reach a private registry.
func TestMainSaysWhoMayInstallAPlugin(t *testing.T) {
	authorizations := func(inspect func(testing.TB, func(ast.Node))) []string {
		var wired []string
		inspect(t, func(node ast.Node) {
			assignment, assigns := node.(*ast.AssignStmt)
			if !assigns {
				return
			}
			if target := types.ExprString(assignment.Lhs[0]); strings.HasPrefix(target, "pluginManagerSvc.Authorize") {
				wired = append(wired, target+" = "+types.ExprString(assignment.Rhs[0]))
			}
		})
		return wired
	}
	wired := authorizations(inspectAlways)
	require.ElementsMatch(t, authorizations(inspectHost), wired, "who may install is said where a start can pass it by")
	require.ElementsMatch(t, []string{
		"pluginManagerSvc.AuthorizePrivateRegistry = authorizeLocalWindow",
		"pluginManagerSvc.AuthorizeLocalInstall = (func(ctx context.Context) bool literal)",
	}, wired)
}

// handedOver is what the host's source gives the field of each composite literal of the named type, wherever in the host it is written. It checks wiring:
// what main hands a service has no other seam, main being one function that only a running app executes.
func handedOver(t *testing.T, literal, field string) []ast.Expr {
	t.Helper()
	var values []ast.Expr
	repolayout.HostSources(t, filepath.Join("..", ".."), func(path string, source []byte) {
		if !bytes.Contains(source, []byte(literal)) {
			return
		}
		ast.Inspect(repolayout.ParseSource(t, path, source), func(node ast.Node) bool {
			composite, ok := node.(*ast.CompositeLit)
			if !ok || composite.Type == nil || types.ExprString(composite.Type) != literal {
				return true
			}
			for _, element := range composite.Elts {
				if pair, keyed := element.(*ast.KeyValueExpr); keyed && types.ExprString(pair.Key) == field {
					values = append(values, pair.Value)
				}
			}
			return true
		})
	})
	always := 0
	inspectAlways(t, func(node ast.Node) {
		if composite, ok := node.(*ast.CompositeLit); ok && composite.Type != nil && types.ExprString(composite.Type) == literal {
			for _, element := range composite.Elts {
				if pair, keyed := element.(*ast.KeyValueExpr); keyed && types.ExprString(pair.Key) == field {
					always++
				}
			}
		}
	})
	require.Equal(t, len(values), always, "%s.%s is handed over where a start can pass it by", literal, field)
	return values
}

// uses says whether the expression names a method of that name, on whatever it is held.
func uses(expression ast.Expr, method string) bool {
	found := false
	ast.Inspect(expression, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == method {
			found = true
		}
		return !found
	})
	return found
}

// What the report window hides, shows and saves with is main's to hand it: without the literals a bundle names what the plugins have seen,
// and without the rest the window has no settings summary, no save dialog or no way to send.
func TestMainHandsTheReportWindowWhatItNeeds(t *testing.T) {
	for field, want := range map[string]string{
		"Literals": "pluginManager.SensitiveLiterals",
		"Settings": "coreSettings.CategoryValues",
		"Gateway":  "reportGateway",
	} {
		values := handedOver(t, "reportwindow.Host", field)
		require.Len(t, values, 1, field)
		require.Equal(t, want, types.ExprString(values[0]), field)
	}
	dialog := handedOver(t, "reportwindow.Host", "SaveDialog")
	require.Len(t, dialog, 1)
	require.True(t, uses(dialog[0], "SaveFileDialog"), types.ExprString(dialog[0]))
}

// Without it a rebuild from the Plugins page ends the shells of the running plugin and asks nobody.
func TestMainHasADevelopmentRebuildAskBeforeItEndsThePlugin(t *testing.T) {
	values := handedOver(t, "devserver.ServiceWrapper", "PrepareEnd")
	require.Len(t, values, 1)
	require.True(t, uses(values[0], "PreparePlugin"), types.ExprString(values[0]))
}

// Without it the uninstall dialog does not name the terminals of the plugin that it ends, and its yes does not cover them.
func TestMainHasTheUninstallDialogNameWhatThePluginsEndEnds(t *testing.T) {
	values := handedOver(t, "resource.ServiceWrapper", "AlsoEnds")
	require.Len(t, values, 1)
	require.True(t, uses(values[0], "NameForUninstall"))
}

// TestDangerousMethodsStayDenied pins the methods whose exposure would give a
// remote browser the OS user's authority. Flipping one of them to allow must
// fail here and be a deliberate, reviewed change to this list.
func TestDangerousMethodsStayDenied(t *testing.T) {
	policy := auditPolicy(t)
	const (
		plugin = "github.com/omniviewdev/omniview/backend/pkg/plugin"
		action = "github.com/omniviewdev/omniview/backend/pkg/actions.Service."
		mcp    = "github.com/omniviewdev/omniview/internal/mcprelay.ServiceWrapper."
	)
	sentinels := []string{
		// A local PTY shell and its input, as the OS user.
		plugin + "/exec.ServiceWrapper.CreateTerminal",
		plugin + "/exec.ServiceWrapper.OpenNativeSession",
		// The channel terminal's calls: whoever holds a capability reads the history of the terminal, types into it and ends it
		// (its stream is /wails/stream/ws, which the gateway denies as a path; the five calls that name it are denied here).
		plugin + "/exec.ServiceWrapper.CloseChannelTerminal",
		plugin + "/exec.ServiceWrapper.ChannelTerminalBusy",
		plugin + "/exec.ServiceWrapper.ChannelTerminalCwd",
		plugin + "/exec.ServiceWrapper.ChannelTerminalCommands",
		plugin + "/exec.ServiceWrapper.ChannelTerminalResolveLink",
		plugin + "/exec.ServiceWrapper.ChannelTerminalRevealFile",
		plugin + "/exec.ServiceWrapper.ListChannelTerminals",
		plugin + "/exec.ServiceWrapper.DismissChannelTerminal",
		// Deleting a channel's data, and replacing the app that runs.
		"github.com/omniviewdev/omniview/backend/pkg/update.UpdateService.DeleteChannelData",
		"github.com/omniviewdev/omniview/backend/pkg/update.UpdateService.Restart",
		"github.com/omniviewdev/omniview/backend/pkg/update.UpdateService.SwitchChannel",
		"github.com/omniviewdev/omniview/backend/pkg/update.UpdateService.Download",
		// Arbitrary file write and native dialogs on the host.
		"github.com/omniviewdev/omniview/backend/window.SaveService.WriteFileContent",
		"github.com/omniviewdev/omniview/backend/pkg/opener.Service.OpenExternalURL",
		"github.com/omniviewdev/omniview/backend/window.SaveService.SaveFileDialog",
		// Installing, linking and starting plugin executables.
		plugin + ".ServiceWrapper.InstallPluginFromPath",
		plugin + ".ServiceWrapper.InstallDevPluginFromPath",
		plugin + ".ServiceWrapper.InstallFromPathPrompt",
		plugin + ".ServiceWrapper.InstallPluginVersion",
		plugin + ".ServiceWrapper.InstallRegistryRelease",
		plugin + ".ServiceWrapper.PickNewLocalPlugin",
		plugin + ".ServiceWrapper.InstallNewLocalPlugin",
		plugin + ".ServiceWrapper.LoadPlugin",
		plugin + ".ServiceWrapper.ReloadPlugin",
		plugin + ".ServiceWrapper.UninstallPlugin",
		plugin + ".ServiceWrapper.SetPluginEnabled",
		// The development plugins: each of these builds from a host path or starts the plugin's processes.
		plugin + "/devtools.ServiceWrapper.Start",
		plugin + "/devtools.ServiceWrapper.Restart",
		plugin + "/devtools.ServiceWrapper.Rebuild",
		plugin + "/devtools.ServiceWrapper.Reload",
		// Settings, ports and remote mutations.
		"github.com/omniviewdev/omniview/backend/pkg/settings.Binding.BrowsePath",
		"github.com/omniviewdev/omniview/backend/pkg/settings.Binding.Commit",
		"github.com/omniviewdev/omniview/backend/pkg/settings.Binding.PickFolder",
		"github.com/omniviewdev/omniview/backend/pkg/settings.Binding.CommitConnectionSettings",
		"github.com/omniviewdev/omniview/backend/pkg/settings.Binding.ResetConnectionSettings",
		// A view-only remote window cannot fetch registry packages, edit themes, change native material, or write plugin logs.
		plugin + ".ThemeService.PreviewRegistryTheme",
		plugin + ".ThemeService.ListUserThemes",
		plugin + ".ThemeService.SaveUserTheme",
		plugin + ".ThemeService.RenameUserTheme",
		plugin + ".ThemeService.DeleteUserTheme",
		plugin + ".ThemeService.ExportUserTheme",
		plugin + ".ThemeService.ConfirmThemeAppearance",
		plugin + ".ThemeService.SetCompiledCache",
		plugin + ".ThemeService.DropCompiledCache",
		plugin + ".ThemeService.ReportThemeRefusals",
		plugin + "/networker.ServiceWrapper.StartResourcePortForwardingSession",
		plugin + "/resource.ServiceWrapper.Mutate",
		plugin + "/resource.ServiceWrapper.SaveConnectionProfile",
		plugin + "/resource.ServiceWrapper.RemoveConnection",
		// The authenticated action surface: descriptors, dispatch, and owner-bound runs.
		action + "List",
		action + "Get",
		action + "Preview",
		action + "ListHost",
		action + "Access",
		action + "Run",
		action + "RunApproved",
		action + "RunAsking",
		action + "Attach",
		action + "Cancel",
		// Metric provider credentials and persisted plugin data.
		plugin + "/metric.ServiceWrapper.SaveProviderConnection",
		plugin + "/data.ServiceWrapper.Set",
		// The MCP relay: its bearer token, policy, and listener.
		mcp + "GetConfig",
		mcp + "CopyClientSetup",
		mcp + "RotateToken",
		mcp + "SetEnabled",
		mcp + "SetPort",
		mcp + "ClearQuarantine",
		mcp + "SetConnectionAccess",
		mcp + "RemoveConnectionRule",
		mcp + "LiftInheritedNone",
		mcp + "ResetAgentTools",
	}

	reflected := make(map[string]struct{})
	relay := 0
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
		if strings.HasPrefix(fqn, mcp) {
			sentinels = append(sentinels, fqn) // the whole relay surface stays denied
			relay++
		}
	}
	require.NotZero(t, relay, "the MCP relay service is no longer bound: update this test")
	for _, fqn := range sentinels {
		_, bound := reflected[fqn]
		require.True(t, bound, "sentinel %s is not a bound method any more: update this list", fqn)
		rule, ok := policy.Method(fqn)
		require.True(t, ok, fqn)
		require.Equal(t, auditgate.Deny, rule.Decision, "%s must stay denied", fqn)

		id := strconv.FormatUint(uint64(auditgate.MethodID(fqn)), 10)
		for name, body := range map[string]string{
			"by name": callBody(`"methodName":` + strconv.Quote(fqn)),
			"by id":   callBody(`"methodID":` + id),
		} {
			verdict := policy.EvaluateRuntime(runtimeRequest(body))
			require.False(t, verdict.Allowed, "%s %s", fqn, name)
			require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, "%s %s", fqn, name)
			require.Equal(t, fqn, verdict.FQN)
		}
	}

	// Wails runtime objects that act on the host must stay unreachable.
	for _, body := range []string{
		`{"object":2,"method":2}`,                                 // Application.Quit
		`{"object":9,"method":0,"args":{"url":"https://x.test"}}`, // Browser.OpenURL
		`{"object":3,"method":0,"args":{"name":"mcp/status"}}`,    // Events.Emit
		`{"object":1,"method":1}`,                                 // Clipboard.Text
		`{"object":5,"method":0,"args":{}}`,                       // Dialog
		`{"object":6,"method":2}`,                                 // Window.Close
		`{"object":6,"method":19}`,                                // Window.OpenDevTools
		`{"object":8,"method":3}`,                                 // System.Flags
	} {
		verdict := policy.EvaluateRuntime(runtimeRequest(body))
		require.False(t, verdict.Allowed, body)
	}
}

// TestGraphHistoryChoicesStayDeniedToARemoteWindow pins the calls of the graph history's admin service: the ones that clear recorded
// history for good, or retry or stop a clearing, or remove older details, or keep them, or compact the files are only a person's in a
// window of the host, and a view-only browser that reaches the host from outside never makes them. What the admin service lists, which
// reads the host's own record (the clearings, the loss of the record, the older details) or the size of the history's file (the cost of
// compacting), is allowed as the connection list is. The service binds these ten methods and no others, and the service that reads
// the history binds none of them.
func TestGraphHistoryChoicesStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const (
		admin = "github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryAdminService."
		reads = "github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService."
	)
	reflected := make(map[string]struct{})
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
	}
	choices := map[string]auditgate.Decision{
		"ClearHistory":       auditgate.Deny,
		"RetryClearing":      auditgate.Deny,
		"StopClearing":       auditgate.Deny,
		"Compact":            auditgate.Deny,
		"RemoveOlderDetails": auditgate.Deny,
		"KeepOlderDetails":   auditgate.Deny,
		"ListClearable":      auditgate.Allow,
		"ListOlderDetails":   auditgate.Allow,
		"RecordLoss":         auditgate.Allow,
		"CompactionCost":     auditgate.Allow,
	}
	for name, decision := range choices {
		fqn := admin + name
		_, bound := reflected[fqn]
		require.True(t, bound, "%s is not a bound method any more: update this test", fqn)
		_, stillThere := reflected[reads+name]
		require.False(t, stillThere, "%s is a method of the service that reads the history: a person's choices are the admin service's", reads+name)
		rule, ok := policy.Method(fqn)
		require.True(t, ok, fqn)
		require.Equal(t, decision, rule.Decision, fqn)
		verdict := policy.EvaluateRuntime(runtimeRequest(callBody(`"methodName":` + strconv.Quote(fqn))))
		require.Equal(t, decision == auditgate.Allow, verdict.Allowed, fqn)
		if decision == auditgate.Deny {
			require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, fqn)
		}
	}
	for fqn := range reflected {
		if name, ours := strings.CutPrefix(fqn, admin); ours {
			_, pinned := choices[name]
			require.True(t, pinned, "%s is bound and not pinned here: decide whether a remote window may call it", fqn)
		}
	}
}

// TestTheGraphReadsKeepTheirDecisionsForARemoteWindow pins the calls of the service that reads the graph. A remote inspection window reads what the
// connections it may reach hold, as it read it before the reads moved to this service, and may read the runs of actions as the list without the session
// labels: only an authenticated host window is shown those, which the service decides from the transport. The calls that watch
// are allowed as the ones that subscribe are, and the service answers a caller that is not a window of the host with a refusal. A statement is allowed:
// its plan cost is asked first and a caller that is not the person's own window runs under the guest budget, so that a remote window runs the statements whose
// plan fits it and no other. Refreshing links also requires the host's own window because it starts plugin reads.
func TestTheGraphReadsKeepTheirDecisionsForARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const queries = "github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService."
	reflected := make(map[string]struct{})
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
	}
	reads := map[string]auditgate.Decision{
		"Info": auditgate.Allow, "History": auditgate.Allow, "ActionRuns": auditgate.Allow, "Find": auditgate.Allow,
		"Neighbourhood": auditgate.Allow, "Path": auditgate.Allow, "Explain": auditgate.Allow, "Linked": auditgate.Allow, "Dependents": auditgate.Allow,
		"Changes": auditgate.Allow, "Diff": auditgate.Allow, "Coverage": auditgate.Allow, "Catalog": auditgate.Allow, "RefreshLinks": auditgate.Deny,
		"Statement": auditgate.Allow,
	}
	for name, decision := range reads {
		fqn := queries + name
		_, bound := reflected[fqn]
		require.True(t, bound, "%s is not a bound method any more: update this test", fqn)
		rule, ok := policy.Method(fqn)
		require.True(t, ok, fqn)
		require.Equal(t, decision, rule.Decision, fqn)
		verdict := policy.EvaluateRuntime(runtimeRequest(callBody(`"methodName":` + strconv.Quote(fqn))))
		require.Equal(t, decision == auditgate.Allow, verdict.Allowed, fqn)
	}
	for fqn := range reflected {
		if name, ours := strings.CutPrefix(fqn, queries); ours {
			_, pinned := reads[name]
			require.True(t, pinned, "%s is bound and not pinned here: decide whether a remote window may call it", fqn)
		}
	}
	for _, name := range []string{"ActionRuns", "Changes", "Diff"} {
		runs, _ := policy.Method(queries + name)
		require.Contains(t, runs.Reason, "without session labels", name)
	}
	statement, _ := policy.Method(queries + "Statement")
	require.Contains(t, statement.Reason, "a plan cost that is checked before it runs, by the caller's budget")
}

// TestRecordingChoicesStayDeniedToARemoteWindow pins that how the host records connections is a person's choice in a window of the
// TestRecordingChoicesStayDeniedToARemoteWindow pins that how the host records connections is a person's choice in a window of the
// host: a view-only browser that reaches the host from outside reads the settings (it is told which connections are left out) and
// never changes them, whichever of them the call names. The mode, the list of left-out connections, the list of chosen ones and the
// memory of the notice are committed by the one settings call, so that call is what stays denied.
func TestRecordingChoicesStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const service = "github.com/omniviewdev/omniview/backend/pkg/settings.Binding."
	reflected := make(map[string]struct{})
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
	}
	commit := service + "Commit"
	read := service + "GetSnapshot"
	for _, fqn := range []string{commit, read} {
		_, bound := reflected[fqn]
		require.True(t, bound, "%s is not a bound method any more: update this test", fqn)
	}

	for name, values := range map[string]string{
		"the mode":                     `{"graphHistory.record":"all"}`,
		"a connection left out":        `{"graphHistory.excluded":"[{\"plugin\":\"acme\",\"connection\":\"east\"}]"}`,
		"a connection chosen":          `{"graphHistory.connections":"[{\"plugin\":\"acme\",\"connection\":\"east\"}]"}`,
		"the memory of the notice":     `{"graphHistory.noticed":true}`,
		"the mode and the limit":       `{"graphHistory.record":"chosen","graphHistory.maxSizeMiB":64}`,
		"the switch of the whole kind": `{"graphHistory.enabled":false}`,
	} {
		body := `{"object":0,"method":0,"args":{"call-id":"c1","methodName":` + strconv.Quote(commit) + `,"args":[{"kind":"host"},` + values + `]}}`
		verdict := policy.EvaluateRuntime(runtimeRequest(body))
		require.False(t, verdict.Allowed, name)
		require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, name)
		require.Equal(t, commit, verdict.FQN, name)
		require.Empty(t, verdict.Forward, "%s: nothing is forwarded upstream", name)
	}

	rule, ok := policy.Method(read)
	require.True(t, ok, read)
	require.Equal(t, auditgate.Allow, rule.Decision, "the page reads the settings that say which connections are recorded")
}

// TestSignalReadsStayDeniedToARemoteWindow pins that the audit gateway serves no signals: an answer can hold log lines, the reads reach plugins, and a session's payloads are sent
// to it as events. A method that the service binds later must be denied here as well until the owner decides otherwise.
func TestSignalReadsStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const service = "github.com/omniviewdev/omniview/backend/pkg/signals/desktop.Service."
	var pinned []string
	for _, fqn := range reflectedFQNs(t) {
		name, ours := strings.CutPrefix(fqn, service)
		if !ours {
			continue
		}
		pinned = append(pinned, name)
		rule, ok := policy.Method(fqn)
		require.True(t, ok, fqn)
		require.Equal(t, auditgate.Deny, rule.Decision, fqn)
		verdict := policy.EvaluateRuntime(runtimeRequest(callBody(`"methodName":` + strconv.Quote(fqn))))
		require.False(t, verdict.Allowed, fqn)
		require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, fqn)
	}
	require.Equal(t, []string{
		"Ack", "AddBinding", "Catalog", "Close", "ConnectionCatalog", "DeleteDatasource", "DiscoverLabels", "FoundSources", "HideFound", "ListBindings", "ListDatasources", "ListFacetValues", "ListSaved",
		"ListSessions", "ListSources", "Open", "PreviewRecipe", "Providers", "Query", "Read", "Refusal", "RemoveBinding", "SaveDatasource", "SetPreference", "SetUpSource", "Settings", "ShowFound", "SourceHealth",
		"TestDatasource", "TrySource", "UpdateSelection", "Watch",
	}, pinned)
	decision, rule, matched := policy.ClassifyEvent("signals/00000000-0000-4000-8000-000000000001")
	require.True(t, matched, "a session's payloads must be dropped by an explicit rule")
	require.Equal(t, auditgate.Deny, decision)
	require.Equal(t, auditgate.Deny, rule.Decision)
}

// TestProblemsStayDeniedToARemoteWindow pins that the audit gateway reads, says and hears nothing of the list of
// problems.
func TestProblemsStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const service = "github.com/omniviewdev/omniview/backend/pkg/problems/desktop.Service."
	methods := 0
	for _, fqn := range reflectedFQNs(t) {
		if strings.HasPrefix(fqn, service) {
			rule, ok := policy.Method(fqn)
			require.True(t, ok, fqn)
			require.Equal(t, auditgate.Deny, rule.Decision, fqn)
			methods++
		}
	}
	require.Equal(t, 4, methods)
	history, ok := policy.Method("github.com/omniviewdev/omniview/backend/pkg/problems/history.Service.Resolved")
	require.True(t, ok)
	require.Equal(t, auditgate.Deny, history.Decision)
	decision, _, matched := policy.ClassifyEvent("problems:changes")
	require.True(t, matched)
	require.Equal(t, auditgate.Deny, decision)
}

// TestCheckFindingsStayDeniedToARemoteWindow pins that the audit gateway reads no finding, which holds text of the objects
// of a connection, and hears nothing of them, and asks for no fix of one. It does read what the checks cover and which
// there are.
func TestCheckFindingsStayDeniedToARemoteWindow(t *testing.T) {
	policy := auditPolicy(t)
	const service = "github.com/omniviewdev/omniview/backend/pkg/checks/desktop.Service."
	decisions := map[string]auditgate.Decision{}
	for _, fqn := range reflectedFQNs(t) {
		if name, ours := strings.CutPrefix(fqn, service); ours {
			rule, ok := policy.Method(fqn)
			require.True(t, ok, fqn)
			decisions[name] = rule.Decision
		}
	}
	require.Equal(t, map[string]auditgate.Decision{
		"Coverage": auditgate.Allow, "Explain": auditgate.Deny, "Get": auditgate.Deny, "List": auditgate.Deny,
		"ListChecks": auditgate.Allow, "Suppressions": auditgate.Deny, "ExportSuppressions": auditgate.Deny,
		"Offers": auditgate.Deny, "PreviewFix": auditgate.Deny, "ApplyFix": auditgate.Deny, "ApplyFixAll": auditgate.Deny, "Rollback": auditgate.Deny,
		"Fixes": auditgate.Deny, "Marks": auditgate.Deny,
	}, decisions)
	decision, rule, matched := policy.ClassifyEvent("checks:findings")
	require.True(t, matched, "the event must be dropped by an explicit rule")
	require.Equal(t, auditgate.Deny, decision)
	require.Equal(t, auditgate.Deny, rule.Decision)
}

var registeredEventPattern = regexp.MustCompile(`export const \w+ = "([^"]+)";`)

// Every event the host registers by name must be classified by an explicit
// rule, so adding one forces a decision instead of falling to the default drop.
func TestRegisteredEventNamesAreClassified(t *testing.T) {
	policy := auditPolicy(t)
	path := filepath.Join("..", "..", "packages", "omniviewdev-runtime", "src", "bindings", "events", "index.ts")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	matches := registeredEventPattern.FindAllSubmatch(content, -1)
	require.NotEmpty(t, matches, "no registered events found in %s", path)

	var unclassified []string
	for _, match := range matches {
		name := string(match[1])
		if _, _, matched := policy.ClassifyEvent(name); !matched {
			unclassified = append(unclassified, name)
		}
	}
	require.Empty(t, unclassified,
		"registered events with no explicit rule in internal/auditgate/policy.json: allow or drop each one")
}

// The event filter reads Wails' own frame encoding; marshal real events to be
// sure the shapes agree.
func TestEventFilterReadsWailsFrames(t *testing.T) {
	policy := auditPolicy(t)
	tests := []struct {
		name    string
		event   *application.CustomEvent
		forward bool
	}{
		{"object payload", &application.CustomEvent{
			Name: "plugin/state_change", Data: map[string]any{"pluginID": "p", "to": "running"},
		}, true},
		{"no payload", &application.CustomEvent{Name: "plugin/init_complete"}, true},
		{"sender and array payload", &application.CustomEvent{
			Name: "windows/changed", Data: []any{1, "a"}, Sender: "main",
		}, true},
		{"log lines", &application.CustomEvent{Name: "core/logs/lines/s1", Data: "line one\nline two"}, true},
		{"log lines of contract v2", &application.CustomEvent{Name: "core/logs2/lines/s1", Data: `{"sources":[],"lines":[]}`}, true},
		{"dropped action stream notification", &application.CustomEvent{Name: "action/stream/r1"}, false},
		{"dropped MCP status", &application.CustomEvent{Name: "mcp/status"}, false},
		{"unlisted event", &application.CustomEvent{Name: "anything/else", Data: 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := tt.event.ToJSON()
			require.NotEmpty(t, frame)
			verdict := policy.FilterEventMessage(auditgate.MessageText, []byte(frame))
			require.Equal(t, tt.forward, verdict.Forward, frame)
			require.Equal(t, tt.event.Name, verdict.Name, frame)
		})
	}
}

// The user chose to let the remote audit browser read logs, knowing they can
// hold secrets. This pins that decision so changing it is deliberate: log
// viewer sessions and dev server logs, with their event streams, are all allowed.
func TestLogViewerAccessIsAllowedByDecision(t *testing.T) {
	policy := auditPolicy(t)
	const plugin = "github.com/omniviewdev/omniview/backend/pkg/plugin"
	reflected := make(map[string]struct{})
	for _, fqn := range reflectedFQNs(t) {
		reflected[fqn] = struct{}{}
	}
	methods := []string{
		plugin + "/logs.ServiceWrapper.CreateSession",
		plugin + "/logs.ServiceWrapper.SendCommand",
		plugin + "/logsv2.ServiceWrapper.CreateSession",
		plugin + "/logsv2.ServiceWrapper.UpdateSelection",
		plugin + "/logsv2.ServiceWrapper.CloseSession",
		plugin + "/logsv2.ServiceWrapper.AckLines",
		plugin + "/devserver.ServiceWrapper.GetDevServerLogs",
		plugin + "/devtools.ServiceWrapper.Logs",
		plugin + "/devtools.ServiceWrapper.Tail",
	}
	for _, fqn := range methods {
		_, bound := reflected[fqn]
		require.True(t, bound, "%s is not a bound method any more: update this list", fqn)
		rule, ok := policy.Method(fqn)
		require.True(t, ok, fqn)
		require.Equal(t, auditgate.Allow, rule.Decision, "%s must stay allowed", fqn)
		verdict := policy.EvaluateRuntime(runtimeRequest(callBody(`"methodName":` + strconv.Quote(fqn))))
		require.True(t, verdict.Allowed, "%s: %s", fqn, verdict.Reason)
	}
	events := []string{"core/logs/lines/s1", "core/logs2/lines/s1", "core/logs2/event/s1", "plugin/devserver/log"}
	for _, name := range events {
		decision, _, matched := policy.ClassifyEvent(name)
		require.Equal(t, auditgate.Allow, decision, name)
		require.True(t, matched, name)
	}
}

// TestWhatAPersonOrganizedStaysInTheHost follows a call through the gateway to what the host would read of it. A binding of the organization source opens in a window, so the one way in that a remote browser has must
// refuse it, however it is written; and the other sources still open.
func TestWhatAPersonOrganizedStaysInTheHost(t *testing.T) {
	policy := auditPolicy(t)
	const open = "github.com/omniviewdev/omniview/backend/pkg/viewdata.Service.Open"
	// arrives is what the host decodes of a call that the gateway lets through, as Wails decodes the arguments.
	arrives := func(argument string) (viewdata.Binding, auditgate.Verdict) {
		verdict := policy.EvaluateRuntime(runtimeRequest(`{"object":0,"method":0,"args":{"call-id":"c1","methodName":` + strconv.Quote(open) + `,"args":[` + argument + `]}}`))
		if !verdict.Allowed {
			return nil, verdict
		}
		var call struct {
			Args struct {
				Args []viewdata.OpenRequest `json:"args"`
			} `json:"args"`
		}
		require.NoError(t, json.Unmarshal(verdict.Forward, &call))
		binding, err := viewdata.Decode([]byte(call.Args.Args[0].Binding))
		require.NoError(t, err, argument)
		return binding, verdict
	}
	text := func(binding viewdata.Binding) string {
		raw, err := binding.MarshalJSON()
		require.NoError(t, err)
		return string(raw)
	}
	home := text(viewdata.OrganizationBinding{Read: viewdata.ReadHome})
	_, err := viewdata.Decode([]byte(home))
	require.NoError(t, err, "the host reads this binding")

	for name, argument := range map[string]string{
		"as a window writes it":                       `{"binding":` + strconv.Quote(home) + `}`,
		"with a key that the host takes for the same": `{"BINDING":` + strconv.Quote(home) + `}`,
		"with a source that is escaped":               `{"binding":` + strconv.Quote(strings.Replace(home, "organization", `\u006frganization`, 1)) + `}`,
		"with white space before it":                  `{"binding":` + strconv.Quote("  "+home) + `}`,
	} {
		_, verdict := arrives(argument)
		require.False(t, verdict.Allowed, name)
		require.Equal(t, auditgate.ReasonSourceDenied, verdict.Reason, name)
		require.Empty(t, verdict.Forward, name)
	}
	for name, argument := range map[string]string{
		"no binding": `{}`, "no text": `{"binding":1}`, "no source": `{"binding":"{}"}`, "two sources": `{"binding":"{\"source\":\"graph\",\"Source\":\"organization\"}"}`, "two arguments": `{},{}`,
	} {
		_, verdict := arrives(argument)
		require.Equal(t, auditgate.ReasonCallArgs, verdict.Reason, name)
	}

	resources := viewdata.ResourcesBinding{Plugin: "acme", Connection: "organization", Type: "t", Updates: viewdata.UpdatesNone}
	binding, verdict := arrives(`{"binding":` + strconv.Quote(text(resources)) + `}`)
	require.True(t, verdict.Allowed, verdict.Reason)
	require.Equal(t, viewdata.SourceResources, binding.Source())
}

// TestWhichConnectionsAListHasStaysInTheHost follows a list of several connections through the gateway: its answer names a person's connections and what a folder holds, so it opens for no remote browser, and none can change one.
func TestWhichConnectionsAListHasStaysInTheHost(t *testing.T) {
	policy := auditPolicy(t)
	raw, err := viewdata.UnionBinding{Plugin: "acme", Type: "t", Folder: "g"}.MarshalJSON()
	require.NoError(t, err)
	_, err = viewdata.Decode(raw)
	require.NoError(t, err, "the host reads this binding")
	for name, call := range map[string]struct {
		method, args string
		reason       auditgate.Reason
	}{
		"opened":  {"Open", `{"binding":` + strconv.Quote(string(raw)) + `}`, auditgate.ReasonSourceDenied},
		"escaped": {"Open", `{"binding":` + strconv.Quote(strings.Replace(string(raw), `"union"`, `"\u0075nion"`, 1)) + `}`, auditgate.ReasonSourceDenied},
		"changed": {"Change", `"v1",` + strconv.Quote(string(raw)), auditgate.ReasonMethodDenied},
	} {
		verdict := policy.EvaluateRuntime(runtimeRequest(`{"object":0,"method":0,"args":{"call-id":"c1","methodName":"github.com/omniviewdev/omniview/backend/pkg/viewdata.Service.` + call.method + `","args":[` + call.args + `]}}`))
		require.False(t, verdict.Allowed, name)
		require.Equal(t, call.reason, verdict.Reason, name)
		require.Empty(t, verdict.Forward, name)
	}
}
