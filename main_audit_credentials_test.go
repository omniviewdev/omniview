package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/auditgate"
)

const credentialServiceFQN = "github.com/omniviewdev/omniview/backend/pkg/plugin.CredentialService."

// credentialClasses is the class of every method of the credential service, and why: a method that takes material, or changes what a
// connection authenticates with, is denied to a remote audit browser, which is the most that the gate can say (it has no class between
// the two). The reads answer metadata, ids and fixed codes, and nothing that could carry material, a handle or a reference.
func credentialClasses() map[string]auditgate.Decision {
	return map[string]auditgate.Decision{
		"CreateCredential":          auditgate.Deny,
		"CreateIssuedCredential":    auditgate.Deny,
		"ResetIssuedCredential":     auditgate.Deny,
		"ReplaceCredentialMaterial": auditgate.Deny,
		"RenameCredential":          auditgate.Deny,
		"DeleteCredential":          auditgate.Deny,
		"SetCredentialBinding":      auditgate.Deny,
		"ClearCredentialBinding":    auditgate.Deny,
		"ResetCredentialStore":      auditgate.Deny,
		"SignInConnection":          auditgate.Deny,
		"CancelSignIn":              auditgate.Deny,
		"GetCredentialDeclarations": auditgate.Allow,
		"GetCredentialPlainFields":  auditgate.Deny,
		"ListCredentials":           auditgate.Allow,
		"ListCredentialTypes":       auditgate.Allow,
		"ListCredentialUses":        auditgate.Allow,
		"ListCredentialBindings":    auditgate.Allow,
		"GetCredentialStoreStatus":  auditgate.Allow,
		"ListCredentialIssuers":     auditgate.Allow,
		"ListCredentialCandidates":  auditgate.Allow,
		"ListCredentialRevocations": auditgate.Allow,
		"SuggestCredentials":        auditgate.Allow,
	}
}

// Every method that Wails binds on the credential service is classified, with the class above, and the service has no other exported
// method: a method that is added without a row is one that the gate does not know.
func TestEveryCredentialServiceMethodIsClassifiedAsItIsHandled(t *testing.T) {
	policy, err := auditgate.Default()
	require.NoError(t, err)
	service := reflect.TypeOf((*plugin.CredentialService)(nil))
	var bound []string
	for i := range service.NumMethod() {
		bound = append(bound, service.Method(i).Name)
	}
	var classified []string
	for name, decision := range credentialClasses() {
		classified = append(classified, name)
		rule, ok := policy.Method(credentialServiceFQN + name)
		require.True(t, ok, "%s has a row", name)
		require.Equal(t, decision, rule.Decision, name)
		byID, ok := policy.MethodByID(auditgate.MethodID(credentialServiceFQN + name))
		require.True(t, ok, "%s has a row by id", name)
		require.Equal(t, decision, byID.Decision, name)
		require.NotEmpty(t, rule.Reason, name)
	}
	sort.Strings(bound)
	sort.Strings(classified)
	require.Equal(t, classified, bound, "the bound methods of the credential service are the ones that are classified")
}

// A policy that leaves a method of the credential service unclassified is one that the gate refuses to run with.
func TestAPolicyThatLeavesACredentialMethodUnclassifiedFailsTheCheck(t *testing.T) {
	data, err := os.ReadFile("internal/auditgate/policy.json")
	require.NoError(t, err)
	var file map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &file))
	var methods []map[string]any
	require.NoError(t, json.Unmarshal(file["methods"], &methods))
	kept := methods[:0]
	for _, method := range methods {
		if method["fqn"] != credentialServiceFQN+"CreateCredential" {
			kept = append(kept, method)
		}
	}
	require.Len(t, kept, len(methods)-1)
	file["methods"], err = json.Marshal(kept)
	require.NoError(t, err)
	data, err = json.Marshal(file)
	require.NoError(t, err)
	policy, err := auditgate.Parse(data)
	require.NoError(t, err)

	var unclassified *auditgate.UnclassifiedError
	require.ErrorAs(t, policy.Verify(&plugin.CredentialService{}), &unclassified)
}

