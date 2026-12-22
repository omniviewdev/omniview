package graphhistorytest

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The sentences of what a statement is refused for: a procedure where the query runs none ([graphhistory.StatementQuery.NoProcedures]),
// and every word that writes. Both are held by the history itself, whatever a host checked before it asked.
const (
	sentenceStatementProcedures = "statement: a query that runs no procedure refuses a call of one, to run or to explain, before it is planned, and runs every other statement"
	sentenceStatementWords      = "statement: a word that writes is refused at the word wherever it stands, after a comment and in a second statement too, and writes nothing"
)

// statementWidgets is how many widgets the statement world holds.
const statementWidgets = 3

// refusedStatement runs a statement that must be refused, and says that it was, with no envelope, at the place of the wrong text, and with
// the code when one is given.
func (k *kit) refusedStatement(query graphhistory.StatementQuery, wrong, code string, relation placeRelation) {
	k.t.Helper()
	result, err := k.b.Statement(k.ctx, query)
	if len(result.Envelope) != 0 {
		k.t.Errorf("%q: a statement that must be refused has an answer of %d bytes", query.Text, len(result.Envelope))
	}
	wantRefusal(k.t, query.Text, query.Text, err, wrong, relation)
	if diagnostic, ok := graphhistory.DiagnosticOf(err); ok && code != "" && diagnostic.Code != code {
		k.t.Errorf("%q: the refusal has the code %q, and not %q", query.Text, diagnostic.Code, code)
	}
}

// refusalQuery is a query of a statement over the statement world, which runs procedures unless it says otherwise.
func refusalQuery(allow []graphhistory.Population, text string, explain, noProcedures bool) graphhistory.StatementQuery {
	return graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Weak: false, Explain: explain, NoProcedures: noProcedures, MaxRows: 0, Allow: allow}
}

// wantWidgetRows runs a statement that must be read, and says how many rows it answers.
func (k *kit) wantWidgetRows(query graphhistory.StatementQuery, rows int) {
	k.t.Helper()
	result, err := k.b.Statement(k.ctx, query)
	if err != nil {
		k.t.Errorf("%q: the statement was refused: %v", query.Text, err)
		return
	}
	if got := k.read(result).Rows; len(got) != rows {
		k.t.Errorf("%q: the statement answered %d rows, and not %d", query.Text, len(got), rows)
	}
}

// wantUnwritten says that the statement world holds what it held.
func (k *kit) wantUnwritten(allow []graphhistory.Population) {
	k.t.Helper()
	wantList(k.t, "the widgets after statements were refused", k.widgetsNow(allow), []string{matchW0, matchW1, matchW2})
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	if len(catalog.Types) != 2 || catalog.Types[0].Count+catalog.Types[1].Count != 4 {
		k.t.Errorf("a statement that was refused changed what the history holds: %v", catalog.Types)
	}
}

