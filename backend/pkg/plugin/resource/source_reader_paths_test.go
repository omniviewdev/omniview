package resource

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Rows reach a reader of a session through a short list of functions, and each of them runs only in a critical section that took the session's lock with the host's answers
// (lockAdmitted), or for an empty snapshot, which carries no rows. This test lists, for each function that hands rows to a reader, every function that calls it. A new path
// that hands rows to a reader fails here until it is added, which is the moment to say how it takes the ticket; and the functions that give rows to a view ask the ticket before they do.
func TestEveryPathThatHandsRowsToAReaderIsListed(t *testing.T) {
	// callee: the functions that may call it.
	expected := map[string][]string{
		// A view is built from the rows the session holds. The delivery of the data plane (viewdata.Delivery) hands the events of the views to the windows.
		"syncLocked": {
			"(*controller).syncView",                         // lockAdmitted
			"(*sourceSession).deliverSnapshotLocked",         // the ticket of the caller's critical section
			"(*sourceSession).publishStatusLocked",           // empty: access was lost and the members were retired first
			"(*sourceSession).retireMismatchedBindingLocked", // empty: the members were retired first
			"(*sourceView).resyncAdmitted",                   // lockAdmitted: the view of a window that was not told what it made is built again (windowQueue.tell)
			"(*sourceView).retrySnapshotLocked",              // lockAdmitted, in the retry
			"(*sourceView).statusLocked",                     // the ticket of the caller's critical section, or no rows
			"(*sourceView).changesLocked",                    // after a queue overflow, inside the ticket that admitted the changes
			"(*sourceView).emitLoop",                         // lockAdmitted, in the catch-up
			"(*sourceSession).refreshViewFor",                // lockAdmitted: the refresh of a page on a session that the host records
		},
		// lockAdmitted: the worker asks for each chunk of the rows of a session that is still read.
		"loadingRows":   {"(*sourceView).emitLoop"},
		"changesLocked": {"(*sourceSession).deliverChangesLocked"},
		// Both sinks, and the admission and cancellation of queued deliveries, check the view's revision.
		"deliveryCurrent": {
			"(*windowQueue).tell", "(*Delivery).Pull", "(*Delivery).Add", "(*Delivery).Cancel",
			"(*pendingViewEvent).needsAdmission", "(*windowQueue).readmitLocked",
		},
		"readmitLocked": {"(*windowQueue).tell", "(*Delivery).Pull"},
		// The session builds its views from the snapshot it holds, or from the changes it applied.
		"deliverSnapshotLocked": {
			"(*sourceSession).commitSnapshotLocked", "(*sourceSession).refreshLocked", "(*sourceSession).resetLocked",
			"(*sourceSession).tellAgainLocked", // lockAdmitted (describeFromCatalog, tellAgain): a new catalog changed what the rows may be named by
		},
		"deliverChangesLocked": {"(*sourceSession).applyLocked"},
		// The search stores of the windows are fed.
		"publishSearchSnapshotLocked": {"(*controller).openAdmitted", "(*sourceSession).observeSearchSnapshotLocked", "(*sourceSession).refreshSearchCatalog"},
		"observeSearchSnapshotLocked": {"(*sourceSession).commitSnapshotLocked"},
		"observeSearchChangesLocked":  {"(*sourceSession).applyLocked"},
		// A session reads its source again and sends the rows it holds to its readers again: a refresh. Each of its callers takes the ticket first (lockAdmitted), which the check below
		// holds them to: a reader's retry of the sources of a connection, a window's refresh of its view, a reader that joins a session that failed, the end of an action run (source_run_refresh.go) and the host's own reading
		// again of a linked source that no view reads.
		"refreshBoundLocked": {
			"(*sourceSession).refresh", "(*sourceSession).refreshViewFor", "(*sourceSession).refreshAfterRun", "(*sourceSession).restartFailed", "(*visualDemand).refresh",
			"(*sourceSession).askNow", "(*sourceSession).divide", // the source said which part of the scope may be read (source_ask.go)
		},
	}
	found, gates, calls := callSitesOf(t, expected)
	for callee, callers := range expected {
		slices.Sort(callers)
		require.Equal(t, callers, found[callee], "the functions that call %s are the ones listed", callee)
	}
	require.True(t, gates["(*sourceView).syncLocked"], "a view asks the ticket before it is built from the rows of the session")
	require.True(t, gates["(*sourceView).changesLocked"], "and before it is given a batch of changes")
	require.True(t, gates["(*sourceView).loadingRows"], "and before it is told rows of a session that is still read")
	for _, refresher := range expected["refreshBoundLocked"] {
		require.True(t, calls[refresher]["lockAdmitted"], "%s takes the session's lock with the host's answers (lockAdmitted) before it refreshes the session", refresher)
	}
}

// callSitesOf finds, in the files of the package that are not tests, the functions that call each of the callees, the functions that ask the ticket (admitsLocked), and what every
// function calls.
func callSitesOf(t *testing.T, callees map[string][]string) (map[string][]string, map[string]bool, map[string]map[string]bool) {
	t.Helper()
	found := map[string][]string{}
	gates := map[string]bool{}
	calls := map[string]map[string]bool{}
	for _, fn := range productionFunctions(t) {
		owner := functionName(fn)
		calls[owner] = map[string]bool{}
		for _, callee := range calledIn(fn.Body) {
			calls[owner][callee] = true
			if _, listed := callees[callee]; listed && (callee != "changesLocked" || owner != "(*sourceView).changesLocked") {
				found[callee] = append(found[callee], owner)
			}
			if callee == "admitsLocked" {
				gates[owner] = true
			}
		}
	}
	for callee, callers := range found {
		slices.Sort(callers)
		found[callee] = slices.Compact(callers)
	}
	return found, gates, calls
}

// productionFunctions are the functions, with their bodies, of the files of the package that are not tests, and of the data plane (backend/pkg/viewdata), which tells a window what
// the views of this package make and asks the host again about the recipient at each hand-off.
func productionFunctions(t *testing.T) []*ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	plane, err := filepath.Glob("../../viewdata/*.go")
	require.NoError(t, err)
	files = append(files, plane...)
	var functions []*ast.FuncDecl
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, parseErr)
		for _, decl := range file.Decls {
			if fn, isFunc := decl.(*ast.FuncDecl); isFunc && fn.Body != nil {
				functions = append(functions, fn)
			}
		}
	}
	return functions
}

// calledIn is the names of the methods that the body calls.
func calledIn(body *ast.BlockStmt) []string {
	var names []string
	ast.Inspect(body, func(n ast.Node) bool {
		if call, isCall := n.(*ast.CallExpr); isCall {
			if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
				names = append(names, selector.Sel.Name)
			}
		}
		return true
	})
	return names
}

// functionName is the name of a function as the list above writes it: (*T).name for a method.
func functionName(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return fn.Name.Name
	}
	if star, isStar := fn.Recv.List[0].Type.(*ast.StarExpr); isStar {
		if receiver, isIdent := star.X.(*ast.Ident); isIdent {
			return "(*" + receiver.Name + ")." + fn.Name.Name
		}
	}
	if receiver, isIdent := fn.Recv.List[0].Type.(*ast.Ident); isIdent {
		return "(" + receiver.Name + ")." + fn.Name.Name
	}
	return fn.Name.Name
}