// A call that takes material is refused by the gate, by name and by id, and the verdict holds nothing of its arguments: a sentinel
// entered as material is in no field of it.
func TestTheGateRefusesACallThatTakesMaterialAndRecordsNothingOfIt(t *testing.T) {
	const sentinel = "audit-sentinel-6c0e2f9d41"
	policy, err := auditgate.Default()
	require.NoError(t, err)
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Wails-Client-Id", "test-client_1")
	for _, name := range []string{"CreateCredential", "ReplaceCredentialMaterial"} {
		fqn := credentialServiceFQN + name
		for _, key := range []string{
			`"methodName":` + strconv.Quote(fqn),
			`"methodID":` + strconv.FormatUint(uint64(auditgate.MethodID(fqn)), 10),
		} {
			body := `{"object":0,"method":0,"args":{"call-id":"c1",` + key +
				`,"args":["plugin",{"type":"t","label":"l","material":{"token":"` + sentinel + `"}}]}}`
			verdict := policy.EvaluateRuntime(auditgate.RuntimeRequest{
				Method: http.MethodPost, Path: "/wails/runtime", RawQuery: "", Header: header, Body: []byte(body),
				ClientID: "test-client_1", CallIDPrefix: "s1/",
			})
			require.False(t, verdict.Allowed, name)
			require.Equal(t, auditgate.ReasonMethodDenied, verdict.Reason, name)
			require.Equal(t, fqn, verdict.FQN, name)
			require.Empty(t, verdict.Forward, "a refused call is forwarded nowhere")
			require.NotContains(t, fmt.Sprintf("%v|%+v|%#v", verdict, verdict, verdict), sentinel, name)
		}
	}
}

// The credential events are classified one by one, exactly, and allowed: they carry ids and fixed codes only.
func TestTheCredentialEventsAreClassifiedExactly(t *testing.T) {
	policy, err := auditgate.Default()
	require.NoError(t, err)
	want := map[string]bool{
		plugin.EventCredentialChanged: false, plugin.EventCredentialBindingChanged: false, plugin.EventCredentialStoreStatusChanged: false,
		plugin.EventCredentialStoreReset: false, plugin.EventCredentialLeaseChanged: false,
	}
	for _, rule := range policy.EventRules() {
		if _, ok := want[rule.Name]; ok {
			require.Equal(t, auditgate.MatchExact, rule.Match, rule.Name)
			require.Equal(t, auditgate.Allow, rule.Decision, rule.Name)
			want[rule.Name] = true
		}
	}
	for name, found := range want {
		require.True(t, found, "%s has an exact row", name)
	}
}

// Wails logs raw arguments and results of bound calls at debug level
// ("Binding call complete" in pkg/application/messageprocessor_call.go).
// The host and profile cleanup helper retain the framework defaults: the host
// may only hand Wails' own default logger, at the unchanged LogLevel, through
// the internal/wailslog wrapper, which lowers the level of user-outcome
// records, hands WebView2 process failures to a receiver, and never raises
// the level that reaches the output or adds an attribute. The
// isolated consent child must discard all logs because stdout is its proof
// pipe. Follow the actual options handed to application.New in each case.
func TestWailsApplicationsKeepPrivateDataOutOfLogs(t *testing.T) {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	hostGoSources(t, func(path string, source []byte) {
		file, err := parser.ParseFile(fset, path, source, parser.SkipObjectResolution)
		require.NoError(t, err, path)
		files[path] = file
	})
	handedOn, consentCalls := 0, 0
	for path, file := range files {
		for _, call := range newApplicationCalls(file) {
			handedOn++
			if call.isConsent(path) {
				consentCalls++
			}
			require.Empty(t, handedOptionsFaults(fset, files, path, call), "%s", path)
		}
	}
	require.Equal(t, 5, handedOn, "the host, its question about a failed profile copy, its hand-over of a second start, the native profile cleanup helper and the isolated consent child each construct one Wails app")
	require.Equal(t, 1, consentCalls, "only the isolated consent child must supply the discard logger")
}

// newApplicationCall is a call of application.New, and the function that makes it.
type newApplicationCall struct {
	function *ast.FuncDecl
	handed   ast.Expr
}

