package main

import (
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
		"GetCredentialDeclarations": auditgate.Allow,
		"GetCredentialPlainFields":  auditgate.Deny,
		"ListCredentials":           auditgate.Allow,
		"ListCredentialTypes":       auditgate.Allow,
		"ListCredentialUses":        auditgate.Allow,
		"ListCredentialBindings":    auditgate.Allow,
		"GetCredentialStoreStatus":  auditgate.Allow,
		"ListCredentialIssuers":     auditgate.Allow,
		"ListCredentialCandidates":  auditgate.Allow,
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

// Wails logs the raw arguments of every bound call at its debug level, which is outside what a Go type can control: the host must keep
// that level off, by leaving the logger and the level of the application to the framework's own defaults (info in a development
// build, none in a production build). The test follows the options value that is handed to application.New, and not the literal that
// it begins as: it has to be a variable that one application.Options literal defines, whose literal sets neither Logger nor LogLevel,
// and that nothing in the function that hands it on sets the logger or the level of, replaces whole, takes the address of (but to
// hand it to a function that the test reads in the same way) or calls a method of. A host that builds its options another way fails
// the test, to be given a rule that says what it does. The line of that log is written for the result of a call too, and not only for its
// arguments: the value that callAction (B-34, packages/omniviewdev-runtime/src/ui/callAction.ts) answers for a revealed Secret key would be in it,
// so this test also guards the promise that such a value is held by the component that asked for it and by nothing else. Check the line again
// (pkg/application/messageprocessor_call.go, "Binding call complete") whenever the Wails version changes.
func TestTheOptionsHandedToWailsSetNeitherLoggerNorLogLevel(t *testing.T) {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	hostGoSources(t, func(path string, source []byte) {
		file, err := parser.ParseFile(fset, path, source, parser.SkipObjectResolution)
		require.NoError(t, err, path)
		files[path] = file
	})
	handedOn := 0
	for path, file := range files {
		for _, call := range newApplicationCalls(file) {
			handedOn++
			require.Empty(t, handedOptionsFaults(fset, files, call.function, call.handed),
				"%s: Wails logs the raw arguments of a call, and so the material of CreateCredential, at its debug level", path)
		}
	}
	require.Equal(t, 2, handedOn, "the host hands options to application.New in two places, the application and the native profile "+
		"cleanup helper, and this test follows both: one that is added has to be read as they are")
}

// newApplicationCall is a call of application.New, and the function that makes it.
type newApplicationCall struct {
	function *ast.FuncDecl
	handed   ast.Expr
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

// handedOptionsFaults is what, in the function that calls application.New, lets the options that it hands over set a logger or a level.
func handedOptionsFaults(fset *token.FileSet, files map[string]*ast.File, function *ast.FuncDecl, handed ast.Expr) []string {
	variable, isVariable := handed.(*ast.Ident)
	if !isVariable {
		return []string{fset.Position(handed.Pos()).String() + ": it is not a variable that this test follows"}
	}
	faults, delegates, defined := optionsUses(fset, function.Body, variable.Name)
	if defined != 1 {
		faults = append(faults, fmt.Sprintf("it is defined by an application.Options literal %d times, and must be once", defined))
	}
	for _, name := range delegates {
		faults = append(faults, delegateFaults(fset, files, name)...)
	}
	return faults
}

// optionsUses is what the statements under root do to the options variable that they must not, the names of the functions that they
// hand its address to, and how many times they define it from an application.Options literal that sets neither Logger nor LogLevel.
func optionsUses(fset *token.FileSet, root ast.Node, variable string) ([]string, []string, int) {
	var faults, delegates []string
	defined := 0
	handedOn := map[*ast.UnaryExpr]bool{}
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			assigned, defines := assignmentFaults(fset, n, variable)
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
				inner, further, _ := optionsUses(fset, function.Body, parameter)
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
func assignmentFaults(fset *token.FileSet, assignment *ast.AssignStmt, variable string) ([]string, int) {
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