func sentenceStatementRefusesProcedures(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	for _, test := range []struct{ text, word string }{
		{"CALL graph.catalog({facet: 'populations'}) YIELD kind RETURN kind", wordProcedure},
		{"call graph.catalog({facet: 'populations'})", "call"},
		{"CALL nothing.here()", wordProcedure},
		{"EXPLAIN CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"AS OF '2026-01-01T00:00:00Z' CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"// a note\n/* and another */ CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"AS OF now() CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"AS OF $at CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"EXPLAIN AS OF now() - duration('PT1H') CALL graph.catalog({facet: 'populations'})", wordProcedure},
		{"AS OF '2026-01-01T00:00:00Z' + duration('PT1H') CALL graph.catalog({facet: 'populations'})", wordProcedure},
	} {
		for _, explain := range []bool{false, true} {
			// The same text is run first as a window runs it, whatever it is answered: a history that keeps the plan of it does not reuse it for a guest.
			_, _ = k.b.Statement(k.ctx, refusalQuery(allow, test.text, explain, false))
			// The code is one that the language of a provider spells as the reference does.
			k.refusedStatement(refusalQuery(allow, test.text, explain, true), test.word, codeUnsupportedClause, placeIs)
		}
	}
	// The word as a value, or in a comment, calls nothing.
	k.wantWidgetRows(refusalQuery(allow, widgetNames, false, true), statementWidgets)
	k.wantWidgetRows(refusalQuery(allow, "MATCH (w:widgets {name: 'CALL'}) RETURN w.name", false, true), 0)
	k.wantWidgetRows(refusalQuery(allow, widgetNames+" // CALL graph.catalog()", false, true), statementWidgets)
	k.wantUnwritten(allow)
	k.wantProceduresRefusedWhileCleared(allow)
}

// wantProceduresRefusedWhileCleared says that a call of a procedure is refused before anything of the history is looked for: while a pass clears the one environment of
// the list, which a read then does not find, the refusal is the same.
func (k *kit) wantProceduresRefusedWhileCleared(allow []graphhistory.Population) {
	k.t.Helper()
	step, err := k.b.Clear(k.ctx, graphhistory.ClearRequest{Environment: k.env, Before: "", MaxRows: 1, Abandon: false})
	k.must("Clear", err)
	if !step.More {
		k.t.Fatalf("a step of one row cleared the whole environment")
	}
	if _, err = k.b.Statement(k.ctx, refusalQuery(allow, widgetNames, false, true)); !notFound(err) {
		k.t.Errorf("a statement of an environment that is being cleared was answered with %v, and not as one of an environment that is not held", err)
	}
	for _, explain := range []bool{false, true} {
		k.refusedStatement(refusalQuery(allow, "CALL graph.catalog({facet: 'populations'})", explain, true), wordProcedure, codeUnsupportedClause, placeIs)
	}
	_, err = k.b.Clear(k.ctx, graphhistory.ClearRequest{Environment: k.env, Before: step.Before, MaxRows: 0, Abandon: true})
	k.must("Clear", err)
}

func sentenceStatementRefusesEveryWrite(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	for _, test := range []struct{ text, word string }{
		{"MERGE (w:widgets {name: 'w-9'})", wordMerge},
		{"merge (w:widgets {name: 'w-9'})", "merge"},
		{"MATCH (w:widgets) REMOVE w.name", wordRemove},
		{"DROP INDEX widgets", "DROP"},
		{"LOAD CSV FROM 'x' AS row RETURN row", "LOAD"},
		{"MATCH (w:widgets) FOREACH (x IN w.name)", "FOREACH"},
		{"MATCH (w:widgets) DETACH DELETE w", wordDetach},
		{"MATCH (w:widgets) RETURN w.name SET w.name = 'x'", "SET"},
		{"MATCH (w:widgets) RETURN w.name LIMIT 1 CREATE (x:widgets {name: 'w-9'})", wordCreate},
		{"// a note\nDELETE w", wordDelete},
		{"/* a note */ MERGE (w:widgets {name: 'w-9'})", wordMerge},
		{"MATCH (w:widgets) RETURN w.name /* then */ REMOVE w.name", wordRemove},
		{"PROFILE DELETE w", wordDelete},
		{"PROFILE MATCH (w:widgets) DETACH DELETE w", wordDetach},
	} {
		for _, explain := range []bool{false, true} {
			k.refusedStatement(refusalQuery(allow, test.text, explain, false), test.word, codeWriteClause, placeIs)
		}
	}
	// A second statement is refused at the word it begins with, whatever it does.
	for _, test := range []struct {
		text, wrong string
		relation    placeRelation
	}{
		{"MATCH (w:widgets) RETURN w.name; DELETE w", wordDelete, placeIs},
		{"MATCH (g:gadgets) RETURN g.name; EXPLAIN MATCH (w:widgets) RETURN w.name", "EXPLAIN", placeIs},
	} {
		k.refusedStatement(refusalQuery(allow, test.text, false, false), test.wrong, "", test.relation)
	}
	// One statement may end with a semicolon, and a word that writes is none in a comment or a value.
	k.wantWidgetRows(refusalQuery(allow, widgetNames+";", false, false), statementWidgets)
	k.wantWidgetRows(refusalQuery(allow, widgetNames+" // DELETE w", false, false), statementWidgets)
	k.wantWidgetRows(refusalQuery(allow, "MATCH (w:widgets {name: 'DELETE'}) RETURN w.name", false, false), 0)
	k.wantUnwritten(allow)
}