const consentChildSource = "internal/consent/child.go"

func (c newApplicationCall) isConsent(path string) bool {
	return path == consentChildSource && c.function.Name.Name == "newWailsDialog" && c.function.Recv == nil
}

// newApplicationCalls is every call of application.New in the file.
func newApplicationCalls(file *ast.File) []newApplicationCall {
	var calls []newApplicationCall
	for _, decl := range file.Decls {
		function, isFunction := decl.(*ast.FuncDecl)
		if !isFunction || function.Body == nil {
			continue
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if call, isCall := node.(*ast.CallExpr); isCall && isSelectorOf(call.Fun, "application", "New") && len(call.Args) == 1 {
				calls = append(calls, newApplicationCall{function: function, handed: call.Args[0]})
			}
			return true
		})
	}
	return calls
}

// handedOptionsFaults checks the logging policy of the actual options handed to Wails.
func handedOptionsFaults(fset *token.FileSet, files map[string]*ast.File, path string, call newApplicationCall) []string {
	variable, isVariable := call.handed.(*ast.Ident)
	if !isVariable {
		return []string{fset.Position(call.handed.Pos()).String() + ": it is not a variable that this test follows"}
	}
	if call.isConsent(path) {
		return consentOptionsFaults(files[path], call.function, variable.Name)
	}
	allowed, wrapFaults := wrappedDefaultLoggers(fset, files[path], call.function, variable.Name)
	faults, delegates, defined := optionsUses(fset, call.function.Body, variable.Name, allowed)
	faults = append(faults, wrapFaults...)
	if defined != 1 {
		faults = append(faults, fmt.Sprintf("it is defined by an application.Options literal %d times, and must be once", defined))
	}
	for _, name := range delegates {
		faults = append(faults, delegateFaults(fset, files, name)...)
	}
	return faults
}

const wailslogImport = `"github.com/omniviewdev/omniview/internal/wailslog"`

// wrappedDefaultLoggers is the one change to the options' logger that the host may make: handing Wails its own default logger, at
// the LogLevel that the options already have, through internal/wailslog. That wrapper only lowers the level of a record of a user
// outcome (see its package comment), so it keeps the framework's destination, level and attributes. It answers the statements that
// do exactly this
//
//	options.Logger = slog.New(wailslog.New(application.DefaultLogger(options.LogLevel).Handler()))
//
// and a fault for any more than one of them. Any other logger, any other level, and any other wrapper is not one of these statements.
func wrappedDefaultLoggers(fset *token.FileSet, file *ast.File, function *ast.FuncDecl, variable string) (map[*ast.AssignStmt]bool, []string) {
	allowed := map[*ast.AssignStmt]bool{}
	if !importsPackage(file, "slog", `"log/slog"`) || !importsPackage(file, "wailslog", wailslogImport) ||
		!importsPackage(file, "application", `"github.com/wailsapp/wails/v3/pkg/application"`) ||
		declaresAny(function, "slog", "wailslog", "application") {
		return allowed, nil
	}
	var faults []string
	ast.Inspect(function.Body, func(node ast.Node) bool {
		if assignment, isAssignment := node.(*ast.AssignStmt); isAssignment && isWrappedDefaultLogger(assignment, variable) {
			if len(allowed) > 0 {
				faults = append(faults, fset.Position(assignment.Pos()).String()+": the logger is wrapped more than once")
			}
			allowed[assignment] = true
		}
		return true
	})
	return allowed, faults
}

// isWrappedDefaultLogger matches variable.Logger = slog.New(wailslog.New(application.DefaultLogger(variable.LogLevel).Handler())).
func isWrappedDefaultLogger(assignment *ast.AssignStmt, variable string) bool {
	if assignment.Tok != token.ASSIGN || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return false
	}
	target, isSelector := assignment.Lhs[0].(*ast.SelectorExpr)
	if !isSelector || target.Sel.Name != "Logger" || !isIdentNamed(target.X, variable) {
		return false
	}
	logger, wrapped := soleCallArgument(assignment.Rhs[0], "slog", "New")
	if !wrapped {
		return false
	}
	handler, defaulted := soleCallArgument(logger, "wailslog", "New")
	if !defaulted {
		return false
	}
	handle, isCall := handler.(*ast.CallExpr)
	if !isCall || len(handle.Args) != 0 || handle.Ellipsis.IsValid() {
		return false
	}
	method, isMethod := handle.Fun.(*ast.SelectorExpr)
	if !isMethod || method.Sel.Name != "Handler" {
		return false
	}
	level, isDefault := soleCallArgument(method.X, "application", "DefaultLogger")
	if !isDefault {
		return false
	}
	levelOfOptions, isLevel := level.(*ast.SelectorExpr)
	return isLevel && levelOfOptions.Sel.Name == "LogLevel" && isIdentNamed(levelOfOptions.X, variable)
}

// soleCallArgument is the argument of expr when it is a call of pkg.name with exactly one argument that is not spread.
func soleCallArgument(expr ast.Expr, pkg, name string) (ast.Expr, bool) {
	call, isCall := expr.(*ast.CallExpr)
	if !isCall || len(call.Args) != 1 || call.Ellipsis.IsValid() || !isSelectorOf(call.Fun, pkg, name) {
		return nil, false
	}
	return call.Args[0], true
}

func isIdentNamed(expr ast.Expr, name string) bool {
	ident, isIdent := expr.(*ast.Ident)
	return isIdent && ident.Name == name
}

// importsPackage says whether the file imports the path under the name, which is the name that the guard reads it by.
func importsPackage(file *ast.File, name, path string) bool {
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool {
		return spec.Path.Value == path && (spec.Name == nil || spec.Name.Name == name)
	})
}

// declaresAny says whether the function declares a variable, constant or parameter of one of the names, which would shadow a package.
func declaresAny(function *ast.FuncDecl, names ...string) bool {
	declared := false
	ast.Inspect(function, func(node ast.Node) bool {
		declared = declared || slices.ContainsFunc(declaredIdents(node), func(ident *ast.Ident) bool {
			return slices.Contains(names, ident.Name)
		})
		return true
	})
	return declared
}

// declaredIdents is the names that the node declares, when it is a declaration of variables, constants, parameters or fields.
func declaredIdents(node ast.Node) []*ast.Ident {
	switch n := node.(type) {
	case *ast.AssignStmt:
		if n.Tok == token.DEFINE {
			return identsOf(n.Lhs...)
		}
	case *ast.ValueSpec:
		return n.Names
	case *ast.Field:
		return n.Names
	case *ast.RangeStmt:
		return identsOf(n.Key, n.Value)
	}
	return nil
}

// identsOf is the expressions that are plain names, in order.
func identsOf(exprs ...ast.Expr) []*ast.Ident {
	var idents []*ast.Ident
	for _, expr := range exprs {
		if ident, isIdent := expr.(*ast.Ident); isIdent {
			idents = append(idents, ident)
		}
	}
	return idents
}

// consentOptionsFaults permits only the literal initialization and the call
// that consumes it. No writes, aliases or delegates may change the logger.
func consentOptionsFaults(file *ast.File, function *ast.FuncDecl, variable string) []string {
	literal, uses, slogUses := consentOptionsLiteral(function, variable)
	if literal == nil || uses != 2 {
		return []string{"consent options must go directly from one application.Options initializer to application.New"}
	}
	if slogUses != 2 || !importsStandardSlog(file) || !hasDiscardLogger(literal) {
		return []string{"consent options must set Logger: slog.New(slog.DiscardHandler) and omit LogLevel"}
	}
	return nil
}

func consentOptionsLiteral(function *ast.FuncDecl, variable string) (*ast.CompositeLit, int, int) {
	var literal *ast.CompositeLit
	var uses, slogUses int
	ast.Inspect(function, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			switch n.Name {
			case variable:
				uses++
			case "slog":
				slogUses++
			}
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok && ident.Name == variable {
					literal = optionsLiteral(n, i)
				}
			}
		}
		return true
	})
	return literal, uses, slogUses
}

func importsStandardSlog(file *ast.File) bool {
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool {
		return spec.Path.Value == `"log/slog"` && (spec.Name == nil || spec.Name.Name == "slog")
	})
}

func hasDiscardLogger(literal *ast.CompositeLit) bool {
	for _, elt := range literal.Elts {
		pair, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, isIdent := pair.Key.(*ast.Ident); isIdent && key.Name == "Logger" {
			logger, isCall := pair.Value.(*ast.CallExpr)
			return isCall && len(logger.Args) == 1 && !logger.Ellipsis.IsValid() &&
				isSelectorOf(logger.Fun, "slog", "New") && isSelectorOf(logger.Args[0], "slog", "DiscardHandler") &&
				len(keysNamed(literal, "Logger", "LogLevel")) == 1
		}
	}
	return false
}

func TestWailsLoggingGuardRejectsOtherLoggerAndOptionsFlows(t *testing.T) {
	const (
		hostSource   = "main.go"
		discard      = "options := application.Options{Logger: slog.New(slog.DiscardHandler)}"
		mustDiscard  = "must set Logger: slog.New(slog.DiscardHandler) and omit LogLevel"
		mustBeDirect = "must go directly"
	)
	const (
		defaultOptions = `options := application.Options{Name: "host"}; `
		wrapped        = "options.Logger = slog.New(wailslog.New(application.DefaultLogger(options.LogLevel).Handler()))"
		changesLogging = "it changes the logger or the level"
	)
	for _, tc := range []struct {
		name, source, function, body, fault string
		wailslogImport                      string
	}{
		{"host default", hostSource, "main", `options := application.Options{Name: "host"}`, "", ""},
		{"host wrapped default logger", hostSource, "main", defaultOptions + wrapped, "", ""},
		{"host wrapped at another level", hostSource, "main",
			defaultOptions + "options.Logger = slog.New(wailslog.New(application.DefaultLogger(slog.LevelDebug).Handler()))", changesLogging, ""},
		{"host wrapped over another logger", hostSource, "main",
			defaultOptions + "options.Logger = slog.New(wailslog.New(slog.Default().Handler()))", changesLogging, ""},
		{"host wrapped with attributes", hostSource, "main",
			defaultOptions + "options.Logger = slog.New(wailslog.New(application.DefaultLogger(options.LogLevel).Handler()).WithAttrs(nil))",
			changesLogging, ""},
		{"host wrapped in another wrapper", hostSource, "main",
			defaultOptions + "options.Logger = slog.New(other.New(application.DefaultLogger(options.LogLevel).Handler()))", changesLogging, ""},
		{"host wrapped for the level of another variable", hostSource, "main",
			defaultOptions + "options.Logger = slog.New(wailslog.New(application.DefaultLogger(other.LogLevel).Handler()))", changesLogging, ""},
		{"host wrapped twice", hostSource, "main", defaultOptions + wrapped + "; " + wrapped, "wrapped more than once", ""},
		{"host wrapped then level raised", hostSource, "main", defaultOptions + wrapped + "; options.LogLevel = slog.LevelDebug", changesLogging, ""},
		{"host wrapped by a shadowed package", hostSource, "main", `wailslog := fake(); ` + defaultOptions + wrapped, changesLogging, ""},
		{"host wrapped by another package", hostSource, "main", defaultOptions + wrapped, changesLogging, `"example.com/wailslog"`},
		{"host discard refused", hostSource, "main", discard, "the literal sets Logger", ""},
		{"other file refused", hostSource, "newWailsDialog", discard, "the literal sets Logger", ""},
		{"other child function refused", consentChildSource, "other", discard, "the literal sets Logger", ""},
		{"consent exact discard", consentChildSource, "newWailsDialog", discard, "", ""},
		{"consent missing logger", consentChildSource, "newWailsDialog", "options := application.Options{}", mustDiscard, ""},
		{"consent logging handler", consentChildSource, "newWailsDialog",
			`options := application.Options{Logger: slog.Default()}`, mustDiscard, ""},
		{"consent level override", consentChildSource, "newWailsDialog",
			`options := application.Options{Logger: slog.New(slog.DiscardHandler), LogLevel: slog.LevelDebug}`, mustDiscard, ""},
		{"consent reassignment", consentChildSource, "newWailsDialog", discard + "; options.Logger = nil", mustBeDirect, ""},
		{"consent delegated mutation", consentChildSource, "newWailsDialog", discard + "; configure(&options)", mustBeDirect, ""},
		{"consent shadowed slog", consentChildSource, "newWailsDialog", "slog := fakeSlog(); " + discard, mustDiscard, ""},

		{"consent wrapped default logger refused", consentChildSource, "newWailsDialog", "options := application.Options{}; " + wrapped, mustBeDirect, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wailslog := cmp.Or(tc.wailslogImport, wailslogImport)
			source := fmt.Sprintf(`package fixture
import ("log/slog"; "github.com/wailsapp/wails/v3/pkg/application"; wailslog %s)
func %s() { %s; application.New(options) }`, wailslog, tc.function, tc.body)
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, tc.source, source, parser.SkipObjectResolution)
			require.NoError(t, err)
			calls := newApplicationCalls(file)
			require.Len(t, calls, 1)
			faults := handedOptionsFaults(fset, map[string]*ast.File{tc.source: file}, tc.source, calls[0])
			if tc.fault == "" {
				require.Empty(t, faults)
			} else {
				require.Contains(t, strings.Join(faults, "\n"), tc.fault)
			}
		})
	}
}

// optionsUses is what the statements under root do to the options variable that they must not, the names of the functions that they
// hand its address to, and how many times they define it from an application.Options literal that sets neither Logger nor LogLevel.
// The allowed assignments are the ones that the host may make to the logger (see wrappedDefaultLoggers); the delegates have none.
func optionsUses(fset *token.FileSet, root ast.Node, variable string, allowed map[*ast.AssignStmt]bool) ([]string, []string, int) {
	var faults, delegates []string
	defined := 0
	handedOn := map[*ast.UnaryExpr]bool{}
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			assigned, defines := assignmentFaults(fset, n, variable, allowed)
			faults, defined = append(faults, assigned...), defined+defines
		case *ast.IncDecStmt:
			if setsLogging(n.X, variable) {
				faults = append(faults, fset.Position(n.Pos()).String()+": it changes the logger or the level")
			}
		case *ast.CallExpr:
			called, fault := callUses(fset, n, variable, handedOn)
			delegates, faults = append(delegates, called...), append(faults, fault...)
		case *ast.UnaryExpr:
			if n.Op == token.AND && rootName(n.X) == variable && !handedOn[n] {
				faults = append(faults, fset.Position(n.Pos()).String()+": its address is taken, other than to hand it to a function")
			}
		}
		return true
	})
	return faults, delegates, defined
}

// callUses is what a call does with the options variable: the names of the functions that it hands its address to (it marks that
// address as handed on), and a fault for a method that it calls of it.
func callUses(fset *token.FileSet, call *ast.CallExpr, variable string, handedOn map[*ast.UnaryExpr]bool) ([]string, []string) {
	var delegates, faults []string
	for _, argument := range call.Args {
		address, isAddress := argument.(*ast.UnaryExpr)
		if !isAddress || address.Op != token.AND || rootName(address.X) != variable {
			continue
		}
		if direct, isDirect := address.X.(*ast.Ident); isDirect && direct.Name == variable {
			handedOn[address] = true
			delegates = append(delegates, calleeName(call))
		}
	}
	if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
		if direct, isDirect := selector.X.(*ast.Ident); isDirect && direct.Name == variable {
			faults = append(faults, fset.Position(call.Pos()).String()+": a method of it is called")
		}
	}
	return delegates, faults
}

// calleeName is the name that a call is made by, without the package.
func calleeName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

// delegateFaults is what, in the functions of the host that are called name and take the options by pointer, lets them set a logger
// or a level; they may not hand the options on again.
func delegateFaults(fset *token.FileSet, files map[string]*ast.File, name string) []string {
	var faults []string
	found := 0
	for _, file := range files {
		for _, decl := range file.Decls {
			function, isFunction := decl.(*ast.FuncDecl)
			if !isFunction || function.Name.Name != name || function.Body == nil {
				continue
			}
			for _, parameter := range optionsParameters(function) {
				found++
				inner, further, _ := optionsUses(fset, function.Body, parameter, nil)
				faults = append(faults, inner...)
				for _, next := range further {
					faults = append(faults, fset.Position(function.Pos()).String()+": it hands the options on to "+next+", which this test does not read")
				}
			}
		}
	}
	if found == 0 {
		faults = append(faults, name+": no function of the host that takes application.Options by pointer is called that")
	}
	return faults
}

// optionsParameters is the names of the parameters of the function that are an *application.Options, but for the blank ones.
func optionsParameters(function *ast.FuncDecl) []string {
	var names []string
	for _, field := range function.Type.Params.List {
		star, isStar := field.Type.(*ast.StarExpr)
		if !isStar || !isApplicationOptionsType(star.X) {
			continue
		}
		for _, name := range field.Names {
			if name.Name != "_" {
				names = append(names, name.Name)
			}
		}
	}
	return names
}

// assignmentFaults is what an assignment does to the options variable that it must not: it answers the faults, and how many times the
// statement defines the variable from an application.Options literal that sets neither Logger nor LogLevel.
func assignmentFaults(fset *token.FileSet, assignment *ast.AssignStmt, variable string, allowed map[*ast.AssignStmt]bool) ([]string, int) {
	if allowed[assignment] {
		return nil, 0
	}
	var faults []string
	defined := 0
	for i, lhs := range assignment.Lhs {
		if ident, isIdent := lhs.(*ast.Ident); isIdent && ident.Name == variable {
			literal := optionsLiteral(assignment, i)
			if literal == nil {
				faults = append(faults, fset.Position(assignment.Pos()).String()+": the variable is assigned something else")
				continue
			}
			defined++
			for _, key := range keysNamed(literal, "Logger", "LogLevel") {
				faults = append(faults, fset.Position(literal.Pos()).String()+": the literal sets "+key)
			}
			continue
		}
		if setsLogging(lhs, variable) {
			faults = append(faults, fset.Position(assignment.Pos()).String()+": it changes the logger or the level")
		}
	}
	return faults, defined
}

// optionsLiteral is the application.Options literal that the assignment defines its i-th variable from, or nil.
func optionsLiteral(assignment *ast.AssignStmt, i int) *ast.CompositeLit {
	if assignment.Tok != token.DEFINE || len(assignment.Lhs) != len(assignment.Rhs) {
		return nil
	}
	literal, isLiteral := assignment.Rhs[i].(*ast.CompositeLit)
	if !isLiteral || !isApplicationOptionsType(literal.Type) {
		return nil
	}
	return literal
}

// setsLogging says whether the expression is the Logger or the LogLevel of the variable.
func setsLogging(expr ast.Expr, variable string) bool {
	selector, isSelector := expr.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	if root, isRoot := selector.X.(*ast.Ident); isRoot {
		return root.Name == variable && (selector.Sel.Name == "Logger" || selector.Sel.Name == "LogLevel")
	}
	return setsLogging(selector.X, variable)
}

// rootName is the name of the variable that the expression selects from, indexes or dereferences, or "".
func rootName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.StarExpr:
			expr = e.X
		default:
			return ""
		}
	}
}

// isSelectorOf matches pkg.name.
func isSelectorOf(expr ast.Expr, pkg, name string) bool {
	selector, isSelector := expr.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	root, isIdent := selector.X.(*ast.Ident)
	return isIdent && root.Name == pkg && selector.Sel.Name == name
}

// isApplicationOptionsType matches application.Options.
func isApplicationOptionsType(expr ast.Expr) bool {
	return isSelectorOf(expr, "application", "Options")
}

// keysNamed is the keys of the literal that are one of the names.
func keysNamed(literal *ast.CompositeLit, names ...string) []string {
	var keys []string
	for _, element := range literal.Elts {
		pair, isPair := element.(*ast.KeyValueExpr)
		if !isPair {
			continue
		}
		if key, isIdent := pair.Key.(*ast.Ident); isIdent && slices.Contains(names, key.Name) {
			keys = append(keys, key.Name)
		}
	}
	return keys
}
